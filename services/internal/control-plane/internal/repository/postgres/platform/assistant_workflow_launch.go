package platform

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

const (
	// assistantWorkflowLaunchRevisionField encodes the published owner revision in a plan snapshot.
	// assistantWorkflowLaunchRevisionField сохраняет опубликованную редакцию в снимке плана.
	assistantWorkflowLaunchRevisionField = "expectedWorkflowRevisionRef"
	// assistantWorkflowLaunchCoordinatorField encodes the coordinator of the pinned publication.
	// assistantWorkflowLaunchCoordinatorField сохраняет координатора закреплённой публикации.
	assistantWorkflowLaunchCoordinatorField = "coordinatorAgentRef"
)

// pinAssistantWorkflowLaunch stores the current published workflow revision and coordinator in
// a newly prepared, authorized recipe. A supplied pin is never used as authority.
// pinAssistantWorkflowLaunch сохраняет опубликованную редакцию процесса и координатора
// в новой разрешённой версии рецепта. Переданные вызывающим значения полномочий не дают.
func pinAssistantWorkflowLaunch(ctx context.Context, tx pgx.Tx, current scope,
	operation entity.AssistantPlanOperation, launch command.LaunchRunInput,
) (entity.AssistantPlanOperation, error) {
	var workflowName, versionRef, coordinatorRef string
	if launch.Target.Type == "WORKFLOW" {
		projectID := mustProjectID(ctx, tx, current.organizationID, launch.ProjectRef)
		if projectID == "" {
			return entity.AssistantPlanOperation{}, errs.ErrNotFound
		}
		var spec []byte
		err := tx.QueryRow(ctx, queryCommandsLaunchrunSelectWorkflowsOrganizationIdProjectIdRef, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "project_id": projectID, "workflow_ref": launch.Target.Ref,
		}).Scan(&workflowName, new(string), &versionRef, &spec, new(string), &coordinatorRef, new(string))
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.AssistantPlanOperation{}, errs.ErrConflict
		}
		if err != nil || versionRef == "" || coordinatorRef == "" {
			return entity.AssistantPlanOperation{}, errs.ErrUnavailable
		}
		var version entity.WorkflowVersion
		if json.Unmarshal(spec, &version) != nil || workflowLaunchInvalidField(version) != "" || version.CoordinatorAgentRef != coordinatorRef {
			return entity.AssistantPlanOperation{}, errs.ErrConflict
		}
		operation.Target = entity.AssistantPlanTarget{Kind: "WORKFLOW", Ref: launch.Target.Ref, Name: workflowName}
		operation.TargetKind, operation.TargetRef = operation.Target.Kind, operation.Target.Ref
	}
	operation.Parameters = cloneAssistantFields(operation.Parameters)
	operation.Input = cloneAssistantFields(operation.Input)
	operation.After = cloneAssistantFields(operation.After)
	for _, values := range []map[string]any{operation.Parameters, operation.Input, operation.After} {
		delete(values, assistantWorkflowLaunchRevisionField)
		delete(values, assistantWorkflowLaunchCoordinatorField)
		if versionRef != "" {
			values[assistantWorkflowLaunchRevisionField] = versionRef
			values[assistantWorkflowLaunchCoordinatorField] = coordinatorRef
		}
	}
	return operation, nil
}

// assistantWorkflowLaunchRevisionMatches recognizes only an explicitly pinned matching revision
// of a workflow recipe, including when a previously stored recipe has no revision pin.
// assistantWorkflowLaunchRevisionMatches принимает только совпадающую закреплённую редакцию
// процесса. Сохранённый ранее рецепт без ссылки не проходит проверку.
func assistantWorkflowLaunchRevisionMatches(launch command.LaunchRunInput, publishedRef string) bool {
	return launch.ExpectedWorkflowRevisionRef != "" && launch.ExpectedWorkflowRevisionRef == publishedRef
}
