package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	roleimagerepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/roleimage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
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

// launchImageRequired carries the authorized launch target out of a discarded launch savepoint.
// launchImageRequired передаёт проверенную цель после отката незавершённого запуска.
type launchImageRequired struct {
	projectID, projectRef string
	agents                []string
}

// Error deliberately excludes target identities from client-visible errors.
// Error исключает идентификаторы целей из клиентских ошибок.
func (*launchImageRequired) Error() string { return "runtime image contract is unavailable" }

// Unwrap keeps all other call paths closed without scheduling work.
// Unwrap сохраняет закрытый отказ без постановки задачи для остальных путей.
func (*launchImageRequired) Unwrap() error { return errs.ErrConflict }

// launchImageTarget binds an immutable published recipe generation to the locked source environment.
// launchImageTarget связывает опубликованную версию рецепта с заблокированным окружением.
type launchImageTarget struct {
	AgentRef, RevisionID string
	RecipeRef            string
	Generation           uint64
	SpecDigest           string
}

// launchContractReady checks every selected agent against the installed contract and default image.
// launchContractReady сверяет каждого выбранного сотрудника с установленным контрактом и штатным образом.
func (repository *Repository) launchContractReady(ctx context.Context, tx pgx.Tx, organizationID, projectID string, agents []string) (bool, error) {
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

// applyWithLaunchPreparation keeps the validated launch within a savepoint. If only a custom image is
// missing, discard the entire launch before preparing the image. No successful run receipt is fabricated.
// applyWithLaunchPreparation выполняет проверяемый запуск внутри точки сохранения. Если нет образа,
// полностью откатывает запуск перед подготовкой. Успешная квитанция запуска не создаётся.
func (repository *Repository) applyWithLaunchPreparation(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	if input.Principal.CallerWorkload != "control-api-gateway" || (input.Kind != command.LaunchRun && input.Kind != command.AddSessionTurn && input.Kind != command.RetryRun) {
		return repository.applyCommand(ctx, tx, current, input)
	}
	launch, err := tx.Begin(ctx)
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	outcome, err := repository.applyCommand(ctx, launch, current, input)
	if err == nil {
		if launch.Commit(ctx) != nil {
			return commandOutcome{}, errs.ErrUnavailable
		}
		return outcome, nil
	}
	if launch.Rollback(ctx) != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	var missing *launchImageRequired
	if !errors.As(err, &missing) {
		return commandOutcome{}, err
	}
	rows, err := tx.Query(ctx, queryLaunchImageTargets, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "project_id": missing.projectID, "agents": missing.agents,
		"contract_revision": repository.roleImages.RoleRuntimeContractRevision, "contract_digest": repository.roleImages.RoleRuntimeContractSHA256,
	})
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[launchImageTarget])
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	if len(targets) == 0 {
		return commandOutcome{}, errs.ErrConflict
	}
	// Не начинать частичную сборку, если остальные участники процесса недоступны.
	selected := make(map[string]bool, len(targets))
	for _, target := range targets {
		selected[target.AgentRef] = true
	}
	var others []string
	for _, agent := range missing.agents {
		if !selected[agent] {
			others = append(others, agent)
		}
	}
	if len(others) != 0 {
		ready, err := repository.launchContractReady(ctx, tx, current.organizationID, missing.projectID, others)
		if err != nil {
			return commandOutcome{}, err
		}
		if !ready {
			return commandOutcome{}, errs.ErrConflict
		}
	}
	last := ""
	for _, target := range targets {
		if last == target.RecipeRef {
			continue
		}
		if err := repository.prepareLaunchImage(ctx, tx, current, missing, target); err != nil {
			return commandOutcome{}, err
		}
		last = target.RecipeRef
	}
	return commandOutcome{}, errs.ErrLaunchImageBuilding
}

// prepareLaunchImage requires exact build authority, a trusted unchanged base and an active managed
// source. All callers share one recipe lock. Incomplete work, failed builds and pending promotions
// are never replaced. Builder grants and admission stay in the regular image pipeline.
// prepareLaunchImage требует права сборки, неизменной доверенной базы и действующего исходника.
// Блокировка рецепта общая. Подготовка не заменяет открытую работу, неудачную сборку или публикацию.
// Полномочия исполнителя и допуск остаются в штатном процессе сборки.
func (repository *Repository) prepareLaunchImage(ctx context.Context, tx pgx.Tx, current scope, missing *launchImageRequired, target launchImageTarget) error {
	input := roleimagerepo.ManageInput{Action: "REQUEST_BUILD", ScopeKind: "PROJECT", ProjectRef: missing.projectRef, RecipeRef: target.RecipeRef}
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
	if managed == nil || managed.projectID != missing.projectID || managed.currentRevisionID != target.RevisionID {
		return errs.ErrConflict
	}
	locked, err := scanLockedRecipe(tx.QueryRow(ctx, queryRoleImagesLockRecipe, current.organizationID, target.RecipeRef))
	if err != nil {
		return errs.ErrUnavailable
	}
	recipe := locked.Recipe
	recipe.Ref = target.RecipeRef
	if locked.ProjectID != missing.projectID || recipe.ProjectRef != missing.projectRef || recipe.State != "ACTIVE" ||
		recipe.ScopeKind != "PROJECT" || recipe.Generation != target.Generation || recipe.SpecSHA256 != target.SpecDigest ||
		recipe.SpecSHA256 != roleImageDigest(recipe.Input) || shippedRoleImage(recipe) ||
		recipe.Input.BaseImageDigest == "" || recipe.Input.BaseImageDigest != repository.roleImages.TrustedRoleBaseDigest ||
		recipe.PolicyRevision > repository.roleImages.PolicyRevision || recipe.RoleRuntimeContractRevision > repository.roleImages.RoleRuntimeContractRevision {
		return errs.ErrConflict
	}
	refresh := !repository.roleImageRecipePolicyCurrent(recipe)
	recipe.PolicyRevision, recipe.PolicySHA256 = repository.roleImages.PolicyRevision, repository.roleImages.PolicySHA256
	recipe.RoleRuntimeContractRevision, recipe.RoleRuntimeContractSHA256 = repository.roleImages.RoleRuntimeContractRevision, repository.roleImages.RoleRuntimeContractSHA256
	var stage string
	var busy bool
	err = tx.QueryRow(ctx, queryLaunchImageExisting, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "recipe_id": locked.ID, "generation": recipe.Generation, "input_digest": roleImageBuildDigest(recipe),
	}).Scan(&stage, &busy)
	if err != nil {
		return errs.ErrUnavailable
	}
	switch stage {
	case "CANCELLED", "DEAD_LETTER", "COMPLETED":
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
	if err := repository.auditRoleImage(ctx, tx, current, missing.projectID, "role_image.launch_build", "ROLE_IMAGE_RECIPE", recipe.Ref, "i18n:ROLE_IMAGE_RECIPE_CHANGED"); err != nil {
		return err
	}
	return repository.emitPlatformEventSnapshot(ctx, tx, current, "ROLE_IMAGE_RECIPE_CHANGED", recipe.ProjectRef, recipe.Ref, "i18n:ROLE_IMAGE_RECIPE_CHANGED", int64(recipe.Version), "")
}
