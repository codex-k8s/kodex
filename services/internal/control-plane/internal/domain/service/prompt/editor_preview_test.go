package prompt

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestEditorPreviewUsesPublicValuesAndTypedExamples(t *testing.T) {
	text := "# {{ .agent.name }}\n{{ .run.ref }} · {{ .task }} · {{ range $key, $value := .input.values }}{{ $key }}={{ $value }};{{ end }}"
	owner := Snapshot{
		TargetKind: TargetAgent, TargetRef: "agt_example", ProjectRef: "prj_example",
		TemplateRef: "preview_example", TemplateDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(text))),
		Locale: "ru", ServiceTemplateRevision: ServiceTemplateRevision,
		Variables: map[string]string{
			"agent.name": "Реальный сотрудник", "run.ref": "run_hidden_value",
			"task": "hidden task", "tools.summary": "hidden authority details",
		},
		StructuredVariables: map[string]any{"input": map[string]any{"values": map[string]string{"secret": "hidden input"}}},
	}
	result, err := MaterializeEditorPreview(text, owner)
	if err != nil || !result.Complete {
		t.Fatalf("editor preview failed: %v, %v", err, result.Diagnostics)
	}
	for _, want := range []string{"# Реальный сотрудник", "run_example", "Пример задачи", "count=2", "enabled=true"} {
		if !strings.Contains(result.EditorPreview, want) {
			t.Fatalf("preview is missing %q: %q", want, result.EditorPreview)
		}
	}
	if strings.Contains(result.EditorPreview, "hidden") ||
		!slices.Equal(result.ExampleVariables, []string{"input.values", "run.ref", "task"}) {
		t.Fatalf("preview returned private content or wrong examples: %+v", result.ExampleVariables)
	}
}

// TestEditorPreviewLanguage keeps generated examples in the language selected by the editor.
// TestEditorPreviewLanguage сверяет язык примеров с языком, выбранным в редакторе.
func TestEditorPreviewLanguage(t *testing.T) {
	const source = "{{ .task }} · {{ .automation.name }}"
	for _, item := range []struct{ actor, project, want string }{
		{"en", "ru", "Example task · Example automation"},
		{"ru", "en", "Пример задачи · Пример автоматизации"},
		{"", "ru", "Пример задачи · Пример автоматизации"},
	} {
		result, err := MaterializeEditorPreview(source, Snapshot{
			TargetKind: TargetAgent, TargetRef: "agt_example", ProjectRef: "prj_example",
			TemplateRef: "preview_example", TemplateDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(source))),
			Locale: item.project, Variables: map[string]string{"user.locale": item.actor},
		})
		if err != nil || !result.Complete || result.EditorPreview != item.want {
			t.Errorf("actor %q, project %q: preview %q, diagnostics %v, error %v", item.actor, item.project, result.EditorPreview, result.Diagnostics, err)
		}
	}
}

func TestEditorPreviewPreservesPermissionDenial(t *testing.T) {
	text := "{{ .task }}"
	owner := Snapshot{
		TargetKind: TargetAgent, TargetRef: "agt_example", ProjectRef: "prj_example",
		TemplateRef: "preview_example", TemplateDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(text))),
		ServiceTemplateRevision: ServiceTemplateRevision,
		UnavailableVariables:    map[string]string{"task": "PERMISSION_REQUIRED"},
	}
	result, err := MaterializeEditorPreview(text, owner)
	if result.Complete || result.EditorPreview != "" || (err == nil && len(result.Diagnostics) == 0) {
		t.Fatal("permission denial was replaced with a sample")
	}
}
