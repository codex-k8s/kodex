package codex

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// TestCurrentTaskKeepsUserRole verifies that only the exact current task leaves the system channel.
// TestCurrentTaskKeepsUserRole проверяет исключение только точного текущего задания из системной роли.
func TestCurrentTaskKeepsUserRole(t *testing.T) {
	input := openCodeInputFixture()
	input.Task = "task-marker"
	input.PromptTargetKind = "AGENT"
	input.PromptServiceTemplateRevision = runtimecontract.PromptServiceRevision
	slots := []string{"PURPOSE", "INPUT", "CONSTRAINTS", "EFFECTIVE_CAPABILITIES", "FILES", "TOOLS", "INTEGRATIONS"}
	pin, _ := json.Marshal(struct {
		Revision, Locale, Kind string
		Slots                  []string
	}{input.PromptServiceTemplateRevision, "en", input.PromptTargetKind, slots})
	digest := sha256.Sum256(pin)
	input.PromptServiceTemplateDigest = hex.EncodeToString(digest[:])
	envelope := runtimecontract.PromptServiceEnvelope{Revision: input.PromptServiceTemplateRevision, Locale: "en"}
	for _, slot := range slots {
		envelope.Sections = append(envelope.Sections, runtimecontract.PromptServiceSection{Source: "PLATFORM", Slot: slot})
	}
	for _, purpose := range []string{input.Task, "workflow-marker"} {
		envelope.Sections[0].Content = purpose
		raw, _ := json.Marshal(envelope)
		input.Instructions = string(raw)
		text, err := currentSystemText(input)
		if err != nil || strings.Contains(text, input.Task) || strings.Contains(text, "workflow-marker") != (purpose != input.Task) {
			t.Fatalf("invalid role projection: %v", err)
		}
	}

	input.Task = "task-marker\n{{.agent.name}} {{task_message}}"
	envelope.Sections[0].Content = input.Task
	envelope.Sections = append([]runtimecontract.PromptServiceSection{{Source: "USER_TEMPLATE", Content: "employee-marker\n"}}, envelope.Sections...)
	envelope.Sections = append(envelope.Sections, runtimecontract.PromptServiceSection{Source: "USER_TEMPLATE", UserKind: "AUTOMATION_TASK", TemplateRef: "automation_example", TemplateDigest: strings.Repeat("a", 64), Content: input.Task})
	raw, _ := json.Marshal(envelope)
	input.Instructions = string(raw)
	message, projected := model.FirstMessage(input, envelope)
	if !projected || message != "employee-marker\n"+input.Task {
		t.Fatal("task was transformed or duplicated")
	}
	text, err := currentSystemText(input)
	expected, _ := json.Marshal(runtimecontract.PromptServiceEnvelope{Revision: envelope.Revision, Locale: envelope.Locale, Sections: envelope.Sections[2 : len(envelope.Sections)-1]})
	if err != nil || text != string(expected) {
		t.Fatalf("system role contains extra instructions or task data: %v", err)
	}
	input.WorkMessagePump = true
	if _, ok := model.FirstMessage(input, envelope); ok {
		t.Fatal("message pump dropped the employee instructions")
	}
	text, err = currentSystemText(input)
	if err != nil || !strings.Contains(text, "employee-marker") || strings.Contains(text, "task-marker") {
		t.Fatalf("incorrect message pump projection: %v", err)
	}
}
