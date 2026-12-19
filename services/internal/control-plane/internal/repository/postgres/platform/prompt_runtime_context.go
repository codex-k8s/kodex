package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"

	texti18n "github.com/codex-k8s/kodex/libs/go/i18n"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	promptservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/prompt"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryPromptRuntimeContext embeds exact node locale/agent version and pinned root workflow
// revision/spec lookup within the organization. Published row identity is returned separately from
// the version number carried in the stored specification.
// queryPromptRuntimeContext встраивает поиск locale и версии агента точного узла и закреплённой
// ревизии и спецификации корневого workflow внутри организации. Идентичность опубликованной строки
// возвращается отдельно от номера версии внутри сохранённой спецификации.
//
//go:embed sql/prompt_runtime_context.sql
var queryPromptRuntimeContext string

// queryPromptWorkflowException proves an active owner-created exception manager before prompt binding.
// queryPromptWorkflowException подтверждает активный узел менеджера до привязки контекста.
//
//go:embed sql/prompt_workflow_exception_context.sql
var queryPromptWorkflowException string

// hydrateRuntimePromptContext pins the published stage and validates private exception ownership.
// hydrateRuntimePromptContext закрепляет опубликованный шаг и проверяет принадлежность исключения.
func (repository *Repository) hydrateRuntimePromptContext(ctx context.Context, tx pgx.Tx, current scope, nodeRef string, snapshot *entity.PromptMaterializationSnapshot, policy runtimecontract.RuntimeEnvironmentPolicy, targets int) error {
	var workflowRef, revisionRef, delegatorRef, delegatorName, purpose, description, userLocale string
	var revision int64
	var raw []byte
	var systemLimit, agentLimit int32
	if err := tx.QueryRow(ctx, queryPromptRuntimeContext, pgx.StrictNamedArgs{"organization_id": current.organizationID, "node_ref": nodeRef}).Scan(
		&snapshot.Locale, &snapshot.ContextPin.AgentVersion, &workflowRef, &revisionRef, &revision, &raw, &delegatorRef, &delegatorName, &purpose, &description, &userLocale,
		&systemLimit, &agentLimit); err != nil {
		return errs.ErrConflict
	}
	snapshot.ServiceTemplateRevision = promptservice.ServiceTemplateRevision
	snapshot.ContextPin.AgentRef = snapshot.Variables["agent.ref"]
	snapshot.Variables["agent.purpose"], snapshot.Variables["agent.description"] = purpose, description
	snapshot.Variables["user.locale"] = userLocale
	bindWorkingContext(snapshot, policy, delegatorRef, delegatorName, targets, effectiveFileLimitBytes(systemLimit, agentLimit))
	if err := repository.hydrateAssistantCoreTx(ctx, tx, current, snapshot); err != nil {
		return err
	}
	if workflowRef == "" {
		return nil
	}
	var version entity.WorkflowVersion
	if json.Unmarshal(raw, &version) != nil || !validWorkflowVersion(version) {
		return errs.ErrConflict
	}
	version.Ref = revisionRef
	// Spec сохраняет draft number; published identity принадлежит строке version.
	version.VersionNumber = int32(revision)
	step, ok := promptWorkflowStep(version, snapshot.Variables["workflow.stage.key"])
	if !ok || step.AgentRef != snapshot.Variables["agent.ref"] {
		return errs.ErrConflict
	}
	if episode, exception := workflowExceptionStepNumber(step.Key); exception {
		var eligible bool
		if tx.QueryRow(ctx, queryPromptWorkflowException, pgx.StrictNamedArgs{"organization_id": current.organizationID, "node_ref": nodeRef, "episode": episode}).Scan(&eligible) != nil {
			return errs.ErrUnavailable
		}
		if !eligible {
			return errs.ErrConflict
		}
	}
	applyWorkflowPromptContext(snapshot, workflowRef, revision, version, step)
	if err := repository.hydrateWorkflowPromptTemplateTx(ctx, tx, current, snapshot); err != nil {
		return err
	}
	return repository.hydrateWorkflowExecutionPromptTx(ctx, tx, current, nodeRef, snapshot)
}

// workflowExceptionStepNumber parses only canonical bounded server exception keys; it grants no authority.
// workflowExceptionStepNumber разбирает только канонические ограниченные ключи, не выдавая полномочий.
func workflowExceptionStepNumber(key string) (int64, bool) {
	value := strings.TrimPrefix(key, "workflow.coordinator.exception.")
	number, err := strconv.ParseInt(value, 10, 64)
	return number, value != key && err == nil && number > 0 && number <= workflowExceptionEpisodeLimit && strconv.FormatInt(number, 10) == value
}

// promptWorkflowStep keeps legacy coordination separate from server-owned exception analysis.
// promptWorkflowStep отделяет прежнюю координацию от принадлежащего серверу разбора исключения.
func promptWorkflowStep(version entity.WorkflowVersion, key string) (entity.WorkflowStep, bool) {
	for _, step := range version.Steps {
		if step.Key == key {
			return step, true
		}
	}
	if version.ExecutionMode == workflowservice.ServerDAGV1 {
		if _, exception := workflowExceptionStepNumber(key); exception {
			return entity.WorkflowStep{Key: key, Name: "Разбор исключения процесса", AgentRef: version.CoordinatorAgentRef,
				Instructions:           "WORKFLOW_EXCEPTION_ANALYSIS",
				ExpectedResult:         "WORKFLOW_EXCEPTION_DIAGNOSTIC",
				RequiredCapabilityKeys: []string{runtimecontract.ArtifactCapability}}, true
		}
		return entity.WorkflowStep{}, false
	}
	continuation := strings.TrimPrefix(key, "workflow.coordinator.continue.")
	attempt, parseErr := strconv.ParseInt(continuation, 10, 32)
	if key == "workflow.coordinator.initial" || (continuation != key && parseErr == nil && attempt > 0 && strconv.FormatInt(attempt, 10) == continuation) {
		instructions := version.Instructions
		if strings.TrimSpace(instructions) == "" {
			instructions = version.Purpose
		}
		return entity.WorkflowStep{Key: key, Name: version.Name, AgentRef: version.CoordinatorAgentRef, Instructions: instructions,
			ExpectedResult: version.CompletionCriteria, RequiredCapabilityKeys: []string{"platform.run.delegate", runtimecontract.ArtifactCapability}}, true
	}
	return entity.WorkflowStep{}, false
}

// applyWorkflowPromptContext mutates a prepared snapshot with exact workflow/stage pins, copied
// required capabilities, stage templates and a compact published DAG. Dependency/gate slices are
// copied and structured workflow maps initialized; the projection describes publication, not live
// frontier or execution authority.
// applyWorkflowPromptContext изменяет подготовленный снимок, назначая точные workflow/stage pins,
// копию требуемых capabilities, шаблоны шага и компактный опубликованный DAG. Срезы зависимостей и
// gates копируются, структурные карты workflow инициализируются; проекция описывает публикацию, а
// не текущий frontier и не полномочия исполнения.
func applyWorkflowPromptContext(snapshot *entity.PromptMaterializationSnapshot, workflowRef string, workflowVersion int64, version entity.WorkflowVersion, step entity.WorkflowStep) {
	snapshot.TargetKind, snapshot.TargetRef = promptservice.TargetWorkflowStage, step.Key
	snapshot.ContextPin.WorkflowRef, snapshot.ContextPin.WorkflowVersion = workflowRef, workflowVersion
	snapshot.ContextPin.WorkflowRevisionRef, snapshot.ContextPin.WorkflowStageKey = version.Ref, step.Key
	snapshot.WorkflowCapabilities = append([]string{}, step.RequiredCapabilityKeys...)
	snapshot.Variables["workflow.ref"], snapshot.Variables["workflow.name"], snapshot.Variables["workflow.purpose"] = workflowRef, version.Name, version.Purpose
	snapshot.Variables["workflow.stage.key"], snapshot.Variables["step.key"], snapshot.Variables["step.name"] = step.Key, step.Key, step.Name
	snapshot.Variables["step.purpose"], snapshot.Variables["step.expected_result"] = step.Instructions, step.ExpectedResult
	snapshot.StagePurposeTemplate, snapshot.StageExpectedResultTemplate = step.Instructions, step.ExpectedResult
	snapshot.WorkflowStage = step.Name
	if snapshot.StructuredVariables == nil {
		snapshot.StructuredVariables = make(map[string]any)
	}
	workflow, ok := snapshot.StructuredVariables["workflow"].(map[string]any)
	if !ok {
		workflow = make(map[string]any)
		snapshot.StructuredVariables["workflow"] = workflow
	}
	// Полный pinned DAG — данные, не текущий frontier и не право делегирования.
	steps := make([]promptWorkflowStepDescriptor, 0, len(version.Steps))
	for _, published := range version.Steps {
		steps = append(steps, promptWorkflowStepDescriptor{
			Key: published.Key, Name: published.Name, AgentRef: published.AgentRef, Position: published.Position,
			DependsOn: append([]string{}, published.DependsOn...), Parallel: published.Parallel, ParallelGroup: published.ParallelGroup,
			HumanGateAfter: published.HumanGateAfter, GateDecisions: append([]string{}, published.GateDecisions...),
		})
	}
	workflow["publication"] = promptWorkflowPublication{
		RevisionRef: version.Ref, VersionNumber: version.VersionNumber, CoordinatorAgentRef: version.CoordinatorAgentRef, Steps: steps,
	}
}

// promptWorkflowPublication carries exact published revision identity/number, coordinator and
// compact steps for prompt navigation. It excludes instructions, input values, result schemas and
// capability grants and does not represent the current runnable frontier.
// promptWorkflowPublication хранит точные идентичность и номер опубликованной ревизии,
// координатора и компактные шаги для навигации в prompt. Исключает инструкции, input values,
// result schemas и grants и не представляет текущий исполнимый frontier.
type promptWorkflowPublication struct {
	RevisionRef         string                         `json:"revision_ref"`
	VersionNumber       int32                          `json:"version_number"`
	CoordinatorAgentRef string                         `json:"coordinator_agent_ref"`
	Steps               []promptWorkflowStepDescriptor `json:"steps"`
}

// promptWorkflowStepDescriptor serializes step identity, agent, position, dependency/parallel and
// human-gate metadata in the compact published DAG. These structural hints do not authorize node
// creation, delegation or a gate decision.
// promptWorkflowStepDescriptor сериализует идентичность шага, агента, позицию, зависимости,
// параллельность и human-gate метаданные компактного опубликованного DAG. Эти структурные сведения
// не разрешают создание узла, делегирование и решение gate.
type promptWorkflowStepDescriptor struct {
	Key            string   `json:"step_key"`
	Name           string   `json:"name"`
	AgentRef       string   `json:"agent_ref"`
	Position       int32    `json:"position"`
	DependsOn      []string `json:"depends_on"`
	Parallel       bool     `json:"parallel"`
	ParallelGroup  int32    `json:"parallel_group"`
	HumanGateAfter bool     `json:"human_gate_after"`
	GateDecisions  []string `json:"gate_decisions"`
}

// bindWorkingContext exposes only typed environment data and a verified parent edge to templates.
// It never reads credentials or infers executable permissions from the prompt.
// bindWorkingContext открывает шаблонам только параметры окружения и проверенную родительскую связь.
// Функция не читает секреты и не выводит исполняемые полномочия из текста.
func bindWorkingContext(snapshot *entity.PromptMaterializationSnapshot, policy runtimecontract.RuntimeEnvironmentPolicy, delegatorRef, delegatorName string, targets int, fileLimitBytes int64) {
	vars := snapshot.Variables
	vars["project.locale"] = snapshot.Locale
	vars["installation.locale"] = texti18n.DefaultLocale
	vars["runtime.delegator"] = ""
	if delegatorRef != "" {
		raw, _ := json.Marshal(map[string]string{"ref": delegatorRef, "name": delegatorName})
		vars["runtime.delegator"] = string(raw)
	}
	metadata := map[string]any{"managed_workspace": policy.ManagedWorkspace, "web_access": policy.Network.WebAccess,
		"input_file_max_bytes": fileLimitBytes, "input_set_max_bytes": runtimecontract.MaximumInputArtifactBytes}
	resources := policy.Resources
	if policy.ManagedWorkspace {
		if resources.WorkspaceCommands == nil {
			resources.WorkspaceCommands = &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsCorporate}
		}
		if resources.WorkspacePackages == nil {
			resources.WorkspacePackages = &runtimecontract.RuntimeWorkspacePackages{Mode: runtimecontract.WorkspacePackagesNone}
		}
		metadata["workspace_permissions"] = resources.EffectiveWorkspacePermissions()
		if limits, err := runtimecontract.RuntimeWorkspacePolicyWithLimits(resources.WorkspaceLimits); err == nil {
			metadata["workspace_max_bytes"] = limits.MaximumWritableBytes
			metadata["workspace_max_files"] = limits.MaximumFileCount
		}
		metadata["workspace_commands_permitted_by_files"] = resources.WorkspaceCommandsPermitted()
	}
	metadata["resources"] = resources
	if targets >= 0 {
		metadata["delegation_candidates"] = targets
	}
	raw, _ := json.Marshal(metadata)
	vars["runtime.policy"] = string(raw)
}
