package platform

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	roleimagerepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/roleimage"
	roleimageservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/roleimage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// queryLaunchImageEffects counts durable graph, audit and invalidation records for a fixture.
// queryLaunchImageEffects считает устойчивые записи графа, аудита и события для тестовой цели.
//
//go:embed testdata/sql/launch_image_effects.sql
var queryLaunchImageEffects string

// TestLaunchImagePreparationComponent rotates a synthetic runtime contract after real owner promotion.
// Concurrent launches can only schedule one build and cannot issue a lease, replace work or bypass approval.
// TestLaunchImagePreparationComponent меняет тестовый контракт после штатного подтверждения публикации.
// Одновременные запуски не дублируют сборку, не выдают аренду, не подменяют работу и не обходят допуск.
func TestLaunchImagePreparationComponent(t *testing.T) {
	t.Run("cancel", func(t *testing.T) { testLaunchImagePreparation(t, false) })
	t.Run("apply", func(t *testing.T) { testLaunchImagePreparation(t, true) })
}

// testLaunchImagePreparation verifies both terminal branches with independent catalogs. Admission
// evidence is synthetic. The worker must complete promotion and select only the waiting consumer.
// testLaunchImagePreparation проверяет оба исхода на независимых каталогах. Подтверждения допуска
// синтетические. Исполнитель завершает публикацию и выбирает только ожидающего потребителя.
func testLaunchImagePreparation(t *testing.T, apply bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	r, service, owner, runtimeWorker, err := newRunComponentFixture(t, ctx, pool, false)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "launch-build-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return result
	}
	project := execute(command.CreateProject, "project", nil, command.ProjectInput{Name: "Image launch fixture", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "launch-build-agent", "Image launch")
	resolved, err := r.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	catalog, recipe := promotionComponentCatalog(t)
	images, err := roleimageservice.New(r, catalog)
	if err != nil {
		t.Fatal(err)
	}
	created, err := r.Manage(ctx, roleimagerepo.ManageInput{Principal: resolved, Action: "CREATE", ProjectRef: project.Ref,
		RoleDefinitionRef: agent.RoleDefinitionRef, Name: "Launch recipe", Recipe: recipe, Mutation: roleImageTestMutation("launch-create-recipe", "CREATE", nil)})
	if err != nil || created.Build == nil {
		t.Fatalf("create managed recipe: %v", err)
	}
	artifact := seedAdmittedPromotionArtifact(t, ctx, r, resolved, created.Recipe, *created.Build)
	promoter := owner
	promoter.Permission = "platform.command.role-images.promote"
	promoteComponentImage(t, ctx, r, images, promoter, created.Recipe, artifact)
	environment := execute(command.CreateRuntimeEnvironment, "environment", nil, command.RuntimeEnvironmentInput{ProjectRef: project.Ref, Name: "Custom launch", ImageArtifactRef: artifact.Ref, Values: []entity.RuntimeEnvironmentValue{{Name: "MODE", Value: "preserved"}}}).RuntimeEnvironment
	execute(command.BindAgentRuntimeEnvironment, "bind", &agent.Version, command.RuntimeEnvironmentBindingInput{AgentRef: agent.Ref, EnvironmentRef: environment.Ref, VersionRef: environment.CurrentVersion.Ref})
	reader := contextProjectReader(t, ctx, r, service, owner, project.Ref, "LAUNCH_BUILD")
	identity, err := r.ResolvePrincipal(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	role := execute(command.CreateAccessRole, "launch-only", nil, command.AccessRoleInput{Name: "Launch without image authority", PermissionKeys: []string{"agent.launch", "run.view"}, AllowedScopes: []string{"PROJECT"}, ChangeComment: "Launch fixture"}).AccessRole
	execute(command.CreateAccessBinding, "launch-access", nil, command.AccessBindingInput{SubjectKind: "USER", SubjectRef: identity.ActorID, RoleVersionRef: role.CurrentVersion.Ref, Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref}})
	var queued *entity.Run
	launch := func(actor value.Principal, key string) error {
		result, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "try-image-" + key},
			Payload: command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Synthetic launch"}})
		if key == "ready" {
			queued = result.Run
		}
		if err == nil && result.Run == nil {
			return errs.ErrUnavailable
		}
		return err
	}
	if err := launch(reader, "ready"); err != nil {
		t.Fatalf("ordinary launch unexpectedly required build permission: %v", err)
	}
	promoted, err := r.Get(ctx, resolved, created.Recipe.Ref)
	if err != nil {
		t.Fatal(err)
	}
	inspect := func(builds int) {
		t.Helper()
		detail, err := r.Get(ctx, resolved, created.Recipe.Ref)
		if err != nil || len(detail.Builds) != builds {
			t.Fatalf("unexpected build count: got %d expected %d error %v", len(detail.Builds), builds, err)
		}
		var sessions, runs, audits, events int
		if err := pool.QueryRow(ctx, queryLaunchImageEffects, project.Ref, created.Recipe.Ref, promoted.Recipe.Version+1).Scan(&sessions, &runs, &audits, &events); err != nil || sessions != builds || runs != builds || audits != builds-1 || events != builds-1 {
			t.Fatalf("unexpected launch effects: %d sessions %d runs %d audits %d events %v", sessions, runs, audits, events, err)
		}
	}
	inspect(1)
	stale := r.roleImages
	stale.RoleRuntimeContractRevision++
	stale.RoleRuntimeContractSHA256 = strings.Repeat("3", 64)
	stale.TrustedRoleBaseDigest = stale.DefaultImageDigest
	if err := r.ConfigureRoleImages(stale); err != nil {
		t.Fatal(err)
	}
	if err := launch(owner, "untrusted"); !errors.Is(err, errs.ErrLaunchImageReview) {
		t.Fatalf("an incompatible image must stop before build with a non-retryable review reason: %v", err)
	}
	inspect(1)
	stale.TrustedRoleBaseDigest = recipe.BaseImageDigest
	if err := r.ConfigureRoleImages(stale); err != nil {
		t.Fatal(err)
	}
	replies := make(chan error, 2)
	for range 2 {
		go func() { replies <- launch(reader, "concurrent-one") }()
	}
	for range 2 {
		if err := <-replies; err != nil {
			t.Fatalf("launch did not queue the authorized work: %v", err)
		}
	}
	inspect(2)
	worker := owner
	worker.CallerWorkload, worker.Permission = "role-image-builder", "platform.role-images.builds.claim"
	claim, err := images.ClaimBuild(ctx, worker, "launch-builder-claim")
	if err != nil || claim.Build.Ref == "" || claim.Build.Ref == created.Build.Ref || claim.Build.RecipeRef != created.Recipe.Ref {
		t.Fatalf("missing build lease: %v", err)
	}
	detail, err := r.Get(ctx, resolved, created.Recipe.Ref)
	if err != nil || detail.Recipe.Generation != created.Recipe.Generation || detail.Recipe.RoleRuntimeContractSHA256 != stale.RoleRuntimeContractSHA256 {
		t.Fatal("build did not pin the new contract", err)
	}
	assertManagedRoleImageBuild(t, ctx, r, detail.Recipe, claim.Build)
	if err := launch(reader, "concurrent-one"); err != nil {
		t.Fatalf("launch replaced claimed work: %v", err)
	}
	inspect(2)
	if apply {
		blocked := func(key string) {
			t.Helper()
			result, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: runtimeWorker, Mutation: value.Mutation{IdempotencyKey: "launch-claim-" + key}, Payload: command.LeaseInput{WorkloadInstance: "runtime-launch", Limit: 1, ImagePreparationSupported: true}})
			if err != nil || len(result.RuntimeItems) != 0 || result.ImagePreparation != nil {
				t.Fatalf("%s: claim issued authority before a verified rebind: %v", key, err)
			}
			run, graph, err := service.GetRunGraph(ctx, reader, queued.Ref)
			if err != nil || run.State != "QUEUED" || run.SessionRef != queued.SessionRef || run.QueueReason != "PREPARING_IMAGES" {
				t.Fatalf("%s: waiting work changed: %v state=%s reason=%s failure=%s", key, err, run.State, run.QueueReason, run.SafeErrorCode)
			}
			pending := 0
			for _, node := range graph.Nodes {
				if node.Type == "AGENT_EXECUTION" && node.AgentRef == agent.Ref && node.State == "QUEUED" && node.StartedAt == nil {
					pending++
				}
			}
			var leases, turns, revisions int64
			if err := pool.QueryRow(ctx, queryRuntimeClaimFixtureGraphCounts, queued.Ref).Scan(&leases, &turns, &revisions); err != nil || pending != 1 || leases != 0 || turns != 1 || revisions != 0 {
				t.Fatalf("%s: waiting work changed execution authority: %v", key, err)
			}
		}
		blocked("building")
		replacement := seedAdmittedPromotionArtifact(t, ctx, r, resolved, detail.Recipe, claim.Build)
		blocked("admitted")
		blocked("promotion already requested")
		completeComponentPromotion(t, ctx, r, images, promoter, replacement)
		blocked("automatic rebind")
		view, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
		if err != nil || view.Environment.CurrentVersion.Image.ArtifactRef != replacement.Ref || len(view.Environment.CurrentVersion.Values) != 1 || view.Environment.CurrentVersion.Values[0].Value != "preserved" {
			t.Fatal("rebind lost environment settings", err)
		}
		resumed := claimComponentExecution(t, ctx, service, runtimeWorker, queued.Ref, "launch-resumed")
		if stringMap(resumed, "roleImageArtifactRef") != replacement.Ref || stringMap(resumed, "sessionRef") != queued.SessionRef || stringMap(resumed, "roleRuntimeContractSHA256") != stale.RoleRuntimeContractSHA256 {
			t.Fatal("claim did not retain the waiting session with the new image")
		}
		inspect(2)
		// Последующее обновление базы не должно уничтожить объяснение отказа в завершённом чате.
		_, err = service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: runtimeWorker,
			Mutation: value.Mutation{IdempotencyKey: "launch-finish-before-rotation"},
			Payload: command.CompleteExecutionInput{
				LeaseRef: stringMap(resumed, "leaseRef"), Fence: stringMap(resumed, "fence"), Generation: runtimeRevisionMapInt64(resumed, "generation"),
				Success: true, Usage: turnUsageFixture(), NativeSession: nativeCheckpointFixture("00000000-0000-4000-8000-000000000033", 1, strings.Repeat("a", 64), 128),
			}})
		if err != nil {
			t.Fatal(err)
		}
		rotated := stale
		rotated.RoleRuntimeContractSHA256 = strings.Repeat("4", 64)
		rotated.TrustedRoleBaseDigest = rotated.DefaultImageDigest
		if err := r.ConfigureRoleImages(rotated); err != nil {
			t.Fatal(err)
		}
		closed, err := service.GetRun(ctx, reader, queued.Ref)
		if err != nil || closed.SessionReadiness == nil || closed.SessionReadiness.Reason != "ROLE_RUNTIME_CONTRACT_STALE" ||
			closed.SessionReadiness.SessionRef != queued.SessionRef || containsString(closed.NextActions, "ADD_TURN") {
			t.Fatalf("bound image mismatch lost on read: %v, %#v", err, closed.SessionReadiness)
		}
		if err := r.ConfigureRoleImages(stale); err != nil {
			t.Fatal(err)
		}
		compatible, err := service.GetRun(ctx, reader, queued.Ref)
		if err != nil || compatible.SessionReadiness == nil || compatible.SessionReadiness.Reason != "NO_SESSION_BLOCKER" ||
			!containsString(compatible.NextActions, "ADD_TURN") {
			t.Fatalf("eligible session remained blocked after restoring compatible policy: %v, %#v", err, compatible.SessionReadiness)
		}
		return
	}
	version := int64(detail.Recipe.Version)
	if _, err := r.Manage(ctx, roleimagerepo.ManageInput{Principal: resolved, Action: "CANCEL_BUILD", ProjectRef: project.Ref, RecipeRef: created.Recipe.Ref, BuildRef: claim.Build.Ref, Mutation: roleImageTestMutation("launch-cancel-build", "CANCEL_BUILD", &version)}); err != nil {
		t.Fatal(err)
	}
	if err := launch(owner, "after-cancel"); !errors.Is(err, errs.ErrLaunchImageReview) {
		t.Fatalf("cancelled work restarted: %v", err)
	}
	result, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: runtimeWorker, Mutation: value.Mutation{IdempotencyKey: "launch-claim-cancelled"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-launch", Limit: 1, ImagePreparationSupported: true}})
	if err != nil || len(result.RuntimeItems) != 0 || result.ImagePreparation != nil {
		t.Fatalf("cancelled build leaked a claim: %v", err)
	}
	stopped, _, err := service.GetRunGraph(ctx, reader, queued.Ref)
	if err != nil || stopped.State != "FAILED" || stopped.SafeErrorCode != runtimeRecipeRefreshFailed {
		t.Fatalf("wrong failure after cancellation: %s %s %v", stopped.State, stopped.SafeErrorCode, err)
	}
	inspect(2)
}
