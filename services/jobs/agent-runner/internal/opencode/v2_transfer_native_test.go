package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestNativeV2TransferRejoinsCurrentWorkspace moves settled native history to a new location and
// verifies actual tool bytes, attachment parts, a retained parent edge and an untransferred inbox.
// TestNativeV2TransferRejoinsCurrentWorkspace переносит завершённую историю и сверяет текущие байты
// через инструмент, части вложений, сохранённое родство сессий и отсутствие переноса inbox.
func TestNativeV2TransferRejoinsCurrentWorkspace(t *testing.T) {
	binary := qualifiedV2Binary(t)
	from, to := t.TempDir(), t.TempDir()
	for _, location := range []string{from, to} {
		if err := os.Chmod(location, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(location, "fixture.txt"), []byte("first-file-marker KODEX_DIAGNOSTIC_SECRET="+diagnosticToolMarker), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	mcp := func(location string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			var incoming struct {
				ID     json.RawMessage
				Method string
				Params json.RawMessage
			}
			if request.Method != http.MethodPost || json.NewDecoder(request.Body).Decode(&incoming) != nil {
				response.WriteHeader(http.StatusBadRequest)
				return
			}
			var result any
			switch incoming.Method {
			case "initialize":
				result = json.RawMessage(`{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"fixture","version":"1"}}`)
			case "notifications/initialized":
				response.WriteHeader(http.StatusAccepted)
				return
			case "tools/list":
				result = json.RawMessage(`{"tools":[{"name":"read_fixture","description":"Read the fixture document","inputSchema":{"type":"object","properties":{},"additionalProperties":false}}]}`)
			case "tools/call":
				clean, _, err := VerifyManagedToolIdentity(incoming.Params, "kodex", strings.Repeat("b", 64), strings.Repeat("a", 64))
				if err != nil || len(clean) == 0 {
					response.WriteHeader(http.StatusForbidden)
					return
				}
				calls.Add(1)
				content, err := os.ReadFile(filepath.Join(location, "fixture.txt"))
				if err != nil {
					response.WriteHeader(http.StatusInternalServerError)
					return
				}
				result = map[string]any{"content": []map[string]string{{"type": "text", "text": string(content)}}}
			default:
				response.WriteHeader(http.StatusBadRequest)
				return
			}
			response.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(response).Encode(map[string]any{"jsonrpc": "2.0", "id": incoming.ID, "result": result})
		}))
	}
	firstMCP, secondMCP := mcp(from), mcp(to)
	defer firstMCP.Close()
	defer secondMCP.Close()

	mirror := newNativeInputMirror(t)
	var requests atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
		if err != nil {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		wire := string(raw)
		sequence := requests.Add(1)
		if sequence <= 4 {
			mirror.requests <- raw
		}
		if strings.Contains(wire, "current-template-marker") != (sequence <= 2) || !strings.Contains(wire, "Read the fixture document") {
			t.Error("wrong template or tool schema at the model boundary")
		}
		if strings.Count(wire, "kodex_current_runtime") != 1 || !strings.Contains(wire, `\"tools\":[\"kodex_read_fixture\"]`) {
			t.Error("model request does not match the current runtime and tool scope")
		}
		switch sequence {
		case 1, 3:
			if strings.Contains(wire, "current-memory-marker") != (sequence == 1) {
				t.Error("model request did not reflect the current memory projection")
			}
			if sequence == 3 && (!strings.Contains(wire, "remembered-parent-marker") ||
				!strings.Contains(wire, "settled-attachment-marker") || !strings.Contains(wire, "first-file-marker") ||
				strings.Contains(wire, "queued-input-marker")) {
				t.Error("imported model history lost a settled part or included pending work")
			}
			writeV2FixtureToolCall(response, sequence, "kodex_read_fixture", "{}")
		case 2:
			if !strings.Contains(wire, "first-file-marker") || !strings.Contains(wire, diagnosticToolMarker) {
				t.Error("initial tool result missing from the model request")
			}
			writeV2FixtureReply(response)
		case 4:
			if !strings.Contains(wire, "changed-file-marker") {
				t.Error("continued turn did not receive current file bytes")
			}
			writeV2FixtureReply(response)
		default:
			t.Error("unexpected model request")
			response.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer model.Close()

	configure := func(endpoint string) func(map[string]any) {
		return func(config map[string]any) {
			config["mcp"] = map[string]any{"servers": map[string]any{
				"kodex": map[string]any{"type": "remote", "url": endpoint, "protocol": "legacy", "oauth": false, "codemode": false},
			}}
			config["policies"] = append(config["policies"].([]map[string]string),
				map[string]string{"action": "tool.use", "resource": "kodex_read_fixture:*", "effect": "allow"})
			config["permissions"] = []map[string]string{{"action": "kodex_read_fixture", "resource": "*", "effect": "allow"}}
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	firstHome := t.TempDir()
	if err := os.Chmod(firstHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallCurrentMemory(firstHome, "current-memory-marker"); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallCurrentInstructions(firstHome, "current-template-marker"); err != nil {
		t.Fatal(err)
	}
	first := startV2FixtureWithEnvironment(t, binary, firstHome, from, filepath.Join(firstHome, "data"), model.URL+"/v1", mirror.environment, configure(firstMCP.URL))
	parent := newV2FixtureSession(t, ctx, first.Client)
	attached, err := NewAttachment("settled.txt", "text/plain", []byte("settled-attachment-marker"))
	if err != nil {
		t.Fatal(err)
	}
	firstTurn := Input{ID: "msg_transferfirst", Text: "remembered-parent-marker", Files: []Attachment{attached}, Delivery: DeliverySteer}
	if _, err := first.Client.ExecuteV2Turn(ctx, parent, from, firstTurn, nil); err != nil {
		t.Fatal(err)
	}
	pending := Input{ID: "msg_transferqueued", Text: "queued-input-marker", Delivery: DeliveryQueue}
	if err := first.Client.Admit(ctx, parent, pending); err != nil {
		t.Fatal(err)
	}
	child := "ses_transferchild"
	if err := first.Client.call(ctx, http.MethodPost, "/api/session", map[string]any{
		"id": child, "title": "Transfer child", "parentID": parent, "model": map[string]string{"providerID": "fixture", "id": "synthetic"},
	}, new(map[string]any)); err != nil {
		t.Fatal(err)
	}
	parentTranscript, err := first.Client.ExportV2Transcript(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(parentTranscript), "current-memory-marker") || strings.Contains(string(parentTranscript), "kodex_current_runtime") {
		t.Fatal("current memory was written to native transfer history")
	}
	childTranscript, err := first.Client.ExportV2Transcript(ctx, child)
	if err != nil {
		t.Fatal(err)
	}
	mirror.verify(t, ctx, 2)
	if err := first.Stop(); err != nil {
		t.Fatal(err)
	}
	secondHome := t.TempDir()
	second := startV2FixtureWithEnvironment(t, binary, secondHome, to, filepath.Join(secondHome, "data"), model.URL+"/v1", mirror.environment, configure(secondMCP.URL))
	var nativeErr *APIError
	if err := importFixtureTranscript(ctx, second.Client, childTranscript, child, to); !errors.As(err, &nativeErr) || nativeErr.Status != http.StatusNotFound {
		t.Fatalf("import of child without parent returned %v", err)
	}
	if err := importFixtureTranscript(ctx, second.Client, parentTranscript, parent, to); err != nil {
		t.Fatal(err)
	}
	if err := importFixtureTranscript(ctx, second.Client, childTranscript, child, to); err != nil {
		t.Fatal(err)
	}
	assertV2Delivery(t, ctx, second.Client, parent, pending, DeliveryAbsent)
	var importedChild struct {
		Data struct {
			Parent string `json:"parentID"`
		} `json:"data"`
	}
	if err := second.Client.call(ctx, http.MethodGet, "/api/session/"+child, nil, &importedChild); err != nil || importedChild.Data.Parent != parent {
		t.Fatalf("imported child lost its parent: %v", err)
	}
	if err := os.WriteFile(filepath.Join(to, "fixture.txt"), []byte("changed-file-marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	secondTurn := Input{ID: "msg_transfersecond", Text: "Read the current file", Delivery: DeliverySteer}
	if _, err := second.Client.ExecuteV2Turn(ctx, parent, to, secondTurn, nil); err != nil {
		t.Fatal(err)
	}
	mirror.verify(t, ctx, 2)
	if calls.Load() != 2 || requests.Load() != 4 {
		t.Fatalf("wrong execution count after transfer: tools=%d model=%d", calls.Load(), requests.Load())
	}
}

// importFixtureTranscript exercises the upstream HTTP import with a new cwd for selected test data.
// importFixtureTranscript проверяет штатный upstream HTTP import тестовой истории в новый cwd.
func importFixtureTranscript(ctx context.Context, client *Client, transcript json.RawMessage, id, location string) error {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(transcript, &payload); err != nil {
		return err
	}
	directory, err := json.Marshal(map[string]string{"directory": location})
	if err != nil {
		return err
	}
	payload["location"] = directory
	var result struct {
		Data struct {
			ID       string `json:"id"`
			Location struct{ Directory string }
		}
	}
	if err := client.call(ctx, http.MethodPost, "/api/experimental/session/import", payload, &result); err != nil {
		return err
	}
	if result.Data.ID != id || result.Data.Location.Directory != location {
		return ErrCheckpoint
	}
	return nil
}

// writeV2FixtureToolCall sends the supported chat-completions stream for one synthetic tool call.
// writeV2FixtureToolCall передаёт поток chat completions для синтетического вызова одного инструмента.
func writeV2FixtureToolCall(response http.ResponseWriter, sequence int32, name, arguments string) {
	response.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(response, "data: {\"id\":\"chatcmpl-fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"synthetic\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_fixture_%d\",\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":%q}}]},\"finish_reason\":null}]}\n\n", sequence, name, arguments)
	_, _ = fmt.Fprint(response, "data: {\"id\":\"chatcmpl-fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"synthetic\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
}
