package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/modelcatalog"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// providerRouteReviewFixture stores synthetic evidence through the isolated operator connection.
// providerRouteReviewFixture хранит синтетическое свидетельство через изолированное подключение оператора.
//
//go:embed testdata/sql/provider_route_review_fixture.sql
var providerRouteReviewFixture string

// TestProviderRouteRegistrationComponent exercises saved requests, exact replay, guarded withdrawal
// and separation from provider-account and rollout authority on isolated PostgreSQL.
// TestProviderRouteRegistrationComponent проверяет сохранение заявки, точный повтор, условный отзыв
// и отделение от полномочий аккаунта и установки на одноразовой PostgreSQL.
func TestProviderRouteRegistrationComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	owner := func(operation string) value.Principal {
		return resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
			ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
			CallerWorkload: "control-api-gateway", Operation: operation,
		}, "control-api-gateway")
	}
	submit := owner(providerRouteRegistrationSubmitOperation)
	read := owner(providerRouteRegistrationListOperation)
	withdraw := owner(providerRouteRegistrationCancelOperation)
	const document = `{"schema":"kodex.model-provider-registration/v1","provider_id":"candidate-model-provider","base_url":"https://models.example.com/v1","api":"RESPONSES","route_kind":"DIRECT","models":[{"id":"test-model","context_window_tokens":32768,"maximum_output_tokens":4096}]}`
	input := command.Command{Kind: command.SubmitProviderRouteRegistration, Principal: submit,
		Mutation: value.Mutation{IdempotencyKey: "route-registration-create"},
		Payload:  command.ProviderRouteRegistrationInput{Document: []byte(document)},
	}
	if page, err := service.ListProviderRouteRegistrations(ctx, read); err != nil || len(page.Items) != 0 {
		t.Fatalf("new organization did not have an empty history: %d %v", len(page.Items), err)
	}
	if _, err := service.ListProviderRouteRegistrations(ctx, submit); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("write authority could read requests: %v", err)
	}
	wrong := input
	wrong.Principal = owner("platform.command.provider-accounts.create")
	if _, err := service.Execute(ctx, wrong); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("account authority created a route request: %v", err)
	}
	initial, err := service.Execute(ctx, input)
	if err != nil || initial.ProviderRouteRegistration == nil || initial.ProviderRouteRegistration.State != "SUBMITTED" ||
		initial.ProviderRouteRegistration.Version != 1 || initial.ProviderRouteRegistration.DefinitionKey != "opencode-candidate-model-provider" {
		t.Fatalf("submission did not persist its request: %#v %v", initial.ProviderRouteRegistration, err)
	}
	item := *initial.ProviderRouteRegistration
	replay := input
	replay.Payload = command.ProviderRouteRegistrationInput{Document: []byte(" \n" + document + "\n")}
	again, err := service.Execute(ctx, replay)
	if err != nil || again.ProviderRouteRegistration == nil || again.ProviderRouteRegistration.Ref != item.Ref ||
		again.ProviderRouteRegistration.Version != item.Version || again.ProviderRouteRegistration.RegistrationSHA256 != item.RegistrationSHA256 {
		t.Fatalf("canonical replay lost the original receipt: %v", err)
	}
	replay.Payload = command.ProviderRouteRegistrationInput{Document: []byte(strings.Replace(document, "test-model", "other-model", 1))}
	if _, err := service.Execute(ctx, replay); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("changed proposal reused past receipt: %v", err)
	}
	replay.Mutation.IdempotencyKey = "route-registration-duplicate"
	if _, err := service.Execute(ctx, replay); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("second pending proposal used the same provider ID: %v", err)
	}
	_, rewriteErr := pool.Exec(ctx, "UPDATE control_plane.model_provider_route_registrations SET provider_id='replaced' WHERE ref=$1", item.Ref)
	var permissionErr *pgconn.PgError
	if !errors.As(rewriteErr, &permissionErr) || permissionErr.Code != "42501" {
		t.Fatalf("database did not protect immutable request column privileges: %v", rewriteErr)
	}

	stale := int64(2)
	cancelInput := command.Command{Kind: command.CancelProviderRouteRegistration, Principal: withdraw,
		Mutation: value.Mutation{IdempotencyKey: "route-registration-cancel", ExpectedVersion: &stale},
		Payload:  command.ProviderRouteRegistrationInput{Ref: item.Ref},
	}
	if _, err := service.Execute(ctx, cancelInput); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale version cancelled the request: %v", err)
	}
	cancelInput.Mutation.ExpectedVersion = &item.Version
	cancelled, err := service.Execute(ctx, cancelInput)
	if err != nil || cancelled.ProviderRouteRegistration == nil || cancelled.ProviderRouteRegistration.State != "CANCELLED" ||
		cancelled.ProviderRouteRegistration.Version != 2 || cancelled.ProviderRouteRegistration.RegistrationSHA256 != item.RegistrationSHA256 {
		t.Fatalf("conditional withdrawal did not preserve the request digest: %v", err)
	}
	repeated, err := service.Execute(ctx, cancelInput)
	if err != nil || repeated.ProviderRouteRegistration == nil || repeated.ProviderRouteRegistration.Ref != item.Ref ||
		repeated.ProviderRouteRegistration.Version != 2 {
		t.Fatalf("withdrawal replay did not use the committed receipt: %v", err)
	}
	page, err := service.ListProviderRouteRegistrations(ctx, read)
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "CANCELLED" {
		t.Fatalf("cancelled proposal was not observable by its organization: %d %v", len(page.Items), err)
	}
	var requests, audits, definitions, routeEvents int
	err = pool.QueryRow(ctx, `SELECT
	    (SELECT count(*) FROM control_plane.model_provider_route_registrations WHERE ref=$1),
	    (SELECT count(*) FROM control_plane.audit_events WHERE resource_ref=$1 AND resource_kind='MODEL_PROVIDER_ROUTE_REGISTRATION'),
	    (SELECT count(*) FROM control_plane.provider_definitions WHERE stable_key=$2),
	    (SELECT count(*) FROM control_plane.outbox_events WHERE convert_from(payload,'UTF8')::jsonb->>'aggregateRef'=$1)`,
		item.Ref, item.DefinitionKey).Scan(&requests, &audits, &definitions, &routeEvents)
	if err != nil || requests != 1 || audits != 2 || definitions != 0 || routeEvents != 0 {
		t.Fatalf("unexpected effects: requests=%d audit=%d definitions=%d route events=%d err=%v", requests, audits, definitions, routeEvents, err)
	}

	input.Mutation.IdempotencyKey = "route-registration-after-withdrawal"
	replacement, err := service.Execute(ctx, input)
	if err != nil || replacement.ProviderRouteRegistration == nil || replacement.ProviderRouteRegistration.Ref == item.Ref {
		t.Fatalf("withdrawal prevented a later independent proposal: %v", err)
	}
	item = *replacement.ProviderRouteRegistration

	config, err := pgx.ParseConfig(os.Getenv("KODEX_CONTROL_PLANE_TEST_ADMIN_DSN"))
	runtimeConfig := pool.Config().ConnConfig
	if err != nil || config.User != "postgres" || config.Database != "postgres" ||
		config.Host != runtimeConfig.Host || config.Port != runtimeConfig.Port ||
		!strings.HasPrefix(runtimeConfig.Database, "kodex_assistant_test_") {
		t.Fatal("operator fixture did not identify the same disposable database")
	}
	config.Database = runtimeConfig.Database
	operator, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal("open exact disposable operator connection")
	}
	defer func() { _ = operator.Close(context.WithoutCancel(ctx)) }()
	const transitionSQL = `SELECT control_plane.transition_model_provider_route_registration(
	    $1::text,$2::bigint,$3::text,$4::text,$5::text,$6::text,$7::uuid,$8::uuid,$9::jsonb)`
	planSHA, catalogSHA := strings.Repeat("a", 64), strings.Repeat("b", 64)
	const clusterUID = "bebc5f8c-f2cc-4ff3-a4f8-47307f820b4a"
	const namespaceUID = "98f3b937-0801-4a47-88fc-0347be162208"
	err = pool.QueryRow(ctx, transitionSQL, item.Ref, item.Version, item.RegistrationSHA256, "approve",
		planSHA, catalogSHA, clusterUID, namespaceUID, nil).Scan(new([]byte))
	if !errors.As(err, &permissionErr) || permissionErr.Code != "42501" {
		t.Fatalf("application database identity acquired operator authority: %v", err)
	}
	transition := func(action, plan string, descriptor []byte, want string) *pgconn.PgError {
		t.Helper()
		var result struct {
			Ref                string `json:"ref"`
			State              string `json:"state"`
			Version            int64  `json:"version"`
			RegistrationSHA256 string `json:"registrationSha256"`
		}
		var raw []byte
		err := operator.QueryRow(ctx, transitionSQL, item.Ref, item.Version, item.RegistrationSHA256, action,
			plan, catalogSHA, clusterUID, namespaceUID, descriptor).Scan(&raw)
		if want == "" {
			var rejection *pgconn.PgError
			if !errors.As(err, &rejection) || rejection.Code != "23514" {
				t.Fatalf("operation %s crossed its installation guard: %v", action, err)
			}
			return rejection
		}
		if err != nil || json.Unmarshal(raw, &result) != nil || result.State != want || result.Ref != item.Ref ||
			result.RegistrationSHA256 != item.RegistrationSHA256 || result.Version != item.Version+1 {
			t.Fatalf("operator operation %s did not record %s: %v", action, want, err)
		}
		item.Version = result.Version
		return nil
	}
	transition("approve", planSHA, nil, "APPROVED")
	transition("begin", planSHA, nil, "")
	if _, err := operator.Exec(ctx, "UPDATE control_plane.installation_maintenance SET enabled=true WHERE singleton"); err != nil {
		t.Fatal(err)
	}
	transition("begin", strings.Repeat("e", 64), nil, "")
	transition("begin", planSHA, nil, "APPLYING")
	transition("reconcile", planSHA, nil, "RECONCILIATION_REQUIRED")
	transition("resume", planSHA, nil, "APPLYING")

	profile := runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("c", 40),
		Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp",
		ProviderID: item.ProviderID, BaseURL: "https://models.example.com/v1", AddressCIDRs: []string{"8.8.8.8/32"},
		API: runtimecontract.ModelAPIResponses, RouteKind: "DIRECT",
		Models: []runtimecontract.ModelProviderModel{{ID: "test-model", ContextWindowTokens: 32768, MaximumOutputTokens: 4096}},
	}
	if modelcatalog.RegistrationSHA256(profile) != item.RegistrationSHA256 {
		t.Fatal("fixture model descriptor differs from the request")
	}
	descriptor, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	transition("publish", planSHA, descriptor, "")
	catalog, err := repository.modelProviderCatalog.Clone()
	if err != nil {
		t.Fatal(err)
	}
	catalog.SourceRevision = profile.SourceRevision
	catalog.Providers = append(catalog.Providers, profile)
	if err := repository.ConfigureModelProviderCatalog(catalog); err != nil {
		t.Fatal(err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	transition("publish", planSHA, descriptor, "PUBLISHED")
	page, err = service.ListProviderRouteRegistrations(ctx, read)
	if err != nil || len(page.Items) != 2 || page.Items[0].State != "PUBLISHED" || page.Items[0].Ref != item.Ref {
		t.Fatalf("installed route receipt did not return to the organization: %v", err)
	}

	input.Mutation.IdempotencyKey = "decision-submission"
	input.Payload = command.ProviderRouteRegistrationInput{Document: []byte(strings.ReplaceAll(document, "candidate-model-provider", "review-provider"))}
	submission, err := service.Execute(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	pending := submission.ProviderRouteRegistration
	first := int64(1)
	approval := command.Command{Kind: command.ApproveProviderRouteRegistration, Principal: owner(providerRouteRegistrationApproveOperation),
		Mutation: value.Mutation{IdempotencyKey: "route-approval-1", ExpectedVersion: &first},
		Payload:  command.ProviderRouteRegistrationInput{Ref: pending.Ref, PlanSHA256: planSHA}}
	wrong = approval
	wrong.Principal = withdraw
	if _, err = service.Execute(ctx, wrong); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("withdrawal approved plan: %v", err)
	}
	if _, err = service.Execute(ctx, approval); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("approved without plan: %v", err)
	}
	if _, err = pool.Exec(ctx, providerRouteReviewFixture, pending.Ref, planSHA, catalogSHA, clusterUID, namespaceUID, "1 hour"); !errors.As(err, &permissionErr) || permissionErr.Code != "42501" {
		t.Fatalf("runtime wrote evidence: %v", err)
	}
	for _, ttl := range []string{"-1 minute", "5 minutes"} {
		if _, err = operator.Exec(ctx, providerRouteReviewFixture, pending.Ref, planSHA, catalogSHA, clusterUID, namespaceUID, ttl); err != nil {
			t.Fatal(err)
		}
		page, err = service.ListProviderRouteRegistrations(ctx, read)
		if err != nil || len(page.Items) == 0 || page.Items[0].Review == nil || !page.CanDecide {
			t.Fatalf("review unavailable: %v", err)
		}
		review := page.Items[0].Review
		if ttl == "-1 minute" {
			if review.Step != "WAITING" || review.PlanSHA256 != "" || len(review.Addresses) > 0 {
				t.Fatal("expired evidence exposed")
			}
			if _, err = service.Execute(ctx, approval); !errors.Is(err, errs.ErrVersionMismatch) {
				t.Fatalf("expired plan approved: %v", err)
			}
		} else if review.Step != "VERIFIED" || review.PlanSHA256 != planSHA || review.Protocol != "RESPONSES" || len(review.ModelIDs) != 1 || len(review.Addresses) != 1 {
			t.Fatal("missing route review details")
		}
	}
	wrong = approval
	wrong.Payload = command.ProviderRouteRegistrationInput{Ref: pending.Ref, PlanSHA256: catalogSHA}
	if _, err = service.Execute(ctx, wrong); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("wrong plan approved: %v", err)
	}
	for range 2 {
		confirmed, err := service.Execute(ctx, approval)
		if err != nil || confirmed.ProviderRouteRegistration.State != "APPROVED" || confirmed.ProviderRouteRegistration.Version != 2 {
			t.Fatalf("approval or replay failed: %v", err)
		}
	}
	if _, err = service.Execute(ctx, wrong); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("changed plan replayed confirmation: %v", err)
	}
	decline := command.Command{Kind: command.DeclineProviderRouteRegistration, Principal: owner(providerRouteRegistrationDeclineOperation),
		Mutation: value.Mutation{IdempotencyKey: "route-decline-1", ExpectedVersion: &first},
		Payload:  command.ProviderRouteRegistrationInput{Ref: pending.Ref, ReasonCode: "NETWORK_POLICY"}}
	if _, err = service.Execute(ctx, decline); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("declined approved plan: %v", err)
	}
	input.Mutation.IdempotencyKey = "decline-submission"
	input.Payload = command.ProviderRouteRegistrationInput{Document: []byte(strings.ReplaceAll(document, "candidate-model-provider", "decline-provider"))}
	submission, err = service.Execute(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	decline.Payload = command.ProviderRouteRegistrationInput{Ref: submission.ProviderRouteRegistration.Ref, ReasonCode: "NETWORK_POLICY"}
	denied, err := service.Execute(ctx, decline)
	if err != nil || denied.ProviderRouteRegistration.State != "DECLINED" {
		t.Fatalf("decline: %v", err)
	}
	page, err = service.ListProviderRouteRegistrations(ctx, read)
	if err != nil || page.Items[0].Review.ReasonCode != "NETWORK_POLICY" {
		t.Fatal("decline status not visible")
	}
	// После решения в интерфейсе никакая реплика не должна преждевременно включить новый маршрут.
	item = *pending
	item.Version = 2
	transition("begin", planSHA, nil, "")
	if _, err = operator.Exec(ctx, "UPDATE control_plane.installation_maintenance SET enabled=false WHERE singleton"); err != nil {
		t.Fatal(err)
	}
	transition("begin", planSHA, nil, "APPLYING")
	transition("invalidate", planSHA, nil, "")
	transition("reconcile", planSHA, nil, "RECONCILIATION_REQUIRED")
	transition("resume", planSHA, nil, "APPLYING")
	profile.ProviderID = item.ProviderID
	descriptor, err = json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if modelcatalog.RegistrationSHA256(profile) != item.RegistrationSHA256 {
		t.Fatal("reviewed descriptor does not match")
	}
	catalog.Providers = append(catalog.Providers, profile)
	if err = repository.ConfigureModelProviderCatalog(catalog); err != nil {
		t.Fatal(err)
	}
	checkEnabled := func(want bool) {
		t.Helper()
		var active, profileActive, existing bool
		if err := operator.QueryRow(ctx, `SELECT
          (SELECT enabled FROM control_plane.provider_definitions WHERE stable_key=$1),
          (SELECT enabled FROM control_plane.runtime_profiles WHERE provider=$1),
          (SELECT enabled FROM control_plane.provider_definitions WHERE stable_key='opencode-candidate-model-provider')`, item.DefinitionKey).Scan(&active, &profileActive, &existing); err != nil || !existing || active != want || profileActive != want {
			t.Fatalf("unexpected staged route: definition=%v profile=%v previous=%v error=%v", active, profileActive, existing, err)
		}
	}
	for range 2 {
		if err := repository.Bootstrap(ctx); err != nil {
			t.Fatal(err)
		}
		checkEnabled(false)
	}
	transition("publish", planSHA, descriptor, "")
	if _, err = operator.Exec(ctx, `UPDATE control_plane.provider_route_reviews SET step='VERIFYING', problem='TLS_FAILED'
        WHERE request_id=(SELECT id FROM control_plane.model_provider_route_registrations WHERE ref=$1)`, item.Ref); err != nil {
		t.Fatal(err)
	}
	transition("publish", planSHA, descriptor, "")
	checkEnabled(false)
	page, err = service.ListProviderRouteRegistrations(ctx, read)
	if err != nil || len(page.Items) == 0 || page.Items[0].Ref != item.Ref || page.Items[0].Review == nil ||
		page.Items[0].Review.Step != "VERIFYING" || page.Items[0].Review.ReasonCode != "TLS_FAILED" {
		t.Fatalf("publication TLS problem missing: %v", err)
	}
	if _, err = operator.Exec(ctx, `UPDATE control_plane.provider_route_reviews SET problem=''
        WHERE request_id=(SELECT id FROM control_plane.model_provider_route_registrations WHERE ref=$1)`, item.Ref); err != nil {
		t.Fatal(err)
	}
	// Ошибка записи аудита возникает после включения определения и профиля.
	// Оба изменения должны отмениться вместе с переходом заявки.
	if _, err = operator.Exec(ctx, `ALTER TABLE control_plane.audit_events ADD CONSTRAINT fixture_route_publish
	    CHECK (action <> 'controlplane.installation.model_provider_registration.publish') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if failure := transition("publish", planSHA, descriptor, ""); failure == nil || failure.ConstraintName != "fixture_route_publish" {
		t.Fatal("publication did not reach the failing audit constraint")
	}
	checkEnabled(false)
	if _, err = operator.Exec(ctx, "ALTER TABLE control_plane.audit_events DROP CONSTRAINT fixture_route_publish"); err != nil {
		t.Fatal(err)
	}
	transition("publish", planSHA, descriptor, "PUBLISHED")
	checkEnabled(true)
	transition("publish", planSHA, descriptor, "")
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	checkEnabled(true)

	// Повторы одобрения и публикации, а также отвергнутые команды не создают повторного аудита.
	var approved, reconciled, resumed, published, unexpected int
	err = operator.QueryRow(ctx, `SELECT
	  count(*) FILTER (WHERE a.action='controlplane.approve_provider_route_registration'
	      AND a.actor_id=r.decided_by AND a.safe_summary='i18n:MODEL_PROVIDER_ROUTE_REGISTRATION_APPROVED'),
	  count(*) FILTER (WHERE a.action='controlplane.installation.model_provider_registration.reconcile'),
	  count(*) FILTER (WHERE a.action='controlplane.installation.model_provider_registration.resume'),
	  count(*) FILTER (WHERE a.action='controlplane.installation.model_provider_registration.publish'
	      AND actor.ref='sys_platform' AND a.correlation_ref=r.ref),
	  count(*) FILTER (WHERE a.outcome<>'SUCCEEDED' OR a.safe_summary NOT IN (
	      'i18n:MODEL_PROVIDER_ROUTE_REGISTRATION_SUBMITTED','i18n:MODEL_PROVIDER_ROUTE_REGISTRATION_APPROVED',
	      'i18n:MODEL_PROVIDER_ROUTE_INSTALLATION_TRANSITIONED')),
	  count(*)
	FROM control_plane.audit_events a
	JOIN control_plane.model_provider_route_registrations r ON a.resource_ref=r.ref AND a.organization_id=r.organization_id
	JOIN control_plane.subjects actor ON actor.id=a.actor_id
	WHERE a.resource_kind='MODEL_PROVIDER_ROUTE_REGISTRATION' AND r.ref=$1 AND r.state='PUBLISHED'`, item.Ref).
		Scan(&approved, &reconciled, &resumed, &published, &unexpected, &audits)
	if err != nil || approved != 1 || reconciled != 1 || resumed != 1 || published != 1 || unexpected != 0 || audits != 6 {
		t.Fatalf("unexpected publication audit: approved=%d reconciled=%d resumed=%d published=%d unexpected=%d total=%d err=%v",
			approved, reconciled, resumed, published, unexpected, audits, err)
	}

	// Проверяем подлинное членство и выдачу права через прикладные команды.
	candidate := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000003530", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Route Reviewer", CallerWorkload: "control-api-gateway", Operation: providerRouteRegistrationListOperation,
	}
	if _, err := repository.ResolveProofAuthority(ctx, candidate); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("unbound reviewer: %v", err)
	}
	accounts, _, err := service.ListPlatformMembershipCandidates(ctx, read, query.Filter{Query: candidate.ExternalDisplayName, Page: query.Page{Size: 20}})
	if err != nil || len(accounts) != 1 {
		t.Fatalf("reviewer candidates: %v", err)
	}
	membership, err := service.Execute(ctx, command.Command{Kind: command.AddPlatformMembership, Principal: read,
		Mutation: value.Mutation{IdempotencyKey: "route-admin-add"}, Payload: command.PlatformMembershipInput{UserRef: accounts[0].Ref, Role: "ADMINISTRATOR", Active: true}})
	if err != nil || membership.Membership == nil {
		t.Fatalf("add route administrator: %v", err)
	}
	reviewer := func(operation string) value.Principal {
		principal := candidate
		principal.Operation = operation
		return resolvedTestPrincipal(t, ctx, repository, principal, "control-api-gateway")
	}
	decisionVisible := func(want bool) {
		t.Helper()
		actual, err := service.ListProviderRouteRegistrations(ctx, reviewer(providerRouteRegistrationListOperation))
		if err != nil || actual.CanDecide != want {
			t.Fatalf("administrator can decide=%v, want %v: %v", actual.CanDecide, want, err)
		}
	}
	decisionVisible(false)
	localRequest := command.Command{Kind: command.SubmitProviderRouteRegistration, Principal: reviewer(providerRouteRegistrationSubmitOperation),
		Mutation: value.Mutation{IdempotencyKey: "local-route-submit"},
		Payload:  command.ProviderRouteRegistrationInput{Document: []byte(`{"schema":"kodex.model-provider-registration/v1","provider_id":"lan-http","base_url":"http://192.168.10.50:8080/v1","api":"CHAT_COMPLETIONS","route_kind":"DIRECT","probe_mode":"MAX_TOKENS","models":[]}`)},
	}
	if _, err := service.Execute(ctx, localRequest); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("local route accepted without a grant: %v", err)
	}
	input.Mutation.IdempotencyKey = "route-admin-submit"
	input.Principal = reviewer(providerRouteRegistrationSubmitOperation)
	input.Payload = command.ProviderRouteRegistrationInput{Document: []byte(strings.ReplaceAll(document, "candidate-model-provider", "admin-proposal"))}
	proposal, err := service.Execute(ctx, input)
	if err != nil || proposal.ProviderRouteRegistration == nil {
		t.Fatalf("admin submit: %v", err)
	}
	id := proposal.ProviderRouteRegistration.Ref
	if _, err = operator.Exec(ctx, providerRouteReviewFixture, id, planSHA, catalogSHA, clusterUID, namespaceUID, "5 minutes"); err != nil {
		t.Fatal(err)
	}
	approval.Mutation.IdempotencyKey = "route-admin-approval"
	approval.Payload = command.ProviderRouteRegistrationInput{Ref: id, PlanSHA256: planSHA}
	approval.Principal = reviewer(providerRouteRegistrationApproveOperation)
	if _, err = service.Execute(ctx, approval); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("administrator approved without grant: %v", err)
	}
	role := createRoleImageAccessRole(t, ctx, service, read, "route-approval-role", "Route approval", []string{"provider.route.approve"}, []string{"ORGANIZATION"})
	if _, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessBinding, Principal: reviewer("platform.access.bindings.create"),
		Mutation: value.Mutation{IdempotencyKey: "route-admin-self-grant"},
		Payload:  command.AccessBindingInput{SubjectKind: "USER", SubjectRef: accounts[0].Ref, RoleVersionRef: role.CurrentVersion.Ref, Scope: entity.AccessScope{Kind: "ORGANIZATION"}}}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("route self-grant: %v", err)
	}
	binding := createRoleImageAccessBinding(t, ctx, service, read, "route-approval-binding", accounts[0].Ref, role.CurrentVersion.Ref, entity.AccessScope{Kind: "ORGANIZATION"})
	decisionVisible(true)
	localRequest.Principal = reviewer(providerRouteRegistrationSubmitOperation)
	localReceipt, err := service.Execute(ctx, localRequest)
	if err != nil || localReceipt.ProviderRouteRegistration == nil {
		t.Fatalf("submit local request: %v", err)
	}
	item = *localReceipt.ProviderRouteRegistration
	localProfile := profile
	localProfile.ProviderID, localProfile.BaseURL, localProfile.API, localProfile.ProbeMode = "lan-http", "http://192.168.10.50:8080/v1", runtimecontract.ModelAPIChatCompletions, "MAX_TOKENS"
	localProfile.AddressCIDRs = []string{"192.168.10.50/32"}
	localProfile.Models = []runtimecontract.ModelProviderModel{}
	if modelcatalog.RegistrationSHA256(localProfile) != item.RegistrationSHA256 {
		t.Fatal("local route registration fingerprint mismatch")
	}
	if _, err := operator.Exec(ctx, strings.Replace(providerRouteReviewFixture, "8.8.8.8", "192.168.10.50", 1), item.Ref, planSHA, catalogSHA, clusterUID, namespaceUID, "5 minutes"); err != nil {
		t.Fatal(err)
	}
	localApproval := approval
	localApproval.Principal = reviewer(providerRouteRegistrationApproveOperation)
	localApproval.Payload = command.ProviderRouteRegistrationInput{Ref: item.Ref, PlanSHA256: planSHA}
	localApproval.Mutation.IdempotencyKey = "local-approval"
	if _, err := service.Execute(ctx, localApproval); err != nil {
		t.Fatal("approve verified local provider", err)
	}
	item.Version = 2
	transition("begin", planSHA, nil, "APPLYING")
	catalog.Providers = append(catalog.Providers, localProfile)
	if err := repository.ConfigureModelProviderCatalog(catalog); err != nil {
		t.Fatal(err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	localAccount := command.Command{Kind: command.CreateProviderAccount, Principal: reviewer("platform.command.provider-accounts.create"),
		Mutation: value.Mutation{IdempotencyKey: "local-admin-account"},
		Payload:  command.ProviderAccountInput{Name: "LAN", DefinitionKey: localProfile.DefinitionKey(), ExpectedRegistrationSHA256: item.RegistrationSHA256},
	}
	if _, err := service.Execute(ctx, localAccount); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("account created before verified publication: %v", err)
	}
	if _, err := operator.Exec(ctx, `UPDATE control_plane.provider_route_reviews SET step='VERIFYING'
		WHERE request_id=(SELECT id FROM control_plane.model_provider_route_registrations WHERE ref=$1)`, item.Ref); err != nil {
		t.Fatal(err)
	}
	localDescriptor, err := json.Marshal(localProfile)
	if err != nil {
		t.Fatal(err)
	}
	transition("publish", planSHA, localDescriptor, "PUBLISHED")
	testLocalModelObservation(t, ctx, repository, service, localAccount, owner)
	approval.Principal = reviewer(providerRouteRegistrationApproveOperation)
	confirmed, err := service.Execute(ctx, approval)
	if err != nil || confirmed.ProviderRouteRegistration == nil || confirmed.ProviderRouteRegistration.State != "APPROVED" {
		t.Fatalf("admin approval: %v", err)
	}
	if _, err = service.Execute(ctx, command.Command{Kind: command.RevokeAccessBinding, Principal: read, Mutation: value.Mutation{IdempotencyKey: "route-approval-revoke", ExpectedVersion: &binding.Version}, Payload: command.AccessBindingInput{BindingRef: binding.Ref}}); err != nil {
		t.Fatal(err)
	}
	decisionVisible(false)
	localRequest.Principal = reviewer(providerRouteRegistrationSubmitOperation)
	localAccount.Principal = reviewer("platform.command.provider-accounts.create")
	for _, input := range []command.Command{localRequest, localAccount} {
		if _, err := service.Execute(ctx, input); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("replayed local operation %s after revocation: %v", input.Kind, err)
		}
	}
	approval.Principal = reviewer(providerRouteRegistrationApproveOperation)
	if _, err = service.Execute(ctx, approval); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("replayed decision after revocation: %v", err)
	}

	// Заявка старого формата без записи проверки остаётся доступной после заполнения страницы истории.
	input.Principal = submit
	input.Mutation.IdempotencyKey = "route-old-submission"
	input.Payload = command.ProviderRouteRegistrationInput{Document: []byte(strings.ReplaceAll(document, "candidate-model-provider", "older-pending"))}
	older, err := service.Execute(ctx, input)
	if err != nil || older.ProviderRouteRegistration == nil {
		t.Fatalf("submit older request: %v", err)
	}
	input.Payload = command.ProviderRouteRegistrationInput{Document: []byte(strings.ReplaceAll(document, "candidate-model-provider", "withdrawn-proposal"))}
	for i := range providerRouteRegistrationPageLimit {
		input.Mutation.IdempotencyKey = "route-new-submit-" + strconv.Itoa(i)
		recent, err := service.Execute(ctx, input)
		if err != nil || recent.ProviderRouteRegistration == nil {
			t.Fatalf("submit newer request: %v", err)
		}
		cancelInput.Mutation.ExpectedVersion = &first
		cancelInput.Mutation.IdempotencyKey = "route-new-cancel-" + strconv.Itoa(i)
		cancelInput.Payload = command.ProviderRouteRegistrationInput{Ref: recent.ProviderRouteRegistration.Ref}
		if _, err = service.Execute(ctx, cancelInput); err != nil {
			t.Fatalf("cancel newer request: %v", err)
		}
	}
	page, err = service.ListProviderRouteRegistrations(ctx, read)
	if err != nil || len(page.Items) != providerRouteRegistrationPageLimit {
		t.Fatalf("unexpected history length: %d err=%v", len(page.Items), err)
	}
	var pendingVisible, approvedVisible bool
	for _, row := range page.Items {
		if row.Ref == older.ProviderRouteRegistration.Ref && row.State == "SUBMITTED" && row.Review != nil && row.Review.Step == "WAITING" {
			pendingVisible = true
		}
		if row.Ref == id && row.State == "APPROVED" {
			approvedVisible = true
		}
	}
	if !pendingVisible || !approvedVisible {
		t.Fatalf("history hid active routes: pending=%v approved=%v", pendingVisible, approvedVisible)
	}
	decline.Mutation.IdempotencyKey = "route-old-decline"
	decline.Payload = command.ProviderRouteRegistrationInput{Ref: older.ProviderRouteRegistration.Ref, ReasonCode: "BUSINESS_POLICY"}
	if rejected, err := service.Execute(ctx, decline); err != nil || rejected.ProviderRouteRegistration.State != "DECLINED" {
		t.Fatalf("older pending proposal could not be declined: %v", err)
	}
}
