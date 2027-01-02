package managedworkspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

var (
	// errSchema rejects malformed parameters before any call is admitted.
	// errSchema отклоняет неверные параметры до допуска вызова.
	errSchema = errors.New("Invalid workspace arguments. Check the current tool schema. No operation was started.")
	// errCommandInput retains executor error classification without implying an uncertain run.
	// errCommandInput сохраняет класс ошибки исполнителя при доказанном отсутствии запуска.
	errCommandInput = fmt.Errorf("invalid command arguments: %w", errExecutor)
	// errAdmission covers denied or unverifiable current owner permission.
	// errAdmission обозначает отказ или неподтверждённое разрешение владельца.
	errAdmission = errors.New("Workspace access was denied or could not be verified. No operation was started.")
	// errInvalidPath signals a lexical selector error without echoing the submitted path.
	// errInvalidPath обозначает неверную форму пути без возврата переданного значения.
	errInvalidPath = errors.New("Invalid workspace path. Use a canonical relative selector under work or a top-level outbox entry.")
	// errMissing identifies absence only inside an authorized, open work root.
	// errMissing означает отсутствие только внутри открытого разрешённого каталога.
	errMissing = errors.New("No entry at this relative path in the current workspace. Check the current attachment manifest or list the parent directory.")
	// errAccess covers confinement and late permission denials without disclosing metadata.
	// errAccess обозначает запрет ядра или поздний отказ без раскрытия метаданных.
	errAccess = errors.New("Workspace access denied or no longer verified.")
	// errReadContent distinguishes an unsupported file from a missing one.
	// errReadContent отделяет неподдерживаемый тип содержимого от отсутствия файла.
	errReadContent = errors.New("Workspace text read requires a bounded UTF-8 file and a valid byte offset.")
)

// safeWorkspaceDiagnostic exposes only known single failures. A joined failure or unknown
// command outcome never receives guidance suggesting a corrected call.
// safeWorkspaceDiagnostic выдаёт только известные одиночные ошибки. Смешанная ошибка или
// неизвестный исход команды не получают подсказку для повторного вызова.
func safeWorkspaceDiagnostic(err error, input runtimecontract.RunnerInput) (string, bool) {
	switch err {
	case errGit, errGitDecision, errSchema, errReadRange, errAdmission, errInvalidPath, errAccess, errMissing, errReadContent:
		return err.Error(), true
	case errCommandDenied, errCommandConnect, errCommandStart, errCommandAfter, errCommandUnknown:
		return err.Error(), true
	case errCommandInput:
		return fmt.Sprintf("Invalid command. No program was started. Use an allowed program name, separate string arguments, directory work or its subdirectory and integer timeout_seconds from 1 to %d. Service messages and skip markers are not commands.", input.EnvironmentPolicy.Resources.CommandTimeoutSeconds()), true
	}
	return "", false
}

// validateToolArguments enforces the published schema of this revision before admission or
// activity recording. Additional checks constrain the executor wire, paths and script payload.
// validateToolArguments проверяет выданную схему до допуска и записи активности.
// Дополнительно ограничивает параметры исполнителя, пути и текст команды.
func validateToolArguments(input runtimecontract.RunnerInput, name string, raw json.RawMessage) (int, ExecutorRequest, error) {
	var request ExecutorRequest
	var fields map[string]any
	if internalrpcauth.DecodeStrictJSON(raw, &fields) != nil || fields == nil {
		return 0, request, errSchema
	}
	for key, field := range fields {
		if number, ok := field.(json.Number); ok {
			if _, err := number.Int64(); err != nil {
				return 0, request, errSchema
			}
		}
		switch key {
		case "path", "source_path", "destination":
			if selector, ok := field.(string); ok {
				if _, valid := runtimecontract.ManagedWorkspacePath(input, selector); !valid {
					return 0, request, errInvalidPath
				}
			}
		}
	}
	for _, tool := range Tools(input) {
		if tool["name"] != name {
			continue
		}
		if name == runtimecontract.WorkspaceToolExecute {
			if command, ok := fields["command"].(string); ok && runtimecontract.ValidWorkspaceCommandName(command) && !runtimecontract.RuntimeWorkspaceCommandAllowed(input, command) {
				return 0, request, errCommandDenied
			}
		}
		if !validToolObject(tool["inputSchema"], fields) {
			switch name {
			case runtimecontract.WorkspaceToolExecute:
				return 0, request, errCommandInput
			case runtimecontract.WorkspaceToolRead:
				if invalidReadRange(fields) {
					return 0, request, errReadRange
				}
			}
			return 0, request, errSchema
		}
		if name == runtimecontract.WorkspaceToolExecute {
			var params struct {
				Command   string   `json:"command"`
				Arguments []string `json:"arguments"`
				Directory string   `json:"directory"`
				Timeout   int      `json:"timeout_seconds"`
			}
			if internalrpcauth.DecodeStrictJSON(raw, &params) != nil || !runtimecontract.RuntimeWorkspaceCommandAllowed(input, params.Command) {
				return 0, request, errCommandInput
			}
			request = ExecutorRequest{Action: "RUN", Binding: input.InputDigest, Command: params.Command, Arguments: params.Arguments, Directory: params.Directory, TimeoutSeconds: params.Timeout}
			if !validCommandArguments(request) || request.TimeoutSeconds > input.EnvironmentPolicy.Resources.CommandTimeoutSeconds() {
				return 0, request, errCommandInput
			}
		}
		return len(fields), request, nil
	}
	return 0, request, errAdmission
}

// validToolObject compiles only the local producer schema and disables external loading.
// validToolObject компилирует только локальную схему и закрывает загрузку внешних ресурсов.
func validToolObject(schema any, fields map[string]any) bool {
	// resource is local to this compiler and cannot select a network endpoint.
	// resource действует только внутри компилятора и не может указать сетевой адрес.
	const resource = "urn:kodex:workspace:arguments"
	raw, err := json.Marshal(schema)
	var document map[string]any
	if err != nil || json.Unmarshal(raw, &document) != nil {
		return false
	}
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(jsonschema.SchemeURLLoader{})
	compiler.DefaultDraft(jsonschema.Draft2020)
	if compiler.AddResource(resource, document) != nil {
		return false
	}
	compiled, err := compiler.Compile(resource)
	return err == nil && compiled.Validate(fields) == nil
}

// invalidReadRange preserves a precise bounded diagnostic for correctable chunk sizes.
// invalidReadRange сохраняет точную подсказку для исправления размера читаемой части.
func invalidReadRange(fields map[string]any) bool {
	for _, key := range []string{"offset_bytes", "maximum_bytes"} {
		if number, ok := fields[key].(json.Number); ok {
			value, _ := number.Int64()
			if key == "offset_bytes" && (value < 0 || value > maximumFileBytes) ||
				key == "maximum_bytes" && (value < 4 || value > 32768) {
				return true
			}
		}
	}
	return false
}

// serviceCommand checks the executable or interpreter source slot, never ordinary data
// arguments. This filter catches protocol mistakes and grants no isolation or authority.
// serviceCommand проверяет имя программы и позицию исходного текста интерпретатора,
// сохраняя обычные аргументы данных. Фильтр ловит ошибки протокола и прав не выдаёт.
func serviceCommand(command string, arguments []string) bool {
	if serviceMarker(command) {
		return true
	}
	switch command {
	case "bash", "sh", "dash", "ash", "zsh", "ksh", "fish", "python", "python3", "node":
	default:
		return false
	}
	for index, argument := range arguments {
		if argument == "-" {
			return false
		}
		if !strings.HasPrefix(argument, "-") {
			return serviceMarker(argument)
		}
		if argument == "--" || argument == "--eval" || argument == "-e" && command == "node" ||
			!strings.HasPrefix(argument, "--") && strings.Contains(argument, "c") {
			return index+1 == len(arguments) || serviceMarker(arguments[index+1])
		}
	}
	return false
}

// serviceMarker recognizes standalone control words and explicit model-protocol envelopes.
// serviceMarker распознаёт отдельные служебные слова и явные конверты протокола модели.
func serviceMarker(value string) bool {
	text := strings.ToLower(strings.TrimSpace(value))
	for _, prefix := range []string{"<|", "<think>", "<tool_call>", "<tool_response>", "<system", "<assistant", "[system]", "[assistant]", "assistant to=", "assistant:", "system:", "служебное сообщение:", "пропуск действия:", "skip action:", "\ue000kodex_file_access."} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	text = strings.Trim(text, "[]<>_(){}*#.!- \t\r\n")
	switch strings.Join(strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(text)), " ") {
	case "", "skip", "skipped", "skip action", "skip tool", "skip tool call", "skip command", "no action", "no action needed", "no tool", "no tool call", "no tool needed", "noop", "no op", "none", "null", "пропуск", "пропустить", "пропускаю", "пропуск действия", "пропустить действие", "действие пропущено", "без действий":
		return true
	}
	return false
}
