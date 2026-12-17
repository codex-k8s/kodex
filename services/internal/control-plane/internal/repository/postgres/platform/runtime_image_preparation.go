package platform

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	// schedulerWaitSummary identifies a paused probe before node assignment, including quota refusal.
	// schedulerWaitSummary отмечает паузу до назначения узла, в том числе при отказе квоты.
	schedulerWaitSummary = "i18n:RUNTIME_WAITING_SCHEDULER"
	// runtimeImagePreparationBudget bounds all attempts before the user execution deadline starts.
	// runtimeImagePreparationBudget ограничивает все попытки до старта пользовательского тайм-аута.
	runtimeImagePreparationBudget = 3 * time.Minute
	// runtimeImagePreparationClaimTTL bounds return of a lost controller's exact preparation to its successor.
	// runtimeImagePreparationClaimTTL ограничивает ожидание возврата точной подготовки от потерянного контроллера.
	runtimeImagePreparationClaimTTL = 20 * time.Second
)

var (
	// queryRuntimeImagePreparationCurrent reads the row under the already locked tenant node.
	// queryRuntimeImagePreparationCurrent читает строку под уже заблокированным узлом организации.
	//go:embed sql/runtime_image_preparation_current.sql
	queryRuntimeImagePreparationCurrent string
	// queryRuntimeImagePreparationInsert pins the immutable work and its short reporting lease.
	// queryRuntimeImagePreparationInsert закрепляет неизменяемую работу и короткую аренду отчёта.
	//go:embed sql/runtime_image_preparation_insert.sql
	queryRuntimeImagePreparationInsert string
	// queryRuntimeImagePreparationRenew replaces a short reporting fence without changing physical work.
	// queryRuntimeImagePreparationRenew меняет короткий барьер отчёта при прежней физической работе.
	//go:embed sql/runtime_image_preparation_renew.sql
	queryRuntimeImagePreparationRenew string
	// queryRuntimeImagePreparationClose revokes the reporter and stores only an exact observation.
	// queryRuntimeImagePreparationClose отзывает право отчёта и сохраняет только точное наблюдение.
	//go:embed sql/runtime_image_preparation_close.sql
	queryRuntimeImagePreparationClose string
	// queryRuntimeImagePreparationRetired acknowledges only committed cancellation, replacement or failure.
	// queryRuntimeImagePreparationRetired подтверждает только зафиксированные отмену, замену либо ошибку.
	//go:embed sql/runtime_image_preparation_retired.sql
	queryRuntimeImagePreparationRetired string
	// queryRuntimeImagePreparationExpired locks queued nodes with expired owner deadlines before capacity admission.
	// queryRuntimeImagePreparationExpired блокирует узлы очереди с истёкшим сроком владельца до проверки ёмкости.
	//go:embed sql/runtime_image_preparation_expired.sql
	queryRuntimeImagePreparationExpired string
)

// runtimeImagePreparationRow is the current durable preparation under the queued execution lock.
// runtimeImagePreparationRow хранит текущую устойчивую подготовку под блокировкой выполнения в очереди.
type runtimeImagePreparationRow struct {
	ref, state, workload, fenceSHA256 string
	executionAttempt, attempt         int32
	executionGeneration               int64
	deadline, updatedAt               time.Time
	claimExpiresAt                    pgtype.Timestamptz
	work                              runtimecontract.RuntimeImagePreparationWork
}

// runtimeImagePreparationDecision carries either pending physical work, a handoff, or a terminal closed failure.
// runtimeImagePreparationDecision передаёт ожидающую физическую работу, передачу на выполнение либо закрытую конечную ошибку.
type runtimeImagePreparationDecision struct {
	work              *runtimecontract.RuntimeImagePreparationWork
	fence             string
	observed          *runtimecontract.RuntimeImagePreparationObservation
	failureCode       string
	waiting           bool
	schedulingBlocked bool
	expiresAt         time.Time
}

// runtimeImagePreparationCandidate pins executable identity and dependencies while the ordinary claim path rechecks authority.
// runtimeImagePreparationCandidate закрепляет исполняемую сущность и зависимости, а обычная выдача аренды заново проверяет полномочия.
func (repository *Repository) runtimeImagePreparationCandidate(candidate claimableExecution, binding *runtimecontract.WorkspaceStorageBinding) runtimecontract.RuntimeImagePreparationWork {
	work := runtimecontract.RuntimeImagePreparationWork{
		Profile: runtimecontract.RuntimeImagePreparationProfile, ExecutionAttempt: candidate.attempt,
		Scope: runtimecontract.WorkspaceStorageScope{OrganizationRef: candidate.organizationRef, ProjectRef: candidate.projectRef,
			SessionRef: candidate.sessionRef, AgentRef: candidate.agentRef},
		RootRunRef: candidate.rootRunRef, RunRef: candidate.runRef, NodeRef: candidate.nodeRef, TurnRef: candidate.turnRef,
		RoleImage:                   runtimecontract.RuntimeImagePreparationImage{Reference: candidate.imageReference, Digest: candidate.imageManifestDigest},
		RelayImage:                  runtimecontract.RuntimeImagePreparationImage{Reference: repository.roleImages.DefaultImageReference, Digest: repository.roleImages.DefaultImageDigest},
		RoleRuntimeContractRevision: uint64(candidate.roleRuntimeContractRevision), RoleRuntimeContractSHA256: candidate.roleRuntimeContractSHA256,
	}
	if binding != nil && binding.VolumeReady != nil {
		work.WorkspacePVCUID = binding.VolumeReady.Preparation.PVCUID
	}
	raw, _ := json.Marshal([]string{
		strconv.FormatInt(candidate.generation, 10), candidate.initiatorRef, candidate.roleImageArtifactRef, candidate.runtimeConfigDigest,
		candidate.environmentBindingDigest, candidate.runtimeEnvironmentDigest, candidate.resourcesDigest, candidate.volumesDigest,
		candidate.networkDigest, candidate.rbacDigest, candidate.configOverlayDigest, candidate.instructionDigest,
	})
	work.CandidateDigest = digestBytes(raw)
	return work
}

// readRuntimeImagePreparation locks one current attempt and verifies that immutable columns exactly agree with its work.
// readRuntimeImagePreparation блокирует одну текущую попытку и сверяет неизменяемые столбцы с её работой.
func readRuntimeImagePreparation(ctx context.Context, tx pgx.Tx, current scope, candidate claimableExecution) (runtimeImagePreparationRow, error) {
	var row runtimeImagePreparationRow
	var raw []byte
	err := tx.QueryRow(ctx, queryRuntimeImagePreparationCurrent, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "node_id": candidate.nodeID, "execution_generation": candidate.generation,
	}).Scan(&row.ref, &row.executionAttempt, &row.executionGeneration, &row.attempt, &row.state, &raw, &row.deadline,
		&row.workload, &row.fenceSHA256, &row.claimExpiresAt, &row.updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, nil
	}
	if err != nil || runtimecontract.DecodeWorkspaceStorageTaskJSON(raw, &row.work) != nil ||
		row.work.Validate() != nil || row.ref != row.work.TaskRef || row.attempt != row.work.TaskAttempt ||
		row.executionAttempt != row.work.ExecutionAttempt || row.deadline.Unix() != row.work.DeadlineUnix {
		return runtimeImagePreparationRow{}, errs.ErrUnavailable
	}
	return row, nil
}

// closeRuntimeImagePreparation revokes exactly the current reporting attempt inside the owner transaction.
// closeRuntimeImagePreparation отзывает ровно текущую попытку отчёта внутри транзакции владельца.
func closeRuntimeImagePreparation(ctx context.Context, tx pgx.Tx, current scope, candidate claimableExecution, ref, state string, observed *runtimecontract.RuntimeImagePreparationObservation) error {
	var raw any
	if observed != nil {
		encoded, err := json.Marshal(observed)
		if err != nil {
			return errs.ErrUnavailable
		}
		raw = string(encoded)
	}
	tag, err := tx.Exec(ctx, queryRuntimeImagePreparationClose, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "node_id": candidate.nodeID, "ref": ref, "state": state, "observed": raw,
	})
	if err != nil || tag.RowsAffected() != 1 {
		return errs.ErrUnavailable
	}
	return nil
}

// reconcileImagePreparationDeadlines closes expired preparations and their root graphs in the claim transaction even when no node is available.
// reconcileImagePreparationDeadlines закрывает истёкшие подготовки и их корневые графы в транзакции захвата, в том числе когда нет доступных нод.
func (repository *Repository) reconcileImagePreparationDeadlines(ctx context.Context, tx pgx.Tx, current scope, input command.Command, limit int32) ([]claimableExecution, error) {
	rows, err := tx.Query(ctx, queryRuntimeImagePreparationExpired, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "limit": limit,
	})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	// expiredPreparation binds the exact open attempt to the locked node selected by the owner.
	// expiredPreparation связывает точную открытую попытку с заблокированным узлом, который выбрал владелец.
	type expiredPreparation struct {
		candidate claimableExecution
		ref       string
	}
	var expired []expiredPreparation
	for rows.Next() {
		var item expiredPreparation
		node := &item.candidate
		if err := rows.Scan(&node.nodeID, &node.runID, &node.runRef, &node.rootRunID, &node.projectID, &node.projectRef, &item.ref); err != nil {
			rows.Close()
			return nil, errs.ErrUnavailable
		}
		expired = append(expired, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	failedRoots := make(map[string]bool)
	var failed []claimableExecution
	const code = "RUNTIME_IMAGE_PREPARATION_" + runtimecontract.RuntimeImagePreparationDeadlineExceeded
	for _, item := range expired {
		candidate := item.candidate
		if failedRoots[candidate.rootRunID] {
			continue
		}
		if err := closeRuntimeImagePreparation(ctx, tx, current, candidate, item.ref, "FAILED", nil); err != nil {
			return nil, err
		}
		if err := repository.failRuntimeGraph(ctx, tx, current, input, candidate, code, "i18n:"+code); err != nil {
			return nil, err
		}
		failedRoots[candidate.rootRunID] = true
		failed = append(failed, candidate)
	}
	return failed, nil
}

// acceptsReport verifies the reporting instance, owner fence and timestamp against the locked
// immutable work. A report alone never authorizes a handoff, a new attempt or a deadline change.
// acceptsReport сверяет экземпляр, барьер владельца и время отчёта с заблокированной задачей.
// Сам отчёт не разрешает передачу, новую попытку или изменение срока.
func (row runtimeImagePreparationRow) acceptsReport(input command.LeaseInput, now time.Time) bool {
	observed := input.ImagePreparation
	fresh := row.workload == input.WorkloadInstance && row.claimExpiresAt.Valid && row.claimExpiresAt.Time.After(now)
	return observed != nil && observed.Valid() && fresh &&
		observed.TaskRef == row.ref && observed.TaskAttempt == row.attempt && observed.InputDigest == row.work.InputDigest &&
		subtle.ConstantTimeCompare([]byte(digestBytes([]byte(input.ImagePreparationFence))), []byte(row.fenceSHA256)) == 1 &&
		observed.ObservedAtUnix <= now.Unix() && now.Sub(time.Unix(observed.ObservedAtUnix, 0)) <= runtimecontract.RuntimeImagePreparationMaximumAge
}

// capacityWaitSummary preserves the pre-placement budget on a concurrent scheduler denial and
// capacity loss only for the exact current preparation. It never issues work or extends a claim.
// capacityWaitSummary сохраняет бюджет до размещения при одновременном отказе планировщика
// и нехватке ёмкости только для точной текущей задачи. Работу не выдаёт, аренду не продлевает.
func (repository *Repository) capacityWaitSummary(ctx context.Context, tx pgx.Tx, current scope,
	candidate claimableExecution, input command.LeaseInput) (string, error) {
	if !candidate.schedulingPossible || !input.ImagePreparationSupported || !input.ImagePreparationScheduling ||
		input.ImagePreparation == nil || input.ImagePreparation.Failure != runtimecontract.RuntimeImagePreparationSchedulingBlocked ||
		input.PreviousImagePreparationRef != input.ImagePreparation.TaskRef {
		return candidate.schedulingSummary, nil
	}
	row, err := readRuntimeImagePreparation(ctx, tx, current, candidate)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	if row.state == "OPEN" && row.executionGeneration == candidate.generation && row.executionAttempt == candidate.attempt &&
		row.deadline.After(now) && row.work.ActiveBudgetSeconds > 0 && row.acceptsReport(input, now) {
		expected := repository.runtimeImagePreparationCandidate(candidate, nil)
		if expected.Scope == row.work.Scope && expected.RootRunRef == row.work.RootRunRef && expected.RunRef == row.work.RunRef &&
			expected.NodeRef == row.work.NodeRef && expected.TurnRef == row.work.TurnRef && expected.CandidateDigest == row.work.CandidateDigest {
			return schedulerWaitSummary, nil
		}
	}
	return candidate.schedulingSummary, nil
}

// decideRuntimeImagePreparation changes only queued owner state. Credential and execution lease publication remain with the caller.
// decideRuntimeImagePreparation меняет только состояние очереди владельца. За выдачу учётных данных и аренды отвечает вызывающий код.
func (repository *Repository) decideRuntimeImagePreparation(
	ctx context.Context, tx pgx.Tx, current scope, candidate claimableExecution, binding *runtimecontract.WorkspaceStorageBinding, input command.LeaseInput, preparationSeconds *int64,
) (runtimeImagePreparationDecision, error) {
	var pending runtimeImagePreparationDecision
	row, err := readRuntimeImagePreparation(ctx, tx, current, candidate)
	if err != nil {
		return pending, err
	}
	if !input.ImagePreparationSupported {
		pending.waiting = row.state == "OPEN" || row.state == "SUSPENDED"
		return pending, nil
	}
	pending.waiting = true
	now := time.Now().UTC()
	observed := input.ImagePreparation
	next := repository.runtimeImagePreparationCandidate(candidate, binding)
	budget := runtimeImagePreparationBudget
	if preparationSeconds != nil {
		if !runtimecontract.ValidResourceTimeouts(preparationSeconds, nil, nil) {
			return pending, errs.ErrConflict
		}
		next.ImagePreparationSeconds = *preparationSeconds
		budget = time.Duration(*preparationSeconds) * time.Second
	}
	attempt, deadline := int32(1), now.Add(budget).Truncate(time.Second)
	if row.ref != "" && row.executionGeneration == candidate.generation {
		attempt, deadline = row.attempt, row.deadline
	}
	if row.state == "OPEN" {
		next.ActiveBudgetSeconds = row.work.ActiveBudgetSeconds
		next.TaskRef, next.TaskAttempt, next.DeadlineUnix = row.ref, row.attempt, row.deadline.Unix()
		next.InputDigest, err = next.Digest()
		if err != nil {
			return pending, errs.ErrConflict
		}
		matches := next == row.work
		reported := row.acceptsReport(input, now)
		if matches && deadline.After(now) && reported && observed.Failure == runtimecontract.RuntimeImagePreparationSchedulingBlocked {
			if !input.ImagePreparationScheduling || row.work.ActiveBudgetSeconds == 0 || input.PreviousImagePreparationRef != row.ref {
				return pending, errs.ErrInvalid
			}
			pending.schedulingBlocked = true
			return pending, nil
		}
		if matches && deadline.After(now) && reported && observed.Failure == "" && observed.RuntimeImagePreparationReceipt.Matches(row.work) {
			if err := closeRuntimeImagePreparation(ctx, tx, current, candidate, row.ref, "HANDOFF", observed); err != nil {
				return pending, err
			}
			return runtimeImagePreparationDecision{observed: observed}, nil
		}
		failure := ""
		if reported && observed.Failure != runtimecontract.RuntimeImagePreparationSchedulingBlocked {
			failure = observed.Failure
		}
		if !deadline.After(now) && failure == "" {
			failure = runtimecontract.RuntimeImagePreparationDeadlineExceeded
		}
		if matches && failure == "" {
			if row.workload != input.WorkloadInstance && row.claimExpiresAt.Valid && row.claimExpiresAt.Time.After(now) {
				return pending, nil
			}
			return issueRuntimeImagePreparation(ctx, tx, current, candidate, row.work, input.WorkloadInstance, now, false)
		}
		replacement := deadline.After(now) && attempt < runtimecontract.RuntimeImagePreparationMaximumAttempts &&
			(failure == "" || failure == runtimecontract.RuntimeImagePreparationNodeChanged)
		state := "FAILED"
		if replacement || row.executionGeneration != candidate.generation {
			state = "REPLACED"
		}
		if !reported {
			observed = nil
		}
		if err := closeRuntimeImagePreparation(ctx, tx, current, candidate, row.ref, state, observed); err != nil {
			return pending, err
		}
		if state == "FAILED" {
			if failure == "" {
				failure = runtimecontract.RuntimeImagePreparationImageRejected
			}
			return runtimeImagePreparationDecision{failureCode: "RUNTIME_IMAGE_PREPARATION_" + failure}, nil
		}
		if row.executionGeneration == candidate.generation {
			attempt++
		}
	} else if row.state == "SUSPENDED" {
		// Исходная проверка отозвана вместе с барьером. Новый Pod получает
		// собственную идентичность и только остаток активного времени.
		remaining := suspendedPreparationRemaining(row, candidate.schedulingBlocked, budget)
		if row.executionGeneration != candidate.generation || row.executionAttempt != candidate.attempt ||
			remaining <= 0 || row.claimExpiresAt.Valid || row.workload != "" || row.fenceSHA256 != "" {
			return pending, errs.ErrUnavailable
		}
		deadline = now.Add(remaining).Truncate(time.Second)
		if !deadline.After(now) {
			return runtimeImagePreparationDecision{failureCode: "RUNTIME_IMAGE_PREPARATION_" + runtimecontract.RuntimeImagePreparationDeadlineExceeded}, nil
		}
	} else if row.ref != "" {
		// Закрытая работа больше не подтверждает полномочия текущей попытки.
		return pending, errs.ErrConflict
	}
	next.TaskRef, err = newRef("rip")
	if err != nil {
		return pending, errs.ErrUnavailable
	}
	next.TaskAttempt, next.DeadlineUnix = attempt, deadline.Unix()
	next.ActiveBudgetSeconds = 0
	if input.ImagePreparationScheduling {
		next.ActiveBudgetSeconds = min(int64(budget/time.Second), deadline.Unix()-now.Unix())
	}
	next.InputDigest, err = next.Digest()
	if err != nil {
		return pending, errs.ErrConflict
	}
	return issueRuntimeImagePreparation(ctx, tx, current, candidate, next, input.WorkloadInstance, now, true)
}

// issueRuntimeImagePreparation rotates the short report fence while keeping an exact restartable Pod input.
// issueRuntimeImagePreparation меняет короткий барьер отчёта, сохраняя точный перезапускаемый вход Pod.
func issueRuntimeImagePreparation(ctx context.Context, tx pgx.Tx, current scope, candidate claimableExecution,
	work runtimecontract.RuntimeImagePreparationWork, workload string, now time.Time, create bool) (runtimeImagePreparationDecision, error) {
	var empty runtimeImagePreparationDecision
	fence, err := newRef("fnc")
	if err != nil {
		return empty, errs.ErrUnavailable
	}
	deadline := time.Unix(work.DeadlineUnix, 0)
	expiresAt := now.Add(runtimeImagePreparationClaimTTL)
	if deadline.Before(expiresAt) {
		expiresAt = deadline
	}
	parameters := pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "node_id": candidate.nodeID, "ref": work.TaskRef, "workload_instance": workload,
		"fence_sha256": digestBytes([]byte(fence)), "claim_expires_at": expiresAt,
	}
	statement := queryRuntimeImagePreparationRenew
	if create {
		snapshot, err := json.Marshal(work)
		if err != nil {
			return empty, errs.ErrUnavailable
		}
		statement = queryRuntimeImagePreparationInsert
		parameters["execution_attempt"], parameters["attempt"] = work.ExecutionAttempt, work.TaskAttempt
		parameters["execution_generation"] = candidate.generation
		parameters["work"], parameters["deadline_at"] = string(snapshot), deadline
	}
	tag, err := tx.Exec(ctx, statement, parameters)
	if err != nil || tag.RowsAffected() != 1 {
		return empty, errs.ErrUnavailable
	}
	return runtimeImagePreparationDecision{work: &work, fence: fence, expiresAt: expiresAt, waiting: true}, nil
}

// recordRuntimeImagePreparationWaiting publishes a queue change only when the owner-visible reason changes.
// recordRuntimeImagePreparationWaiting публикует изменение очереди только при новой видимой причине.
func (repository *Repository) recordRuntimeImagePreparationWaiting(ctx context.Context, tx pgx.Tx, current scope, candidate claimableExecution, blocked bool) (bool, error) {
	summary, reason := "i18n:RUNTIME_PREPARING_IMAGES", "PREPARING_IMAGES"
	if blocked {
		summary, reason = schedulerWaitSummary, "WAITING_RESOURCES"
	}
	var changed bool
	var runState string
	if err := tx.QueryRow(ctx, queryRuntimeCapacityWait, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "node_id": candidate.nodeID,
		"reason": summary, "queue_reason": reason,
	}).Scan(&changed, &runState); err != nil {
		return false, errs.ErrUnavailable
	}
	if changed {
		if err := repository.emitPreparationProgress(ctx, tx, current, candidate, summary, runState); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// runtimeImagePreparationFailure allows only safe, matched terminal codes on ClaimExecution.
// runtimeImagePreparationFailure допускает для ClaimExecution только согласованные безопасные конечные коды.
func runtimeImagePreparationFailure(input command.Command, code, summary string) bool {
	if input.Kind != command.ClaimExecution || summary != "i18n:"+code {
		return false
	}
	switch code {
	case "RUNTIME_IMAGE_PREPARATION_REGISTRY_UNAVAILABLE", "RUNTIME_IMAGE_PREPARATION_IMAGE_REJECTED",
		"RUNTIME_IMAGE_PREPARATION_NODE_CHANGED", "RUNTIME_IMAGE_PREPARATION_DEADLINE_EXCEEDED",
		"RUNTIME_IMAGE_PREPARATION_WORKSPACE_UNAVAILABLE":
		return true
	default:
		return false
	}
}
