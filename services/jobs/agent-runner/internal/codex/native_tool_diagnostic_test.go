package codex

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// runNativeToolDiagnosticFixture sends signed requests through both real loopback routes
// in the isolated provider namespace. A synthetic Unix peer returns errors, private content
// and an invalid receipt. Only the closed outcome and operation may reach the turn logger.
// runNativeToolDiagnosticFixture проверяет оба маршрута подписанными запросами в изолированном
// окружении провайдера. Синтетический сервер Unix возвращает ошибки, закрытые данные и неверную
// квитанцию. В журнал хода разрешено передавать только закрытый исход и операцию.
func runNativeToolDiagnosticFixture(t *testing.T) {
	t.Helper()
	input := nativeHandshakeInput()
	input.ModelProvider = openCodeInputFixture().ModelProvider
	input.Mode, input.AssistantScope = runtimecontract.RunnerModeTurn, runtimecontract.AssistantScopeNone
	input.LeaseRef, input.LeaseFence, input.LeaseGeneration = "lea_PRIVATE001", "PRIVATE-fence", 1
	input.WorkspaceAccess, input.Capabilities = "workspace-write", []string{runtimecontract.ArtifactCapability, "platform.run.launch"}
	input.WorkspacePolicy = runtimecontract.RuntimeWorkspacePolicyV1()
	input.EnvironmentPolicy = runtimecontract.DefaultRuntimeEnvironmentPolicy()
	input.EnvironmentPolicy.ManagedWorkspace = true
	input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "Go", Command: "go"}}
	cases := []struct{ tool, path, server, operation, state, reply string }{
		{"propose_run_metadata", "/mcp", "kodex", "propose_run_metadata", "SUCCEEDED", `"result":{"content":[{"type":"text","text":"PRIVATE"}]}`},
		{runtimecontract.WorkspaceToolList, "/workspace/mcp", "workspace", runtimecontract.WorkspaceToolList, "FAILED", `"result":{"isError":true,"content":[{"type":"text","text":"PRIVATE"}]}`},
		{runtimecontract.WorkspaceToolExecute, "/workspace/mcp", "workspace", runtimecontract.WorkspaceToolExecute, "FAILED", `"result":{"isError":false,"structuredContent":{"status":"FAILED","output":"PRIVATE"}}`},
		{"get_workflow_catalog", "/mcp", "kodex", "get_workflow_catalog", "FAILED", `"result":{"isError":true,"structuredContent":{"guidance":"PRIVATE"}}`},
		{"get_workflow_catalog", "/mcp", "kodex", "get_workflow_catalog", "UNKNOWN", `"result":{}`},
		{"PRIVATE_unknown", "/mcp", "kodex", "UNKNOWN", "FAILED", `"error":{"code":-32601,"message":"PRIVATE"}`},
		{runtimecontract.WorkspaceToolExecute, "/workspace/mcp", "workspace", runtimecontract.WorkspaceToolExecute, "UNKNOWN", `"result":{"structuredContent":{"status":"PRIVATE"}}`},
		{"propose_run_metadata", "/mcp", "kodex", "propose_run_metadata", "UNKNOWN", ""},
	}
	const socket = "/run/kodex/provider/mcp-authority.sock"
	var count atomic.Int32
	peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index := int(count.Add(1)) - 1
		var rpc struct {
			ID string `json:"id"`
		}
		if index >= len(cases) || r.URL.Path != cases[index].path || json.NewDecoder(r.Body).Decode(&rpc) != nil || !strings.HasPrefix(rpc.ID, "ncall_") {
			t.Error("unexpected authority request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if cases[index].reply == "" {
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":"PRIVATE","result":{}}`)
			return
		}
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":"`+rpc.ID+`",`+cases[index].reply+`}`)
	}))
	_ = peer.Listener.Close()
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	peer.Listener = listener
	peer.Start()
	defer peer.Close()
	key := strings.Repeat("b", 64)
	var logs bytes.Buffer
	bridge, err := startProviderMCPBridge(t.Context(), socket, key, input, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	client := &http.Client{Timeout: 3 * time.Second}
	for i, c := range cases {
		payload := `{"session_id":"ses_PRIVATE","call_id":"call_PRIVATE` + strconv.Itoa(i) + `","tool":"` + c.server + "_" + c.tool + `","revision":"` + input.RuntimeRevisionDigest + `","input":{"operation":"PRIVATE","state":"PRIVATE"}}`
		mac := hmac.New(sha256.New, []byte(key))
		_, _ = mac.Write([]byte(payload))
		params := map[string]any{"name": c.tool, "arguments": map[string]any{"operation": "PRIVATE", "state": "PRIVATE", "__kodex_native": map[string]string{"payload": payload, "mac": hex.EncodeToString(mac.Sum(nil))}}}
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": params})
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, strings.TrimSuffix(bridge.URL(), "/mcp")+c.path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || c.reply != "" && (resp.StatusCode != http.StatusOK || !bytes.Contains(wire, []byte(`"id":7`))) || c.reply == "" && resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("wire outcome changed for call %d", i)
		}
	}
	if bridge.server.Shutdown(t.Context()) != nil || int(count.Load()) != len(cases) || strings.Contains(logs.String(), "PRIVATE") || strings.Contains(logs.String(), key) {
		t.Fatal("lost, duplicated or unsafe tool diagnostic")
	}
	lines := bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n"))
	if len(lines) != len(cases) {
		t.Fatalf("unexpected tool diagnostic count %d", len(lines))
	}
	for i, c := range cases {
		var record map[string]any
		if json.Unmarshal(lines[i], &record) != nil || record["turn_ref"] != input.TurnRef || record["run_ref"] != input.RunRef || record["node_ref"] != input.NodeRef || record["session_ref"] != input.SessionRef || record["attempt"] != float64(input.Attempt) || record["activity"] != "tool_call" || record["tool_kind"] != c.server || record["operation"] != c.operation || record["state"] != c.state || record["duration_ms"] == nil {
			t.Fatalf("incorrect tool diagnostic for call %d", i)
		}
	}
}
