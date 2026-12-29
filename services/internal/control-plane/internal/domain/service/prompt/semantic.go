package prompt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"text/template"
	"text/template/parse"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// ServiceTemplateRevision identifies the current mandatory section format and semantics; changing
// section order, representation or meaning requires a new pinned revision.
// ServiceTemplateRevision обозначает текущие обязательные форму и семантику секций; изменение
// порядка, представления либо смысла требует новой закреплённой ревизии.
const ServiceTemplateRevision = "prompt-service-v3"

// pinnedServiceTemplateV2 identifies the exact historical v2 contract replayed without new rules
// or altered digests; unknown service revisions never fall back to it.
// pinnedServiceTemplateV2 обозначает точный исторический контракт v2, воспроизводимый без новых
// правил и изменения дайджестов; неизвестные service revisions не переводятся в него
// автоматически.
const pinnedServiceTemplateV2 = "prompt-service-v2"

// SemanticSlot names a platform-owned prompt insertion from the closed slot registry,
// independently of user template text and capability authority.
// SemanticSlot именует вставку prompt платформы из закрытого реестра слотов независимо от
// пользовательского текста шаблона и полномочий capabilities.
type SemanticSlot string

const (
	// SlotWorkflow carries pinned workflow identity, purpose and optional publication context for
	// workflow-stage prompts.
	// SlotWorkflow содержит закреплённые identity, назначение и необязательный контекст публикации
	// workflow для prompt стадии.
	SlotWorkflow SemanticSlot = "WORKFLOW"
	// SlotStage carries the captured workflow-stage context required only by workflow-stage prompts.
	// SlotStage содержит захваченный контекст стадии workflow, обязательный только для prompt стадии
	// workflow.
	SlotStage SemanticSlot = "STAGE"
	// SlotPurpose carries the task or materialized stage purpose without re-executing template syntax
	// inside its value.
	// SlotPurpose содержит задачу либо материализованное назначение стадии без повторного исполнения
	// синтаксиса шаблона в значении.
	SlotPurpose SemanticSlot = "PURPOSE"
	// SlotExpectedResult carries the captured expected result for workflow-stage prompts, including a
	// canonical empty value when optional.
	// SlotExpectedResult содержит захваченный ожидаемый результат prompt стадии workflow, включая
	// каноническое пустое значение необязательного поля.
	SlotExpectedResult SemanticSlot = "EXPECTED_RESULT"
	// SlotInput carries canonical JSON input values as a platform section rather than treating them as
	// another template.
	// SlotInput содержит канонические JSON-значения ввода в секции платформы без интерпретации как
	// дополнительного шаблона.
	SlotInput SemanticSlot = "INPUT"
	// SlotConstraints carries mandatory platform constraints with any permitted owner additions,
	// assistant core and revision-specific outcome guidance.
	// SlotConstraints содержит обязательные ограничения платформы с допустимыми дополнениями
	// владельца, базой помощника и правилами результата конкретной ревизии.
	SlotConstraints SemanticSlot = "CONSTRAINTS"
	// SlotCapabilities carries only the computed effective capability intersection and cannot be
	// overridden by snapshot semantic values.
	// SlotCapabilities содержит только вычисленное пересечение effective capabilities и не
	// переопределяется семантическими значениями снимка.
	SlotCapabilities SemanticSlot = "EFFECTIVE_CAPABILITIES"
	// SlotFiles carries captured file descriptors, workspace metadata and the platform
	// result-directory publication guidance.
	// SlotFiles содержит захваченные дескрипторы файлов, метаданные workspace и правила платформы
	// публикации в каталог результатов.
	SlotFiles SemanticSlot = "FILES"
	// SlotTools carries JSON tool descriptors from the pinned runtime environment without inventing
	// executable grants.
	// SlotTools содержит JSON-дескрипторы инструментов закреплённого runtime-окружения без создания
	// исполняемых grants.
	SlotTools SemanticSlot = "TOOLS"
	// SlotIntegrations carries canonical JSON integration context already supplied by the immutable
	// owner snapshot.
	// SlotIntegrations содержит канонический JSON-контекст интеграций, уже предоставленный
	// immutable-снимком владельца.
	SlotIntegrations SemanticSlot = "INTEGRATIONS"
	// SlotRuntimeChanges carries the captured continuation context and is required only for
	// session-continuation targets.
	// SlotRuntimeChanges содержит захваченный контекст продолжения и обязателен только для целей
	// продолжения сессии.
	SlotRuntimeChanges SemanticSlot = "RUNTIME_CHANGES"
)

// semanticOrder fixes closed slot membership and append order for mandatory platform sections not
// explicitly executed by a user template.
// semanticOrder фиксирует закрытый набор слотов и порядок добавления обязательных секций
// платформы, явно не выполненных пользовательским шаблоном.
var semanticOrder = []SemanticSlot{SlotWorkflow, SlotStage, SlotPurpose, SlotExpectedResult, SlotInput,
	SlotConstraints, SlotCapabilities, SlotFiles, SlotTools, SlotIntegrations, SlotRuntimeChanges}

// SlotProvenance records each inserted slot, whether insertion came from the user template or
// platform append and its one-based actual insertion order.
// SlotProvenance записывает каждый вставленный слот, источник вставки из пользовательского шаблона
// либо добавления платформы и фактический порядок от единицы.
type SlotProvenance struct {
	Slot     SemanticSlot `json:"slot"`
	Source   string       `json:"source"`
	Position int32        `json:"position"`
}

// Section stores one user or platform section with optional template lineage or slot identity;
// safe projections replace content while preserving this provenance.
// Section хранит одну секцию пользователя либо платформы с необязательными происхождением шаблона
// или identity слота; безопасная проекция скрывает содержимое, сохраняя происхождение.
type Section struct {
	UserKind       string       `json:"userKind,omitempty"`
	TemplateRef    string       `json:"templateRef,omitempty"`
	TemplateDigest string       `json:"templateDigest,omitempty"`
	Source         string       `json:"source"`
	Slot           SemanticSlot `json:"slot,omitempty"`
	Content        string       `json:"content"`
}

// semanticEnvelope encodes service revision, locale and ordered sections as the bounded JSON
// prompt instead of concatenating user-controlled closing tags.
// semanticEnvelope кодирует service revision, локаль и упорядоченные секции в ограниченный
// JSON-prompt вместо склеивания с закрывающими тегами пользователя.
type semanticEnvelope struct {
	Revision string    `json:"revision"`
	Locale   string    `json:"locale"`
	Sections []Section `json:"sections"`
}

// validateSlot accepts only a registered semantic slot name and returns no text during validation;
// runtime insertion is installed separately.
// validateSlot принимает только зарегистрированное имя семантического слота и не возвращает текст
// при валидации; runtime-вставка назначается отдельно.
func validateSlot(name string) (string, error) {
	if !slices.Contains(semanticOrder, SemanticSlot(name)) {
		return "", ErrInvalid
	}
	return "", nil
}

// requiredSlots returns mandatory slots in canonical order, adding workflow context only for
// workflow stages and runtime changes only for continuation.
// requiredSlots возвращает обязательные слоты в каноническом порядке, добавляя workflow-контекст
// только стадиям workflow и runtime-изменения только продолжению.
func requiredSlots(kind string) []SemanticSlot {
	result := make([]SemanticSlot, 0, len(semanticOrder))
	for _, slot := range semanticOrder {
		if (slot == SlotWorkflow || slot == SlotStage || slot == SlotExpectedResult) && kind != TargetWorkflowStage {
			continue
		}
		if slot == SlotRuntimeChanges && kind != TargetSessionContinuation {
			continue
		}
		result = append(result, slot)
	}
	return result
}

// materializeSemantic validates pinned revisions and single-pass templates, computes authority
// intersections and ordered safe/full sections and digests; unavailable referenced context
// withholds full prompt and executable digest.
// materializeSemantic проверяет закреплённые ревизии и однопроходные шаблоны, вычисляет
// пересечения полномочий, упорядоченные скрытые и полные секции и дайджесты; недоступный
// использованный контекст исключает полный prompt и исполняемый дайджест.
func materializeSemantic(text string, snapshot Snapshot) (Materialization, error) {
	invalid := func(code, message string) (Materialization, error) {
		return Materialization{Diagnostics: []Diagnostic{{Severity: "ERROR", Code: code, Message: message, Line: 1, Column: 1}}}, ErrInvalid
	}
	if (snapshot.ServiceTemplateRevision != ServiceTemplateRevision && snapshot.ServiceTemplateRevision != pinnedServiceTemplateV2) || !validTargetKind(snapshot.TargetKind) ||
		snapshot.TargetRef == "" || snapshot.TemplateRef == "" || !validDigest(snapshot.TemplateDigest) {
		return invalid("PROMPT_SNAPSHOT_INVALID", "Prompt snapshot is incomplete")
	}
	locale := snapshot.Locale
	if locale == "" {
		locale = "en"
	}
	if locale != "en" && locale != "ru" {
		return invalid("PROMPT_LOCALE_INVALID", "Prompt locale is unsupported")
	}
	if diagnostics := Validate(text, Catalog()); len(diagnostics) != 0 {
		return Materialization{Diagnostics: diagnostics}, ErrInvalid
	}
	// Одинаковое представление до и после durable JSON readback: typed nil map
	// не должна превращаться из пустого object в null при повторном renderer.
	rawStructured, encodeErr := json.Marshal(snapshot.StructuredVariables)
	var structured map[string]any
	if encodeErr != nil || json.Unmarshal(rawStructured, &structured) != nil {
		return invalid("PROMPT_SNAPSHOT_INVALID", "Prompt snapshot is incomplete")
	}
	data := canonicalTemplateData(structured)
	variables := copyVariables(snapshot.Variables)
	variables["project.ref"], variables["run.ref"], variables["session.ref"], variables["target.ref"] = snapshot.ProjectRef, snapshot.RunRef, snapshot.SessionRef, snapshot.TargetRef
	for name, value := range variables {
		setNestedTemplateValue(data, name, value)
	}
	if snapshot.TargetKind == TargetWorkflowStage && (snapshot.StagePurposeTemplate != "" || snapshot.StageExpectedResultTemplate != "") {
		allowed := Catalog()
		delete(allowed, "step.purpose")
		delete(allowed, "step.expected_result")
		for _, field := range []struct{ key, text string }{
			{"step.purpose", snapshot.StagePurposeTemplate},
			{"step.expected_result", snapshot.StageExpectedResultTemplate},
		} {
			// Purpose и expected result независимы и optional в Workflow contract.
			// Отсутствующее поле сохраняет канонический пустой slot и не является
			// попыткой опубликовать пустой пользовательский шаблон.
			if field.text == "" {
				continue
			}
			if len(Validate(field.text, allowed)) != 0 {
				return invalid("PROMPT_STAGE_TEMPLATE_INVALID", "Workflow stage template is invalid")
			}
			parsed, err := parseTemplate(field.text)
			if err != nil {
				return invalid("PROMPT_STAGE_TEMPLATE_INVALID", "Workflow stage template is invalid")
			}
			slots, _ := templateSlots(parsed)
			if len(slots) != 0 {
				return invalid("PROMPT_STAGE_TEMPLATE_INVALID", "Workflow stage fields cannot contain semantic slots")
			}
			value, err := executeTemplate(parsed, data)
			if err != nil {
				return invalid("PROMPT_STAGE_TEMPLATE_INVALID", "Workflow stage template is invalid")
			}
			setNestedTemplateValue(data, field.key, value)
		}
	}
	effective := Intersection(snapshot.UserCapabilities, Union(snapshot.AgentCapabilities, snapshot.ConnectionCapabilities), snapshot.WorkflowCapabilities, snapshot.HumanGateCapabilities)
	required := requiredSlots(snapshot.TargetKind)
	core, err := renderAssistantCore(snapshot, data)
	if err != nil {
		return invalid("PROMPT_ASSISTANT_CORE_INVALID", "Platform assistant core is invalid")
	}
	values := semanticValues(snapshot, data, effective, core)
	if _, fresh := snapshot.Variables["runtime.policy"]; !fresh && snapshot.StagePurposeTemplate != "" {
		values[SlotPurpose] = data["step"].(map[string]any)["purpose"].(string)
	}
	if snapshot.StageExpectedResultTemplate != "" {
		values[SlotExpectedResult] = data["step"].(map[string]any)["expected_result"].(string)
	}
	for slot := range snapshot.SemanticValues {
		if !slices.Contains(required, slot) || slot == SlotCapabilities {
			return invalid("PROMPT_SLOT_UNAVAILABLE", "Prompt slot is unavailable in this context")
		}
	}
	parsed, err := parseTemplate(text)
	if err != nil {
		return invalid("PROMPT_TEMPLATE_SYNTAX_INVALID", "Prompt template syntax is invalid")
	}
	used := make(map[SemanticSlot]bool)
	provenance := make([]SlotProvenance, 0, len(required))
	var output boundedPromptBuffer
	sections := make([]Section, 0, len(required)+1)
	userOffset := 0
	var activeUserKind, activeTemplateRef, activeTemplateDigest string
	flushUser := func() {
		if output.Len() > userOffset {
			sections = append(sections, Section{Source: "USER_TEMPLATE", Content: output.String()[userOffset:], UserKind: activeUserKind, TemplateRef: activeTemplateRef, TemplateDigest: activeTemplateDigest})
			userOffset = output.Len()
		}
	}
	insertSlot := func(name string) (string, error) {
		slot := SemanticSlot(name)
		if !slices.Contains(required, slot) {
			return "", ErrInvalid
		}
		if used[slot] {
			return "", nil
		}
		used[slot] = true
		provenance = append(provenance, SlotProvenance{Slot: slot, Source: "USER_TEMPLATE", Position: int32(len(provenance) + 1)})
		// AST допускает slot только как самостоятельное действие: flush точно
		// сохраняет положение, не смешивая platform value с пользовательским текстом.
		flushUser()
		sections = append(sections, Section{Source: "PLATFORM", Slot: slot, Content: values[slot]})
		return "", nil
	}
	slotFunctions := template.FuncMap{"slot": insertSlot, "task_message": func() (string, error) { return insertSlot(string(SlotPurpose)) }}
	parsed.Funcs(slotFunctions)
	if analyzeTemplate(parsed, Catalog(), data).unknown != "" {
		return invalid("PROMPT_TEMPLATE_EXECUTION_INVALID", "Prompt template exceeds its execution budget")
	}
	if err := parsed.Execute(&output, data); err != nil {
		return invalid("PROMPT_TEMPLATE_EXECUTION_INVALID", "Prompt template cannot be executed with this snapshot")
	}
	flushUser()
	if len(snapshot.ExtraTemplates) > 2 {
		return invalid("PROMPT_SNAPSHOT_INVALID", "Prompt snapshot is incomplete")
	}
	seenKinds := map[string]bool{}
	for _, extra := range snapshot.ExtraTemplates {
		if extra.Kind == "WORKFLOW_CONTEXT" && snapshot.TargetKind != TargetWorkflowStage {
			return invalid("PROMPT_SNAPSHOT_INVALID", "Prompt snapshot is incomplete")
		}
		if (extra.Kind != "WORKFLOW_CONTEXT" && extra.Kind != "AUTOMATION_TASK") || seenKinds[extra.Kind] || extra.Ref == "" || !validDigest(extra.Digest) || len(extra.Content) > 100000 {
			return invalid("PROMPT_SNAPSHOT_INVALID", "Prompt snapshot is incomplete")
		}
		seenKinds[extra.Kind] = true
		digest := sha256.Sum256([]byte(extra.Content))
		if hex.EncodeToString(digest[:]) != extra.Digest || len(Validate(extra.Content, Catalog())) != 0 {
			return invalid("PROMPT_SNAPSHOT_INVALID", "Prompt snapshot is incomplete")
		}
		if extra.Rendered != nil {
			renderedDigest := sha256.Sum256([]byte(extra.Rendered.Content))
			if extra.Kind != "AUTOMATION_TASK" || extra.Rendered.Content == "" || len(extra.Rendered.Content) > 65536 || extra.Rendered.Digest != hex.EncodeToString(renderedDigest[:]) {
				return invalid("PROMPT_SNAPSHOT_INVALID", "Prompt snapshot is incomplete")
			}
			sections = append(sections, Section{Source: "USER_TEMPLATE", UserKind: extra.Kind, TemplateRef: extra.Ref, TemplateDigest: extra.Digest, Content: extra.Rendered.Content})
			continue
		}
		extraParsed, err := parseTemplate(extra.Content)
		if err != nil {
			return invalid("PROMPT_TEMPLATE_SYNTAX_INVALID", "Prompt template syntax is invalid")
		}
		activeUserKind, activeTemplateRef, activeTemplateDigest = extra.Kind, extra.Ref, extra.Digest
		extraParsed.Funcs(slotFunctions)
		if analyzeTemplate(extraParsed, Catalog(), data).unknown != "" {
			return invalid("PROMPT_TEMPLATE_EXECUTION_INVALID", "Prompt template exceeds its execution budget")
		}
		if err := extraParsed.Execute(&output, data); err != nil {
			return invalid("PROMPT_TEMPLATE_EXECUTION_INVALID", "Prompt template cannot be executed with this snapshot")
		}
		flushUser()
	}
	// Повторное выполнение с замаскированными значениями меняет условия веток.
	// Projection сохраняет фактический состав, а пользовательский текст скрывает
	// целиком до отдельной проверки permission на полный материализованный текст.
	for _, slot := range required {
		if !used[slot] {
			sections = append(sections, Section{Source: "PLATFORM", Slot: slot, Content: values[slot]})
			provenance = append(provenance, SlotProvenance{Slot: slot, Source: "PLATFORM", Position: int32(len(provenance) + 1)})
		}
	}
	safeSections := make([]Section, 0, len(sections))
	for _, section := range sections {
		content := "[USER_TEMPLATE]"
		if section.Source == "PLATFORM" {
			content = "[" + string(section.Slot) + "]"
		}
		section.Content = content
		safeSections = append(safeSections, section)
	}
	encoded, err := json.Marshal(semanticEnvelope{Revision: snapshot.ServiceTemplateRevision, Locale: locale, Sections: sections})
	if err != nil || len(encoded) > 256<<10 {
		return invalid("PROMPT_MATERIALIZATION_TOO_LARGE", "Materialized prompt exceeds the size limit")
	}
	safeEncoded, err := json.Marshal(semanticEnvelope{Revision: snapshot.ServiceTemplateRevision, Locale: locale, Sections: safeSections})
	if err != nil || len(safeEncoded) > 256<<10 {
		return invalid("PROMPT_MATERIALIZATION_TOO_LARGE", "Materialized prompt exceeds the size limit")
	}
	serviceDigest := semanticDigest(struct {
		Revision, Locale, Kind string
		Slots                  []SemanticSlot
	}{snapshot.ServiceTemplateRevision, locale, snapshot.TargetKind, required})
	variableDigest := semanticDigest(struct {
		AssistantCore *entity.PromptAssistantCore `json:",omitempty"`
		Data          map[string]any
		Values        map[SemanticSlot]string
		Effective     []string
	}{snapshot.AssistantCore, data, values, effective})
	digest := semanticDigest(struct {
		Snapshot                     Snapshot
		Service, Variables, Rendered string
	}{snapshot, serviceDigest, variableDigest, string(encoded)})
	if serviceDigest == "" || variableDigest == "" || digest == "" {
		return invalid("PROMPT_SNAPSHOT_INVALID", "Prompt snapshot is incomplete")
	}
	result := Materialization{Complete: true, Prompt: string(encoded), SafePrompt: string(safeEncoded), Digest: digest,
		TemplateRef: snapshot.TemplateRef, TemplateDigest: snapshot.TemplateDigest, EffectiveCapabilities: effective,
		ServiceTemplateRevision: snapshot.ServiceTemplateRevision, ServiceTemplateDigest: serviceDigest, VariableSnapshotDigest: variableDigest,
		Locale: locale, Slots: provenance, Sections: safeSections, FullSections: sections}
	if snapshot.TargetKind == TargetSessionContinuation && snapshot.SessionContinuation != "" {
		var diff RuntimeDiff
		decoder := json.NewDecoder(strings.NewReader(snapshot.SessionContinuation))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&diff) != nil || decoder.Decode(new(any)) != io.EOF || ValidateRuntimeDiff(diff) != nil {
			return invalid("PROMPT_SNAPSHOT_INVALID", "Prompt snapshot is incomplete")
		}
		result.RuntimeDiff = &diff
	}
	references := templateVariableReferences(parsed)
	if snapshot.AssistantCore != nil {
		// Тот же validated catalog и single-pass renderer; mandatory context
		// базы не превращается в optional только потому, что owner его не читает.
		coreTemplate, err := parseTemplate(snapshot.AssistantCore.Content)
		if err != nil {
			return invalid("PROMPT_ASSISTANT_CORE_INVALID", "Platform assistant core is invalid")
		}
		references = append(references, templateVariableReferences(coreTemplate)...)
	}
	for _, extra := range snapshot.ExtraTemplates {
		if template, err := parseTemplate(extra.Content); err == nil {
			references = append(references, templateVariableReferences(template)...)
		}
	}
	for _, text := range []string{snapshot.StagePurposeTemplate, snapshot.StageExpectedResultTemplate} {
		if text != "" {
			parsed, err := parseTemplate(text)
			if err == nil {
				references = append(references, templateVariableReferences(parsed)...)
			}
		}
	}
	slices.Sort(references)
	references = slices.Compact(references)
	unavailableNames := make([]string, 0, len(snapshot.UnavailableVariables))
	for name := range snapshot.UnavailableVariables {
		unavailableNames = append(unavailableNames, name)
	}
	slices.Sort(unavailableNames)
	for _, name := range references {
		for _, unavailable := range unavailableNames {
			reason := snapshot.UnavailableVariables[unavailable]
			if name == unavailable || strings.HasPrefix(unavailable, name+".") {
				result.Diagnostics = append(result.Diagnostics, Diagnostic{Severity: "ERROR", Code: reason, Message: "Prompt variable requires an available runtime context", Line: 1, Column: 1, VariableName: name})
				break
			}
		}
	}
	if len(result.Diagnostics) > 0 {
		result.Complete = false
	}
	if snapshot.UnavailableVariables["input.files"] == "PERMISSION_REQUIRED" {
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Severity: "ERROR", Code: "PERMISSION_REQUIRED", Message: "Selected file context requires read permission", VariableName: "input.files"})
		result.Complete = false
	}
	if !result.Complete {
		result.Prompt = ""
		result.Digest = ""
		result.FullSections = nil
	}
	return result, nil
}

// templateSlots allows slot calls only as standalone literal action insertions, rejecting
// condition, assignment and pipeline uses that do not prove value insertion.
// templateSlots разрешает slot только отдельной вставкой action с литералом, отклоняя условия,
// присваивания и pipelines, не доказывающие вставку значения.
func templateSlots(parsed *template.Template) ([]SemanticSlot, bool) {
	var slots []SemanticSlot
	var task *parse.ActionNode
	for _, node := range parsed.Tree.Root.Nodes {
		if action, ok := node.(*parse.ActionNode); ok && taskMessageAction(action) {
			if task != nil {
				return nil, false
			}
			task = action
		}
	}
	var visit func(parse.Node) bool
	visit = func(node parse.Node) bool {
		if node == nil || (reflect.ValueOf(node).Kind() == reflect.Pointer && reflect.ValueOf(node).IsNil()) {
			return true
		}
		switch current := node.(type) {
		case *parse.ListNode:
			for _, child := range current.Nodes {
				if !visit(child) {
					return false
				}
			}
		case *parse.ActionNode:
			if current == task {
				slots = append(slots, SlotPurpose)
				return true
			}
			if len(current.Pipe.Decl) == 0 && len(current.Pipe.Cmds) == 1 {
				args := current.Pipe.Cmds[0].Args
				if len(args) == 2 {
					function, ok := args[0].(*parse.IdentifierNode)
					name, literal := args[1].(*parse.StringNode)
					if ok && function.Ident == "slot" && literal {
						if _, err := validateSlot(name.Text); err != nil {
							return false
						}
						slots = append(slots, SemanticSlot(name.Text))
						return true
					}
				}
			}
			return visit(current.Pipe)
		case *parse.IfNode:
			return visit(current.Pipe) && visit(current.List) && visit(current.ElseList)
		case *parse.RangeNode:
			return visit(current.Pipe) && visit(current.List) && visit(current.ElseList)
		case *parse.WithNode:
			return visit(current.Pipe) && visit(current.List) && visit(current.ElseList)
		case *parse.PipeNode:
			for _, command := range current.Cmds {
				if !visit(command) {
					return false
				}
			}
		case *parse.CommandNode:
			for _, argument := range current.Args {
				if !visit(argument) {
					return false
				}
			}
		case *parse.IdentifierNode:
			return current.Ident != "slot" && current.Ident != "task_message"
		}
		return true
	}
	valid := true
	for _, defined := range parsed.Templates() {
		valid = visit(defined.Tree.Root) && valid
	}
	if task != nil {
		count := 0
		for _, slot := range slots {
			if slot == SlotPurpose {
				count++
			}
		}
		valid = valid && count == 1 && !slices.Contains(templateVariableReferences(parsed), "task")
	}
	return slots, valid
}

// taskMessageAction recognizes a direct insertion without pipeline transformations or binding.
// taskMessageAction распознаёт прямую вставку без преобразований или присваивания.
func taskMessageAction(action *parse.ActionNode) bool {
	pipe := action.Pipe
	if len(pipe.Decl) != 0 || len(pipe.Cmds) != 1 || len(pipe.Cmds[0].Args) != 1 {
		return false
	}
	id, ok := pipe.Cmds[0].Args[0].(*parse.IdentifierNode)
	return ok && id.Ident == "task_message"
}

// HasTaskMessage requires one unconditional first-message insertion on new instruction revisions.
// HasTaskMessage требует одну безусловную вставку первого сообщения в новых редакциях инструкций.
func HasTaskMessage(text string) bool {
	if len(text) > 100000 {
		return false
	}
	parsed, err := parseTemplate(text)
	if err != nil {
		return false
	}
	if _, valid := templateSlots(parsed); !valid {
		return false
	}
	for _, node := range parsed.Tree.Root.Nodes {
		if action, ok := node.(*parse.ActionNode); ok && taskMessageAction(action) {
			return true
		}
	}
	return false
}

// semanticDigest returns lowercase SHA-256 of JSON-encoded materialization data, returning an
// empty string if the data cannot be encoded.
// semanticDigest возвращает lowercase SHA-256 JSON-кодированных данных материализации либо пустую
// строку при невозможности кодирования.
func semanticDigest(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// ProjectInputValues removes only a duplicate of the scheduled task from the platform input.
// The flag indicates a projected copy. Otherwise the original input is returned untouched.
// ProjectInputValues исключает из служебного ввода только повтор задания по расписанию.
// Флаг отмечает созданную копию. Иначе возвращается исходный ввод без изменений.
func ProjectInputValues(variables map[string]string, input any) (any, bool) {
	values, _ := input.(map[string]any)
	automation, _ := values["automation"].(map[string]any)
	text, ok := automation["text"].(string)
	if variables["automation.ref"] == "" || !ok || text != variables["automation.task"] {
		return input, false
	}
	projected := maps.Clone(values)
	metadata := maps.Clone(automation)
	delete(metadata, "text")
	projected["automation"] = metadata
	return projected, true
}

// semanticValues projects data and published owner text. The presence of runtime.policy
// distinguishes new v3 inputs from stored snapshots that need byte-exact historical rendering.
// semanticValues выводит данные и опубликованный текст. Наличие runtime.policy отличает
// новые входы v3 от сохранённых снимков, требующих побайтового воспроизведения.
func semanticValues(snapshot Snapshot, data map[string]any, effective []string, core string) map[SemanticSlot]string {
	encode := func(value any) string { encoded, _ := json.Marshal(value); return string(encoded) }
	workflow, _ := data["workflow"].(map[string]any)
	input, _ := data["input"].(map[string]any)
	runtime, _ := data["runtime"].(map[string]any)
	environment, _ := runtime["environment"].(map[string]any)
	files := make(map[string]any)
	for _, name := range []string{"input", "session", "run", "workflow", "project", "gate"} {
		scope, _ := data[name].(map[string]any)
		files[name] = map[string]any{"files": scope["files"], "files_count": scope["files_count"], "files_dir": scope["files_dir"], "manifest_path": scope["manifest_path"]}
	}
	// Старые immutable snapshots без descriptor сохраняют прежний FILES.
	if workspace, ok := input["workspace"].(map[string]any); ok {
		files["workspace"] = workspace
	}
	if _, fresh := snapshot.Variables["runtime.policy"]; fresh {
		files["result"] = map[string]any{"directory": "/workspace/.kodex/outbox"}
	} else {
		resultInstruction := "Place every file requested as a user-visible result directly in this directory. Use the requested file name. Keep scratch files outside this directory."
		if snapshot.Locale == "ru" {
			resultInstruction = "Помещай каждый запрошенный пользователем файл результата прямо в этот каталог. Используй запрошенное имя файла. Черновые файлы храни вне этого каталога."
		}
		if snapshot.ServiceTemplateRevision == ServiceTemplateRevision {
			if snapshot.Locale == "ru" {
				resultInstruction += " Промежуточные архивы GZIP, TAR и ZIP, копии репозитория и материалы сборки храни вне этого каталога. Доказательства контрактов публикуй отдельными текстовыми файлами UTF-8 или валидным JSON, не сжатыми архивами. Публикуются только допущенные форматы результата; если запрошенный формат не поддерживается, сообщи об ограничении, не подменяя формат и не объявляя файл опубликованным. Один финальный ответ не подтверждает публикацию артефактов."
			} else {
				resultInstruction += " Keep intermediate GZIP, TAR and ZIP archives, repository copies and generated build evidence outside this directory. Publish contract evidence as individual UTF-8 text files or valid JSON, not compressed archives. Only admitted result formats can be published; if a requested format is unsupported, report that restriction without changing the requested format or claiming publication. A final message alone does not confirm artifact publication."
			}
		}
		resultFiles := map[string]any{"directory": "/workspace/.kodex/outbox", "instruction": resultInstruction}
		if snapshot.ServiceTemplateRevision == ServiceTemplateRevision {
			resultFiles["instruction_revision"] = "runtime-result-guidance-v1"
		}
		files["result"] = resultFiles
	}
	workflowContext := map[string]any{"ref": workflow["ref"], "name": workflow["name"], "purpose": workflow["purpose"]}
	if _, fresh := snapshot.Variables["runtime.policy"]; fresh && snapshot.StagePurposeTemplate != "" {
		step, _ := data["step"].(map[string]any)
		workflowContext["stagePurpose"] = step["purpose"]
	}
	if publication, ok := workflow["publication"]; ok {
		workflowContext["publication"] = publication
	}
	values := map[SemanticSlot]string{
		SlotWorkflow: encode(workflowContext), SlotStage: snapshot.WorkflowStage,
		SlotPurpose: snapshot.Variables["task"], SlotExpectedResult: snapshot.Variables["step.expected_result"],
		SlotInput: encode(input["values"]), SlotConstraints: "Only the effective capabilities and provided resources are available.",
		SlotCapabilities: strings.Join(effective, "\n"), SlotFiles: encode(files),
		SlotTools: encode(environment["tools"]), SlotIntegrations: encode(data["integrations"]), SlotRuntimeChanges: snapshot.SessionContinuation,
	}
	for slot, value := range snapshot.SemanticValues {
		if slot != SlotCapabilities {
			values[slot] = value
		}
	}
	// Новый снимок содержит только структурные данные и опубликованный текст.
	// Для исторических снимков сохраняем побайтовое воспроизведение старых правил.
	if _, fresh := snapshot.Variables["runtime.policy"]; fresh {
		// В уведомлении об исходе уже есть очищенный ввод вместе с решением.
		// Повторная проекция расписания потеряла бы квитанцию.
		if snapshot.TargetKind != TargetSessionContinuation || snapshot.SemanticValues[SlotInput] == "" {
			if projected, changed := ProjectInputValues(snapshot.Variables, input["values"]); changed {
				values[SlotInput] = encode(projected)
			}
		}
		values[SlotConstraints] = snapshot.SemanticValues[SlotConstraints]
		if core != "" {
			values[SlotConstraints] = strings.TrimPrefix(values[SlotConstraints]+"\n"+core, "\n")
		}
		return values
	}
	if snapshot.Locale == "ru" {
		values[SlotConstraints] = "Доступны только эффективные возможности и предоставленные ресурсы."
	}
	if snapshot.ServiceTemplateRevision == ServiceTemplateRevision {
		values[SlotConstraints] = "Only the effective capabilities and provided resources are available."
		if snapshot.Locale == "ru" {
			values[SlotConstraints] = "Доступны только эффективные возможности и предоставленные ресурсы."
		}
		if owner, present := snapshot.SemanticValues[SlotConstraints]; present && owner != "" && owner != values[SlotConstraints] {
			values[SlotConstraints] += "\n\n" + owner
		}
		if core != "" {
			values[SlotConstraints] += "\n\n" + core
		}
		values[SlotConstraints] += "\n\n" + unexpectedOutcomeConstraints(snapshot.Locale)
	}
	return values
}

// PrepareInstructions makes the implicit task position explicit in new plain instruction drafts.
// Ambiguous legacy expressions require an edit and immutable versions are never rewritten.
// PrepareInstructions явно задаёт положение задания в новых черновиках простых инструкций.
// Неоднозначные выражения требуют правки, неизменяемые версии не перезаписываются.
func PrepareInstructions(text string) string {
	if len(text) > 100000 {
		return text
	}
	parsed, err := parseTemplate(text)
	if err != nil {
		return text
	}
	slots, ok := templateSlots(parsed)
	if !ok || slices.Contains(slots, SlotPurpose) || slices.Contains(templateVariableReferences(parsed), "task") {
		return text
	}
	return text + "\n\n{{task_message}}"
}
