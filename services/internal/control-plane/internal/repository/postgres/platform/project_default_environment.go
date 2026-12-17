package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/jackc/pgx/v5"
)

var (
	// queryBootstrapListProjectDefaultEnvironments locks default heads and their exact owning recipes under the release transaction.
	// queryBootstrapListProjectDefaultEnvironments блокирует стандартные ревизии и их точные рецепты в транзакции установки.
	//go:embed sql/repository_bootstrap_list_project_default_environments.sql
	queryBootstrapListProjectDefaultEnvironments string
	// queryBootstrapAuditProjectDefaultEnvironment audits a release-managed publication under the project's installation actor.
	// queryBootstrapAuditProjectDefaultEnvironment аудирует публикацию установки от штатной системной учётной записи в области проекта.
	//go:embed sql/repository_bootstrap_audit_project_default_environment.sql
	queryBootstrapAuditProjectDefaultEnvironment string
	// queryProjectImageSource retrieves the exact pinned settings before copying them.
	// queryProjectImageSource получает точные закреплённые настройки перед копированием.
	//go:embed sql/repository_bootstrap_project_image_source.sql
	queryProjectImageSource string
	// queryProjectImagePublish reuses a matching publication or copies one immutable source.
	// queryProjectImagePublish находит готовую публикацию либо копирует неизменяемую версию.
	//go:embed sql/repository_bootstrap_project_image_publish.sql
	queryProjectImagePublish string
	// queryProjectImageBindings advances only agents pinned to this source version.
	// queryProjectImageBindings переводит только сотрудников, закреплённых за исходной версией.
	//go:embed sql/repository_bootstrap_project_image_bindings.sql
	queryProjectImageBindings string
	// queryAuditProjectImageBinding records the installation actor for each updated agent.
	// queryAuditProjectImageBinding фиксирует системного субъекта для каждого обновления.
	//go:embed sql/repository_bootstrap_audit_project_image_binding.sql
	queryAuditProjectImageBinding string
)

// projectDefaultEnvironment identifies a locked project environment and a source version using the installed runner.
// projectDefaultEnvironment задаёт заблокированное окружение и исходную версию на штатном образе.
type projectDefaultEnvironment struct {
	OrganizationID, ProjectID, AgentID, EnvironmentID, EnvironmentRef, VersionID string
	ActorID, OrganizationRef, ProjectRef                                         string
}

// projectImageBinding carries the committed agent identity and generation for audit and events.
// projectImageBinding хранит идентификатор и новое поколение сотрудника для аудита и события.
type projectImageBinding struct {
	AgentRef string
	Version  int64
}

// projectWorkspaceDefaults applies only to initial project environments. Effective tools
// still require an ordinary OpenCode turn, an artifact grant and a writable workspace.
// projectWorkspaceDefaults применяется только при создании штатного окружения проекта.
// Для инструментов нужны обычный ход OpenCode, право на артефакты и запись в рабочую область.
func projectWorkspaceDefaults() (runtimecontract.RuntimeEnvironmentPolicy, error) {
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	policy.ManagedWorkspace = true
	policy.Resources.WorkspaceCommands = &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsYOLO}
	return runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
}

// reconcileProjectDefaultEnvironments migrates only platform-owned images before serving traffic.
// The serializable installation transaction owns the publications, bindings, audit and notifications.
// reconcileProjectDefaultEnvironments обновляет только штатные образы до приёма трафика.
// Публикации, привязки, аудит и уведомления входят в сериализуемую транзакцию установки.
func (repository *Repository) reconcileProjectDefaultEnvironments(ctx context.Context, tx pgx.Tx) error {
	digest := repository.roleImages.TrustedRoleBaseDigest
	if digest == "" || digest != repository.roleImages.DefaultImageDigest {
		return nil
	}
	rows, err := tx.Query(ctx, queryBootstrapListProjectDefaultEnvironments, pgx.StrictNamedArgs{
		"default_image_digest": digest, "policy_revision": repository.roleImages.PolicyRevision,
		"contract_revision": repository.roleImages.RoleRuntimeContractRevision, "contract_sha256": repository.roleImages.RoleRuntimeContractSHA256,
	})
	if err != nil {
		return bootstrapFailure("list project default runtime environments", err)
	}
	targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[projectDefaultEnvironment])
	if err != nil {
		return bootstrapFailure("read project default runtime environments", err)
	}
	for _, target := range targets {
		if err := repository.publishProjectDefaultEnvironment(ctx, tx, target); err != nil {
			return err
		}
	}
	return nil
}

// publishProjectDefaultEnvironment verifies the previous immutable settings and recalculates
// the digests with just the image replaced. Historical pins never overwrite a later project head.
// publishProjectDefaultEnvironment проверяет неизменяемые настройки и пересчитывает дайджесты
// только с заменой образа. Историческая привязка не перезаписывает новую версию проекта.
func (repository *Repository) publishProjectDefaultEnvironment(ctx context.Context, tx pgx.Tx, target projectDefaultEnvironment) error {
	source, err := scanRuntimeEnvironmentVersion(tx.QueryRow(ctx, queryProjectImageSource, pgx.StrictNamedArgs{
		"organization_id": target.OrganizationID, "environment_id": target.EnvironmentID, "source_id": target.VersionID,
	}))
	if err != nil {
		return bootstrapFailure("verify project runtime environment source", err)
	}
	imageID, image, _, err := repository.ensureBootstrapRuntimeEnvironmentImage(ctx, tx, target.OrganizationID, target.AgentID, target.ProjectID, target.ActorID)
	if err != nil || imageID == "" || image.Digest != repository.roleImages.DefaultImageDigest || image.Reference != repository.roleImages.DefaultImageReference {
		return bootstrapFailure("materialize project default runtime image", err)
	}
	values, secrets := runtimeEnvironmentContract(source)
	coreDigest, digest, err := runtimeEnvironmentConfigurationDigests(values, secrets, image, source.Tools, source.Policy)
	if err != nil {
		return bootstrapFailure("compute project default runtime environment digest", err)
	}
	versionRef, err := newRef("renvv")
	if err != nil {
		return err
	}
	var nextID string
	var version int64
	err = tx.QueryRow(ctx, queryProjectImagePublish, pgx.StrictNamedArgs{
		"organization_id": target.OrganizationID, "environment_id": target.EnvironmentID, "source_id": target.VersionID,
		"image_id": imageID, "reference": image.Reference, "image_digest": image.Digest,
		"contract_revision": repository.roleImages.RoleRuntimeContractRevision, "contract_sha256": repository.roleImages.RoleRuntimeContractSHA256,
		"actor_id": target.ActorID, "version_ref": versionRef, "environment_ref": target.EnvironmentRef, "digest": digest, "core_digest": coreDigest,
	}).Scan(&nextID, &version)
	if err != nil || nextID == "" {
		return bootstrapFailure("publish project default runtime environment", err)
	}
	current := scope{organizationID: target.OrganizationID, organizationRef: target.OrganizationRef, correlationRef: "bootstrap"}
	if version > 0 {
		if err := repository.auditProjectImageUpdate(ctx, tx, current, target, projectImageBinding{Version: version}); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, queryProjectImageBindings, pgx.StrictNamedArgs{
		"organization_id": target.OrganizationID, "environment_id": target.EnvironmentID, "source_id": target.VersionID,
		"next_id": nextID, "actor_id": target.ActorID,
	})
	if err != nil {
		return bootstrapFailure("advance project default image bindings", err)
	}
	bindings, err := pgx.CollectRows(rows, pgx.RowToStructByPos[projectImageBinding])
	if err != nil {
		return bootstrapFailure("read project default image bindings", err)
	}
	for _, binding := range bindings {
		if err := repository.auditProjectImageUpdate(ctx, tx, current, target, binding); err != nil {
			return err
		}
	}
	return nil
}

// auditProjectImageUpdate emits one audit record and notification per changed aggregate, using
// the post-update generation. An empty agent reference designates an environment publication.
// auditProjectImageUpdate сохраняет аудит и уведомление каждого изменённого агрегата с его новой
// версией. Пустая ссылка на сотрудника обозначает публикацию окружения.
func (repository *Repository) auditProjectImageUpdate(ctx context.Context, tx pgx.Tx, current scope, target projectDefaultEnvironment, update projectImageBinding) error {
	auditRef, err := newRef("aud")
	if err != nil {
		return err
	}
	args := pgx.StrictNamedArgs{"audit_ref": auditRef, "organization_id": target.OrganizationID, "project_id": target.ProjectID, "actor_id": target.ActorID}
	query, event, ref, summary, state := queryBootstrapAuditProjectDefaultEnvironment, "RUNTIME_ENVIRONMENT_CHANGED", target.EnvironmentRef, "i18n:RUNTIME_ENVIRONMENT_PUBLISHED", "ACTIVE"
	if update.AgentRef == "" {
		args["environment_ref"] = target.EnvironmentRef
	} else {
		args["agent_ref"] = update.AgentRef
		query, event, ref, summary, state = queryAuditProjectImageBinding, "AGENT_RUNTIME_CHANGED", update.AgentRef, "i18n:AGENT_RUNTIME_ENVIRONMENT_BOUND", ""
	}
	tag, err := tx.Exec(ctx, query, args)
	if err != nil || tag.RowsAffected() != 1 {
		return bootstrapFailure("audit project runtime image update", err)
	}
	if err := repository.emitPlatformEventSnapshot(ctx, tx, current, event, target.ProjectRef, ref, summary, update.Version, state); err != nil {
		return bootstrapFailure("notify project runtime image update", err)
	}
	return nil
}
