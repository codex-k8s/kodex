package platform

import (
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/redaction"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestRedactFormedPromptText removes credentials and file data embedded in historical markup.
// TestRedactFormedPromptText удаляет реквизиты и содержимое файлов, встроенные в историческую разметку.
func TestRedactFormedPromptText(t *testing.T) {
	text := "Fixture code block:\n" +
		"```json\n{\"token\":\"fixture-plain-token\",\"api_key\":\"fixture-inline-key\",\"state\":\"ok\"}\n```\n" +
		"https://example.test/a?token=fixture-signed-url&passwd=fixture-signed-url&display=1\n" +
		"data:image/png;base64,fixture-inline-file\n" +
		"eyJfixtureHeader.fixturePayload.fixtureSignature\n" +
		"xoxb-fixture-chat-token\n" +
		"Basic Zml4dHVyZTpiYXNpYw"
	clean := redaction.Text(text)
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

// TestFormedPromptAssignments checks plain text redaction with the same markers as the native adapter.
// TestFormedPromptAssignments проверяет маскирование обычного текста теми же маркерами, что и нативный адаптер.
func TestFormedPromptAssignments(t *testing.T) {
	for _, field := range []string{"token", "private_key", "signature", "X_API_KEY", "accessToken", "KODEX_DIAGNOSTIC_SECRET"} {
		const marker = "fixture-authorization-marker"
		text := "result: " + field + " = \"" + marker + " with spaces\"\npublic=visible"
		clean := redaction.Text(text)
		if strings.Contains(clean, marker) || !strings.Contains(clean, "public=visible") || !strings.Contains(clean, "[REDACTED]") {
			t.Errorf("invalid assignment redaction for %s", field)
		}
	}
}

// TestModelInputDisclosureDeadline checks that a successful preflight cannot release expired content even with a fresh identity.
// TestModelInputDisclosureDeadline проверяет, что после успешной начальной проверки даже свежий вход не разрешает выдачу истёкшего снимка.
func TestModelInputDisclosureDeadline(t *testing.T) {
	started := time.Now()
	principal := value.Principal{CredentialAuthenticatedAt: started.Add(-5 * time.Minute), CredentialACR: "interactive", CredentialAMR: []string{"pwd"}}
	deadline := started.Add(time.Second)
	if err := checkModelInputDisclosure(principal, deadline, started); err != nil {
		t.Fatalf("valid initial access refused: %v", err)
	}
	if err := checkModelInputDisclosure(principal, deadline, started.Add(time.Nanosecond)); err != errs.ErrFreshAuthenticationRequired {
		t.Fatalf("expired authentication returned %v", err)
	}
	principal.CredentialAuthenticatedAt = started
	if err := checkModelInputDisclosure(principal, deadline, deadline); err != errs.ErrNotFound {
		t.Fatalf("expired access or retention returned %v", err)
	}
	if err := checkModelInputDisclosure(principal, time.Time{}, deadline); err != nil {
		t.Fatalf("unbounded access refused: %v", err)
	}
}

// TestFormedPromptPrivateKey removes complete and truncated multiline key blocks without suppressing adjacent public fields.
// TestFormedPromptPrivateKey удаляет полные и оборванные многострочные блоки ключей, сохраняя соседние открытые поля.
func TestFormedPromptPrivateKey(t *testing.T) {
	for _, kind := range []string{"PRIVATE KEY", "RSA PRIVATE KEY", "OPENSSH PRIVATE KEY"} {
		prefix := "private_key=-----BEGIN " + kind + "-----\nfixture-key-body\n"
		clean := redaction.Text(prefix + "-----END " + kind + "-----\npublic=visible\n" + prefix)
		if strings.Contains(clean, "fixture-key-body") || !strings.Contains(clean, "public=visible") {
			t.Errorf("invalid multiline key redaction for %s", kind)
		}
	}
}

// TestDiagnosticCredentialBoundaries hides quoted credentials through the matching quote or the end of a tool excerpt.
// TestDiagnosticCredentialBoundaries скрывает реквизиты до парной кавычки либо до конца фрагмента ответа инструмента.
func TestDiagnosticCredentialBoundaries(t *testing.T) {
	for _, field := range []string{"token", "X_API_KEY", "signature", "password", "private_key", "OPENAI_API_KEY", "GITHUB_TOKEN", "AWS_SECRET_ACCESS_KEY", "cookie", "api.key"} {
		for _, quote := range []string{"'", "\""} {
			prefix := quote + "line 1\\" + quote + "\r\nfixture-marker"
			for _, name := range []string{field + "=", field + ": ", quote + field + quote + ": "} {
				for _, suffix := range []string{quote + "\npublic=visible", "", "\\"} {
					clean := redaction.Text("tool result: " + name + prefix + suffix)
					if strings.Contains(clean, "fixture-marker") || strings.Contains(clean, "line 1") || strings.HasPrefix(suffix, quote) && !strings.Contains(clean, "public=visible") {
						t.Errorf("invalid quoted redaction for %s", field)
					}
				}
			}
		}
		clean := redaction.Project(map[string]any{field: "fixture-marker", "text": field + "=fixture-marker"}).(map[string]any)
		if clean[field] != "[REDACTED]" || strings.Contains(clean["text"].(string), "fixture-marker") {
			t.Errorf("invalid field redaction for %s", field)
		}
	}
}
