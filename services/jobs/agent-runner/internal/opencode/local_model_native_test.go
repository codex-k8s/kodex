package opencode

import (
	"os"
	"os/exec"
	"path/filepath"

	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// localGatewayFixture runs the real egress handler with synthetic authorization and a single pinned origin.
// The module-only test still exercises streaming when the companion test binary has not been built.
// localGatewayFixture запускает штатный шлюз с тестовым допуском и одной закреплённой целью.
// Без соседнего тестового бинарника проверка модуля всё равно проверяет потоковый ответ.
func localGatewayFixture(t *testing.T, home string, model *httptest.Server) (string, []string) {
	t.Helper()
	binary := os.Getenv("KODEX_TEST_MODEL_GATEWAY")
	if binary == "" {
		return model.URL + "/api/v1", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 145*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestLocalModelBridge$", "-test.timeout=140s")
	cmd.Env = []string{"KODEX_TEST_MODEL_ORIGIN=" + model.Listener.Addr().String()}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error("model gateway failed")
		}
	})
	var ready struct{ Model, Proxy, CA string }
	if err := json.NewDecoder(out).Decode(&ready); err != nil || ready.Proxy == "" || ready.CA == "" || !strings.HasSuffix(ready.Model, ".model.invalid/api/v1") {
		t.Fatal("test gateway did not become ready")
	}
	ca := filepath.Join(home, "proxy-ca.crt")
	if err := os.WriteFile(ca, []byte(ready.CA), 0600); err != nil {
		t.Fatal(err)
	}
	return ready.Model, []string{"HTTPS_PROXY=" + ready.Proxy, "HTTP_PROXY=" + ready.Proxy, "NO_PROXY=127.0.0.1,localhost", "NODE_EXTRA_CA_CERTS=" + ca, "SSL_CERT_FILE=" + ca}
}

// TestNativeV2LocalModelStock checks real OpenCode streaming and signed MCP delivery against a local Chat Completions server.
// TestNativeV2LocalModelStock проверяет поток OpenCode и подписанный вызов MCP с локальным сервером Chat Completions.
func TestNativeV2LocalModelStock(t *testing.T) {
	binary := qualifiedV2Binary(t)
	var requests, calls atomic.Int32
	mcp := namedManagedToolFixture(t, "get_stock", func(*http.Request) json.RawMessage {
		calls.Add(1)
		return json.RawMessage(`{"content":[{"type":"text","text":"stock=47"}]}`)
	})
	defer mcp.Close()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Stream   bool
			Messages []struct {
				Role    string
				ID      string `json:"tool_call_id"`
				Content json.RawMessage
			}
			Tools []struct{ Function struct{ Name string } }
		}
		if os.Getenv("KODEX_TEST_MODEL_GATEWAY") != "" && (r.Host != "192.168.10.50:8080" || r.TLS != nil || r.Header.Get("Proxy-Authorization") != "") {
			t.Error("unexpected local origin transport")
		}
		if r.Method != "POST" || r.URL.Path != "/api/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer synthetic-placeholder" || json.NewDecoder(r.Body).Decode(&body) != nil || !body.Stream {
			t.Error("unexpected local inference request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch requests.Add(1) {
		case 1:
			writeV2FixtureText(w, "Ready")
		case 2:
			if len(body.Tools) != 1 || body.Tools[0].Function.Name != "kodex_get_stock" {
				t.Error("wrong MCP tool")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"id":"chatcmpl-stock","object":"chat.completion.chunk","created":1,"model":"synthetic","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_stock_1","type":"function","function":{"name":"kodex_get_stock","arguments":"{\"value\":"}}]},"finish_reason":null}]}

`)
			w.(http.Flusher).Flush()
			fmt.Fprint(w, `data: {"id":"chatcmpl-stock","object":"chat.completion.chunk","created":1,"model":"synthetic","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]},"finish_reason":null}]}

data: {"id":"chatcmpl-stock","object":"chat.completion.chunk","created":1,"model":"synthetic","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]

`)
		case 3:
			count := 0
			for _, m := range body.Messages {
				if m.Role == "tool" && m.ID == "call_stock_1" && strings.Contains(string(m.Content), "stock=47") {
					count++
				}
			}
			if count != 1 || calls.Load() != 1 {
				t.Error("missing or duplicate stock result")
			}
			writeV2FixtureText(w, "47")
		default:
			t.Error("unexpected additional inference")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer model.Close()
	home := t.TempDir()
	modelURL, env := localGatewayFixture(t, home, model)
	server := startV2FixtureWithEnvironment(t, binary, home, home, filepath.Join(home, "data"), modelURL, env, func(config map[string]any) {
		configureStockTool(config, mcp.URL)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	session := newV2FixtureSession(t, ctx, server.Client)
	for i, want := range []string{"Ready", "47"} {
		result, err := server.Client.ExecuteV2Turn(ctx, session, home, Input{ID: fmt.Sprintf("msg_stock%024d", i), Text: []string{"Confirm availability", "Look up stock"}[i], Delivery: DeliverySteer}, nil)
		if err != nil || result.FinalText != want || calls.Load() != int32(i) {
			t.Fatalf("turn %d incomplete, calls=%d, requests=%d, error=%v", i, calls.Load(), requests.Load(), err)
		}
	}
	if requests.Load() != 3 {
		t.Fatal("unexpected model request count")
	}
}

// configureStockTool limits the native client's permissions to the stock lookup of this test.
// configureStockTool ограничивает полномочия нативного клиента чтением остатка в этом тесте.
func configureStockTool(config map[string]any, endpoint string) {
	fixtureMCPConfig(endpoint)(config)
	rules := config["policies"].([]map[string]string)
	rules[len(rules)-1]["resource"] = "kodex_get_stock:*"
	config["permissions"].([]map[string]string)[0]["action"] = "kodex_get_stock"
}
