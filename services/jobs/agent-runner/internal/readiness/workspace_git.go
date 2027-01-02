package readiness

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// allowModelIntegration keeps private Git payloads off the model-facing MCP route.
// Reuse the exact checked bytes. Reject batches, conflicting keys and opaque request bodies.
// allowModelIntegration закрывает модели доступ к содержимому пакетов Git через основной MCP.
// Пересылает проверенные байты, отвергает массивы, конфликтующие ключи и непрозрачный ввод.
func allowModelIntegration(request *http.Request, input runtimecontract.RunnerInput) bool {
	reserved := map[string]bool{}
	for _, grant := range input.IntegrationGrants {
		if runtimecontract.WorkspaceGitOperation(grant.Operation) || runtimecontract.WorkspaceGitOperation(grant.CapabilityKey) {
			reserved[grant.Ref] = true
		}
	}
	if len(reserved) == 0 {
		return true
	}
	if request.Method != http.MethodPost {
		return request.ContentLength == 0 && len(request.TransferEncoding) == 0
	}
	raw, err := io.ReadAll(io.LimitReader(request.Body, maximumMCPBodyBytes+1))
	request.Body.Close()
	request.Body = io.NopCloser(bytes.NewReader(raw))
	var envelope map[string]json.RawMessage
	var version, method string
	if err != nil || len(raw) > maximumMCPBodyBytes || request.Header.Get("Content-Encoding") != "" ||
		internalrpcauth.DecodeStrictJSON(raw, &envelope) != nil || json.Unmarshal(envelope["jsonrpc"], &version) != nil || version != "2.0" ||
		json.Unmarshal(envelope["method"], &method) != nil || method == "" {
		return false
	}
	for key := range envelope {
		switch key {
		case "jsonrpc", "id", "method", "params":
		default:
			return false
		}
	}
	if method != "tools/call" {
		return true
	}
	var params map[string]json.RawMessage
	var name string
	if json.Unmarshal(envelope["params"], &params) != nil || json.Unmarshal(params["name"], &name) != nil || name == "" {
		return false
	}
	for key := range params {
		switch key {
		case "name", "arguments", "_meta":
		default:
			return false
		}
	}
	if name != "invoke_integration" {
		return true
	}
	var args map[string]json.RawMessage
	var grant string
	if json.Unmarshal(params["arguments"], &args) != nil || len(args) != 2 || args["input"] == nil ||
		json.Unmarshal(args["grant_ref"], &grant) != nil || grant == "" || strings.TrimSpace(grant) != grant {
		return false
	}
	return !reserved[grant]
}
