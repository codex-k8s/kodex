package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	domainerrs "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// testPublicAccessQueryScopes checks public access scopes, nonpersistent simulation, and tenant
// and protected-image authority through owner transactions.
// testPublicAccessQueryScopes проверяет публичные области доступа, симуляцию без записи и
// полномочия арендатора и защищённого образа через транзакции владельца.
func testPublicAccessQueryScopes(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	ownerInput := platformrepo.ProofPrincipalInput{ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002", ExternalDisplayName: "Access query owner", CallerWorkload: "control-api-gateway", Operation: "platform.query.bootstrap"}
	owner := resolvedTestPrincipal(t, ctx, repository, ownerInput, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("first proof browser access remains pending until assigned", func(t *testing.T) {
		identity := ownerInput
		identity.ExternalActorID = "20000000-0000-4000-8000-000000009331"
		identity.ExternalDisplayName = "First proof browser login"
		identity.Operation = "platform.query.bootstrap.get"
		for range 2 {
			if _, err := repository.ResolveProofAuthority(ctx, identity); !errors.Is(err, domainerrs.ErrOIDCAccessPending) {
				t.Fatalf("unassigned bootstrap = %v", err)
			}
		}
		other := identity
		other.Operation = "platform.query.bootstrap"
		if _, err := repository.ResolveProofAuthority(ctx, other); !errors.Is(err, domainerrs.ErrForbidden) {
			t.Fatalf("non-bootstrap access = %v", err)
		}
		subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{Query: identity.ExternalDisplayName, Page: query.Page{Size: 10}}, "USER")
		if err != nil || len(subjects) != 1 {
			t.Fatalf("pending subject = %v", err)
		}
		role := createRoleImageAccessRole(t, ctx, service, owner, "proof-first-access-role", "First proof access", []string{"organization.view"}, []string{"ORGANIZATION"})
		binding := createRoleImageAccessBinding(t, ctx, service, owner, "proof-first-access-binding", subjects[0].Ref, role.CurrentVersion.Ref, entity.AccessScope{Kind: "ORGANIZATION"})
		if _, err := repository.ResolveProofAuthority(ctx, identity); err != nil {
			t.Fatalf("assigned bootstrap = %v", err)
		}
		if _, err := service.Execute(ctx, command.Command{Kind: command.RevokeAccessBinding, Principal: owner,
			Mutation: value.Mutation{ExpectedVersion: &binding.Version, IdempotencyKey: "proof-first-access-revoke"}, Payload: command.AccessBindingInput{BindingRef: binding.Ref}}); err != nil {
			t.Fatal(err)
		}
		if _, err := repository.ResolveProofAuthority(ctx, identity); !errors.Is(err, domainerrs.ErrForbidden) {
			t.Fatalf("revoked bootstrap = %v", err)
		}
	})
	t.Run("enabled catalog row projections", func(t *testing.T) {
		capabilities, err := service.ListCapabilities(ctx, owner)
		if err != nil || len(capabilities) == 0 || capabilities[0].Key == "" || capabilities[0].Name == "" {
			t.Fatal("enabled capability catalog projection is unavailable")
		}
		runtimes, err := service.ListRuntimes(ctx, owner)
		if err != nil || len(runtimes) == 0 || runtimes[0].Ref == "" || runtimes[0].Provider == "" || runtimes[0].Model == "" || !runtimes[0].Ready {
			t.Fatal("enabled runtime catalog projection is unavailable")
		}
	})
	createProject := func(key string) entity.Project {
		result, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.ProjectInput{Name: key, Language: "en"}})
		if err != nil || result.Project == nil {
			t.Fatalf("create query project: %v", err)
		}
		return *result.Project
	}
	resolvedOwner, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	ownerScope, err := repository.resolveScope(ctx, resolvedOwner)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("access list lookahead and row projections", func(t *testing.T) {
		filter := query.Filter{Page: query.Page{Size: 1}}
		groups, groupNext, err := repository.ListOIDCGroups(ctx, resolvedOwner, filter)
		if err != nil || len(groups) > 1 || groupNext != "" && len(groups) != 1 {
			t.Fatalf("group page boundary: rows=%d next=%t err=%v", len(groups), groupNext != "", err)
		}
		roles, roleNext, err := repository.ListAccessRoles(ctx, resolvedOwner, filter, false)
		if err != nil || len(roles) != 1 || roleNext != roles[0].Ref {
			t.Fatalf("role lookahead page: rows=%d next=%t err=%v", len(roles), roleNext != "", err)
		}
		filter.Page.Token = roleNext
		moreRoles, _, err := repository.ListAccessRoles(ctx, resolvedOwner, filter, false)
		if err != nil || len(moreRoles) != 1 || moreRoles[0].Ref == roles[0].Ref {
			t.Fatalf("role continuation: rows=%d err=%v", len(moreRoles), err)
		}
		bindings, bindingNext, err := repository.ListAccessBindings(ctx, resolvedOwner, query.AccessBindingFilter{Page: query.Page{Size: 1}})
		if err != nil || len(bindings) > 1 || bindingNext != "" && len(bindings) != 1 {
			t.Fatalf("binding page boundary: rows=%d next=%t err=%v", len(bindings), bindingNext != "", err)
		}
	})
	project, hidden := createProject("access-query-project"), createProject("access-query-hidden")
	t.Run("project member role grants one project only", func(t *testing.T) {
		input := ownerInput
		input.ExternalActorID = "20000000-0000-4000-8000-000000009332"
		input.ExternalDisplayName = "Member without projects"
		if _, err := repository.ResolveProofAuthority(ctx, input); !errors.Is(err, domainerrs.ErrForbidden) {
			t.Fatalf("unassigned participant: %v", err)
		}
		candidates, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{Query: input.ExternalDisplayName, Page: query.Page{Size: 10}}, "USER")
		if err != nil || len(candidates) != 1 {
			t.Fatalf("participant lookup: %v", err)
		}
		subjectRef := candidates[0].Ref
		execute := newComponentCommandExecutor(t, ctx, service, "project-member-")
		execute(command.AddPlatformMembership, owner, "organization", nil, command.PlatformMembershipInput{UserRef: subjectRef, Role: "MEMBER", Active: true})
		actor := resolvedTestPrincipal(t, ctx, repository, input, "control-api-gateway")
		checkOverview := func(count int32) {
			t.Helper()
			overview, err := service.GetOverview(ctx, actor, "")
			if err != nil || overview.ProjectCount != count {
				t.Fatalf("project count: got %d want %d err=%v", overview.ProjectCount, count, err)
			}
			assertProjectReadParity(t, ctx, repository, actor, count, project.Ref, hidden.Ref)
			if _, err := service.GetOverview(ctx, actor, hidden.Ref); !errors.Is(err, domainerrs.ErrNotFound) {
				t.Fatalf("foreign project overview: %v", err)
			}
		}
		checkOverview(0)
		roleFilter := query.Filter{Query: "Участник", Aliases: []string{"i18n:SYSTEM_ROLE_MEMBER", "i18n:SYSTEM_ROLE_PROJECT_MEMBER"}, Page: query.Page{Size: 1}}
		var member entity.AccessRole
		for {
			roles, next, err := service.ListAccessRoles(ctx, owner, roleFilter, false)
			if err != nil || len(roles) != 1 {
				t.Fatalf("role page: count=%d err=%v", len(roles), err)
			}
			role := roles[0]
			if role.Kind != "SYSTEM" {
				t.Fatal("project membership role leaked into catalog")
			}
			if role.CurrentVersion.Name == "i18n:SYSTEM_ROLE_PROJECT_MEMBER" {
				if member.Ref != "" || role.CurrentVersion.Revision != 1 || !reflect.DeepEqual(role.CurrentVersion.AllowedScopes, []string{"PROJECT"}) || !reflect.DeepEqual(role.CurrentVersion.PermissionKeys, []string{"project.view"}) {
					t.Fatal("unexpected project role definition")
				}
				member = role
			}
			if next == "" {
				break
			}
			if roleFilter.Page.Token >= next {
				t.Fatal("non-advancing role cursor")
			}
			roleFilter.Page.Token = next
		}
		if member.Ref == "" {
			t.Fatal("missing project member role")
		}
		scope := entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref}
		reject := func(key, ref string, target entity.AccessScope, want error) {
			t.Helper()
			result, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessBinding, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "project-member-deny-" + key}, Payload: command.AccessBindingInput{SubjectKind: "USER", SubjectRef: subjectRef, RoleVersionRef: ref, Scope: target}})
			if !errors.Is(err, want) || result.AccessBinding != nil {
				t.Fatalf("unexpected grant %s: %v", key, err)
			}
		}
		reject("organization", member.CurrentVersion.Ref, entity.AccessScope{Kind: "ORGANIZATION"}, domainerrs.ErrInvalid)
		for _, ref := range []string{project.Ref, hidden.Ref} {
			bindings, _, err := service.ListAccessBindings(ctx, owner, query.AccessBindingFilter{ProjectRef: ref, Page: query.Page{Size: 10}})
			if err != nil || len(bindings) != 1 || bindings[0].PresentationKind != "PROJECT_MEMBERSHIP" {
				t.Fatalf("membership history: %v", err)
			}
			reject(ref, bindings[0].RoleVersion.Ref, scope, domainerrs.ErrNotFound)
		}
		custom := createRoleImageAccessRole(t, ctx, service, owner, "project-member-duplicate", "Участник проекта", []string{"project.view"}, []string{"PROJECT"})
		latest := execute(command.CreateAccessRoleVersion, owner, "update", &custom.Version, command.AccessRoleInput{RoleRef: custom.Ref, Name: "Наблюдатель", PermissionKeys: []string{"project.view"}, AllowedScopes: []string{"PROJECT"}}).AccessRole
		reject("previous", custom.CurrentVersion.Ref, scope, domainerrs.ErrVersionMismatch)
		execute(command.ArchiveAccessRole, owner, "archive", &latest.Version, command.AccessRoleInput{RoleRef: latest.Ref})
		reject("archive", latest.CurrentVersion.Ref, scope, domainerrs.ErrNotFound)
		checkOverview(0)
		binding := createRoleImageAccessBinding(t, ctx, service, owner, "project-member-grant", subjectRef, member.CurrentVersion.Ref, scope)
		checkOverview(1)
		if _, err := service.GetOverview(ctx, actor, project.Ref); err != nil {
			t.Fatalf("assigned project overview: %v", err)
		}
		execute(command.RevokeAccessBinding, owner, "revoke", &binding.Version, command.AccessBindingInput{BindingRef: binding.Ref})
		checkOverview(0)
		t.Run("historical version can only narrow binding conditions", func(t *testing.T) {
			testHistoricalBindingConditions(t, ctx, service, owner, subjectRef, scope)
		})
		checkOverview(0)
	})
	candidateInput := platformrepo.ProofPrincipalInput{ExternalActorID: "20000000-0000-4000-8000-000000009330", ExternalTenantID: ownerInput.ExternalTenantID, ExternalDisplayName: "Public query viewer", CallerWorkload: "control-api-gateway", Operation: ownerInput.Operation}
	if _, err := repository.ResolveProofAuthority(ctx, candidateInput); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("unbound principal accepted: %v", err)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{Query: candidateInput.ExternalDisplayName, Page: query.Page{Size: 10}}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatalf("resolve query viewer: %v", err)
	}
	viewerRole := createRoleImageAccessRole(t, ctx, service, owner, "query-viewer-role", "Query viewer", []string{"project.view"}, []string{"PROJECT"})
	viewerBinding := createRoleImageAccessBinding(t, ctx, service, owner, "query-viewer-binding", subjects[0].Ref, viewerRole.CurrentVersion.Ref, entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	viewer := resolvedTestPrincipal(t, ctx, repository, candidateInput, "control-api-gateway")
	t.Run("owner command and applicable matrix agree", func(t *testing.T) {
		target := entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref}
		permissions := []string{"project.view", "project.manage", "agent.launch"}
		matrix, err := service.QueryEffectiveAccess(ctx, owner, "", target, permissions, time.Time{})
		if err != nil || len(matrix.Decisions) != len(permissions) || !matrix.Decisions[0].Allowed || !matrix.Decisions[1].Allowed ||
			matrix.Decisions[2].Allowed || matrix.Decisions[2].Explanation[0].Code != "PERMISSION_NOT_APPLICABLE" {
			t.Fatalf("owner matrix lost its allowed project permissions or applicability: %v", err)
		}
		limited, err := service.QueryEffectiveAccess(ctx, viewer, "", target, permissions, time.Time{})
		if err != nil || len(limited.Decisions) != len(permissions) || !limited.Decisions[0].Allowed || limited.Decisions[1].Allowed ||
			limited.Decisions[1].Explanation[0].Code != "NO_ALLOW_BINDING" {
			t.Fatalf("limited viewer inherited project management: %v", err)
		}
		explanation, err := service.QueryEffectiveAccess(ctx, owner, "", target, []string{"agent.launch"}, time.Time{})
		if err != nil || len(explanation.Decisions) != 1 || !reflect.DeepEqual(explanation.Decisions[0], matrix.Decisions[2]) {
			t.Fatalf("single-action explanation disagreed with the matrix: %v", err)
		}
		agentTarget := entity.AccessScope{Kind: "RESOURCE_KIND", ProjectRef: project.Ref, ResourceKind: "AGENT"}
		for _, entry := range []struct {
			principal value.Principal
			subject   string
		}{{owner, ""}, {viewer, subjects[0].Ref}} {
			agentMatrix, err := service.QueryEffectiveAccess(ctx, owner, entry.subject, agentTarget, []string{"agent.manage"}, time.Time{})
			if err != nil || len(agentMatrix.Decisions) != 1 {
				t.Fatalf("read agent permissions: %v", err)
			}
			principal, err := repository.ResolvePrincipal(ctx, entry.principal)
			if err != nil {
				t.Fatal(err)
			}
			scope, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			admission := repository.authorizeCommand(ctx, tx, scope, command.Command{Kind: command.CreateAgent, Principal: principal, Payload: command.AgentInput{ProjectRef: project.Ref}})
			_ = tx.Rollback(ctx)
			if agentMatrix.Decisions[0].Allowed != (admission == nil) {
				t.Fatalf("agent matrix and command gate disagree: %v", admission)
			}
		}
	})
	read := func(principal value.Principal, body string) (entity.EffectiveAccess, error) {
		var request struct {
			SubjectRef     string
			Target         entity.AccessScope
			PermissionKeys []string
		}
		decoder := json.NewDecoder(strings.NewReader(body))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			t.Fatalf("decode public fixture: %v", err)
		}
		return service.QueryEffectiveAccess(ctx, principal, request.SubjectRef, request.Target, request.PermissionKeys, time.Time{})
	}
	for _, scope := range []struct {
		name, target string
		allowed      []bool
	}{
		{"organization", `{"kind":"ORGANIZATION"}`, []bool{true, true, true}},
		{"project", fmt.Sprintf(`{"kind":"PROJECT","projectRef":%q}`, project.Ref), []bool{true, true, true}},
		{"resource kind", fmt.Sprintf(`{"kind":"RESOURCE_KIND","projectRef":%q,"resourceKind":"ROLE_IMAGE"}`, project.Ref), []bool{true, true, true}},
		{"resource instance", fmt.Sprintf(`{"kind":"RESOURCE_INSTANCE","projectRef":%q,"resourceKind":"PROJECT","resourceRef":%q}`, project.Ref, project.Ref), []bool{true, true, true}},
	} {
		t.Run(scope.name, func(t *testing.T) {
			body := `{"target":` + scope.target + `,"permissionKeys":["image.build","image.source.view","image.source.manage"]}`
			result, err := read(owner, body)
			if err != nil || len(result.Decisions) != 3 {
				t.Fatalf("public owner query: %v", err)
			}
			for i, want := range scope.allowed {
				if result.Decisions[i].Allowed != want {
					t.Fatalf("permission decision %d: actual=%v expected=%v", i, result.Decisions[i].Allowed, want)
				}
			}
			denied, err := read(viewer, body)
			if err != nil || len(denied.Decisions) != 3 {
				t.Fatalf("public viewer query: %v", err)
			}
			for _, decision := range denied.Decisions {
				if decision.Allowed {
					t.Fatal("viewer gained image permission")
				}
			}
			// ExplainAccess RPC вызывает тот же query с одной permission, без другого resolver.
			explained, err := read(owner, `{"target":`+scope.target+`,"permissionKeys":["image.source.view"]}`)
			if err != nil || len(explained.Decisions) != 1 || !explained.Decisions[0].Allowed {
				t.Fatalf("single explanation decision: %v", err)
			}
			var target entity.AccessScope
			if err := json.Unmarshal([]byte(scope.target), &target); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(result.Decisions[0].Target, target) || !reflect.DeepEqual(explained.Decisions[0].Target, target) {
				t.Fatal("public response scope changed")
			}
			simulation := command.AccessSimulationInput{SubjectRef: subjects[0].Ref, PermissionKey: "image.source.view", Target: target, Role: command.AccessRoleInput{PermissionKeys: []string{"image.source.view"}, AllowedScopes: []string{"ORGANIZATION"}}, Binding: command.AccessBindingInput{SubjectKind: "USER", SubjectRef: subjects[0].Ref, RoleVersionRef: "simulation", Scope: entity.AccessScope{Kind: "ORGANIZATION"}}}
			simulated, err := service.SimulateAccess(ctx, owner, simulation)
			if err != nil || simulated.Current.Allowed || !simulated.Simulated.Allowed || !reflect.DeepEqual(simulated.Current.Target, target) || !reflect.DeepEqual(simulated.Simulated.Target, target) {
				t.Fatalf("simulation differs from query: current=%v simulated=%v err=%v", simulated.Current.Allowed, simulated.Simulated.Allowed, err)
			}
			if _, err := service.SimulateAccess(ctx, viewer, simulation); !errors.Is(err, domainerrs.ErrNotFound) {
				t.Fatalf("viewer simulated another grant: %v", err)
			}
			after, err := read(viewer, body)
			if err != nil {
				t.Fatal(err)
			}
			for _, decision := range after.Decisions {
				if decision.Allowed {
					t.Fatal("simulation persisted authority")
				}
			}
		})
	}
	t.Run("organization image owner boundary is not a custom grant", func(t *testing.T) {
		orgRole := createRoleImageAccessRole(t, ctx, service, owner, "query-org-image-role", "Synthetic organization image grant", []string{"organization.manage", "image.build", "image.source.view", "image.source.manage"}, []string{"ORGANIZATION"})
		createRoleImageAccessBinding(t, ctx, service, owner, "query-org-image-binding", subjects[0].Ref, orgRole.CurrentVersion.Ref, entity.AccessScope{Kind: "ORGANIZATION"})
		for _, actor := range []value.Principal{viewer, owner} {
			result, err := read(actor, `{"target":{"kind":"ORGANIZATION"},"permissionKeys":["image.build","image.source.view","image.source.manage"]}`)
			if err != nil || len(result.Decisions) != 3 {
				t.Fatalf("organization image access query: %v", err)
			}
			for _, decision := range result.Decisions {
				if decision.Allowed != (actor.ActorID == owner.ActorID) {
					t.Fatal("custom member grant advertised protected organization image access")
				}
			}
		}
		if _, err := repository.pool.Exec(ctx, queryOrganizationImageComponentOwner, ownerScope.organizationID, ownerScope.actorID, "ADMINISTRATOR"); err != nil {
			t.Fatal(err)
		}
		result, err := read(owner, `{"target":{"kind":"ORGANIZATION"},"permissionKeys":["image.build","image.source.view","image.source.manage"]}`)
		if err != nil || len(result.Decisions) != 3 {
			t.Fatal("administrator organization image query failed")
		}
		for _, decision := range result.Decisions {
			if !decision.Allowed {
				t.Fatal("administrator create image permission absent")
			}
		}
		if _, err := repository.pool.Exec(ctx, queryOrganizationImageComponentOwner, ownerScope.organizationID, ownerScope.actorID, "OWNER"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("foreign tenant authority", func(t *testing.T) {
		foreign := viewer
		foreign.AuthorityTenant = "20000000-0000-4000-8000-000000009999"
		if _, err := read(foreign, `{"target":{"kind":"PROJECT","projectRef":`+fmt.Sprintf("%q", project.Ref)+`},"permissionKeys":["project.view"]}`); !errors.Is(err, domainerrs.ErrForbidden) {
			t.Fatalf("foreign tenant authority accepted: %v", err)
		}
	})

	for _, check := range []struct {
		name, body string
		want       error
	}{
		{"unknown kind", `{"target":{"kind":"UNKNOWN"},"permissionKeys":["project.view"]}`, domainerrs.ErrInvalid},
		{"organization contradictory project", fmt.Sprintf(`{"target":{"kind":"ORGANIZATION","projectRef":%q},"permissionKeys":["project.view"]}`, project.Ref), domainerrs.ErrInvalid},
		{"project contradictory resource", fmt.Sprintf(`{"target":{"kind":"PROJECT","projectRef":%q,"resourceKind":"PROJECT"},"permissionKeys":["project.view"]}`, project.Ref), domainerrs.ErrInvalid},
		{"hidden project", fmt.Sprintf(`{"target":{"kind":"PROJECT","projectRef":%q},"permissionKeys":["project.view"]}`, hidden.Ref), domainerrs.ErrNotFound},
		{"hidden resource kind", fmt.Sprintf(`{"target":{"kind":"RESOURCE_KIND","projectRef":%q,"resourceKind":"ROLE_IMAGE"},"permissionKeys":["image.source.view"]}`, hidden.Ref), domainerrs.ErrNotFound},
		{"foreign project", `{"target":{"kind":"PROJECT","projectRef":"prj_foreign"},"permissionKeys":["project.view"]}`, domainerrs.ErrNotFound},
		{"foreign organization", `{"target":{"kind":"ORGANIZATION","resourceRef":"org_foreign"},"permissionKeys":["project.view"]}`, domainerrs.ErrNotFound},
		{"unknown permission", `{"target":{"kind":"ORGANIZATION"},"permissionKeys":["unknown.permission"]}`, domainerrs.ErrInvalid},
		{"other subject", fmt.Sprintf(`{"subjectRef":%q,"target":{"kind":"ORGANIZATION"},"permissionKeys":["project.view"]}`, ownerScope.actorRef), domainerrs.ErrNotFound},
	} {
		t.Run(check.name, func(t *testing.T) {
			if _, err := read(viewer, check.body); !errors.Is(err, check.want) {
				t.Fatalf("public negative: actual=%v expected=%v", err, check.want)
			}
		})
	}
	t.Run("revoked and foreign subjects", func(t *testing.T) {
		if _, err := service.Execute(ctx, command.Command{Kind: command.RevokeAccessBinding, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "query-viewer-revoke", ExpectedVersion: &viewerBinding.Version}, Payload: command.AccessBindingInput{BindingRef: viewerBinding.Ref}}); err != nil {
			t.Fatal(err)
		}
		for _, target := range []entity.Project{project, hidden} {
			matrix, err := service.QueryEffectiveAccess(ctx, owner, subjects[0].Ref, entity.AccessScope{Kind: "PROJECT", ProjectRef: target.Ref}, []string{"project.view"}, time.Time{})
			if err != nil || len(matrix.Decisions) != 1 || matrix.Decisions[0].Allowed {
				t.Fatalf("revoked or foreign project visibility was granted: %v", err)
			}
		}
	})
}

// testHistoricalBindingConditions checks edits after publication of a new role revision.
// Expired grants cannot be revived, active grants can be narrowed, and revocation stays available.
// testHistoricalBindingConditions проверяет изменение привязок после выпуска новой версии роли.
// Истёкшие права нельзя вернуть, действующие можно сузить, отзыв остаётся доступен.
func testHistoricalBindingConditions(t *testing.T, ctx context.Context, service *platformservice.Service, owner value.Principal, subjectRef string, scope entity.AccessScope) {
	t.Helper()
	execute := newComponentCommandExecutor(t, ctx, service, "historical-binding-")
	role := createRoleImageAccessRole(t, ctx, service, owner, "historical-binding-role", "Ограниченный доступ", []string{"run.cancel.own"}, []string{"PROJECT"})
	now := time.Now().UTC().Truncate(time.Microsecond)
	start, expired, end := now.Add(-time.Hour), now.Add(-time.Second), now.Add(time.Hour)
	bind := func(key string, until time.Time) *entity.AccessBinding {
		t.Helper()
		return execute(command.CreateAccessBinding, owner, key, nil, command.AccessBindingInput{
			SubjectKind: "USER", SubjectRef: subjectRef, RoleVersionRef: role.CurrentVersion.Ref, Scope: scope,
			Conditions: entity.AccessConditions{ValidFrom: &start, ValidUntil: &until, RequireOwner: true},
		}).AccessBinding
	}
	// The validator tolerates one minute of clock skew, so no sleeps or direct database changes are needed.
	// Проверка допускает минутное расхождение часов, поэтому ожидание и прямая запись в базу не нужны.
	past := bind("expired", expired)
	active := bind("active", end)
	latest := execute(command.CreateAccessRoleVersion, owner, "revision", &role.Version, command.AccessRoleInput{
		RoleRef: role.Ref, Name: "Новая версия", PermissionKeys: []string{"run.cancel.own"}, AllowedScopes: []string{"PROJECT"},
	}).AccessRole
	deny := func(key string, binding *entity.AccessBinding, conditions entity.AccessConditions) {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: command.ChangeAccessBinding, Principal: owner,
			Mutation: value.Mutation{ExpectedVersion: &binding.Version, IdempotencyKey: "historical-binding-deny-" + key},
			Payload:  command.AccessBindingInput{BindingRef: binding.Ref, RoleVersionRef: role.CurrentVersion.Ref, Scope: scope, Conditions: conditions},
		})
		if !errors.Is(err, domainerrs.ErrVersionMismatch) || result.AccessBinding != nil {
			t.Fatalf("widened historical grant %s: %v", key, err)
		}
	}
	deny("remove-expiry", past, entity.AccessConditions{ValidFrom: &start, RequireOwner: true})
	deny("extend-expiry", past, entity.AccessConditions{ValidFrom: &start, ValidUntil: &end, RequireOwner: true})
	deny("remove-start", active, entity.AccessConditions{ValidUntil: &end, RequireOwner: true})
	deny("remove-owner", active, entity.AccessConditions{ValidFrom: &start, ValidUntil: &end})
	narrowFrom, narrowUntil := now.Add(-time.Minute), now.Add(time.Minute)
	narrowed := execute(command.ChangeAccessBinding, owner, "narrow", &active.Version, command.AccessBindingInput{
		BindingRef: active.Ref, RoleVersionRef: role.CurrentVersion.Ref, Scope: scope,
		Conditions: entity.AccessConditions{ValidFrom: &narrowFrom, ValidUntil: &narrowUntil, RequireOwner: true},
	}).AccessBinding
	if narrowed.Version != active.Version+1 || narrowed.RoleVersion.Ref != role.CurrentVersion.Ref ||
		!narrowed.Conditions.RequireOwner || narrowed.Conditions.ValidFrom == nil || !narrowed.Conditions.ValidFrom.Equal(narrowFrom) ||
		narrowed.Conditions.ValidUntil == nil || !narrowed.Conditions.ValidUntil.Equal(narrowUntil) {
		t.Fatal("narrow edit changed pin or conditions")
	}
	execute(command.RevokeAccessBinding, owner, "revoke", &narrowed.Version, command.AccessBindingInput{BindingRef: narrowed.Ref})
	renewed := execute(command.ChangeAccessBinding, owner, "renew", &past.Version, command.AccessBindingInput{
		BindingRef: past.Ref, RoleVersionRef: latest.CurrentVersion.Ref, Scope: scope,
	}).AccessBinding
	if renewed.RoleVersion.Ref != latest.CurrentVersion.Ref || renewed.Conditions.ValidUntil != nil {
		t.Fatal("explicit renewal did not use latest revision")
	}
	execute(command.RevokeAccessBinding, owner, "revoke-renewal", &renewed.Version, command.AccessBindingInput{BindingRef: renewed.Ref})
}
