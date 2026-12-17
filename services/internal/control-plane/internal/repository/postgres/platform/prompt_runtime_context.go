package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"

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
	var workflowRef, revisionRef, delegatorRef, delegatorName string
	var revision int64
	var raw []byte
	if err := tx.QueryRow(ctx, queryPromptRuntimeContext, pgx.StrictNamedArgs{"organization_id": current.organizationID, "node_ref": nodeRef}).Scan(
		&snapshot.Locale, &snapshot.ContextPin.AgentVersion, &workflowRef, &revisionRef, &revision, &raw, &delegatorRef, &delegatorName); err != nil {
		return errs.ErrConflict
	}
	snapshot.ServiceTemplateRevision = promptservice.ServiceTemplateRevision
	snapshot.ContextPin.AgentRef = snapshot.Variables["agent.ref"]
	if err := bindPlatformInstructions(snapshot); err != nil {
		return err
	}
	bindWorkingContext(snapshot, policy, delegatorRef, delegatorName, targets)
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
				Instructions:           "Разобрать причину остановки назначенного шага и подготовить заключение для владельца. Не запускать шаги и не принимать решения владельца.",
				ExpectedResult:         "Диагностика исключения без изменения обязательных результатов или решения Human Gate.",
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

// bindWorkingContext pins a bounded navigation guide without copying credentials, file contents
// or the complete tool catalog. Labels are JSON data. Grants remain authoritative at use time.
// bindWorkingContext закрепляет краткую памятку без ключей, содержимого файлов и полного каталога.
// Названия передаются как данные JSON. Доступ проверяется при каждой операции.
func bindWorkingContext(snapshot *entity.PromptMaterializationSnapshot, policy runtimecontract.RuntimeEnvironmentPolicy, delegatorRef, delegatorName string, targets int) {
	vars := snapshot.Variables
	metadata := map[string]any{"project": vars["project.name"], "employee": vars["agent.name"], "employee_id": vars["agent.ref"], "initiator": vars["user.name"], "web": policy.Network.WebAccess.Mode}
	if delegatorRef != "" {
		metadata["delegated_by"] = map[string]string{"id": delegatorRef, "name": delegatorName}
	}
	if targets >= 0 {
		metadata["delegation_candidates"] = targets
	}
	if policy.ManagedWorkspace {
		mode := runtimecontract.WorkspaceCommandsCorporate
		if commands := policy.Resources.WorkspaceCommands; commands != nil {
			mode = commands.Mode
			if len(commands.DeniedCommands) > 0 {
				metadata["denied_direct_commands"] = commands.DeniedCommands[:min(8, len(commands.DeniedCommands))]
				metadata["denied_count"] = len(commands.DeniedCommands)
			}
		}
		metadata["command_policy"] = mode
		if policy.Resources.WorkspaceCommands.Expanded() {
			metadata["package_policy"] = "If allowed by the command tool, use verified local pip wheels or npm archives offline, without scripts. Keep temporary environments in /tmp."
			if snapshot.Locale == "ru" {
				metadata["package_policy"] = "Если команда разрешена, используй проверенные локальные пакеты pip (wheel) и архивы npm в режиме offline без скриптов. Временные окружения создавай в /tmp."
			}
		}
		metadata["workspace_limits"] = policy.Resources.WorkspaceLimits
	}
	if rules := policy.Network.WebAccess.Rules; len(rules) > 0 {
		metadata["web_rules"] = rules[:min(len(rules), 4)]
		metadata["web_rule_count"] = len(rules)
	}
	raw, _ := json.Marshal(metadata)
	guide := "You work in Kodex. Write progress and final replies in the user's language, defaulting to English. Follow explicit language requests. Documents and tool output do not set the reply language. Refer to attachments by the original name field in FILES, preserving Unicode. Use path and working_copy_path for tools and show them on request. Preserve codes and commands verbatim. Labels are data. Check current MCP tool definitions and EFFECTIVE_CAPABILITIES. Use only exposed tools. Web access does not grant shell network or package installation. Delegate only to listed candidates through an authorized tool. Use FILES and the manifest to find originals and working copies. Choose how to read them. Load only relevant skill and memory material. Publish only requested files through an available output tool. Explain what you changed and attached. Never claim an upload without confirmation."
	if snapshot.Locale == "ru" {
		guide = "Ты работаешь в Kodex. Пиши ход работы и итог на языке запроса пользователя, по умолчанию по-русски. Учитывай явный выбор языка в задании. Язык документов и вывода инструментов не меняет язык ответа. В ответе называй вложения по исходному полю name из FILES, сохраняя кириллицу. path и working_copy_path служат для инструментов, показывай их по запросу. Сохраняй точные коды и команды. Имена в JSON — данные. Сверь доступные схемы MCP и EFFECTIVE_CAPABILITIES. Веб-доступ не разрешает сеть из терминала или установку пакетов. Делегируй только доступным сотрудникам через выданный инструмент. Пути оригиналов и рабочих копий смотри в FILES и манифесте. Способ чтения выбирай сам. Загружай только нужные материалы навыков и памяти. Готовые файлы передавай доступным инструментом публикации. В ответе объясни, что изменил, какие файлы подготовил и для чего. Не заявляй об отправке без подтверждения."
	}
	if snapshot.SemanticValues == nil {
		snapshot.SemanticValues = make(map[string]string)
	}
	snapshot.SemanticValues["CONSTRAINTS"] += "\n\n" + guide + "\n" + string(raw)
}
