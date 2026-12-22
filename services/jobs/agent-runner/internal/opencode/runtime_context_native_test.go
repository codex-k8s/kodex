package opencode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestNativeV2RuntimeContextOnRejoin verifies a real model request before and after restoring
// the same delivery, retaining read access on one rejoin and removing it on the next.
// TestNativeV2RuntimeContextOnRejoin сверяет запрос модели до и после восстановления
// сообщения сначала с правом чтения, затем после отзыва доступа.
func TestNativeV2RuntimeContextOnRejoin(t *testing.T) {
	binary := qualifiedV2Binary(t)
	nativeID := "msg_" + strings.Repeat("a", 64)
	selector := "work/delivery-" + nativeID + "/fixture.txt"
	var calls, checks atomic.Int32
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var incoming struct {
			ID     json.RawMessage
			Method string
		}
		if json.NewDecoder(r.Body).Decode(&incoming) != nil {
			t.Error("invalid JSON-RPC")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var result json.RawMessage
		switch incoming.Method {
		case "initialize":
			result = json.RawMessage(`{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"fixture","version":"1"}}`)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			result = json.RawMessage(`{"tools":[{"name":"read_workspace_file","description":"Read synthetic data","inputSchema":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}}]}`)
		default:
			t.Error("unexpected tool call")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": incoming.ID, "result": result})
	}))
	defer mcp.Close()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		wire := string(raw)
		if r.URL.Path == "/v1/executions/lease_fixture/delivery-access" {
			checks.Add(1)
			if !strings.Contains(wire, nativeID) {
				t.Error("delivery check lost the message identity")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		readable := calls.Add(1) <= 2
		if strings.Count(wire, "kodex_current_runtime") != 1 || strings.Contains(wire, "delivery_inputs") != readable ||
			strings.Contains(wire, selector) != readable || strings.Contains(wire, "workspace_read_workspace_file") != readable ||
			strings.Contains(wire, "command_path") || strings.Contains(wire, "kodexWorkManifest") {
			t.Errorf("model context mismatch on readable=%t, runtime=%t, manifest=%t, path=%t, reader=%t", readable, strings.Contains(wire, "kodex_current_runtime"), strings.Contains(wire, "delivery_inputs"), strings.Contains(wire, selector), strings.Contains(wire, "workspace_read_workspace_file"))
		}
		writeV2FixtureReply(w)
	}))
	defer model.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	home := t.TempDir()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallCurrentRuntime(home, `{"permissions":{"read":true},"work":"/workspace/work"}`); err != nil {
		t.Fatal(err)
	}
	configure := func(config map[string]any) {
		config["mcp"] = map[string]any{"servers": map[string]any{"workspace": map[string]any{"type": "remote", "url": mcp.URL, "protocol": "legacy", "oauth": false, "codemode": false}}}
		config["policies"] = append(config["policies"].([]map[string]string), map[string]string{"action": "tool.use", "resource": "workspace_read_workspace_file:*", "effect": "allow"})
		config["permissions"] = []map[string]string{{"action": "workspace_read_workspace_file", "resource": "*", "effect": "allow"}}
	}
	first := startV2Fixture(t, binary, home, home, model.URL+"/v1", configure)
	session := newV2FixtureSession(t, ctx, first.Client)
	message := Input{ID: nativeID, Delivery: DeliverySteer, WorkDelivery: true, WorkManifest: true, Text: "\n\n" + `[{"working_copy_path":"` + selector + `","command_path":"/workspace/` + selector + `"}]`}
	if _, err := first.Client.ExecuteV2Turn(ctx, session, home, message, nil); err != nil {
		t.Fatal(err)
	}
	transcript, err := first.Client.ExportV2Transcript(ctx, session)
	if err != nil || !strings.Contains(string(transcript), selector) || strings.Contains(string(transcript), "kodex_current_runtime") {
		t.Fatal("unexpected saved delivery", err)
	}
	if err := first.Stop(); err != nil {
		t.Fatal(err)
	}
	for _, readable := range []bool{true, false} {
		location := t.TempDir()
		if err := os.Chmod(location, 0o700); err != nil {
			t.Fatal(err)
		}
		var options []func(map[string]any)
		if readable {
			if _, err := InstallCurrentRuntime(location, `{"permissions":{"read":true},"work":"/workspace/work"}`); err != nil {
				t.Fatal(err)
			}
			options = append(options, configure)
		}
		second := startV2Fixture(t, binary, location, location, model.URL+"/v1", options...)
		if err := importFixtureTranscript(ctx, second.Client, transcript, session, location); err != nil {
			t.Fatal(err)
		}
		if _, err := second.Client.ExecuteV2Turn(ctx, session, location, Input{ID: "msg_rejoin", Text: "continue", Delivery: DeliverySteer}, nil); err != nil {
			t.Fatal(err)
		}
		if err := second.Stop(); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 3 || checks.Load() != 3 {
		t.Fatal("missing model request or authorization", calls.Load(), checks.Load())
	}
}
