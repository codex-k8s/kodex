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
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	r, service, owner, _, err := newRunComponentFixture(t, ctx, pool, false)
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
	environment := execute(command.CreateRuntimeEnvironment, "environment", nil, command.RuntimeEnvironmentInput{ProjectRef: project.Ref, Name: "Custom launch", ImageArtifactRef: artifact.Ref}).RuntimeEnvironment
	execute(command.BindAgentRuntimeEnvironment, "bind", &agent.Version, command.RuntimeEnvironmentBindingInput{AgentRef: agent.Ref, EnvironmentRef: environment.Ref, VersionRef: environment.CurrentVersion.Ref})
	reader := contextProjectReader(t, ctx, r, service, owner, project.Ref, "LAUNCH_BUILD")
	identity, err := r.ResolvePrincipal(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	role := execute(command.CreateAccessRole, "launch-only", nil, command.AccessRoleInput{Name: "Launch without image authority", PermissionKeys: []string{"agent.launch", "run.view"}, AllowedScopes: []string{"PROJECT"}, ChangeComment: "Launch fixture"}).AccessRole
	execute(command.CreateAccessBinding, "launch-access", nil, command.AccessBindingInput{SubjectKind: "USER", SubjectRef: identity.ActorID, RoleVersionRef: role.CurrentVersion.Ref, Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref}})
	launch := func(actor value.Principal, key string) error {
		result, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "try-image-" + key},
			Payload: command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Synthetic launch"}})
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
		if err := pool.QueryRow(ctx, queryLaunchImageEffects, project.Ref, created.Recipe.Ref, promoted.Recipe.Version+1).Scan(&sessions, &runs, &audits, &events); err != nil || sessions != 1 || runs != 1 || audits != builds-1 || events != builds-1 {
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
	if err := launch(owner, "untrusted"); !errors.Is(err, errs.ErrConflict) || errors.Is(err, errs.ErrLaunchImageBuilding) {
		t.Fatalf("untrusted base entered build: %v", err)
	}
	inspect(1)
	stale.TrustedRoleBaseDigest = recipe.BaseImageDigest
	if err := r.ConfigureRoleImages(stale); err != nil {
		t.Fatal(err)
	}
	if err := launch(reader, "denied"); !errors.Is(err, errs.ErrConflict) || errors.Is(err, errs.ErrLaunchImageBuilding) {
		t.Fatalf("launch privilege escalated: %v", err)
	}
	inspect(1)
	replies := make(chan error, 2)
	for _, key := range []string{"concurrent-one", "concurrent-two"} {
		go func() { replies <- launch(owner, key) }()
	}
	for range 2 {
		if err := <-replies; !errors.Is(err, errs.ErrLaunchImageBuilding) {
			t.Fatalf("launch did not prepare a missing image: %v", err)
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
	if err := launch(owner, "concurrent-one"); !errors.Is(err, errs.ErrLaunchImageBuilding) {
		t.Fatalf("launch replaced claimed work: %v", err)
	}
	inspect(2)
	version := int64(detail.Recipe.Version)
	if _, err := r.Manage(ctx, roleimagerepo.ManageInput{Principal: resolved, Action: "CANCEL_BUILD", ProjectRef: project.Ref, RecipeRef: created.Recipe.Ref, BuildRef: claim.Build.Ref, Mutation: roleImageTestMutation("launch-cancel-build", "CANCEL_BUILD", &version)}); err != nil {
		t.Fatal(err)
	}
	if err := launch(owner, "after-cancel"); !errors.Is(err, errs.ErrLaunchImageReview) {
		t.Fatalf("cancelled work restarted: %v", err)
	}
	inspect(2)
}
