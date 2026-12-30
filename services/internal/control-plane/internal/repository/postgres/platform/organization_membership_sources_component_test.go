package platform

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestOrganizationMembershipAccessSourcesComponent checks the cascade to project memberships and
// independent user and OIDC group roles. It uses owner commands and synthetic identity observations,
// not a live identity provider. Every stage obtains a fresh decision for the cursor and each project.
// TestOrganizationMembershipAccessSourcesComponent проверяет каскадный отзыв членства в проектах
// и независимые назначения пользователю и группе OIDC. Используются команды владельца и тестовые
// сведения о личности. На каждом шаге заново проверяется доступ к курсору и каждому проекту.
func TestOrganizationMembershipAccessSourcesComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open membership fixture database")
	}
	defer pool.Close()
	repository, service, owner, _, _ := newReadyAssistantComponentService(t, ctx, pool)
	execute := func(kind command.Kind, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{
			Kind: kind, Principal: owner, Payload: payload,
			Mutation: value.Mutation{IdempotencyKey: "access-sources-" + key, ExpectedVersion: version},
		})
		if err != nil {
			t.Fatalf("membership fixture command %s failed: %v", kind, err)
		}
		return result
	}
	a := execute(command.CreateProject, "a", nil, command.ProjectInput{Name: "Direct access", Language: "en"}).Project
	b := execute(command.CreateProject, "b", nil, command.ProjectInput{Name: "Membership and group", Language: "en"}).Project
	identity := platformrepo.ProofPrincipalInput{
		ExternalActorID: uuid.NewString(), ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Direct and grouped participant", ExternalIssuer: "https://identity.example.test",
		ExternalSessionRevision: 1, ExternalGroups: []string{"fixture-project-group"},
		CallerWorkload: "control-api-gateway", Operation: "platform.query.event-cursor.get",
	}
	if _, err := repository.ResolveProofAuthority(ctx, identity); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("unassigned participant admitted")
	}
	users, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{Query: identity.ExternalDisplayName}, "USER")
	if err != nil || len(users) != 1 {
		t.Fatal("missing participant")
	}
	subject := users[0].Ref
	check := func(stage string, wantA, wantB bool) {
		t.Helper()
		resolve := func(operation, project string, allowed bool) value.Principal {
			t.Helper()
			input := identity
			input.Operation, input.ProjectRef = operation, project
			authority, err := repository.ResolveProofAuthority(ctx, input)
			if !allowed {
				if !errors.Is(err, errs.ErrForbidden) {
					t.Fatalf("%s: expected denial for %s", stage, operation)
				}
				return value.Principal{}
			}
			if err != nil {
				t.Fatalf("%s: failed to resolve %s: %v", stage, operation, err)
			}
			return value.Principal{
				ActorID: authority.ActorID, AuthorityTenant: authority.OrganizationID, ProjectRef: authority.ProjectID,
				Permission: operation, CallerWorkload: input.CallerWorkload,
				CredentialRevision: input.ExternalSessionRevision, CorrelationRef: "access-sources",
			}
		}
		allowed := wantA || wantB
		cursor := resolve(identity.Operation, "", allowed)
		overview := resolve("platform.query.overview.get", "", allowed)
		var count int32
		for _, project := range []struct {
			ref     string
			visible bool
		}{{a.Ref, wantA}, {b.Ref, wantB}} {
			actor := resolve("platform.query.projects.get", project.ref, project.visible)
			if project.visible {
				count++
				item, err := service.GetProject(ctx, actor, project.ref)
				if err != nil || item.Ref != project.ref {
					t.Fatalf("%s: scoped project read failed", stage)
				}
			} else if allowed {
				if _, err := service.GetOverview(ctx, overview, project.ref); !errors.Is(err, errs.ErrNotFound) {
					t.Fatalf("%s: hidden project exposed by selected overview", stage)
				}
			}
		}
		if allowed {
			if _, _, err := service.GetPlatformEventCursor(ctx, cursor); err != nil {
				t.Fatalf("%s: cursor denied", stage)
			}
			if result, err := service.GetOverview(ctx, overview, ""); err != nil || result.ProjectCount != count {
				t.Fatalf("%s: expected %d visible projects, got %d: %v", stage, count, result.ProjectCount, err)
			}
		}
	}

	member := execute(command.AddPlatformMembership, "membership", nil, command.PlatformMembershipInput{
		UserRef: subject, Role: "OPERATOR", Active: true,
	}).Membership
	execute(command.AddMembership, "member-b", nil, command.MembershipInput{
		ProjectRef: b.Ref, UserRef: subject, Permissions: []string{"VIEW"}, Active: true,
	})
	direct := previewAuthorityGrant(t, ctx, service, owner, "direct-a", subject, []string{"project.view"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: a.Ref})
	check("direct and membership", true, true)
	execute(command.RemovePlatformMembership, "remove-membership", &member.Version, command.PlatformMembershipInput{
		MembershipRef: member.Ref, Role: member.Role,
	})
	check("direct only", true, false)

	groups, _, err := service.ListOIDCGroups(ctx, owner, query.Filter{Query: identity.ExternalGroups[0]})
	if err != nil || len(groups) != 1 {
		t.Fatal("missing observed group")
	}
	execute(command.CreateAccessBinding, "group-b", nil, command.AccessBindingInput{
		SubjectKind: "OIDC_GROUP", SubjectRef: groups[0].Ref, RoleVersionRef: direct.RoleVersion.Ref,
		Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: b.Ref},
	})
	check("direct and group", true, true)
	execute(command.RevokeAccessBinding, "remove-direct", &direct.Version, command.AccessBindingInput{BindingRef: direct.Ref})
	check("group only", false, true)
	identity.ExternalSessionRevision++
	identity.ExternalGroups = nil
	check("all sources removed", false, false)
}
