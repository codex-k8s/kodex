package opencode

import (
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
	server := startV2Fixture(t, binary, home, home, model.URL+"/api/v1", func(config map[string]any) {
		fixtureMCPConfig(mcp.URL)(config)
		rules := config["policies"].([]map[string]string)
		rules[len(rules)-1]["resource"] = "kodex_get_stock:*"
		config["permissions"].([]map[string]string)[0]["action"] = "kodex_get_stock"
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
