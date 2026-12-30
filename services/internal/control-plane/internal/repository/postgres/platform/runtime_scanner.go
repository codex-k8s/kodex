package platform

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	promptservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/prompt"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// runtimeScannerLaunchSQL resolves the same bound environment as ClaimExecution for a verified target.
// runtimeScannerLaunchSQL читает для проверенной цели ту же привязку окружения, что и ClaimExecution.
//
//go:embed sql/runtime_scanner_launch.sql
var runtimeScannerLaunchSQL string

// requireLaunchScanner checks the deployment policy once per launch. During a scanner outage only
// verified text-only targets can enter the queue. Workflow steps use their own published restrictions.
// requireLaunchScanner проверяет политику установки один раз при запуске. Пока сканер недоступен,
// в очередь проходят только подтверждённые текстовые цели с учётом ограничений каждого этапа процесса.
func (repository *Repository) requireLaunchScanner(ctx context.Context, tx pgx.Tx, current scope, projectID, projectRef string, targets []string, workflow *entity.WorkflowVersion, hasInput bool) error {
	err := repository.requireArtifactScanner(ctx)
	if !errors.Is(err, errs.ErrArtifactScannerUnavailable) || hasInput || len(targets) == 0 {
		return err
	}
	for index, agentRef := range targets {
		var allowed []string
		if workflow != nil {
			if index == 0 {
				allowed = []string{"platform.run.delegate", runtimecontract.ArtifactCapability}
			} else {
				allowed = append([]string{}, workflow.Steps[index-1].RequiredCapabilityKeys...)
			}
		}
		if err := repository.requireTextOnlyTarget(ctx, tx, current, projectID, projectRef, agentRef, allowed); err != nil {
			return err
		}
	}
	return nil
}

// requireTextOnlyTarget verifies the bound policy and intersects actor, agent, integration and
// workflow authority. A missing or unreadable profile cannot establish a text-only exception.
// requireTextOnlyTarget проверяет политику окружения и пересекает права инициатора, сотрудника,
// интеграций и процесса. Текстовый режим требует доступного профиля с корректной политикой.
func (repository *Repository) requireTextOnlyTarget(ctx context.Context, tx pgx.Tx, current scope, projectID, projectRef, agentRef string, allowed []string) error {
	var requested []string
	var managed bool
	var rawTools, resources, volumes, network, kube []byte
	var resourceDigest, volumeDigest, networkDigest, kubeDigest string
	if err := tx.QueryRow(ctx, runtimeScannerLaunchSQL, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "project_id": projectID, "agent_ref": agentRef,
	}).Scan(&requested, &rawTools, &managed, &resources, &volumes, &network, &kube,
		&resourceDigest, &volumeDigest, &networkDigest, &kubeDigest); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrArtifactScannerUnavailable
		}
		return errs.ErrUnavailable
	}
	tools, err := runtimecontract.DecodeRuntimeEnvironmentTools(rawTools)
	if err != nil {
		return errs.ErrArtifactScannerUnavailable
	}
	policy, err := decodeRuntimeEnvironmentPolicy(managed, resources, volumes, network, kube, resourceDigest, volumeDigest, networkDigest, kubeDigest)
	if err != nil {
		return errs.ErrArtifactScannerUnavailable
	}
	authority, grants, err := repository.agentCapabilityAuthority(ctx, tx, current, projectRef, agentRef, requested)
	if err != nil {
		return err
	}
	effective := promptservice.Intersection(authority, allowed)
	if runtimeNeedsScanner(policy, len(tools), requested, effective, filterIntegrationGrants(grants, effective)) {
		return errs.ErrArtifactScannerUnavailable
	}
	return nil
}

// runtimeTextCapabilities names operations that cannot obtain external bytes or launch another agent.
// runtimeTextCapabilities перечисляет операции без получения внешних данных и запуска другого сотрудника.
func runtimeTextCapabilities() []string {
	return []string{runtimecontract.TextReviewCapability, "platform.gate.resolve", "platform.agent.manage", "platform.project.manage",
		"platform.schedule.manage", "platform.integration.grant", "platform.presentation.propose",
		"platform.resources.search", "platform.configuration.read", "platform.integration.catalog", "platform.configuration.plan"}
}

// runtimeNeedsScanner allows only the standard service egress and known text operations. A new
// capability must be classified even if the current authority filter silently omits its key.
// runtimeNeedsScanner допускает только штатную служебную сеть и известные текстовые операции.
// Новые возможности требуют классификации даже при их пропуске текущим фильтром полномочий.
func runtimeNeedsScanner(policy runtimecontract.RuntimeEnvironmentPolicy, tools int, requested, effective []string, grants []map[string]string) bool {
	// Even the default project workspace permits local commands only with the artifact capability.
	// Даже в штатном окружении проекта команды доступны лишь с правом работы с файлами.
	if !policy.Resources.WorkspaceCommands.Valid() || tools != 0 || len(grants) != 0 ||
		policy.KubernetesAccess.Kind != runtimecontract.RuntimeKubernetesAccessNone ||
		!policy.Network.DenyByDefault || policy.Network.WebAccess.Mode != runtimecontract.RuntimeWebAccessNone ||
		!slices.Equal(policy.Network.Egress, runtimecontract.DefaultRuntimeEnvironmentPolicy().Network.Egress) {
		return true
	}
	for _, key := range promptservice.Union(requested, effective) {
		if slices.Contains(runtimeTextCapabilities(), key) {
			continue
		}
		switch key {
		case runtimecontract.ArtifactCapability, "platform.run.launch", "platform.run.delegate", "platform.stt.use":
			if slices.Contains(effective, key) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// runtimeToolNeedsScanner leaves text and inspection calls usable while denying new file, shell,
// network, delegation, integration and unclassified operations until scanner recovery.
// runtimeToolNeedsScanner оставляет доступными текст и просмотр состояния. До восстановления сканера
// блокирует файлы, команды, сеть, делегирование, интеграции и неизвестные операции.
func runtimeToolNeedsScanner(tool string) bool {
	switch tool {
	case runtimecontract.TextReviewTool, runtimecontract.ExecutionSnapshotTool, runtimecontract.NativeToolKindSleep,
		"get_configuration_catalog", "get_integration_catalog", "find_platform_resources", "read_task_session",
		"propose_configuration_plan", "propose_assistant_metadata", "propose_run_metadata", "get_workflow_catalog":
		return false
	default:
		return true
	}
}

// scannerClaimPosition records the last inspected scheduler key, never a permission decision.
// The first continued poll bounds the pass by database time so new arrivals cannot delay wraparound.
// scannerClaimPosition хранит последний рассмотренный ключ планировщика без решений о правах.
// Первый повторный опрос ограничивает проход временем базы, чтобы приток задач не мешал возврату к началу.
type scannerClaimPosition struct {
	organizationID, nodeID string
	withCapacity           bool
	priority               []bool
	fitTime, createdAt     time.Time
	ordinary               bool
	through                *time.Time
}

// scannerClaimStart continues only the same organization's scan with the same scheduling mode
// after another failed readiness check. Recovery always restores the original queue immediately.
// scannerClaimStart продолжает поиск в той же организации и режиме планирования только после повторного
// отказа проверки готовности. Восстановление немедленно возвращает исходную очередь.
func (repository *Repository) scannerClaimStart(ctx context.Context, organizationID string, withCapacity bool) (*scannerClaimPosition, scannerClaimPosition) {
	if repository.scannerClaim == nil {
		return nil, scannerClaimPosition{}
	}
	previous := repository.scannerClaim.Load()
	if previous != nil && previous.organizationID == organizationID && previous.withCapacity == withCapacity &&
		errors.Is(repository.requireArtifactScanner(ctx), errs.ErrArtifactScannerUnavailable) {
		return previous, *previous
	}
	return previous, scannerClaimPosition{}
}
