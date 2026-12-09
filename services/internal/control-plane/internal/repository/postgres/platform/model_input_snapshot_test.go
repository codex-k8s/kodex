package platform

import (
	"strings"
	"testing"
)

// TestRedactFormedPromptText removes credentials and file data embedded in historical markup.
// TestRedactFormedPromptText удаляет реквизиты и содержимое файлов, встроенные в историческую разметку.
func TestRedactFormedPromptText(t *testing.T) {
	text := "Fixture code block:\n" +
		"```json\n{\"token\":\"fixture-plain-token\",\"api_key\":\"fixture-inline-key\",\"state\":\"ok\"}\n```\n" +
		"https://example.test/a?token=fixture-signed-url&display=1\n" +
		"data:image/png;base64,fixture-inline-file"
	clean := redactFormedPromptText(text)
	for _, marker := range []string{"fixture-plain-token", "fixture-inline-key", "fixture-signed-url", "fixture-inline-file"} {
		if strings.Contains(clean, marker) {
			t.Error("synthetic credential or file content survived redaction")
		}
	}
	for _, keep := range []string{`"state":"ok"`, "display=1", "[REDACTED]"} {
		if !strings.Contains(clean, keep) {
			t.Error("compatible diagnostic text was removed")
		}
	}
}
