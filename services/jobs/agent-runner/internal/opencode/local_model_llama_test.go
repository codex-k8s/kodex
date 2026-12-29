package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestNativeV2LlamaStock exercises two independent native sessions against an isolated llama-server.
// No generated response or tool call is supplied by the test. Only the stock database is synthetic.
// TestNativeV2LlamaStock запускает две независимые сессии с изолированным llama-server.
// Ответы и вызов инструмента создаёт модель. Данные об остатках подготовлены для теста.
func TestNativeV2LlamaStock(t *testing.T) {
	socket := os.Getenv("KODEX_TEST_LLAMA_SOCKET")
	if socket == "" {
		t.Skip("requires the isolated llama-server test script")
	}
	if os.Getenv("KODEX_TEST_MODEL_GATEWAY") == "" {
		t.Fatal("missing test gateway")
	}
	binary := qualifiedV2Binary(t)
	var requests, calls atomic.Int32
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	proxy := httputil.ReverseProxy{Transport: transport, Rewrite: func(r *httputil.ProxyRequest) {
		r.Out.URL.Scheme = "http"
		r.Out.URL.Host = "localhost"
		r.Out.Host = "localhost"
	}, ModifyResponse: func(response *http.Response) error {
		if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
			return fmt.Errorf("expected streaming response, status %d", response.StatusCode)
		}
		return nil
	}}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := requests.Add(1)
		data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil || len(data) >= 1<<20 || r.Host != "192.168.10.50:8080" || r.Method != http.MethodPost ||
			r.URL.RequestURI() != "/api/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer synthetic-placeholder" ||
			r.Header.Get("Proxy-Authorization") != "" || !validLlamaStockRequest(data, step, calls.Load()) {
			t.Errorf("unexpected inference request at step %d", step)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		proxy.ServeHTTP(w, r)
	}))
	defer model.Close()
	home := t.TempDir()
	url, env := localGatewayFixture(t, home, model)
	mcp := namedManagedToolFixture(t, "get_stock", func(*http.Request) json.RawMessage {
		calls.Add(1)
		return json.RawMessage(`{"content":[{"type":"text","text":"stock=47"}]}`)
	})
	defer mcp.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	for i, turn := range []struct{ prompt, expected string }{
		{"Reply with the single word Ready.", `(?i)\bready\b`},
		{"Call kodex_get_stock once with value 1. Then report only the stock number returned by the tool.", `^[^0-9]*\b47\b[^0-9]*$`},
	} {
		root := t.TempDir()
		server := startV2FixtureWithEnvironment(t, binary, root, root, filepath.Join(root, "data"), url, env, func(config map[string]any) {
			if i == 1 {
				configureStockTool(config, mcp.URL)
			}
		})
		session := newV2FixtureSession(t, ctx, server.Client)
		result, err := server.Client.ExecuteV2Turn(ctx, session, root, Input{ID: fmt.Sprintf("msg_llama%024d", i), Text: turn.prompt, Delivery: DeliverySteer}, nil)
		if err != nil || !regexp.MustCompile(turn.expected).MatchString(result.FinalText) || calls.Load() != int32(i) || requests.Load() != int32(1+2*i) {
			t.Fatalf("incomplete inference at turn %d: calls=%d, requests=%d, error=%v", i, calls.Load(), requests.Load(), err)
		}
	}
}

// validLlamaStockRequest checks the ordered stream requests, including the native tool ID and its only result.
// validLlamaStockRequest сверяет порядок потоковых запросов, идентификатор вызова и единственный результат.
func validLlamaStockRequest(data []byte, step, calls int32) bool {
	var req struct {
		Stream   bool
		Model    string
		Tools    []struct{ Function struct{ Name string } }
		Messages []struct {
			Role    string
			ID      string `json:"tool_call_id"`
			Content json.RawMessage
			Calls   []struct {
				ID       string
				Function struct{ Name, Arguments string }
			} `json:"tool_calls"`
		}
	}
	if json.Unmarshal(data, &req) != nil || !req.Stream || req.Model != "synthetic" {
		return false
	}
	if step == 1 {
		return len(req.Tools) == 0 && calls == 0
	}
	if len(req.Tools) != 1 || req.Tools[0].Function.Name != "kodex_get_stock" {
		return false
	}
	if step == 2 {
		return calls == 0
	}
	if step != 3 || calls != 1 {
		return false
	}
	var id string
	results := 0
	for _, message := range req.Messages {
		if len(message.Calls) > 0 {
			if message.Role != "assistant" || id != "" || len(message.Calls) != 1 {
				return false
			}
			call := message.Calls[0]
			var args struct{ Value int }
			if call.ID == "" || call.Function.Name != "kodex_get_stock" || json.Unmarshal([]byte(call.Function.Arguments), &args) != nil || args.Value != 1 {
				return false
			}
			id = call.ID
		}
		if message.Role == "tool" {
			if id == "" || message.ID != id || !bytes.Contains(message.Content, []byte("stock=47")) {
				return false
			}
			results++
		}
	}
	return results == 1
}
