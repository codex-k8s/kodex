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
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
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
// evidence is synthetic. The owner commands still enforce promotion and explicit consumer selection.
// testLaunchImagePreparation проверяет оба исхода на независимых каталогах. Подтверждения допуска
// синтетические. Команды владельца требуют публикации и явного выбора потребителей.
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
	if apply {
		blocked := func(key string) {
			t.Helper()
			result, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: runtimeWorker, Mutation: value.Mutation{IdempotencyKey: "launch-claim-" + key}, Payload: command.LeaseInput{WorkloadInstance: "runtime-launch", Limit: 1, ImagePreparationSupported: true}})
			if err != nil || len(result.RuntimeItems) != 0 || result.ImagePreparation != nil {
				t.Fatalf("%s: claim issued authority before explicit rebind: %v", key, err)
			}
			run, graph, err := service.GetRunGraph(ctx, reader, queued.Ref)
			if err != nil || run.State != queued.State || run.SessionRef != queued.SessionRef || run.EventSequence != queued.EventSequence {
				t.Fatalf("%s: waiting work changed: %v", key, err)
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
		promoteComponentImage(t, ctx, r, images, promoter, detail.Recipe, replacement)
		blocked("promoted")
		if err := launch(owner, "before-rebind"); !errors.Is(err, errs.ErrLaunchImageReview) {
			t.Fatal("published image bypassed an explicit binding", err)
		}
		inspect(2)
		current, err := r.resolveScope(ctx, resolved)
		if err != nil {
			t.Fatal(err)
		}
		var configurationRef string
		if pool.QueryRow(ctx, queryRoleImageManagedConfiguration, current.organizationID, detail.Recipe.Ref).Scan(&configurationRef) != nil {
			t.Fatal("missing managed configuration")
		}
		configuration, revisions, _, _, err := service.ListManagedConfigurationHistory(ctx, owner, configurationRef, query.Page{Size: 20})
		if err != nil || len(revisions) != 1 || revisions[0].State != "PUBLISHED" {
			t.Fatal("contract refresh changed the published source", err)
		}
		input := command.ManagedConfigurationInput{ConfigurationRef: configurationRef, RevisionRef: revisions[0].Ref}
		plan := execute(command.PrepareRoleImageImpactPlan, "prepare-impact", &configuration.Version, input).RoleImageImpactPlan
		if plan == nil || plan.ArtifactRef != replacement.Ref || plan.BuildRef != claim.Build.Ref {
			t.Fatal("incorrect promoted target")
		}
		page, err := service.GetRoleImageImpactPlan(ctx, owner, plan.Ref, "", query.Page{Size: 20})
		if err != nil || len(page.Items) != 2 {
			t.Fatal("unexpected set of affected consumers", err)
		}
		input.PlanRef, input.ImpactDigest = plan.Ref, plan.Digest
		for _, item := range page.Items {
			if item.EnvironmentRef != environment.Ref || item.SourceVersionRef != environment.CurrentVersion.Ref {
				t.Fatal("foreign environment selected")
			}
			input.SelectedItemRefs = append(input.SelectedItemRefs, item.Ref)
		}
		applied := execute(command.RebindRoleImage, "apply-impact", &configuration.Version, input).RoleImageImpactPlan
		if applied == nil || applied.State != "APPLIED" {
			t.Fatal("impact plan was not applied")
		}
		view, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
		if err != nil || view.Environment.CurrentVersion.Image.ArtifactRef != replacement.Ref || len(view.Environment.CurrentVersion.Values) != 1 || view.Environment.CurrentVersion.Values[0].Value != "preserved" {
			t.Fatal("rebind lost environment settings", err)
		}
		resumed := claimComponentExecution(t, ctx, service, runtimeWorker, queued.Ref, "launch-resumed")
		if stringMap(resumed, "roleImageArtifactRef") != replacement.Ref || stringMap(resumed, "sessionRef") != queued.SessionRef || stringMap(resumed, "roleRuntimeContractSHA256") != stale.RoleRuntimeContractSHA256 {
			t.Fatal("claim did not retain the waiting session with the new image")
		}
		inspect(2)
		return
	}
	version := int64(detail.Recipe.Version)
	if _, err := r.Manage(ctx, roleimagerepo.ManageInput{Principal: resolved, Action: "CANCEL_BUILD", ProjectRef: project.Ref, RecipeRef: created.Recipe.Ref, BuildRef: claim.Build.Ref, Mutation: roleImageTestMutation("launch-cancel-build", "CANCEL_BUILD", &version)}); err != nil {
		t.Fatal(err)
	}
	if err := launch(owner, "after-cancel"); !errors.Is(err, errs.ErrLaunchImageReview) {
		t.Fatalf("cancelled work restarted: %v", err)
	}
	inspect(2)
}
