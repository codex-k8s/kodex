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
// It restores the tool session and pending delivery into fresh SQLite without triggering the tool again.
// TestNativeV2LlamaStock запускает две независимые сессии с изолированным llama-server.
// Сессию с инструментом и ожидающую доставку восстанавливает в новой SQLite без повторного вызова инструмента.
func TestNativeV2LlamaStock(t *testing.T) {
	socket := os.Getenv("KODEX_TEST_LLAMA_SOCKET")
	if socket == "" {
		t.Skip("requires the isolated llama-server test script")
	}
	if os.Getenv("KODEX_TEST_MODEL_GATEWAY") == "" {
		t.Fatal("missing test gateway")
	}
	binary := qualifiedV2Binary(t)
	var requests, calls, checks atomic.Int32
	pendingID := "msg_" + strings.Repeat("a", 64)
	access := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var check struct {
			Purpose string   `json:"purpose"`
			IDs     []string `json:"native_ids"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/executions/lease_fixture/delivery-access" ||
			json.NewDecoder(r.Body).Decode(&check) != nil || check.Purpose != "MODEL" || len(check.IDs) != 1 || check.IDs[0] != pendingID {
			t.Error("unexpected restored attachment authorization")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		checks.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer access.Close()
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
	env = append(env, "KODEX_MODEL_FILE_ACCESS_URL="+access.URL+"/v1/executions/lease_fixture/delivery-access")
	mcp := namedManagedToolFixture(t, "get_stock", func(*http.Request) json.RawMessage {
		calls.Add(1)
		return json.RawMessage(`{"content":[{"type":"text","text":"stock=47"}]}`)
	})
	defer mcp.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	for i, turn := range []struct{ prompt, expected string }{
		{"Reply with the single word Ready.", `(?i)\bready\b`},
		{"Call kodex_get_stock once with value 1. Then report only the stock number returned by the tool.", `^[^0-9]*\b47\b[^0-9]*$`},
	} {
		root, location := t.TempDir(), t.TempDir()
		if err := os.Chmod(location, 0o700); err != nil {
			t.Fatal(err)
		}
		configure := func(config map[string]any) {
			if i == 1 {
				configureStockTool(config, mcp.URL)
			}
		}
		server := startV2FixtureWithEnvironment(t, binary, root, location, filepath.Join(root, "data"), url, env, configure)
		session := newV2FixtureSession(t, ctx, server.Client)
		result, err := server.Client.ExecuteV2Turn(ctx, session, location, Input{ID: fmt.Sprintf("msg_llama%024d", i), Text: turn.prompt, Delivery: DeliverySteer}, nil)
		if err != nil || !regexp.MustCompile(turn.expected).MatchString(result.FinalText) || calls.Load() != int32(i) || requests.Load() != int32(1+2*i) {
			t.Fatalf("incomplete inference at turn %d: calls=%d, requests=%d, error=%v", i, calls.Load(), requests.Load(), err)
		}
		if i != 1 {
			continue
		}
		file, err := NewAttachment("stock.txt", "text/plain", []byte("Use the previous result only."))
		if err != nil {
			t.Fatal(err)
		}
		pending := Input{ID: pendingID, Text: "What stock number did you report before? Do not use any tools. Reply with the number only.", Files: []Attachment{file}, Delivery: DeliveryQueue, WorkDelivery: true}
		if err := server.Client.Admit(ctx, session, pending); err != nil {
			t.Fatal(err)
		}
		checkpointPath := filepath.Join(t.TempDir(), "checkpoint.json")
		checkpoint, err := server.WriteV2StateCheckpoint(ctx, session, checkpointPath, "synthetic-placeholder")
		if err != nil {
			t.Fatal("could not save the pending request", err)
		}
		replacement := t.TempDir()
		dataRoot := filepath.Join(replacement, "data")
		if err := os.Mkdir(dataRoot, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := RestoreV2StateCheckpoint(dataRoot, checkpointPath, session, checkpoint.SHA256); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(root); err != nil {
			t.Fatal(err)
		}
		next := startV2FixtureWithEnvironment(t, binary, replacement, location, dataRoot, url, env, configure)
		assertV2Delivery(t, ctx, next.Client, session, pending, DeliveryPending)
		if err := next.Client.Admit(ctx, session, pending); err != nil {
			t.Fatal("idempotent admission failed on replacement", err)
		}
		result, err = next.Client.ExecuteV2Turn(ctx, session, location, pending, nil)
		if err != nil || !regexp.MustCompile(turn.expected).MatchString(result.FinalText) || calls.Load() != 1 || requests.Load() != 4 || checks.Load() != 1 {
			t.Fatalf("resume failed: calls=%d, requests=%d, checks=%d, error=%v", calls.Load(), requests.Load(), checks.Load(), err)
		}
		assertV2Delivery(t, ctx, next.Client, session, pending, DeliveryDelivered)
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
	if step == 4 && (bytes.Count(data, []byte("Use the previous result only.")) != 1 || bytes.Count(data, []byte("What stock number did you report before?")) != 1) {
		return false
	}
	if (step != 3 && step != 4) || calls != 1 {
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
