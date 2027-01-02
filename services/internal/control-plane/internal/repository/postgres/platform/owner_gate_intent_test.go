package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// TestIntegrationGatePreviewBoundsAndOpaqueFields checks bounded valid UTF-8 previews,
// opaque-field suppression, exact input digest and closed unknown-operation previews.
// TestIntegrationGatePreviewBoundsAndOpaqueFields проверяет ограниченный корректный UTF-8
// предпросмотра, скрытие непрозрачных полей, точный дайджест входа и закрытый предпросмотр
// неизвестной операции.
func TestIntegrationGatePreviewBoundsAndOpaqueFields(t *testing.T) {
	definitions, err := integrationpackage.LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"to": "resolver@example.invalid", "subject": "Проверить", "body_text": strings.Repeat("я", gatePreviewImportantFieldBytes/2+1), "attachments": "PRIVATE_ATTACHMENT_BYTES", "headers": "PRIVATE_HEADERS", "credential": "PRIVATE_CREDENTIAL"}
	raw, _ := json.Marshal(input)
	sum := sha256.Sum256(raw)
	preview, err := integrationGatePreview(definitions["email"], "email.message.send", "email.message.send", raw, hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(preview)
	for _, secret := range []string{"PRIVATE_ATTACHMENT_BYTES", "PRIVATE_HEADERS", "PRIVATE_CREDENTIAL"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatal("private field leaked")
		}
	}
	if preview["contentComplete"] != false {
		t.Fatal("partial content presented as complete")
	}
	fields := preview["fields"].([]any)
	var foundBody, foundRecipient bool
	for _, item := range fields {
		field := item.(map[string]any)
		if field["key"] == "body_text" {
			text := field["value"].(string)
			foundBody = true
			if len(text) > gatePreviewImportantFieldBytes || !utf8.ValidString(text) || field["truncated"] != true {
				t.Fatal("invalid bounded text")
			}
		}
		if field["key"] == "to" {
			foundRecipient = field["value"] == "resolver@example.invalid"
		}
	}
	if !foundBody || !foundRecipient {
		t.Fatal("approval content missing")
	}
	if _, err := integrationGatePreview(definitions["email"], "email.message.send", "email.message.send", raw, strings.Repeat("0", 64)); err == nil {
		t.Fatal("input digest mismatch accepted")
	}
	unknown, err := integrationGatePreview(definitions["email"], "email.message.send", "unknown.operation", raw, hex.EncodeToString(sum[:]))
	if err != nil || len(unknown["fields"].([]any)) != 0 || unknown["contentComplete"] != false {
		t.Fatal("unknown operation expanded preview")
	}
}

// TestScopedGatePreviewRedactsValuesWithoutDecisionPermission preserves selected-field type and
// scope digest while exposing values only with decision permission.
// TestScopedGatePreviewRedactsValuesWithoutDecisionPermission сохраняет тип выбранного поля и
// дайджест области, раскрывая значения только при наличии права принятия решения.
func TestScopedGatePreviewRedactsValuesWithoutDecisionPermission(t *testing.T) {
	definitions, err := integrationpackage.LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	capability, ok := definitions["synthetic"].Capability("synthetic.journal.write")
	if !ok {
		t.Fatal("synthetic write capability is missing")
	}
	input := []byte(`{"action":"UPDATE","value":"private-approval-parameter"}`)
	redacted, err := integrationScopedGatePreview("synthetic", capability, input, []string{"/value"}, false)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(redacted)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private-approval-parameter") || strings.Contains(string(encoded), `"value":"UPDATE"`) {
		t.Fatal("scoped values leaked into redacted preview")
	}
	selected, ok := redacted["selected"].([]map[string]string)
	if !ok || len(selected) != 1 || selected[0]["path"] != "/value" || selected[0]["type"] != "string" {
		t.Fatalf("redacted scope descriptor is incomplete: %v", redacted["selected"])
	}
	visible, err := integrationScopedGatePreview("synthetic", capability, input, []string{"/value"}, true)
	if err != nil {
		t.Fatal(err)
	}
	visibleJSON, err := json.Marshal(visible)
	if err != nil || !strings.Contains(string(visibleJSON), "private-approval-parameter") || visible["scopeDigest"] != redacted["scopeDigest"] {
		t.Fatal("authorized scope preview is incomplete")
	}
}

// TestGitHubIssueCommentGatePreviewUsesShippedBounds checks shipped comment fields, exact issue
// binding and bounded UTF-8 body completeness without making a GitHub request.
// TestGitHubIssueCommentGatePreviewUsesShippedBounds проверяет поставляемые поля комментария,
// точную привязку Issue и полноту ограниченного UTF-8 текста без запроса в GitHub.
func TestGitHubIssueCommentGatePreviewUsesShippedBounds(t *testing.T) {
	definitions, err := integrationpackage.LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	for _, large := range []bool{false, true} {
		body := "Проверка безопасного комментария"
		if large {
			body = strings.Repeat("я", gatePreviewImportantFieldBytes/2+1)
		}
		raw, err := json.Marshal(map[string]any{"repository_full_name": "example/demo", "repository_id": 42, "issue_number": 1797, "body": body})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		preview, err := integrationGatePreview(definitions["github"], "github.issue.comment.create", "github.issue.comment.create", raw, hex.EncodeToString(sum[:]))
		if err != nil || preview["contentComplete"] != !large || preview["approvalAvailable"] != !large {
			t.Fatal("comment completeness changed", err)
		}
		fields, ok := preview["fields"].([]any)
		if !ok || len(fields) != 4 {
			t.Fatal("comment preview lost safe fields")
		}
		for _, item := range fields {
			field := item.(map[string]any)
			if field["opaque"] != false {
				t.Fatal("safe comment field became opaque")
			}
			switch field["key"] {
			case "issue_number":
				if field["value"] != int64(1797) || field["type"] != "INTEGER" {
					t.Fatal("comment preview changed issue binding")
				}
			case "body":
				text, ok := field["value"].(string)
				if !ok || !utf8.ValidString(text) || len(text) > gatePreviewImportantFieldBytes || field["truncated"] != large || !strings.HasPrefix(body, text) {
					t.Fatal("comment preview bypassed bounded UTF-8 text")
				}
			case "repository_full_name", "repository_id":
			default:
				t.Fatal("comment preview added an unknown field")
			}
		}
	}
}

// TestGitHubIssueCreateGatePreview checks readable Markdown and a missing mandatory value against the pinned package.
// TestGitHubIssueCreateGatePreview проверяет Markdown и отсутствие обязательного поля по закреплённому пакету.
func TestGitHubIssueCreateGatePreview(t *testing.T) {
	definitions, err := integrationpackage.LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	const operation = "github.issue.create"
	body := "# Verification\n" + strings.Repeat("Visible line.\n", 500)
	for _, withTitle := range []bool{false, true} {
		input := map[string]any{"repository_full_name": "example/demo", "repository_id": 42, "body": body}
		if withTitle {
			input["title"] = "Example issue"
		}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		preview, err := integrationGatePreview(definitions["github"], operation, operation, raw, hex.EncodeToString(sum[:]))
		if err != nil || preview["approvalAvailable"] != withTitle || preview["operationLabel"] == "" || preview["summary"] == "" {
			t.Fatalf("unexpected approval availability or absent operation summary: %v", err)
		}
		fields := preview["fields"].([]any)
		last := fields[len(fields)-1].(map[string]any)
		if last["key"] != "body" || last["format"] != "MARKDOWN" || last["important"] != true || last["value"] != body || last["truncated"] != false {
			t.Fatal("exact Markdown body was not projected in package order")
		}
	}
}

// TestHistoricalGitHubIssueUpdateGatePreview checks that a stored issue edit gets a complete
// Markdown presentation from its original package digest, with optional absent body unchanged.
// TestHistoricalGitHubIssueUpdateGatePreview проверяет полный предпросмотр Markdown для
// сохранённого изменения по исходному дайджесту и корректность ввода без необязательного тела.
func TestHistoricalGitHubIssueUpdateGatePreview(t *testing.T) {
	definitions, err := integrationpackage.LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	historical, ok := integrationpackage.ResolveShippedRevision(definitions["github"], "6.4.0", "bd6d504e4fc1d19d5c083f8585115c04ec75852b7879ad19ed54dc41cbe9a1da")
	if !ok {
		t.Fatal("historical GitHub package is unavailable")
	}
	const operation = "github.issue.update"
	body := "# Verification\n" + strings.Repeat("Visible line.\n", 500)
	for _, hasBody := range []bool{false, true} {
		input := map[string]any{"issue_number": 42, "title": "New title"}
		if hasBody {
			input["body"] = body
		}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		preview, err := integrationGatePreview(historical, operation, operation, raw, hex.EncodeToString(sum[:]))
		if err != nil || preview["approvalAvailable"] != true || preview["contentComplete"] != true {
			t.Fatalf("historical preview is incomplete: %v", err)
		}
		var foundBody bool
		for _, item := range preview["fields"].([]any) {
			field := item.(map[string]any)
			if field["key"] != "body" {
				continue
			}
			foundBody = true
			if field["format"] != "MARKDOWN" || field["value"] != body || field["truncated"] != false {
				t.Fatal("historical preview lost the complete Markdown body")
			}
		}
		if foundBody != hasBody {
			t.Fatal("unexpected body presence in historical preview")
		}
	}
}

// TestGateConsequencesDistinguishExecutionAndDelivery checks decision consequences separately for
// ordinary execution, integration effects and optional delivery.
// TestGateConsequencesDistinguishExecutionAndDelivery проверяет последствия решений отдельно для
// обычного исполнения, эффектов интеграции и необязательной доставки.
func TestGateConsequencesDistinguishExecutionAndDelivery(t *testing.T) {
	decisions := []string{"APPROVE", "REJECT", "CANCEL", "REQUEST_CHANGES"}
	for _, kind := range []string{"ordinary", "integration", "delivery"} {
		t.Run(kind, func(t *testing.T) {
			rows := gateConsequences(decisions, kind == "integration", kind == "delivery", false)
			if len(rows) != 4 {
				t.Fatal("consequences incomplete")
			}
			if rows[0].ExecutesExternalEffect != (kind != "ordinary") || rows[1].TerminalForRun != (kind == "ordinary") || rows[2].TerminalForRun != (kind == "ordinary") || rows[3].ExecutesExternalEffect || rows[3].TerminalForRun {
				t.Fatal("incorrect decision effect")
			}
		})
	}
}

// TestManagedPatchGatePreview checks both patch shapes and prevents approval when important content is hidden.
// TestManagedPatchGatePreview проверяет обе формы изменения и запрещает согласовать скрытое содержимое.
func TestManagedPatchGatePreview(t *testing.T) {
	definitions, err := integrationpackage.LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode    string
		body    any
		visible bool
	}{
		{"MERGE", map[string]any{"metadata": map[string]any{"labels": map[string]any{"review": "ok"}}}, true},
		{"JSON", []any{map[string]any{"op": "add", "path": "/metadata/labels/review", "value": "ok"}}, true},
		{"MERGE", map[string]any{"nested": map[string]any{"password": "never-visible"}}, false},
		{"MERGE", map[string]any{"nested": strings.Repeat("x", gatePreviewImportantFieldBytes+1)}, false},
	} {
		raw, err := json.Marshal(map[string]any{
			"group": "", "version": "v1", "resource": "pods", "namespace": "review", "name": "web",
			"uid": "dc7b5a7f-2421-41bf-bf3b-71f7b362fda8", "resourceVersion": "17",
			"body": tc.body, "options": map[string]any{"patchType": tc.mode},
		})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		preview, err := integrationGatePreview(definitions["kubernetes-managed"], "kubernetes.patch", "kubernetes.patch", raw, hex.EncodeToString(sum[:]))
		if err != nil || preview["approvalAvailable"] != tc.visible {
			t.Fatalf("unexpected patch approval for %s: %v", tc.mode, err)
		}
		fields, err := json.Marshal(preview["fields"])
		if err != nil || strings.Contains(string(fields), "never-visible") || !strings.Contains(string(fields), tc.mode) || strings.Contains(string(fields), "/metadata/labels/review") != (tc.mode == "JSON") {
			t.Fatal("patch preview exposed protected data or omitted declared parameters")
		}
	}
}

// TestScopedSSHFilePreview pins the original bytes while restricting the summary to a reviewer of the managed file operation.
// TestScopedSSHFilePreview проверяет привязку исходных байтов и доступность сводки только принимающему решение по управляемому файлу.
func TestScopedSSHFilePreview(t *testing.T) {
	defs, err := integrationpackage.LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"ssh.file.create", "ssh.file.replace"} {
		cap, ok := defs[integrationpackage.SSHManagedDefinitionKey].Capability(op)
		if !ok {
			t.Fatal("missing operation")
		}
		paths := []string{"/resource", "/path", "/content_base64"}
		fields := map[string]any{"resource": "documents", "path": "dispatch.txt", "content_base64": "dGVzdA=="}
		if op == "ssh.file.replace" {
			fields["expected"] = strings.Repeat("a", 64)
			paths = append(paths, "/expected")
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		expected, err := cap.ResolveApprovalScope(paths, raw)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte("test"))
		for _, scenario := range []struct {
			key             string
			viewer, visible bool
		}{{integrationpackage.SSHManagedDefinitionKey, true, true}, {integrationpackage.SSHManagedDefinitionKey, false, false}, {"unrelated", true, false}} {
			preview, err := integrationScopedGatePreview(scenario.key, cap, raw, paths, scenario.viewer)
			if err != nil || preview["scopeDigest"] != expected.Digest || preview["valuesComplete"] != scenario.visible {
				t.Fatal("unexpected file consent projection", err)
			}
			encoded, err := json.Marshal(preview)
			if err != nil || strings.Contains(string(encoded), "dGVzdA==") || strings.Contains(string(encoded), hex.EncodeToString(sum[:])) != scenario.visible || strings.Contains(string(encoded), `"bytes":4`) != scenario.visible {
				t.Fatal("incorrect file disclosure")
			}
		}
		if _, err := storedSSHScopeInput(raw, strings.Repeat("0", 64)); err == nil {
			t.Fatal("mismatched stored file digest accepted")
		}
	}
}
