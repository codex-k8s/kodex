package platform

import (
	"context"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/jackc/pgx/v5"
)

// advanceLaunchImage can only advance the exact build of a previously published source. Admission
// and registry verification remain independent transactions owned by their existing workers.
// advanceLaunchImage продвигает только точную сборку ранее опубликованного исходника. Допуск
// и обратная проверка реестра остаются отдельными транзакциями штатных исполнителей.
func (r *Repository) advanceLaunchImage(ctx context.Context, tx pgx.Tx, publisher, worker scope, recipe lockedRecipe, set managedSet, target launchImageTarget, node claimableExecution, ref string) error {
	recipe.Recipe.Ref = target.RecipeRef
	artifact, err := lockRoleImageArtifact(ctx, tx, publisher, ref)
	if err != nil {
		return err
	}
	if artifact.RecipeID != recipe.ID || artifact.Artifact.ImmutableBuildSHA256 != roleImageBuildDigest(recipe.Recipe) || artifact.Artifact.ProjectRef != node.projectRef {
		return errs.ErrConflict
	}
	switch artifact.AdmissionState {
	case "PENDING", "CLAIMED":
		return nil
	case "ACCEPTED":
	default:
		return errs.ErrConflict
	}
	resource, err := r.resolveScopedRoleImageAccessTarget(ctx, tx, publisher, target.RecipeRef, node.projectRef, "PROJECT")
	if err != nil {
		return err
	}
	access, err := r.loadRoleImageAccessContext(ctx, tx, publisher)
	if err != nil {
		return err
	}
	if !access.allowed("image.promote", resource) {
		return errs.ErrForbidden
	}
	if artifact.PromotionRequestID == "" {
		if !admittedArtifactCanBePromoted(recipe, artifact, artifact.Artifact.ProvenanceSHA256) {
			return errs.ErrConflict
		}
		_, err = r.queueVerifiedPromotion(ctx, tx, publisher, recipe, artifact, "role_image.launch_promote")
		return err
	}
	request, err := readLockedPromotionRequest(ctx, tx, publisher, artifact.ID)
	if err != nil {
		return errs.ErrUnavailable
	}
	if !promotionRequestMatches(request, artifact) {
		return errs.ErrConflict
	}
	switch request.State {
	case "QUEUED", "PROMOTING":
		return nil
	case "PROMOTED":
		if artifact.PromotionState != "PROMOTED" || recipe.ActiveArtifactID != artifact.ID || !exactPromotionEvidence(artifact.Artifact) ||
			artifact.Artifact.PromotedReference != r.roleImages.PromotedRepository+"@"+artifact.Artifact.ManifestDigest ||
			!exactSHA256(artifact.Artifact.PromotionReadbackSHA256) {
			return errs.ErrConflict
		}
	default:
		return errs.ErrConflict
	}
	if err := r.bindLaunchImage(ctx, tx, publisher, set, target, node, ref); err != nil {
		return err
	}
	return r.auditRoleImage(ctx, tx, worker, node.projectID, "role_image.launch_apply", "ROLE_IMAGE_RECIPE", target.RecipeRef, "i18n:ROLE_IMAGE_RECIPE_CHANGED")
}

// bindLaunchImage selects one exact agent pin from the regular versioned impact plan.
// A skipped, conflicting or partially applied item rolls the whole preparation step back.
// bindLaunchImage выбирает одну точную привязку сотрудника из штатного плана влияния.
// Пропуск, конфликт или частичное применение откатывают шаг подготовки целиком.
func (r *Repository) bindLaunchImage(ctx context.Context, tx pgx.Tx, publisher scope, set managedSet, target launchImageTarget, node claimableExecution, ref string) error {
	payload := command.ManagedConfigurationInput{ConfigurationRef: set.Ref, RevisionRef: target.RevisionRef}
	input := command.Command{Kind: command.PrepareRoleImageImpactPlan, Payload: payload}
	input.Mutation.ExpectedVersion = &set.Version
	if err := r.authorizeRoleImageImpact(ctx, tx, publisher, input); err != nil {
		return err
	}
	prepared, err := r.prepareRoleImageImpact(ctx, tx, publisher, set, input)
	if err != nil {
		return err
	}
	plan := prepared.result.RoleImageImpactPlan
	if plan == nil || plan.ArtifactRef != ref || plan.RecipeRef != target.RecipeRef {
		return errs.ErrConflict
	}
	row, err := r.roleImageImpact(ctx, tx, publisher, plan.Ref)
	if err != nil {
		return err
	}
	items, err := r.roleImageImpactItems(ctx, tx, row.id)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.Consumer.AgentRef == node.agentRef && item.Consumer.BindingRef == node.environmentBindingRef && item.Consumer.BindingVersion == node.environmentBindingVersion &&
			item.SourceVersionRef == target.VersionRef && item.SourceVersionDigest == node.runtimeEnvironmentDigest {
			payload.SelectedItemRefs = append(payload.SelectedItemRefs, item.Ref)
		}
	}
	if len(payload.SelectedItemRefs) != 1 {
		return errs.ErrConflict
	}
	payload.PlanRef, payload.ImpactDigest = plan.Ref, plan.Digest
	input.Kind, input.Payload = command.RebindRoleImage, payload
	if err = r.authorizeRoleImageImpact(ctx, tx, publisher, input); err != nil {
		return err
	}
	applied, err := r.applyRoleImageImpact(ctx, tx, publisher, set, input, true)
	if err != nil {
		return err
	}
	ready, err := r.installedContractReady(ctx, tx, publisher.organizationID, node.projectID, []string{node.agentRef})
	if err != nil {
		return err
	}
	if !ready {
		return errs.ErrConflict
	}
	return r.emitCommandOutcomePlatformEvent(ctx, tx, publisher, applied)
}

// refreshQueuedImage runs under the exact node and environment locks. A successful rebind also
// yields so that the next claim observes a new, fully authorized runtime snapshot.
// refreshQueuedImage работает под блокировками узла и окружения. После смены привязки
// следующий опрос заново выбирает узел и проверяет все права по новому снимку.
func (r *Repository) refreshQueuedImage(ctx context.Context, tx pgx.Tx, worker scope, node claimableExecution) (bool, error) {
	targets, err := r.refreshableLaunchTargets(ctx, tx, worker.organizationID, node.projectID, []string{node.agentRef})
	if err != nil {
		return false, err
	}
	if len(targets) != 1 || targets[0].BindingRef != node.environmentBindingRef || targets[0].ArtifactRef != node.roleImageArtifactRef {
		return false, errs.ErrConflict
	}
	if err = r.prepareLaunchImage(ctx, tx, worker, node.projectID, node.projectRef, targets[0], &node); err != nil {
		if errors.Is(err, errs.ErrLaunchImageReview) {
			return false, errs.ErrConflict
		}
		return false, err
	}
	const summary = "i18n:RUNTIME_PREPARING_IMAGES"
	var changed bool
	var state string
	if err = tx.QueryRow(ctx, queryRuntimeCapacityWait, pgx.StrictNamedArgs{"organization_id": worker.organizationID, "node_id": node.nodeID, "reason": summary, "queue_reason": "PREPARING_IMAGES"}).Scan(&changed, &state); err != nil {
		return false, errs.ErrUnavailable
	}
	if changed {
		err = r.emitPreparationProgress(ctx, tx, worker, node, summary, state)
	}
	return changed, err
}
