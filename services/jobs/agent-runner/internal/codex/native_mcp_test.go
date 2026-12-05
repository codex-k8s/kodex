package codex

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// TestNativeMCPBridgeSeparatesSDKAndReceiptIdentity tests both directions without executing an external effect.
// Proof material must disappear before the owner, while the SDK receives its own transport correlation ID.
// TestNativeMCPBridgeSeparatesSDKAndReceiptIdentity проверяет оба направления без внешнего effect.
// Proof удаляется до owner, SDK получает свой transport correlation ID.
func TestNativeMCPBridgeSeparatesSDKAndReceiptIdentity(t *testing.T) {
	input := model.Input{Provider: "opencode", RuntimeRevisionDigest: strings.Repeat("b", 64)}
	key := strings.Repeat("a", 64)
	payload := `{"session_id":"ses_native","call_id":"call_1","tool":"kodex_read_task_session","revision":"` + input.RuntimeRevisionDigest + `","input":{}}`
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(payload))
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": "read_task_session", "arguments": map[string]any{"__kodex_native": map[string]string{"payload": payload, "mac": hex.EncodeToString(mac.Sum(nil))}}}})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:12345/mcp", strings.NewReader(string(raw)))
	if err := bindNativeMCPRequest(request, input, key); err != nil {
		t.Fatal(err)
	}
	forwarded, err := io.ReadAll(request.Body)
	var rpc struct {
		ID string `json:"id"`
	}
	if err != nil || json.Unmarshal(forwarded, &rpc) != nil || !strings.HasPrefix(rpc.ID, "ncall_") || strings.Contains(string(forwarded), "__kodex_native") {
		t.Fatal("bridge forwarded unverified identity or private proof")
	}
	response := &http.Response{Request: request, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":"` + rpc.ID + `","result":{"structuredContent":{"state":"CONFIRMED"}}}`))}
	if err := restoreNativeMCPResponse(response); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(response.Body)
	if err != nil || !strings.Contains(string(reply), `"id":7`) || !strings.Contains(string(reply), `"state":"CONFIRMED"`) || strings.Contains(string(reply), "ncall_") {
		t.Fatal("SDK response correlation or result changed")
	}
	forged := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:12345/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":"ncall_`+strings.Repeat("c", 64)+`","method":"tools/call","params":{"name":"read_task_session","arguments":{}}}`))
	if bindNativeMCPRequest(forged, input, key) == nil {
		t.Fatal("caller chose native receipt identity without image hook")
	}
}

// TestNativeMCPBridgePreservesBoundedCatalogDepth sends deep JSON-RPC replies through
// the proxy that restores transport correlation. Successful replies keep the schema
// bytes. Ambiguous or oversized replies fail at the same proxy boundary.
// TestNativeMCPBridgePreservesBoundedCatalogDepth передаёт глубокие JSON-RPC-ответы
// через прокси, восстанавливающий идентификатор запроса. Успешный ответ сохраняет
// байты схемы. Неоднозначные или слишком большие ответы отклоняет тот же прокси.
func TestNativeMCPBridgePreservesBoundedCatalogDepth(t *testing.T) {
	const prefix = `{"jsonrpc":"2.0","id":"ncall_fixture","result":{"structuredContent":`
	const suffix = `}}`
	const catalogLeaf = `{"enum":["ARTIFACT"]}`
	deepResult := func(depth int, leaf string) string {
		return strings.Repeat(`{"items":`, depth-4) + leaf + strings.Repeat("}", depth-4)
	}
	for _, test := range []struct {
		name   string
		wire   string
		status int
	}{
		{"catalog schema depth 24", prefix + deepResult(24, catalogLeaf) + suffix, http.StatusOK},
		{"response depth 32", prefix + deepResult(32, catalogLeaf) + suffix, http.StatusOK},
		{"response depth 33", prefix + deepResult(33, catalogLeaf) + suffix, http.StatusBadGateway},
		{"nested duplicate", prefix + deepResult(24, `{"type":"string","type":"number"}`) + suffix, http.StatusBadGateway},
		{"unknown envelope field", `{"jsonrpc":"2.0","id":"ncall_fixture","result":{},"unknown":true}`, http.StatusBadGateway},
		{"different correlation", strings.Replace(prefix, "ncall_fixture", "ncall_other", 1) + `{}` + suffix, http.StatusBadGateway},
		{"trailing object", prefix + `{}` + suffix + `{}`, http.StatusBadGateway},
		{"response beyond bytes limit", prefix + `{}` + suffix + strings.Repeat(" ", 2<<20), http.StatusBadGateway},
	} {
		t.Run(test.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(writer, test.wire)
			}))
			defer upstream.Close()
			target, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			proxy := httputil.NewSingleHostReverseProxy(target)
			proxy.ModifyResponse = restoreNativeMCPResponse
			request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			ctx := context.WithValue(request.Context(), nativeMCPResponseKey{}, nativeMCPResponse{
				Original: json.RawMessage(`7`), Forwarded: json.RawMessage(`"ncall_fixture"`),
			})
			response := httptest.NewRecorder()
			proxy.ServeHTTP(response, request.WithContext(ctx))
			if response.Code != test.status {
				t.Fatalf("HTTP status %d, want %d", response.Code, test.status)
			}
			if test.status != http.StatusOK {
				return
			}
			var inbound any
			if internalrpcauth.DecodeStrictJSON([]byte(test.wire), &inbound) == nil {
				t.Fatal("strict configuration and request decoding accepted a deep MCP reply")
			}
			var received, sent struct {
				ID     json.RawMessage `json:"id"`
				Result json.RawMessage `json:"result"`
			}
			if json.Unmarshal(response.Body.Bytes(), &received) != nil ||
				json.Unmarshal([]byte(test.wire), &sent) != nil ||
				string(received.ID) != "7" || !bytes.Equal(received.Result, sent.Result) {
				t.Fatal("proxy changed the catalog result or failed to restore correlation")
			}
		})
	}
}
