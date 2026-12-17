package prompt

import (
	"strings"
	"testing"
)

// TestUpgradeTaskMessage verifies source preservation, idempotency, and literal task materialization.
// TestUpgradeTaskMessage проверяет сохранность текста, идемпотентность и буквальную вставку задания.
func TestUpgradeTaskMessage(t *testing.T) {
	for source, want := range map[string]string{
		"Сотрудник {{.agent.name}}":              "Сотрудник {{.agent.name}}\n\n{{task_message}}",
		"Задача {{.task}}.":                      "Задача {{task_message}}.",
		"До {{-  slot  \"PURPOSE\"  -}} после":   "До {{-  task_message  -}} после",
		"{{/* {{.task}} */}} {{slot `PURPOSE`}}": "{{/* {{.task}} */}} {{task_message}}",
	} {
		got, changed := UpgradeTaskMessage(source)
		if !changed || got != want {
			t.Fatalf("unexpected task conversion %q -> %q", source, got)
		}
		if repeated, again := UpgradeTaskMessage(got); again || repeated != got {
			t.Fatal("upgraded task was changed a second time")
		}
		snapshot := semanticFixture()
		snapshot.TargetKind = TargetAgent
		snapshot.Variables["task"] = "{{.project.name}}"
		result, err := Materialize(got, snapshot)
		if err != nil || strings.Count(result.Prompt, snapshot.Variables["task"]) != 1 {
			t.Fatal("task was lost, expanded or duplicated")
		}
	}
}

// TestUpgradeTaskMessageRejectsAmbiguity leaves noncanonical and oversized sources to the editor.
// TestUpgradeTaskMessageRejectsAmbiguity оставляет неоднозначные и слишком большие исходники редактору.
func TestUpgradeTaskMessageRejectsAmbiguity(t *testing.T) {
	for _, source := range []string{"", "{{task_message}}", "{{if true}}{{.task}}{{end}}",
		"{{.task}}{{.task}}", `{{slot "PURPOSE"}}{{.task}}`, `{{printf "%s" .task}}`,
		"{{.unknown}}", "{{", "{{if true}}{{task_message}}{{end}}", strings.Repeat("x", 99999)} {
		if got, changed := UpgradeTaskMessage(source); changed || got != source {
			t.Fatal("ambiguous task was changed")
		}
	}
}

// TestFirstMessageTemplateProjectsOnlyAnUnambiguousTask compares a fresh projection against
// historical replay. It keeps both the digest of the published source and literal user text.
// TestFirstMessageTemplateProjectsOnlyAnUnambiguousTask сравнивает новый шаблон с повторным
// чтением истории. Сохраняет хеш опубликованного источника и буквальный текст задания.
func TestFirstMessageTemplateProjectsOnlyAnUnambiguousTask(t *testing.T) {
	const source = "Before {{ .task }} after"
	const task = "{{.project.name}}"
	snapshot := semanticFixture()
	snapshot.TargetKind = TargetAgent
	snapshot.Variables["task"] = task
	original, err := Materialize(source, snapshot)
	if err != nil || !original.Complete {
		t.Fatal("cannot read original snapshot")
	}
	projected, err := FirstMessageTemplate(source)
	if err != nil || projected != "Before {{ task_message }} after" {
		t.Fatal("missing single task projection", err)
	}
	fresh, err := Materialize(projected, snapshot)
	if err != nil || !fresh.Complete || fresh.TemplateRef != original.TemplateRef || fresh.TemplateDigest != original.TemplateDigest ||
		strings.Count(fresh.Prompt, task) != 1 || len(fresh.FullSections) < 3 || fresh.FullSections[1].Slot != SlotPurpose || fresh.FullSections[1].Content != task {
		t.Fatal("fresh projection lost the source pin or changed the task")
	}
	history, err := Materialize(source, snapshot)
	if err != nil || history.Prompt != original.Prompt || history.Digest != original.Digest {
		t.Fatal("historical projection changed")
	}
	for _, input := range []string{"{{.task}}{{.task}}", "{{if true}}{{.task}}{{end}}", "{{.task | print}}", "{{task_message}}{{.task}}", "{{.task"} {
		if got, err := FirstMessageTemplate(input); got != "" || err == nil {
			t.Error("ambiguous task was accepted")
		}
	}
	for _, input := range []string{projected, "{{/* .task */}}", "literal .task", "{{task_message}}", "plain template"} {
		if got, err := FirstMessageTemplate(input); got != input || err != nil {
			t.Error("unrelated source was changed")
		}
	}
}
