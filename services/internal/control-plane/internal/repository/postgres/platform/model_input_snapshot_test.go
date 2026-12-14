package platform

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestRedactFormedPromptText removes credentials and file data embedded in historical markup.
// TestRedactFormedPromptText удаляет реквизиты и содержимое файлов, встроенные в историческую разметку.
func TestRedactFormedPromptText(t *testing.T) {
	text := "Fixture code block:\n" +
		"```json\n{\"token\":\"fixture-plain-token\",\"api_key\":\"fixture-inline-key\",\"state\":\"ok\"}\n```\n" +
		"https://example.test/a?token=fixture-signed-url&display=1\n" +
		"data:image/png;base64,fixture-inline-file\n" +
		"eyJfixtureHeader.fixturePayload.fixtureSignature\n" +
		"xoxb-fixture-chat-token\n" +
		"Basic Zml4dHVyZTpiYXNpYw"
	clean := redactFormedPromptText(text)
	for _, marker := range []string{
		"fixture-plain-token", "fixture-inline-key", "fixture-signed-url", "fixture-inline-file",
		"fixtureSignature", "fixture-chat-token", "Zml4dHVyZTpiYXNpYw",
	} {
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

// TestFormedModelInputPartSizeLimit verifies an oversized formed snapshot returns its size and no inherited sent manifest or bytes.
// TestFormedModelInputPartSizeLimit проверяет, что превышение лимита сформированной сборки возвращает её размер без байтов и манифеста отправленного запроса.
func TestFormedModelInputPartSizeLimit(t *testing.T) {
	snapshot := entity.ModelInputSnapshot{Status: "CAPTURED", PartCount: 1, TotalBytes: 64, SHA256: strings.Repeat("a", 64)}
	formed := []byte(`{"instructions":"` + strings.Repeat("x", runtimecontract.MaximumModelInputSnapshotBytes) + `"}`)
	part, err := formedModelInputPart(&snapshot, formed, 0)
	if err != nil || len(part) != 0 || snapshot.Status != "SIZE_LIMIT" || snapshot.PartCount != 0 || snapshot.TotalBytes != int64(len(formed)) || snapshot.SHA256 != "" {
		t.Fatalf("formed snapshot overflow returned invalid manifest or bytes: status=%q size=%d err=%v", snapshot.Status, snapshot.TotalBytes, err)
	}
}
