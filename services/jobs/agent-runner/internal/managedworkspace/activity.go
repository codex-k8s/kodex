package managedworkspace

import (
	"encoding/json"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// workspaceActivity builds a new snapshot for each revision. Only admitted return values can
// contribute counts and process outcomes. File contents, command output and errors remain private.
// workspaceActivity строит новый снимок каждой версии. Счётчики и исход процесса берутся только
// из допущенного результата. Содержимое файлов, вывод команды и тексты ошибок не публикуются.
func workspaceActivity(name string, count int, arguments json.RawMessage, value any, err error) map[string]any {
	parameters := map[string]any{"namespace": "workspace", "tool": name, "argument_count": count, "argument_shape": "OBJECT"}
	fields := runtimecontract.WorkspaceActivityRequest(name, arguments)
	if fields == nil {
		return parameters
	}
	if errors.Is(err, errReadRange) {
		fields["error"] = "INVALID_RANGE"
	}
	if err == nil {
		switch result := value.(type) {
		case CommandResult:
			fields["status"], fields["exitCode"] = result.Status, result.ExitCode
			fields["outputBytes"], fields["truncated"] = len(result.Output), result.Truncated
		case FileRead:
			fields["bytes"], fields["more"] = len(result.Text), result.NextOffset < result.Size
		case map[string]any:
			switch name {
			case runtimecontract.WorkspaceToolList:
				if entries, ok := result["entries"].([]File); ok {
					fields["files"], fields["more"] = len(entries), result["has_more"]
				}
			case runtimecontract.WorkspaceToolCheckout:
				fields["files"], fields["bytes"] = result["files"], result["bytes"]
			case runtimecontract.WorkspaceToolWrite:
				if result["status"] == "STAGED" {
					fields["status"] = "STAGED"
				}
			}
		}
	}
	if runtimecontract.ValidWorkspaceActivity(name, fields) {
		parameters["workspaceActivity"] = fields
	}
	return parameters
}
