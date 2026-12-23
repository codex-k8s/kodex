package managedworkspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
)

// workspaceActivity projects each phase independently. Only values admitted after the final
// authority check can contribute file text, command streams or process outcomes.
// workspaceActivity строит отдельный снимок каждой фазы. Только после итоговой проверки прав
// в него могут попасть текст файла, потоки команды и исход процесса.
func workspaceActivity(name string, count int, arguments json.RawMessage, value any, err error) map[string]any {
	parameters := map[string]any{"namespace": "workspace", "tool": name, "argument_count": count, "argument_shape": "OBJECT"}
	if name == runtimecontract.WorkspaceToolExecute && err != nil {
		parameters["workspaceActivity"] = map[string]any{"commandOutcome": commandOutcome(err)}
		return parameters
	}
	fields := runtimecontract.WorkspaceActivityRequest(name, arguments)
	var request map[string]any
	if fields == nil || json.Unmarshal(arguments, &request) != nil {
		return parameters
	}
	delete(request, "expected_sha256")
	delete(request, "connection_ref")
	delete(request, "commit_sha")
	for _, key := range []string{"source_url", "url"} {
		if raw, ok := request[key].(string); ok {
			request[key] = runtimecontract.PublicWebActivity(raw)["url"]
		}
	}
	detail := map[string]any{}
	// Не показываем содержимое файла с закрытым именем даже при отсутствии явных меток в тексте.
	restricted := request["path"] != nil && fields["path"] == nil || request["source_path"] != nil && fields["sourcePath"] == nil
	if !restricted {
		detail["request"] = runtimecontract.ActivityJSON(request)
	}
	if err != nil {
		switch {
		case err == errMissing, err == errAccess, err == errReadContent, err == errInvalidPath:
			detail["error"] = err.Error()
		case errors.Is(err, errReadRange):
			fields["error"] = "INVALID_RANGE"
			detail["error"] = errReadRange.Error()
		case errors.Is(err, errCheckout):
			detail["error"] = checkoutDiagnostic(err).Error()
		case errors.Is(err, filetransfer.ErrDownloadDenied):
			detail["error"] = filetransfer.ErrDownloadDenied.Error()
		case errors.Is(err, filetransfer.ErrDownloadContent):
			detail["error"] = filetransfer.ErrDownloadContent.Error()
		case errors.Is(err, errExecutor):
			detail["error"] = errExecutor.Error()
		case errors.Is(err, errPackageArchiveDenied):
			detail["error"] = errPackageArchiveDenied.Error()
		case errors.Is(err, errPackageInstall):
			detail["error"] = errPackageInstall.Error()
		default:
			detail["error"] = errFiles.Error()
		}
	} else {
		switch result := value.(type) {
		case CommandResult:
			fields["status"] = result.Status
			switch result.Status {
			case "TIMED_OUT":
				fields["commandOutcome"] = "TIMEOUT"
			case "CANCELLED":
				fields["commandOutcome"] = "CANCELLED"
			case "SUCCEEDED", "FAILED":
				if result.ExitCode >= 0 && result.ExitCode <= 255 {
					fields["commandOutcome"] = "PROCESS_EXIT"
					fields["exitCode"] = result.ExitCode
				} else {
					fields["commandOutcome"] = "RESULT_UNCONFIRMED"
				}
			}
			fields["outputBytes"], fields["truncated"] = len(result.Output), result.Truncated
			if requestText, ok := detail["request"].(string); !ok || strings.Contains(requestText, "•••") {
				// Команда могла прочитать закрытый источник без явной метки в выводе.
				detail["response"] = "•••"
			} else if result.streams != nil {
				detail["stdout"], detail["stderr"] = result.streams.Stdout, result.streams.Stderr
			} else if result.Output != "" {
				detail["response"] = result.Output
			}
			if result.Truncated {
				detail["truncated"] = true
			}
		case FileRead:
			fields["bytes"], fields["more"] = len(result.Text), result.NextOffset < result.Size
			if !restricted {
				detail["response"] = result.Text
			}
		case map[string]any:
			switch name {
			case runtimecontract.WorkspaceToolList:
				if entries, ok := result["entries"].([]File); ok {
					fields["files"], fields["more"] = len(entries), result["has_more"]
					var lines strings.Builder
					for _, entry := range entries {
						fmt.Fprintf(&lines, "%s · %s · %d B\n", entry.Path, entry.Kind, entry.Size)
					}
					if !restricted {
						detail["response"] = lines.String()
					}
				}
			case runtimecontract.WorkspaceToolCheckout:
				fields["files"], fields["bytes"] = result["files"], result["bytes"]
			case runtimecontract.WorkspaceToolDownload:
				fields["bytes"] = result["size_bytes"]
			case runtimecontract.WorkspaceToolWrite, runtimecontract.WorkspaceToolInstall, runtimecontract.WorkspaceToolMkdir, runtimecontract.WorkspaceToolRemove:
				if result["status"] == "STAGED" {
					fields["status"] = "STAGED"
				}
				if !restricted {
					receipt := map[string]any{"path": request["path"]}
					if status, ok := result["status"]; ok {
						receipt["status"] = status
					}
					detail["response"] = runtimecontract.ActivityJSON(receipt)
				}
			}
		}
	}
	if runtimecontract.ValidWorkspaceActivity(name, fields) {
		parameters["workspaceActivity"] = fields
	}
	runtimecontract.AddUserActivity(parameters, detail, 3<<10)
	return parameters
}
