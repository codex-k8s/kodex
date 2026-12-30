package platform

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// testRuntimeSecretRevocation synchronizes native completion with both admission paths, lost access and real claim expiry. Only disposable synthetic metadata is used.
// testRuntimeSecretRevocation синхронизирует штатное завершение с обоими путями допуска, отзывом доступа и реальным истечением аренды. Используются лишь одноразовые синтетические метаданные.
func testRuntimeSecretRevocation(t *testing.T, ctx context.Context, r *Repository, s *platformservice.Service, owner value.Principal) {
	t.Helper()
	for _, scenario := range []string{"publish", "rebind", "revoke-first", "denied", "expired"} {
		t.Run(scenario, func(t *testing.T) {
			f := newHistoricalRecoveryFixture(t, ctx, r, s, owner, "legacy", "revoke-"+scenario, true)
			f.prepareHistorical(t, ctx)
			f.bindEmpty(t, ctx)
			actor := owner
			var binding entity.AccessBinding
			if scenario == "denied" {
				actor, binding = f.revocationActor(t, ctx)
			}
			prepared, err := s.PrepareRuntimeSecretOperation(ctx, runtimeSecretOwnerPrincipal(actor, "secret.revoke"), port.RuntimeSecretPrepareInput{
				Kind: "REVOKE", SecretRef: f.secret.Ref, Mutation: value.Mutation{IdempotencyKey: "revoke-" + f.key, ExpectedVersion: &f.secret.Version},
			})
			if err != nil {
				t.Fatalf("prepare revocation: %v", err)
			}
			f.operationRef = prepared.OperationRef
			work, err := s.ConsumeRuntimeSecretOperation(ctx, f.broker(t, ctx, "platform.runtime-secrets.operations.consume"), port.RuntimeSecretConsumeInput{OperationGrant: prepared.OperationGrant, ClaimantID: "historical-revoke-broker"})
			if err != nil || len(work.RevisionDescriptors) != 2 {
				t.Fatalf("claim revocation: %v", err)
			}
			input := port.RuntimeSecretCompleteInput{OperationRef: prepared.OperationRef, ClaimantID: "historical-revoke-broker", ClaimGeneration: work.ClaimGeneration}
			broker := f.broker(t, ctx, "platform.runtime-secrets.operations.complete")
			complete := func(ctx context.Context, s *platformservice.Service) (string, error) {
				secret, err := s.CompleteRuntimeSecretOperation(ctx, broker, input)
				return secret.State, err
			}
			want := errs.ErrResourceInUse
			switch scenario {
			case "publish", "rebind":
				admit := f.publishR1
				if scenario == "rebind" {
					impact, err := s.GetRuntimeEnvironmentImpact(ctx, owner, f.environment.Ref, f.historicalRef, "", query.Page{Size: 10})
					if err != nil || len(impact.Consumers) != 1 || impact.Consumers[0].AgentRef != f.agentRef {
						t.Fatal("missing rebind consumer")
					}
					admit = func(ctx context.Context, s *platformservice.Service) (string, error) {
						return "REBOUND", f.rebindHistorical(ctx, s, impact.Consumers)
					}
				}
				admission, release, admitted := startHistoricalSecretCall(t, ctx, r, "runtime_secret_resolve_binding", false, admit)
				winner := awaitHistoricalSecretPhase(t, ctx, admission, admitted)
				revoke, _, revoked := startHistoricalSecretCall(t, ctx, r, "runtime_secret_operation_lock", true, complete)
				waiter := awaitHistoricalSecretPhase(t, ctx, revoke, revoked)
				awaitHistoricalSecretLock(t, ctx, r.pool, waiter, winner, revoked)
				release()
				if result := awaitHistoricalSecretResult(t, ctx, admitted); result.err != nil || result.action == "" {
					t.Fatalf("admission failed: %v", result.err)
				}
				if result := awaitHistoricalSecretResult(t, ctx, revoked); !errors.Is(result.err, want) || result.action != "" {
					t.Fatalf("revocation missed committed reference: state=%s err=%v", result.action, result.err)
				}
			case "revoke-first":
				before := f.snapshot(t, ctx)
				for _, pin := range []string{"claimant", "generation"} {
					mismatch := input
					if pin == "claimant" {
						mismatch.ClaimantID = "another-claimant"
					} else {
						mismatch.ClaimGeneration++
					}
					if _, err := s.CompleteRuntimeSecretOperation(ctx, broker, mismatch); !errors.Is(err, errs.ErrConflict) || f.snapshot(t, ctx) != before {
						t.Fatalf("unexpected %s mismatch result: %v", pin, err)
					}
				}
				revoke, release, revoked := startHistoricalSecretCall(t, ctx, r, "runtime_secret_is_referenced", false, complete)
				winner := awaitHistoricalSecretPhase(t, ctx, revoke, revoked)
				if err := f.rebindR1(t, ctx); !errors.Is(err, errs.ErrUnavailable) {
					t.Fatalf("contended rebind: %v", err)
				}
				admission, _, admitted := startHistoricalSecretCall(t, ctx, r, "runtime_secret_resolve_binding", true, f.publishR1)
				waiter := awaitHistoricalSecretPhase(t, ctx, admission, admitted)
				awaitHistoricalSecretLock(t, ctx, r.pool, waiter, winner, admitted)
				release()
				if result := awaitHistoricalSecretResult(t, ctx, revoked); result.err != nil || result.action != "REVOKED" {
					t.Fatalf("revocation failed: %v", result.err)
				}
				if result := awaitHistoricalSecretResult(t, ctx, admitted); !errors.Is(result.err, errs.ErrNotFound) || result.action != "" {
					t.Fatalf("publication accepted revoked marker: %v", result.err)
				}
				if err := f.rebindR1(t, ctx); !errors.Is(err, errs.ErrNotFound) {
					t.Fatalf("rebind accepted revoked marker: %v", err)
				}
				before = f.snapshot(t, ctx)
				if state, err := complete(ctx, s); err != nil || state != "REVOKED" || f.snapshot(t, ctx) != before {
					t.Fatalf("non-idempotent revocation replay: %v", err)
				}
				assertRuntimeSecretAudit(t, ctx, r, input.OperationRef, "SUCCEEDED", 1)
				return
			case "denied":
				f.execute(t, ctx, command.RevokeAccessBinding, "deny-revoke", &binding.Version, command.AccessBindingInput{BindingRef: binding.Ref})
				want = errs.ErrNotFound
			case "expired":
				want = errs.ErrConflict
				before := f.snapshot(t, ctx)
				revoke, release, revoked := startHistoricalSecretCall(t, ctx, r, "runtime_secret_revoke", false, complete)
				awaitHistoricalSecretPhase(t, ctx, revoke, revoked)
				timer := time.NewTimer(time.Until(work.LeaseDeadline) + 20*time.Millisecond)
				defer timer.Stop()
				select {
				case <-ctx.Done():
					t.Fatal("lease expiry exceeded fixture budget")
				case <-timer.C:
				}
				release()
				if result := awaitHistoricalSecretResult(t, ctx, revoked); !errors.Is(result.err, want) || result.action != "" || f.snapshot(t, ctx) != before {
					t.Fatalf("revocation survived claim expiry: %v", result.err)
				}
			}
			before := f.snapshot(t, ctx)
			for range 2 {
				if state, err := complete(ctx, s); !errors.Is(err, want) || state != "" || f.snapshot(t, ctx) != before {
					t.Fatalf("rejected completion changed owner effects: %v", err)
				}
			}
			secret, err := s.GetRuntimeSecret(ctx, runtimeSecretOwnerPrincipal(owner, "secret.view"), f.secret.Ref)
			if err != nil || secret.State != "ACTIVE" || secret.Version != f.secret.Version || secret.CurrentRevision != 2 {
				t.Fatalf("lost active secret: %v", err)
			}
			assertRuntimeSecretAudit(t, ctx, r, input.OperationRef, "SUCCEEDED", 0)
		})
	}
}

// revocationActor grants one synthetic subject project-scoped revocation rights through the owner API so they can be withdrawn after consume.
// revocationActor выдаёт одному синтетическому субъекту право отзыва в проекте через API владельца для последующего снятия после захвата.
func (f *historicalRecoveryFixture) revocationActor(t *testing.T, ctx context.Context) (value.Principal, entity.AccessBinding) {
	t.Helper()
	candidate := port.ProofPrincipalInput{ExternalActorID: "20000000-0000-4000-8000-000000009378", ExternalTenantID: "20000000-0000-4000-8000-000000000002", ExternalDisplayName: "Revoke principal", CallerWorkload: "control-api-gateway", Operation: "platform.command.projects.create"}
	if _, err := f.repository.ResolveProofAuthority(ctx, candidate); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("unexpected unbound authority: %v", err)
	}
	subjects, _, err := f.service.ListAccessSubjects(ctx, f.owner, query.Filter{Query: candidate.ExternalDisplayName, Page: query.Page{Size: 10}}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatal("missing revoke principal")
	}
	role := createRoleImageAccessRole(t, ctx, f.service, f.owner, "revoke-access-role", "Revoke role", []string{"project.view", "secret.view", "secret.revoke"}, []string{"PROJECT"})
	binding := createRoleImageAccessBinding(t, ctx, f.service, f.owner, "revoke-access-binding", subjects[0].Ref, role.CurrentVersion.Ref, entity.AccessScope{Kind: "PROJECT", ProjectRef: f.projectRef})
	actor := resolvedTestPrincipal(t, ctx, f.repository, candidate, "control-api-gateway")
	actor.CredentialAuthenticatedAt, actor.CredentialACR, actor.CredentialAMR = f.owner.CredentialAuthenticatedAt, f.owner.CredentialACR, f.owner.CredentialAMR
	return actor, binding
}
