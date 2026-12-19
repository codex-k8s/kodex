package prompt

import (
	"slices"
	"strings"
)

// MaterializeEditorPreview renders only the supplied draft with public agent metadata and fixed
// examples. The regular materializer supplies validation, limits and template semantics. Private
// values, extra templates, files and capabilities from the owner snapshot are outside this projection.
// MaterializeEditorPreview обрабатывает черновик с открытыми сведениями и примерами.
// Штатный рендер проверяет синтаксис и размер без подстановки закрытых данных, файлов и прав.
func MaterializeEditorPreview(text string, owner Snapshot) (Materialization, error) {
	preview := Snapshot{
		TargetKind: owner.TargetKind, TargetRef: owner.TargetRef, ProjectRef: owner.ProjectRef,
		TemplateRef: owner.TemplateRef, TemplateDigest: owner.TemplateDigest,
		ServiceTemplateRevision: owner.ServiceTemplateRevision, Locale: owner.Locale, ContextPin: owner.ContextPin,
		Variables: make(map[string]string), UnavailableVariables: make(map[string]string),
	}
	if preview.ServiceTemplateRevision == "" {
		preview.ServiceTemplateRevision = ServiceTemplateRevision
	}
	for name := range Catalog() {
		preview.UnavailableVariables[name] = "RUNTIME_CONTEXT_REQUIRED"
	}
	for name, reason := range owner.UnavailableVariables {
		preview.UnavailableVariables[name] = reason
	}
	for _, name := range []string{"agent.ref", "agent.name", "agent.purpose", "agent.description", "user.locale", "installation.locale", "project.locale", "project.ref", "project.name",
		"organization.ref", "organization.name", "user.ref", "user.name", "target.ref"} {
		if owner.UnavailableVariables[name] == "" {
			preview.Variables[name] = owner.Variables[name]
			delete(preview.UnavailableVariables, name)
		}
	}

	language := editorLanguage(preview.Variables["user.locale"], owner.Locale)
	task, automation, message := "Example task", "Example automation", "Example input"
	if strings.HasPrefix(language, "ru") {
		task, automation, message = "Пример задачи", "Пример автоматизации", "Пример входных данных"
	}
	examples := map[string]string{
		"runtime.policy":          `{"managed_workspace":false,"resources":{"cpu_limit_milli":500,"memory_limit_mib":1024},"web_access":{"mode":"NONE"}}`,
		"runtime.environment.ref": "environment_example", "runtime.environment.image.reference": "image.example/worker",
		"runtime.delegator": "", "workflow.ref": "", "workflow.name": "", "workflow.purpose": "", "step.key": "", "step.name": "",
		"runtime.employee_template": EmployeeTemplate(language),
		"task":                      task, "turn.ref": "trn_example", "node.ref": "nod_example",
		"automation.ref": "sch_example", "automation.name": automation, "automation.task": task,
		"automation.scheduled_at": "2030-01-15T10:00:00Z", "automation.timezone": "UTC", "automation.revision": "schrev_example",
	}
	supplied := make(map[string]bool)
	canExample := func(name string) bool {
		reason := owner.UnavailableVariables[name]
		if reason != "" && reason != "RUNTIME_CONTEXT_REQUIRED" {
			return false
		}
		delete(preview.UnavailableVariables, name)
		supplied[name] = true
		return true
	}
	for name, value := range examples {
		if canExample(name) {
			preview.Variables[name] = value
		}
	}
	if canExample("run.ref") {
		preview.RunRef = "run_example"
	}
	if canExample("session.ref") {
		preview.SessionRef = "ses_example"
	}
	if canExample("input.values") {
		preview.StructuredVariables = map[string]any{
			"input": map[string]any{"values": map[string]any{"message": message, "count": 2, "enabled": true}},
		}
	}

	result, err := Materialize(text, preview)
	if err != nil {
		return result, err
	}
	// Системные данные отображаются отдельно. В первом сообщении отображаем
	// те же пользовательские секции и однократную вставку задания, что и runner.
	var rendered strings.Builder
	for _, section := range result.FullSections {
		if section.Source == "USER_TEMPLATE" || section.Slot == SlotPurpose && HasTaskMessage(text) {
			rendered.WriteString(section.Content)
		}
	}
	used := make(map[string]bool)
	for _, dependency := range result.Dependencies {
		if dependency.Path == "slot.PURPOSE" {
			dependency.Path = "task"
		}
		if supplied[dependency.Path] && !used[dependency.Path] {
			result.ExampleVariables = append(result.ExampleVariables, dependency.Path)
			used[dependency.Path] = true
		}
	}
	slices.Sort(result.ExampleVariables)
	result.EditorPreview = rendered.String()
	result.ContextPin = owner.ContextPin
	return result, nil
}
