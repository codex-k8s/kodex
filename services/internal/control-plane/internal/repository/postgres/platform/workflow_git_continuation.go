package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryWorkflowGitJoin selects an early decision from the completed producer's immutable intents.
// queryWorkflowGitJoin находит раннее решение по неизменным намерениям завершённого хода.
//
//go:embed sql/workflow_git__join.sql
var queryWorkflowGitJoin string

// joinWorkflowGitTx delivers the terminal Git outcome if approval and execution won the race
// with turn completion. A submitted result still goes through the full receipt verifier.
// joinWorkflowGitTx доставляет конечный результат Git, если решение и исполнение опередили
// завершение хода. Представленный результат проходит полную проверку квитанции.
func (repository *Repository) joinWorkflowGitTx(ctx context.Context, tx pgx.Tx, current scope, lease map[string]any, step entity.WorkflowStep, profile, raw string) (bool, error) {
	if !workflowGitProposalSelected(step) {
		return false, nil
	}
	if _, err := workflowservice.DecodeDeclarationForProfile(raw, step.ResultRequirements, profile); err == nil {
		return false, nil
	}
	var operations []string
	for _, key := range step.RequiredCapabilityKeys {
		if workflowGitWrite(key) {
			operations = append(operations, key)
		}
	}
	pins := workflowResultPins(current, lease)
	pins["operations"] = operations
	var invocationID string
	err := tx.QueryRow(ctx, queryWorkflowGitJoin, pins).Scan(&invocationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, errs.ErrUnavailable
	}
	return repository.scheduleIntegrationContinuation(ctx, tx, current, invocationID, stringMap(lease, "projectID"))
}
