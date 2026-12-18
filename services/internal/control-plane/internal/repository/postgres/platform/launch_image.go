package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	roleimagerepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/roleimage"
	"github.com/jackc/pgx/v5"
)

// queryLaunchImageTargets resolves stale artifacts through their published generation and agent binding.
// queryLaunchImageTargets разрешает устаревшие образы через опубликованное поколение и привязку сотрудника.
//
//go:embed sql/launch_image__targets.sql
var queryLaunchImageTargets string

// queryLaunchImageExisting checks immutable input history and concurrent work under a recipe lock.
// queryLaunchImageExisting проверяет историю входа и параллельную работу под блокировкой рецепта.
//
//go:embed sql/launch_image__existing.sql
var queryLaunchImageExisting string

// launchImageTarget binds an immutable published recipe generation to the locked source environment.
// launchImageTarget связывает опубликованную версию рецепта с заблокированным окружением.
type launchImageTarget struct {
	AgentRef, RevisionID                                           string
	RecipeRef                                                      string
	Generation                                                     uint64
	SpecDigest                                                     string
	RevisionRef, PublisherRef, VersionRef, BindingRef, ArtifactRef string
}

// installedContractReady checks every selected agent against the installed contract and default image.
// installedContractReady сверяет каждого выбранного сотрудника с установленным контрактом и штатным образом.
func (repository *Repository) installedContractReady(ctx context.Context, tx pgx.Tx, organizationID, projectID string, agents []string) (bool, error) {
	var runtimeContractReady bool
	if err := tx.QueryRow(ctx, queryCommandsLaunchrunValidateAgentRuntimeContract, pgx.StrictNamedArgs{
		"organization_id":                organizationID,
		"project_id":                     projectID,
		"agent_refs":                     agents,
		"role_runtime_contract_revision": repository.roleImages.RoleRuntimeContractRevision,
		"role_runtime_contract_sha256":   repository.roleImages.RoleRuntimeContractSHA256,
		"default_role_image_digest":      repository.roleImages.DefaultImageDigest,
	}).Scan(&runtimeContractReady); err != nil {
		return false, errs.ErrUnavailable
	}
	return runtimeContractReady, nil
}

// launchContractReady allows queuing a verified refresh without treating the old image as executable.
// launchContractReady допускает ожидание проверяемой пересборки без разрешения исполнять старый образ.
func (repository *Repository) launchContractReady(ctx context.Context, tx pgx.Tx, org, project string, agents []string) (bool, error) {
	ready, err := repository.installedContractReady(ctx, tx, org, project, agents)
	if err != nil || ready {
		return ready, err
	}
	targets, err := repository.refreshableLaunchTargets(ctx, tx, org, project, agents)
	return len(targets) > 0, err
}

// refreshableLaunchTargets requires each participant to be ready or pinned to a verified published source.
// refreshableLaunchTargets проверяет готовность каждого участника либо привязку к проверенному исходнику.
func (repository *Repository) refreshableLaunchTargets(ctx context.Context, tx pgx.Tx, org, project string, agents []string) ([]launchImageTarget, error) {
	rows, err := tx.Query(ctx, queryLaunchImageTargets, pgx.StrictNamedArgs{
		"organization_id": org, "project_id": project, "agents": agents, "base_digest": repository.roleImages.TrustedRoleBaseDigest,
		"contract_revision": repository.roleImages.RoleRuntimeContractRevision, "contract_digest": repository.roleImages.RoleRuntimeContractSHA256,
	})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[launchImageTarget])
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	if len(targets) == 0 {
		return nil, nil
	}
	// Не начинать частичную сборку, если остальные участники процесса недоступны.
	selected := make(map[string]bool, len(targets))
	for _, target := range targets {
		selected[target.AgentRef] = true
	}
	var others []string
	for _, agent := range agents {
		if !selected[agent] {
			others = append(others, agent)
		}
	}
	if len(others) != 0 {
		ready, err := repository.installedContractReady(ctx, tx, org, project, others)
		if err != nil {
			return nil, err
		}
		if !ready {
			return nil, nil
		}
	}
	return targets, nil
}

// prepareLaunchImage rechecks the previous publisher's current authority, never the launching user's
// ability to manage images. Only a locked queued node may publish and rebind its own environment.
// prepareLaunchImage проверяет актуальные права прежнего издателя без расширения прав инициатора.
// Только заблокированный узел очереди может опубликовать образ и сменить свою привязку.
func (repository *Repository) prepareLaunchImage(ctx context.Context, tx pgx.Tx, worker scope, projectID, projectRef string, target launchImageTarget, candidate *claimableExecution) error {
	var current scope
	err := tx.QueryRow(ctx, queryRepositoryResolvescopeSelectMembershipsOrganizationIdSubjectIdActive, target.PublisherRef, worker.organizationRef).Scan(&current.organizationID, &current.organizationRef, &current.actorID, &current.actorRef, &current.actorName, &current.role)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrConflict
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	if current.organizationID != worker.organizationID {
		return errs.ErrConflict
	}
	previous, err := lockRoleImageArtifact(ctx, tx, current, target.ArtifactRef)
	if err != nil {
		return err
	}
	proof, err := readLockedPromotionRequest(ctx, tx, current, previous.ID)
	if err != nil {
		return errs.ErrUnavailable
	}
	if proof.RequestedBy != current.actorID || proof.State != "PROMOTED" || !promotionRequestMatches(proof, previous) ||
		!exactPromotionEvidence(previous.Artifact) || previous.PromotionState != "PROMOTED" ||
		previous.Artifact.ProjectRef != projectRef || previous.Artifact.RecipeRef != target.RecipeRef ||
		previous.Artifact.RecipeGeneration != target.Generation || previous.Artifact.SpecSHA256 != target.SpecDigest ||
		!exactSHA256(previous.Artifact.PromotionReadbackSHA256) {
		return errs.ErrConflict
	}
	current.authorityProjectID = projectID
	current.correlationRef = worker.correlationRef
	input := roleimagerepo.ManageInput{Action: "REQUEST_BUILD", ScopeKind: "PROJECT", ProjectRef: projectRef, RecipeRef: target.RecipeRef}
	if err := repository.authorizeRoleImageManage(ctx, tx, current, input); err != nil {
		if errors.Is(err, errs.ErrForbidden) || errors.Is(err, errs.ErrNotFound) {
			return errs.ErrConflict
		}
		return err
	}
	managed, err := repository.managedRoleImageTarget(ctx, tx, current, input)
	if err != nil {
		return err
	}
	if managed == nil || managed.projectID != projectID || managed.currentRevisionID != target.RevisionID {
		return errs.ErrConflict
	}
	locked, err := scanLockedRecipe(tx.QueryRow(ctx, queryRoleImagesLockRecipe, current.organizationID, target.RecipeRef))
	if err != nil {
		return errs.ErrUnavailable
	}
	recipe := locked.Recipe
	recipe.Ref = target.RecipeRef
	if locked.ProjectID != projectID || recipe.ProjectRef != projectRef || recipe.State != "ACTIVE" ||
		recipe.ScopeKind != "PROJECT" || recipe.Generation != target.Generation || recipe.SpecSHA256 != target.SpecDigest ||
		recipe.SpecSHA256 != roleImageDigest(recipe.Input) || shippedRoleImage(recipe) ||
		recipe.Input.BaseImageDigest == "" || recipe.Input.BaseImageDigest != repository.roleImages.TrustedRoleBaseDigest ||
		recipe.PolicyRevision > repository.roleImages.PolicyRevision || recipe.RoleRuntimeContractRevision > repository.roleImages.RoleRuntimeContractRevision {
		return errs.ErrConflict
	}
	refresh := !repository.roleImageRecipePolicyCurrent(recipe)
	recipe.PolicyRevision, recipe.PolicySHA256 = repository.roleImages.PolicyRevision, repository.roleImages.PolicySHA256
	recipe.RoleRuntimeContractRevision, recipe.RoleRuntimeContractSHA256 = repository.roleImages.RoleRuntimeContractRevision, repository.roleImages.RoleRuntimeContractSHA256
	var stage, artifactRef string
	var busy bool
	err = tx.QueryRow(ctx, queryLaunchImageExisting, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "recipe_id": locked.ID, "generation": recipe.Generation, "input_digest": roleImageBuildDigest(recipe),
	}).Scan(&stage, &artifactRef, &busy)
	if err != nil {
		return errs.ErrUnavailable
	}
	switch stage {
	case "COMPLETED":
		if refresh || artifactRef == "" {
			return errs.ErrLaunchImageReview
		}
		if candidate == nil {
			return nil
		}
		return repository.advanceLaunchImage(ctx, tx, current, worker, locked, *managed, target, *candidate, artifactRef)
	case "CANCELLED", "DEAD_LETTER":
		return errs.ErrLaunchImageReview
	case "":
		if busy {
			return errs.ErrLaunchImageReview
		}
	default:
		if !refresh && busy {
			return nil
		}
		return errs.ErrLaunchImageReview
	}
	if refresh {
		tag, err := tx.Exec(ctx, queryRoleImagesRefreshRecipePolicy, current.organizationID, locked.ID, recipe.PolicyRevision, recipe.PolicySHA256, recipe.RoleRuntimeContractRevision, recipe.RoleRuntimeContractSHA256)
		if err != nil || tag.RowsAffected() != 1 {
			return errs.ErrUnavailable
		}
		recipe.Version++
	}
	build, err := repository.insertRoleImageBuild(ctx, tx, current, locked.ID, recipe)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, queryRoleImageManagedBuild, current.organizationID, build.Ref)
	if err != nil || tag.RowsAffected() != 1 {
		return errs.ErrUnavailable
	}
	if err := repository.auditRoleImage(ctx, tx, worker, projectID, "role_image.launch_build", "ROLE_IMAGE_RECIPE", recipe.Ref, "i18n:ROLE_IMAGE_RECIPE_CHANGED"); err != nil {
		return err
	}
	return repository.emitPlatformEventSnapshot(ctx, tx, current, "ROLE_IMAGE_RECIPE_CHANGED", recipe.ProjectRef, recipe.Ref, "i18n:ROLE_IMAGE_RECIPE_CHANGED", int64(recipe.Version), "")
}
