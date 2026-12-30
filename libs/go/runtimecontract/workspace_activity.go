package runtimecontract

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// privateActivityValue excludes credential file names and common auth flags beyond the web filter.
// privateActivityValue исключает имена файлов реквизитов и параметры авторизации сверх веб-фильтра.
var privateActivityValue = regexp.MustCompile(`(?i)(?:\.env|\.ssh|\.netrc|\.pem|\.key|\.p12|id_rsa|id_ed25519|kubeconfig|\.npmrc|private|access[-_ ]?key|passwd|парол|секрет|токен|[0-9]{10,})`)

// readableActivityText rejects opaque and control data before activity leaves the producer.
// readableActivityText отклоняет непрозрачные и управляющие данные до отправки события.
func readableActivityText(text string) bool {
	return text != "" && !privateWebValue.MatchString(text) && !privateActivityValue.MatchString(text) &&
		!strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) })
}

// activityPath permits only short canonical paths within the two workspace selectors.
// activityPath принимает лишь короткие канонические пути двух областей рабочей директории.
func activityPath(text string) bool {
	return len(text) <= 256 && readableActivityText(text) && path.Clean(text) == text &&
		!strings.ContainsAny(text, "\\<>|$;&") && (text == "work" || text == "outbox" || strings.HasPrefix(text, "work/") || strings.HasPrefix(text, "outbox/"))
}

// argumentPattern covers ordinary flags, formats and relative file selectors. It rejects assignments,
// URLs, inline programs and arbitrary option values. Unknown positions remain visible as masks.
// argumentPattern допускает обычные флаги, форматы и относительные файлы. Присваивания, адреса,
// встроенные программы и неизвестные значения параметров заменяются маской на том же месте.
var argumentPattern = regexp.MustCompile(`^(?:--(?:version|help|offline|no-index|no-deps|ignore-scripts|symlinks|headless|convert-to|outdir|no-cache-dir|quiet|verbose|list|no-color|format|psm|oem)|-(?:a|l|la|al|n|v|m|q|r|f|h|c|lc|ec|xc|e|o|t|i|V|L|R)|[0-9]{1,6}|version|status|log|diff|test|build|install|pip|venv|list|show|run|eng|rus|rus\+eng|stdout|json|pdf|png|csv|txt|\.|(?:[\p{L}0-9_ -]+/)*[\p{L}0-9_. -]+\.(?:py|js|ts|sh|md|txt|csv|json|xml|pdf|docx?|pptx?|xlsx?|odt|ods|png|jpe?g|webp|tiff?|zip))$`)

// projectedArguments masks every unknown value and the tail after a sensitive switch. Inline scripts
// and process output never become part of the durable command record.
// projectedArguments скрывает неизвестные значения и остаток после чувствительного флага. Тексты
// скриптов и вывод процесса в постоянную запись команды не включаются.
func projectedArguments(arguments []string) []string {
	result := make([]string, 0, len(arguments))
	hide := false
	budget := 1152
	for _, arg := range arguments {
		if !readableActivityText(arg) || (strings.HasPrefix(arg, "-") && !argumentPattern.MatchString(arg)) {
			hide = true
		}
		if hide || len(arg) > budget || len(arg) > 160 || !argumentPattern.MatchString(arg) {
			arg = "…"
		}
		if closedString(arg, "-c", "-lc", "-xc", "-ec", "-e") {
			hide = true
		}
		result = append(result, arg)
		budget -= len(arg)
	}
	return result
}

// WorkspaceActivityRequest selects public request coordinates after the MCP object shape check.
// Untrusted text, repository details, hashes and unknown paths are omitted without affecting execution.
// WorkspaceActivityRequest выбирает открытые параметры после проверки структуры MCP. Тексты,
// реквизиты репозитория, хеши и неизвестные пути пропускаются без влияния на выполнение.
func WorkspaceActivityRequest(tool string, raw json.RawMessage) map[string]any {
	var input struct {
		Path        string   `json:"path"`
		Source      string   `json:"source_path"`
		Destination string   `json:"destination"`
		Command     string   `json:"command"`
		Directory   string   `json:"directory"`
		Arguments   []string `json:"arguments"`
		Timeout     int      `json:"timeout_seconds"`
		Offset      int64    `json:"offset_bytes"`
		Maximum     int64    `json:"maximum_bytes"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return nil
	}
	fields := map[string]any{}
	switch tool {
	case WorkspaceToolExecute:
		if ValidWorkspaceCommandName(input.Command) && readableActivityText(input.Command) {
			fields["command"] = input.Command
		}
		if activityPath(input.Directory) {
			fields["directory"] = input.Directory
		}
		if input.Timeout > 0 && input.Timeout <= MaximumSynchronousMCPToolTimeoutSeconds {
			fields["timeoutSeconds"] = input.Timeout
		}
		if input.Arguments != nil && len(input.Arguments) <= 64 {
			fields["argv"] = projectedArguments(input.Arguments)
		}
	case WorkspaceToolGit:
		return nil
	case WorkspaceToolCheckout:
		if activityPath(input.Destination) {
			fields["path"] = input.Destination
		}
	case WorkspaceToolList, WorkspaceToolRead, WorkspaceToolDownload, WorkspaceToolInstall, WorkspaceToolMkdir, WorkspaceToolRemove, WorkspaceToolWrite:
		if activityPath(input.Path) {
			fields["path"] = input.Path
		}
		if tool == WorkspaceToolWrite && activityPath(input.Source) {
			fields["sourcePath"] = input.Source
		}
		if tool == WorkspaceToolRead {
			if input.Offset >= 0 && input.Offset <= 1<<20 {
				fields["offsetBytes"] = input.Offset
			}
			if input.Maximum >= 4 && input.Maximum <= 32768 {
				fields["maximumBytes"] = input.Maximum
			}
		}
	}
	return fields
}

// ValidWorkspaceActivity rechecks each field against the selected tool at every transport boundary.
// ValidWorkspaceActivity повторно сверяет каждое поле с выбранным инструментом на границах транспорта.
func ValidWorkspaceActivity(tool string, value any) bool {
	fields, ok := value.(map[string]any)
	if !ok || len(fields) == 0 {
		return false
	}
	for key, v := range fields {
		text, _ := v.(string)
		valid := false
		switch key {
		case "command":
			valid = tool == WorkspaceToolExecute && ValidWorkspaceCommandName(text) && readableActivityText(text)
		case "directory":
			valid = tool == WorkspaceToolExecute && activityPath(text)
		case "argv":
			args, ok := stringSlice(v)
			if !ok || len(args) > 64 {
				return false
			}
			if !slices.Equal(args, projectedArguments(args)) {
				return false
			}
			valid = tool == WorkspaceToolExecute
		case "timeoutSeconds":
			valid = tool == WorkspaceToolExecute && boundedInteger(v, 1, MaximumSynchronousMCPToolTimeoutSeconds)
		case "commandOutcome":
			valid = tool == WorkspaceToolExecute && closedString(v, "POLICY_DENIED", "ADMISSION_UNVERIFIED", "EXECUTOR_UNAVAILABLE", "START_FAILED", "RESULT_UNCONFIRMED", "RESULT_WITHHELD", "PROCESS_EXIT", "TIMEOUT", "CANCELLED")
		case "exitCode":
			valid = tool == WorkspaceToolExecute && boundedInteger(v, -1, 255)
		case "outputBytes":
			valid = tool == WorkspaceToolExecute && boundedInteger(v, 0, 64<<10)
		case "truncated":
			valid = tool == WorkspaceToolExecute && booleanValue(v)
		case "status":
			valid = tool == WorkspaceToolExecute && closedString(v, "SUCCEEDED", "FAILED", "TIMED_OUT", "CANCELLED") || tool == WorkspaceToolWrite && v == "STAGED"
		case "path":
			valid = closedString(tool, WorkspaceToolList, WorkspaceToolRead, WorkspaceToolDownload, WorkspaceToolInstall, WorkspaceToolMkdir, WorkspaceToolRemove, WorkspaceToolWrite, WorkspaceToolCheckout) && activityPath(text)
		case "sourcePath":
			valid = tool == WorkspaceToolWrite && activityPath(text)
		case "offsetBytes":
			valid = tool == WorkspaceToolRead && boundedInteger(v, 0, 1<<20)
		case "maximumBytes":
			valid = tool == WorkspaceToolRead && boundedInteger(v, 4, 32768)
		case "bytes":
			valid = closedString(tool, WorkspaceToolRead, WorkspaceToolCheckout) && boundedInteger(v, 0, 8<<20) || tool == WorkspaceToolDownload && boundedInteger(v, 0, 1<<30)
		case "files":
			valid = closedString(tool, WorkspaceToolList, WorkspaceToolCheckout) && boundedInteger(v, 0, 10000)
		case "more":
			valid = closedString(tool, WorkspaceToolList, WorkspaceToolRead) && booleanValue(v)
		case "error":
			valid = tool == WorkspaceToolRead && v == "INVALID_RANGE"
		}
		if !valid {
			return false
		}
	}
	return true
}
