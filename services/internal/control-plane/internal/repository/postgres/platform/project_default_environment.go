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
)

// projectDefaultEnvironment is one locked, uncustomized project default eligible for a new immutable head.
// projectDefaultEnvironment хранит заблокированное стандартное окружение, для которого допустима новая неизменяемая ревизия.
type projectDefaultEnvironment struct {
	OrganizationID, ProjectID, AgentID, EnvironmentID, EnvironmentRef, VersionID string
	VersionNumber                                                                int64
	ActorID, OrganizationRef, ProjectRef                                         string
	EnvironmentVersion                                                           int64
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

// reconcileProjectDefaultEnvironments publishes the installed base for uncustomized project defaults once the release's trust and runtime pins agree. Agent bindings, existing execution revisions, and session storage remain pinned.
// reconcileProjectDefaultEnvironments публикует установленный базовый образ для стандартных окружений после сверки привязок допуска и runtime. Привязки сотрудников, прежние ревизии исполнения и хранилища сессий сохраняют прежние связи.
func (repository *Repository) reconcileProjectDefaultEnvironments(ctx context.Context, tx pgx.Tx) error {
	digest := repository.roleImages.TrustedRoleBaseDigest
	if digest == "" || digest != repository.roleImages.DefaultImageDigest {
		return nil
	}
	defaults, err := projectWorkspaceDefaults()
	if err != nil {
		return err
	}
	for _, policy := range []runtimecontract.RuntimeEnvironmentPolicy{runtimecontract.DefaultRuntimeEnvironmentPolicy(), defaults} {
		if err := repository.reconcileDefaultEnvironmentProfile(ctx, tx, digest, policy); err != nil {
			return err
		}
	}
	return nil
}

// reconcileDefaultEnvironmentProfile advances the base image only for this exact historical
// or current profile, keeping its command policy and all existing agent pins unchanged.
// reconcileDefaultEnvironmentProfile обновляет образ только для совпавшего прежнего либо
// текущего профиля, сохраняя режим команд и закреплённые версии сотрудников.
func (repository *Repository) reconcileDefaultEnvironmentProfile(ctx context.Context, tx pgx.Tx, digest string, policy runtimecontract.RuntimeEnvironmentPolicy) error {
	rows, err := tx.Query(ctx, queryBootstrapListProjectDefaultEnvironments, pgx.StrictNamedArgs{
		"default_image_digest": digest, "managed_workspace": policy.ManagedWorkspace,
		"resource_policy": asJSON(policy.Resources), "volume_policy": asJSON(policy.Volumes),
		"network_policy": asJSON(policy.Network), "kubernetes_access_profile": asJSON(policy.KubernetesAccess),
		"resources_digest": policy.ResourcesDigest, "volumes_digest": policy.VolumesDigest,
		"network_digest": policy.NetworkDigest, "rbac_digest": policy.RBACDigest,
	})
	if err != nil {
		return bootstrapFailure("list project default runtime environments", err)
	}
	targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[projectDefaultEnvironment])
	if err != nil {
		return bootstrapFailure("read project default runtime environments", err)
	}
	for _, target := range targets {
		if err := repository.publishProjectDefaultEnvironment(ctx, tx, target, policy); err != nil {
			return err
		}
	}
	return nil
}

// publishProjectDefaultEnvironment materializes the exact installed base and appends one audited revision to the previously locked project head.
// publishProjectDefaultEnvironment регистрирует точный установленный образ и добавляет одну аудируемую ревизию после заблокированного предыдущего head.
func (repository *Repository) publishProjectDefaultEnvironment(ctx context.Context, tx pgx.Tx, target projectDefaultEnvironment, policy runtimecontract.RuntimeEnvironmentPolicy) error {
	imageID, image, emptyTools, err := repository.ensureBootstrapRuntimeEnvironmentImage(ctx, tx, target.OrganizationID, target.AgentID, target.ProjectID, target.ActorID)
	if err != nil || imageID == "" || image.Digest != repository.roleImages.DefaultImageDigest || image.Reference != repository.roleImages.DefaultImageReference {
		return bootstrapFailure("materialize project default runtime image", err)
	}
	coreDigest, digest, err := runtimeEnvironmentConfigurationDigests(nil, nil, image, nil, policy)
	if err != nil {
		return bootstrapFailure("compute project default runtime environment digest", err)
	}
	versionRef, err := newRef("renvv")
	if err != nil {
		return err
	}
	var environmentRef string
	err = tx.QueryRow(ctx, queryRuntimeConfigurationPublishEnvironment, pgx.StrictNamedArgs{
		"version_ref": versionRef, "organization_id": target.OrganizationID, "environment_id": target.EnvironmentID,
		"version_number": target.VersionNumber + 1, "parent_version_id": target.VersionID,
		"non_secret_values": []byte(`[]`), "secret_descriptors": []byte(`[]`), "selected_tools": emptyTools,
		"image_artifact_id": imageID, "created_by": target.ActorID, "core_digest": coreDigest, "digest": digest,
		"managed_workspace": policy.ManagedWorkspace, "resource_policy": asJSON(policy.Resources), "volume_policy": asJSON(policy.Volumes),
		"network_policy": asJSON(policy.Network), "kubernetes_access_profile": asJSON(policy.KubernetesAccess),
		"resources_digest": policy.ResourcesDigest, "volumes_digest": policy.VolumesDigest,
		"network_digest": policy.NetworkDigest, "rbac_digest": policy.RBACDigest,
		"name": "i18n:DEFAULT_RUNTIME_ENVIRONMENT", "description": "i18n:DEFAULT_RUNTIME_ENVIRONMENT_DESCRIPTION",
	}).Scan(&environmentRef)
	if err != nil || environmentRef != target.EnvironmentRef {
		return bootstrapFailure("publish project default runtime environment", err)
	}
	auditRef, err := newRef("aud")
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, queryBootstrapAuditProjectDefaultEnvironment, pgx.StrictNamedArgs{
		"audit_ref": auditRef, "organization_id": target.OrganizationID, "project_id": target.ProjectID,
		"actor_id": target.ActorID, "environment_ref": target.EnvironmentRef,
	})
	if err != nil || tag.RowsAffected() != 1 {
		return bootstrapFailure("audit project default runtime environment", err)
	}
	if err := repository.emitPlatformEventSnapshot(ctx, tx, scope{
		organizationID: target.OrganizationID, organizationRef: target.OrganizationRef, correlationRef: "bootstrap",
	}, "RUNTIME_ENVIRONMENT_CHANGED", target.ProjectRef, target.EnvironmentRef,
		"i18n:RUNTIME_ENVIRONMENT_PUBLISHED", target.EnvironmentVersion+1, "ACTIVE"); err != nil {
		return bootstrapFailure("notify project default runtime environment publication", err)
	}
	return nil
}
