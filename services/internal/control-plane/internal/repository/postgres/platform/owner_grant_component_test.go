package platform

import (
	"context"
	_ "embed"
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// checkOwnerGrantDemotion lets a second owner demote the issuer after scope resolution.
// The new administrator retains access management but cannot delegate owner-only rights.
// checkOwnerGrantDemotion понижает инициатора командой другого владельца после определения роли.
// Новый администратор сохраняет управление доступом без права выдавать особые полномочия.
func checkOwnerGrantDemotion(t *testing.T, ctx context.Context, r *Repository, service *platformservice.Service, owner value.Principal, project string) {
	t.Helper()
	trace := &catalogRoleTrace{}
	changing, err := platformservice.New(tracedRoleRepository(t, ctx, r, trace))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"grant", "change", "add", "promote", "remove", "demote", "legacy"} {
		t.Run(name, func(t *testing.T) {
			key := "demotion-" + name
			execute := newComponentCommandExecutor(t, ctx, service, key+"-")
			actor := func(label string) (value.Principal, string) {
				return previewAuthorityActor(t, ctx, r, service, owner, key+label, []string{"project.view"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project})
			}
			issuer, issuerRef := actor("-issuer")
			member := execute(command.AddPlatformMembership, owner, "owner", nil, command.PlatformMembershipInput{UserRef: issuerRef, Role: "OWNER", Active: true}).Membership
			input := command.Command{Principal: issuer, Mutation: value.Mutation{IdempotencyKey: key + "-attempt"}}
			switch name {
			case "grant", "change", "legacy":
				org := entity.AccessScope{Kind: "ORGANIZATION"}
				payload := command.AccessBindingInput{SubjectRef: issuerRef, SubjectKind: "USER", Scope: org}
				input.Kind = command.CreateAccessBinding
				if name == "legacy" {
					payload.RoleVersionRef = legacyOwnerRevision(t, ctx, r, owner)
				} else {
					permission := "chat.overview"
					if name == "change" {
						permission = "support.view"
					}
					role := createRoleImageAccessRole(t, ctx, service, owner, key+"-role", key, []string{permission}, []string{org.Kind})
					payload.RoleVersionRef = role.CurrentVersion.Ref
				}
				if name == "change" {
					binding := previewAuthorityGrant(t, ctx, service, owner, key+"-seed", issuerRef, []string{"organization.view"}, org)
					input.Kind = command.ChangeAccessBinding
					input.Mutation.ExpectedVersion = &binding.Version
					payload.BindingRef = binding.Ref
				}
				input.Payload = payload
			default:
				_, target := actor("-target")
				input.Kind = command.AddPlatformMembership
				payload := command.PlatformMembershipInput{UserRef: target, Role: "OWNER", Active: true}
				if name != "add" {
					before, after := "OWNER", "MEMBER"
					if name == "promote" {
						before, after = after, before
					}
					existing := execute(command.AddPlatformMembership, owner, "target", nil, command.PlatformMembershipInput{UserRef: target, Role: before, Active: true}).Membership
					input.Kind = command.ChangePlatformMembership
					input.Mutation.ExpectedVersion = &existing.Version
					payload = command.PlatformMembershipInput{MembershipRef: existing.Ref, Role: after, Active: true}
					if name == "remove" {
						input.Kind = command.RemovePlatformMembership
						payload = command.PlatformMembershipInput{MembershipRef: existing.Ref}
					}
				}
				input.Payload = payload
			}
			if name == "grant" {
				t.Run("concurrent update", func(t *testing.T) {
					current, probe := openComponentScopeTransaction(t, ctx, r, issuer)
					defer func() { _ = probe.Rollback(ctx) }()
					_, blocker := openComponentScopeTransaction(t, ctx, r, owner)
					defer func() { _ = blocker.Rollback(ctx) }()
					var locked entity.Membership
					if _, _, err := lockVersionedPlatformMembership(ctx, blocker, current.organizationID, member.Ref, &member.Version, &locked); err != nil {
						t.Fatal(err)
					}
					if err := lockOwnerGrantAuthority(ctx, probe, current); !errors.Is(err, errs.ErrUnavailable) || ctx.Err() != nil {
						t.Fatalf("concurrent owner mutation: %v", err)
					}
				})
			}
			trace.revoke = func() {
				execute(command.ChangePlatformMembership, owner, "lower", &member.Version, command.PlatformMembershipInput{MembershipRef: member.Ref, Role: "ADMINISTRATOR", Active: true})
			}
			result, err := changing.Execute(ctx, input)
			if trace.revoke != nil || !errors.Is(err, errs.ErrForbidden) || result.AccessBinding != nil || result.Membership != nil {
				t.Fatalf("demoted owner: changed=%t binding=%t membership=%t err=%v", trace.revoke == nil, result.AccessBinding != nil, result.Membership != nil, err)
			}
		})
	}
}

// queryOwnerLegacyGrant adds an unpinned fixture revision with the pre-upgrade owner permissions.
// queryOwnerLegacyGrant добавляет тестовую версию прав владельца до обновления без смены текущей версии.
//
//go:embed testdata/sql/owner_legacy_grant.sql
var queryOwnerLegacyGrant string

// legacyOwnerRevision reproduces a system owner whose version predates separately granted permissions.
// legacyOwnerRevision воспроизводит системную роль владельца до появления отдельно выдаваемых разрешений.
func legacyOwnerRevision(t *testing.T, ctx context.Context, r *Repository, owner value.Principal) string {
	t.Helper()
	current, tx := openComponentScopeTransaction(t, ctx, r, owner)
	defer func() { _ = tx.Rollback(ctx) }()
	ref, err := newRef("arv")
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, queryOwnerLegacyGrant, pgx.StrictNamedArgs{"organization_id": current.organizationID, "version_ref": ref}).Scan(&ref); err != nil {
		t.Fatal("create legacy owner revision")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal("commit legacy owner revision")
	}
	return ref
}
