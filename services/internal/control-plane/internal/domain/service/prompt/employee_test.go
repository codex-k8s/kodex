package prompt

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestEmployeeTemplate verifies byte equality of the two independently built applications and
// exercises both locales with literal task data and the same public preview path as the editor.
// TestEmployeeTemplate сверяет исходники двух независимо собираемых приложений и проверяет
// обе локали с буквальными данными задания через тот же открытый просмотр, что и редактор.
func TestEmployeeTemplate(t *testing.T) {
	for _, locale := range []string{"ru", "en"} {
		t.Run(locale, func(t *testing.T) {
			source := EmployeeTemplate(locale)
			raw, err := os.ReadFile("../../../../../../staff/control-center/src/features/agents/detail/employee." + locale + ".tmpl")
			if err != nil || strings.TrimSpace(string(raw)) != source {
				t.Fatalf("employee template sources differ: %v", err)
			}
			if !HasTaskMessage(source) || strings.Count(source, "{{task_message}}") != 1 || !strings.HasSuffix(source, "{{task_message}}") {
				t.Fatalf("invalid task marker: %v", Validate(source, Catalog()))
			}
			owner := Snapshot{TargetKind: TargetAgent, TargetRef: "agt_example", ProjectRef: "prj_example", TemplateRef: "preview_example", TemplateDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(source))), Locale: locale, ServiceTemplateRevision: ServiceTemplateRevision, Variables: map[string]string{"agent.name": "Name", "agent.description": "{{.task}}", "project.locale": locale, "user.locale": "", "installation.locale": "en", "runtime.policy": `{"managed_workspace":true,"workspace_max_files":321}`}}
			result, err := MaterializeEditorPreview(source, owner)
			if err != nil || !result.Complete {
				t.Fatalf("preview failed: %v, %v", err, result.Diagnostics)
			}
			example := "Example task"
			if locale == "ru" {
				example = "Пример задачи"
			}
			if strings.Contains(result.EditorPreview, `"workspace_max_files":321`) || !strings.HasSuffix(result.EditorPreview, example) || strings.Count(result.EditorPreview, example) != 1 || !strings.Contains(result.EditorPreview, "{{.task}}") {
				t.Fatal("example task or description lost literal position")
			}
			owner.Variables["agent.purpose"] = "Example profession"
			owner.Variables["user.locale"] = "ru"
			const task = "line 1\n{{.agent.name}} {{task_message}}"
			owner.Variables["task"] = task
			owner.Variables["runtime.policy"] = "{}"
			owner.Variables["agent.name"] = "NAME"
			owner.Variables["runtime.delegator"] = "DELEGATOR"
			owner.Variables["workflow.ref"] = "wfl_example"
			owner.Variables["step.key"] = "STEP_MARKER_2519"
			owner.Variables["automation.ref"] = "sch_example"
			owner.Variables["automation.name"] = "SCHEDULE"
			owner.Variables["automation.task"] = task
			automation := map[string]any{"text": task, "scheduleRef": "sch_example"}
			owner.StructuredVariables = map[string]any{"input": map[string]any{"values": map[string]any{"automation": automation}}}
			owner.TargetKind = TargetWorkflowStage
			owner.StagePurposeTemplate = "STAGE_GOAL"
			result, err = Materialize(source, owner)
			if err != nil || !result.Complete {
				t.Fatalf("materialize failed: %v, %v", err, result.Diagnostics)
			}
			var rendered strings.Builder
			for _, s := range result.FullSections {
				if s.Source == "USER_TEMPLATE" || s.Slot == SlotPurpose {
					rendered.WriteString(s.Content)
				}
				if s.Slot == SlotConstraints && s.Content != "" || s.Slot == SlotFiles && strings.Contains(s.Content, "instruction") {
					t.Errorf("added hidden content in %s", s.Slot)
				}
			}
			for _, marker := range []string{"NAME", "DELEGATOR", "STEP_MARKER_2519", "SCHEDULE", task} {
				if strings.Count(rendered.String(), marker) != 1 {
					t.Errorf("marker %q lost or repeated", marker)
				}
			}
			if !strings.Contains(rendered.String(), "kodex.workflow-recovery-feedback.v1") {
				t.Fatal("rework guidance missing from the editable template")
			}
			for _, marker := range []string{"capturedArtifactKeys", "kodex.workflow-evidence-manifest.v1", "RESULT_INVALID", "modelResultData"} {
				if !strings.Contains(rendered.String(), marker) {
					t.Errorf("missing continuation marker %s in editable template", marker)
				}
			}
			formatRule, fileRule := "without Markdown or surrounding text", "In a free-form reply"
			if locale == "ru" {
				formatRule, fileRule = "без Markdown и текста вокруг объекта", "В ответе свободной формы"
			}
			if !strings.Contains(rendered.String(), formatRule) || !strings.Contains(rendered.String(), fileRule) {
				t.Fatal("editable instructions must distinguish a stage declaration from a free-form file summary")
			}
			_, capture, _ := strings.Cut(rendered.String(), "kodex.workflow-capture-progress.v1")
			guidance, _, _ := strings.Cut(capture, "\n")
			if !strings.Contains(guidance, formatRule) || !strings.Contains(guidance, "CURRENT_COMPLETION") {
				t.Fatal("the intermediate response must require raw JSON and distinguish immediate file delivery")
			}
			if !strings.Contains(rendered.String(), "STAGED") {
				t.Fatal("local staging guidance missing from the editable template")
			}
			if strings.Count(result.Prompt, "line 1") != 1 || !strings.Contains(result.Prompt, "sch_example") || automation["text"] != task {
				t.Fatal("automatic input duplicated task or changed immutable schedule data")
			}
			if !strings.HasSuffix(rendered.String(), task) || !strings.Contains(result.Prompt, "STAGE_GOAL") {
				t.Fatal("task position or stage goal lost")
			}
		})
	}
}

// TestEmployeeTemplateForActor checks both directions of UI override and the project fallback.
// TestEmployeeTemplateForActor проверяет оба варианта выбора языка интерфейса и резерв языка проекта.
func TestEmployeeTemplateForActor(t *testing.T) {
	for _, test := range []struct{ actor, project, want string }{
		{"ru", "en", "ru"}, {"en", "ru", "en"}, {"", "ru", "ru"}, {"", "en", "en"}, {"unknown", "ru", "ru"},
	} {
		if EmployeeTemplateForActor(test.actor, test.project) != EmployeeTemplate(test.want) {
			t.Errorf("wrong employee template for %s / %s", test.actor, test.project)
		}
	}
}
