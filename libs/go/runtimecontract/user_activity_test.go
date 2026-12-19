package runtimecontract

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestUserActivityBudgets covers multi-byte clipping, serialized limits and independent streams.
// TestUserActivityBudgets проверяет границы UTF-8, размер после сериализации и независимые потоки.
func TestUserActivityBudgets(t *testing.T) {
	params := map[string]any{"tool": WorkspaceToolExecute}
	fields := map[string]any{"request": ActivityJSON(map[string]any{"arguments": []string{"-c", "print(42)"}, "command": "python3"}), "stdout": strings.Repeat("Пример <>& ", 4000), "stderr": "Line 4"}
	AddUserActivity(params, fields, 3072)
	detail := params[UserActivityKey].(map[string]any)
	raw, _ := json.Marshal(params)
	if len(raw) > 3072 || detail["truncated"] != true || detail["stderr"] != "Line 4" || !strings.Contains(detail["request"].(string), "print(42)") || !strings.HasPrefix(detail["stdout"].(string), "Пример") || !utf8.ValidString(detail["stdout"].(string)) || !ValidUserActivity(detail, false, true, false) || ValidUserActivity(detail, true, true, false) || ValidUserActivity(detail, false, false, false) {
		t.Fatal("invalid transport limit, masking or phase")
	}
}

// TestUserActivityRedaction verifies sensitive fields and signed URLs are removed before clipping.
// TestUserActivityRedaction проверяет очистку реквизитов и подписанных ссылок до сокращения текста.
func TestUserActivityRedaction(t *testing.T) {
	for _, sample := range []string{"Authorization: Bearer NEVER", "password=NEVER", "https://u:NEVER@example.org/api", "https://example.org/api?ticket=NEVER", "-----BEGIN PRIVATE KEY-----\nNEVER", "Cookie: NEVER", "pg://usr:NEVER@localhost", "token=NEVER", "ghp_NEVER", "X-API-Key: NEVER", "./.env NEVER"} {
		if strings.Contains(activityText(sample), "NEVER") || ValidUserActivity(map[string]any{"response": sample}, false, false, false) {
			t.Fatal("credential accepted")
		}
	}
	text := ActivityJSON(map[string]any{"q": "Проверка", "headers": map[string]string{"custom": "NEVER"}, "password": "NEVER", "argv": []string{"-u", "NEVER"}, "url": "https://example.org/item?signature=NEVER"})
	if strings.Contains(text, "NEVER") || !strings.Contains(text, "Проверка") || !strings.Contains(text, "https://example.org/item") {
		t.Fatal("invalid parameter projection")
	}
}

// TestActivityMixedStreams keeps unrelated rows and never releases ambiguous multi-line credentials.
// TestActivityMixedStreams сохраняет соседние строки и не раскрывает неоднозначные многострочные реквизиты.
func TestActivityMixedStreams(t *testing.T) {
	if value := activityText("Ready\npassword=NEVER\nDone"); value != "Ready\n•••\nDone" {
		t.Fatal("unrelated rows lost")
	}
	if value := activityText("Ready\npassword=\nNEVER\nDone"); value != activityMask {
		t.Fatal("ambiguous token accepted")
	}
	fields := map[string]any{}
	AddUserActivity(fields, map[string]any{"stdout": strings.Repeat("x", 8192)}, 3072)
	detail := fields[UserActivityKey].(map[string]any)
	if detail["truncated"] != true || detail["originalBytes"] != 8192 {
		t.Fatal("missing length of masked output")
	}
}

// TestActivityMultilineArchive preserves individual command switches and the useful lines around a digest.
// TestActivityMultilineArchive сохраняет параметры команд и полезные строки рядом с контрольной суммой.
func TestActivityMultilineArchive(t *testing.T) {
	const command = "set -euo pipefail\nmkdir -p proba221\nfind . -type f -name 'Пример221' -printf '%p %s\\n'\nmkdir -p proba221/Сверка"
	raw := ActivityJSON(map[string]any{"command": "bash", "arguments": []string{"-c", command}})
	if !strings.Contains(raw, "mkdir -p proba221") || !strings.Contains(raw, "-printf") || activityText(raw) != raw {
		t.Error("archive commands were masked")
	}
	fields := map[string]any{}
	const digest = "dc575a2be363041a8b0bcc6b84ea38b80963a5455b48ad5f7d9809e70139c9a0"
	AddUserActivity(fields, map[string]any{"stdout": "size=17828707\n" + digest + "  proba221/Пример221\nDone"}, 3072)
	detail := fields[UserActivityKey].(map[string]any)
	if detail["stdout"] != "size=17828707\n•••  proba221/Пример221\nDone" || !ValidUserActivity(detail, false, true, false) {
		t.Error("the checksum hid unrelated output")
	}
	for _, line := range []string{"client -p NEVER", "find ./test -name foo && client -printf NEVER", "find . -name 'a; curl -u NEVER' -printf name", "mkdir -p dir\nclient -u NEVER", "mkdir -p dir -H NEVER", "mkdir -p dir\necho token=NEVER", "client mkdir -p NEVER", "client \\\nmkdir -p NEVER"} {
		raw := ActivityJSON(map[string]any{"command": "bash", "arguments": []string{"-c", command + "\n" + line}})
		if strings.Contains(raw, "NEVER") {
			t.Error("unsafe argument disclosed")
		}
	}
}

// TestActivityCompoundCommands keeps ordinary archive verification visible in both
// raw arguments and serialized receipts without exempting subsequent authentication switches.
// TestActivityCompoundCommands сохраняет команды проверки архива в аргументах и квитанции,
// не исключая из проверки следующие за ними параметры доступа.
func TestActivityCompoundCommands(t *testing.T) {
	t.Parallel()
	for _, script := range []string{
		`set -e; stat -c "%n %s" Пример; mkdir -p /tmp/check; tar -tzf Пример`,
		`mkdir -p Сверка; echo "== find -printf (work) =="; find . -type f -name "Пример" -printf "%p %s\n"`,
		`find . -type f \( -name "*.tar" -o -name "*.zip" \) -printf "%p\n"; ls -la`,
	} {
		receipt := func(text string) string {
			return ActivityJSON(map[string]any{"command": "bash", "arguments": []string{"-c", text}})
		}
		raw := receipt(script)
		if strings.Contains(raw, activityMask) || activityText(raw) != raw || !ValidUserActivity(map[string]any{"request": raw}, true, true, false) {
			t.Errorf("compound command was hidden: %s", script)
		}
		for _, tail := range []string{"client -p NEVER", "client -printf NEVER", "find . -name x; client -u NEVER", "client \\; mkdir -p NEVER", "echo 'x'; echo password=NEVER"} {
			if strings.Contains(receipt(script+"; "+tail), "NEVER") {
				t.Error("unsafe value in compound command")
			}
		}
	}
}

// TestActivityFileDiscovery keeps read-only file discovery arguments and independent output rows.
// TestActivityFileDiscovery сохраняет параметры поиска файлов и независимые строки результата.
func TestActivityFileDiscovery(t *testing.T) {
	const root = "/workspace/input/aset_abcdefghijklmnopqrstuvwx/files/"
	const command = "find input -type f -printf '%p | %s bytes\\n'; ls -la " + root + "; sha256sum " + root + "*"
	raw := ActivityJSON(map[string]any{"command": "bash", "arguments": []string{"-c", command}})
	if !strings.Contains(raw, "find input -type f -printf") || !strings.Contains(raw, root) || activityText(raw) != raw {
		t.Error("file inspection script omitted")
	}
	const failure = "ls: cannot access '" + root + "': No such file or directory"
	if activityText(failure) != failure {
		t.Error("directory failure omitted")
	}
	const head = "row: 42, amount: 180"
	opaque := strings.Repeat("NEVER", 38)
	result := head + "\nrow: [19, '" + opaque + "']\nend"
	out := map[string]any{}
	AddUserActivity(out, map[string]any{"stdout": result}, 3072)
	detail := out[UserActivityKey].(map[string]any)
	if detail["stdout"] != head+"\nrow: [19, '•••']\nend" || !ValidUserActivity(detail, false, true, false) {
		t.Error("masked cell discarded adjacent records")
	}
	for _, line := range []string{"find input -type f -printf '%s'; client -p NEVER", "find input -p NEVER", "client -printf NEVER", root + opaque, root + "token=NEVER", root + ".env", root + " -H NEVER"} {
		if !activitySensitive(line) {
			t.Error("credential or ambiguous option allowed")
		}
	}
}

// TestActivityDirectoryCommand preserves the directory creation flag and checks every other argument.
// TestActivityDirectoryCommand сохраняет флаг создания каталогов и проверяет остальные аргументы.
func TestActivityDirectoryCommand(t *testing.T) {
	const command = "mkdir -p qa198 Сверка/Документы && command -v python3 && command -v node"
	request := ActivityJSON(map[string]any{"command": "bash", "arguments": []string{"-c", command}, "directory": "work"})
	if !strings.Contains(request, "mkdir -p qa198 Сверка/Документы") || !ValidUserActivity(map[string]any{"request": request}, true, true, false) {
		t.Fatal("folder command not visible through receipt validation")
	}
	for _, line := range []string{
		"client -p NEVER", "client mkdir -p NEVER", "mkdir -p folder && client -p NEVER",
		"mkdir -p folder && client -u NEVER", "mkdir -p folder && client -H NEVER",
		"mkdir -p folder && echo password=NEVER", "mkdir -p folder && echo " + strings.Repeat("NEVER", 12),
	} {
		output := ActivityJSON(map[string]any{"command": "bash", "arguments": []string{"-c", line}})
		if strings.Contains(output, "NEVER") || ValidUserActivity(map[string]any{"request": line}, true, true, false) {
			t.Fatal("unsafe shell parameters in activity")
		}
	}
}

// TestActivityAttachmentPath distinguishes normal attachment coordinates from an opaque secret.
// TestActivityAttachmentPath различает штатный путь вложения и непрозрачный секрет.
func TestActivityAttachmentPath(t *testing.T) {
	const input = "input/aset_abcdefghijklmnopqrstuvwx/files/0001-_______________________________.XLS"
	for _, dir := range []string{"", "work/", "/workspace/", "/workspace/work/"} {
		script := "import xlrd\nbook = xlrd.open_workbook('" + dir + input + "')"
		text := ActivityJSON(map[string]any{"arguments": []string{"-c", script}})
		if !strings.Contains(text, input) || activityText(text) != text {
			t.Fatal("ordinary attachment path lost")
		}
	}
	for _, sensitive := range []string{"password=NEVER", "Bearer NEVER", ".env", strings.Repeat("x", 48)} {
		for _, raw := range []string{input + " " + sensitive, sensitive + " " + input, input + "." + sensitive} {
			if activityText(raw) != activityMask || ValidUserActivity(map[string]any{"request": raw}, false, true, false) {
				t.Fatal("secret next to attachment path accepted")
			}
		}
	}
}
