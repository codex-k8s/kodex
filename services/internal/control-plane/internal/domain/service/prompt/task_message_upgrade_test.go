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
