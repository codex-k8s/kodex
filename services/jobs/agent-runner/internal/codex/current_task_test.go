package codex

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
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
}
