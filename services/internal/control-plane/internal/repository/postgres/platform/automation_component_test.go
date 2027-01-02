package platform

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// setupAutomationComponent returns an isolated owner and an eligible target in its verified project.
// setupAutomationComponent создаёт изолированного владельца и доступную цель его проверенного проекта.
func setupAutomationComponent(t *testing.T, ctx context.Context) (*Repository, *platformservice.Service, value.Principal, entity.Agent) {
	t.Helper()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	t.Cleanup(pool.Close)
	r := newSyntheticRuntimeComponentRepository(t, ctx, pool, currentGitHubComponent(t))
	prepareObservedWarmFixture(t, ctx, r)
	svc, err := platformservice.New(r, platformservice.WithCredentialMaterializer(&telegramDestinationMaterializer{}))
	if err != nil {
		t.Fatal(err)
	}
	if err = r.ConfigureInteractionPublicOrigin("https://control.example.org"); err != nil {
		t.Fatal(err)
	}
	owner, _, _ := resolveIntegrationEffectTestPrincipals(t, ctx, r)
	reportReadySystemAssistantFixture(t, ctx, r, svc, owner)
	run := newComponentCommandExecutor(t, ctx, svc, "automation-")
	project := run(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Automation", Language: "ru"}).Project
	agent := createLifecycleAgent(t, ctx, svc, owner, project.Ref, "automation-agent", "Обработчик")
	current, tx := openComponentScopeTransaction(t, ctx, r, owner)
	owner.ProjectRef = mustProjectID(ctx, tx, current.organizationID, project.Ref)
	if tx.Rollback(ctx) != nil || owner.ProjectRef == "" || agent.ProjectRef != project.Ref {
		t.Fatal("missing verified project")
	}
	return r, svc, owner, agent
}

// componentSigningKey authenticates fixture bytes and rejects a different materialized digest.
// componentSigningKey проверяет подпись тестовых байтов и отклоняет иной закреплённый хеш.
type componentSigningKey []byte

// VerifyAutomation emulates only the secret adapter without changing routing or ownership.
// VerifyAutomation заменяет только адаптер секрета, сохраняя проверку полномочий и маршрутизацию.
func (k componentSigningKey) VerifyAutomation(_ context.Context, v entity.IntegrationCredentialRevision, data, sig []byte) (bool, error) {
	hash := sha256.Sum256(k)
	mac := hmac.New(sha256.New, k)
	mac.Write(data)
	return hex.EncodeToString(hash[:]) == v.ContentSHA256 && hmac.Equal(mac.Sum(nil), sig), nil
}

// automationRetentionAge ages fixtures in an isolated database without changing the production clock.
// automationRetentionAge сдвигает время двух событий в изолированной базе для проверки срока хранения.
//
//go:embed testdata/sql/automation_retention_age.sql
var automationRetentionAge string

// TestAutomationRulesComponent exercises the authenticated admission and history from publication to archive.
// TestAutomationRulesComponent проверяет подписанный приём и журнал от публикации до архива.
func TestAutomationRulesComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	r, svc, actor, agent := setupAutomationComponent(t, ctx)
	key := componentSigningKey(strings.Repeat("x", 36))
	r.ConfigureAutomationVerifier(key)
	d := automation.Definition{Name: "Заявка", MaxConcurrent: 1, MaxAttempts: 3, Source: automation.Source{Kind: "WEBHOOK", EventTypes: []string{"ticket"}},
		Routing: automation.Routing{Mode: "ALL", Branches: []automation.Branch{{Key: "support", Fields: []automation.Field{{Key: "summary", Path: "/summary", Kind: "STRING", Required: true}}}}},
		Targets: []automation.Target{{Kind: "AGENT", Key: "support", TargetRef: agent.Ref, TargetVersion: agent.Version, AutomationText: "Проверь обращение"}}}
	data := []byte(`{"eventType":"ticket","summary":"hello","role":"OWNER"}`)
	actor.Permission = "platform.query.automations.rules.preview"
	got, err := svc.PreviewAutomationRule(ctx, actor, agent.ProjectRef, d, data)
	if err != nil || len(got) != 1 || string(got[0].Input) != `{"summary":"hello"}` {
		t.Fatal("invalid preview", err)
	}
	secret := d
	secret.Routing = automation.Routing{Mode: "ALL", Branches: []automation.Branch{{Key: "support", Fields: []automation.Field{{Key: "summary", Path: "/authorization", Kind: "STRING", Required: true}}}}}
	got, err = svc.PreviewAutomationRule(ctx, actor, agent.ProjectRef, secret, []byte(`{"authorization":"preview-marker"}`))
	if err != nil || len(got) != 1 || string(got[0].Input) != `{"summary":"[REDACTED]"}` {
		t.Fatal("exposed preview", err)
	}
	input := command.AutomationInput{ProjectRef: agent.ProjectRef, Definition: &d}
	create := command.Command{Kind: command.CreateAutomationRule, Principal: actor, Payload: input, Mutation: value.Mutation{IdempotencyKey: "automation-denied"}}
	if _, err = svc.Execute(ctx, create); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("wrong permission", err)
	}
	create.Principal.ProjectRef = "20000000-0000-4000-8000-000000000003"
	create.Principal.Permission = command.AutomationPermission(create.Kind)
	if _, err = svc.Execute(ctx, create); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("cross-project rule", err)
	}
	run := newComponentCommandExecutor(t, ctx, svc, "automation-rule-")
	change := func(k command.Kind, id string, version *int64) *entity.AutomationRule {
		actor.Permission = command.AutomationPermission(k)
		return run(k, actor, id, version, input).AutomationRule
	}
	draft := change(command.CreateAutomationRule, "draft", nil)
	if draft.State != "DRAFT" || draft.Endpoint != "" || contains(draft.NextActions, "PUBLISH") {
		t.Fatal("unconfigured draft")
	}
	input.RuleRef = draft.Ref
	input.Definition = nil
	actor.Permission = command.AutomationPermission(command.RotateAutomationKey)
	m := value.Mutation{ExpectedVersion: &draft.Version, IdempotencyKey: "automation-key-1"}
	rotated, err := svc.ConfigureAutomationCredential(ctx, actor, command.RotateAutomationKey, m, input, key, nil)
	if err != nil {
		t.Fatal("rotate", err)
	}
	repeat, err := svc.ConfigureAutomationCredential(ctx, actor, command.RotateAutomationKey, m, input, key, nil)
	if err != nil || repeat.AutomationRule.Version != rotated.AutomationRule.Version {
		t.Fatal("rotation replay", err)
	}
	pub := change(command.PublishAutomationRule, "publish", &rotated.AutomationRule.Version)
	if pub.State != "ACTIVE" || pub.CurrentRevision == nil || pub.CurrentRevision.Revision != 1 || pub.Endpoint == "" {
		t.Fatal("not published")
	}
	gateway := actor
	gateway.CallerWorkload = "interaction-gateway"
	gateway.Permission = "platform.interactions.automations.receive"
	gateway.ProjectRef = ""
	receive := func(id string, body []byte, delta int64) (value.AutomationReceipt, error) {
		sig := value.AutomationSignature{DeliveryID: id, TimestampSeconds: time.Now().Unix() + delta, Origin: "https://control.example.org"}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte("v1\n" + strconv.FormatInt(sig.TimestampSeconds, 10) + "\n" + id + "\n" + pub.Endpoint + "\n"))
		mac.Write(body)
		sig.Signature = mac.Sum(nil)
		return svc.ReceiveAutomationEvent(ctx, gateway, strings.TrimPrefix(pub.Endpoint, sig.Origin+"/api/v1/hooks/"), sig, body)
	}
	if _, err = receive("event_000", data, -180); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("expired", err)
	}
	if _, err = receive("event_000", []byte(`{"eventType":"ticket","eventType":"other"}`), 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("duplicate key", err)
	}
	type answer struct {
		receipt value.AutomationReceipt
		failure error
	}
	responses := make(chan answer, 4)
	for range 4 {
		go func() { v, e := receive("event_001", data, 0); responses <- answer{v, e} }()
	}
	first := value.AutomationReceipt{}
	created := 0
	for range 4 {
		out := <-responses
		if out.failure != nil || out.receipt.Ref == "" || first.Ref != "" && first.Ref != out.receipt.Ref {
			t.Fatal("concurrent delivery", out.failure)
		}
		first = out.receipt
		if !first.Duplicate {
			created++
		}
	}
	if created != 1 {
		t.Fatal("duplicate receipts")
	}
	again, err := receive("event_001", data, 0)
	if err != nil || again.Ref != first.Ref || !again.Duplicate {
		t.Fatal("duplicate delivery", err)
	}
	if _, err = receive("event_001", append(data, ' '), 0); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("changed input", err)
	}
	if _, err = receive("event_002", []byte(`{"eventType":"other"}`), 0); err != nil {
		t.Fatal("filtered event", err)
	}
	actor.Permission = "platform.query.automations.events.list"
	f := query.Filter{ProjectRef: agent.ProjectRef, ResourceRef: draft.Ref, Page: query.Page{Size: 1}}
	rows, next, err := svc.ListAutomationEvents(ctx, actor, f)
	if err != nil || len(rows) != 1 || rows[0].State != "FILTERED" || next == "" {
		t.Fatal("filtered history", err)
	}
	f.Page.Token = next
	rows, next, err = svc.ListAutomationEvents(ctx, actor, f)
	if err != nil || len(rows) != 1 || rows[0].State != "ROUTED" || next != "" || len(rows[0].Actions) != 1 || rows[0].Actions[0].State != "PENDING" || contains(rows[0].NextActions, "REPROCESS") {
		t.Fatal("history", err)
	}
	actor.Permission = command.AutomationPermission(command.CancelAutomationEvent)
	stop := run(command.CancelAutomationEvent, actor, "cancel", &rows[0].Version, command.AutomationInput{ProjectRef: agent.ProjectRef, EventRef: first.Ref}).AutomationEvent
	if stop.State != "CANCELLED" || stop.Actions[0].State != "CANCELLED" {
		t.Fatal("cancel")
	}
	actor.Permission = command.AutomationPermission(command.ReprocessAutomationEvent)
	replay := run(command.ReprocessAutomationEvent, actor, "reprocess", &stop.Version, command.AutomationInput{ProjectRef: agent.ProjectRef, EventRef: first.Ref}).AutomationEvent
	if replay.Ref == first.Ref || replay.State != "ROUTED" || len(replay.Actions) != 1 || replay.Actions[0].Ref == stop.Actions[0].Ref {
		t.Fatal("reprocessing lost the original event")
	}
	// Only the cancelled event may lose its payload. The same key must still match its original receipt.
	// Только у отменённого события удаляется содержимое. Ключ по-прежнему связан с исходной квитанцией.
	admin := evidenceRetentionAdministrator(t, ctx, r.pool.Config().ConnConfig)
	if tag, e := admin.Exec(ctx, automationRetentionAge, first.Ref, replay.Ref); e != nil || tag.RowsAffected() != 2 {
		t.Fatal("age events", e)
	}
	scheduler := resolvedTestPrincipal(t, ctx, r, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "automation-scheduler", Operation: "platform.runtime.schedules.claim",
	}, "automation-scheduler")
	for range 2 {
		if _, e := svc.ClaimDueSchedules(ctx, scheduler, "expiry-check", 1); e != nil {
			t.Fatal("expire inputs", e)
		}
	}
	actor.Permission = "platform.query.automations.events.list"
	f.Page = query.Page{Size: 10}
	rows, _, err = svc.ListAutomationEvents(ctx, actor, f)
	if err != nil || len(rows) != 3 {
		t.Fatal("retained history", err)
	}
	for _, entry := range rows {
		if entry.Ref == first.Ref && (entry.Version != stop.Version+1 || contains(entry.NextActions, "REPROCESS")) {
			t.Fatal("expired input can be replayed")
		}
		if entry.Ref == replay.Ref && entry.Version != replay.Version {
			t.Fatal("active input touched")
		}
	}
	if receipt, e := receive("event_001", data, 0); e != nil || !receipt.Duplicate || receipt.Ref != first.Ref {
		t.Fatal("retained key", e)
	}
	paused := change(command.PauseAutomationRule, "pause", &pub.Version)
	if _, err = receive("event_003", data, 0); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("paused", err)
	}
	archived := change(command.ArchiveAutomationRule, "archive", &paused.Version)
	input.Name = "Копия заявки"
	restored := change(command.RestoreAutomationRule, "restore", &archived.Version)
	if restored.State != "DRAFT" || restored.Ref == archived.Ref || restored.Endpoint != "" {
		t.Fatal("unsafe copy")
	}
}
