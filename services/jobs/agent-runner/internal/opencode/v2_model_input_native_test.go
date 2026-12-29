package opencode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestNativeV2CapturesActualModelRequest correlates a sanitized capture with exact provider and measurement requests.
// TestNativeV2CapturesActualModelRequest сопоставляет безопасный снимок с фактическим запросом и его измерением.
func TestNativeV2CapturesActualModelRequest(t *testing.T) {
	binary := qualifiedV2Binary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const publicMarker = "model-visible-control-marker"
	const secretMarker = "synthetic-diagnostic-marker"
	fields := []string{"KODEX_DIAGNOSTIC_SECRET", "token", "private_key", "signature", "X_API_KEY"}
	requests := make(chan []byte, 8)
	snapshots := make(chan runtimecontract.ModelInputChunk, 8)
	measurements := make(chan runtimecontract.ModelMeasurement, 8)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/model-inputs":
			var chunk runtimecontract.ModelInputChunk
			if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("a", 64) ||
				r.Header.Get("X-Kodex-Runtime-Revision") != strings.Repeat("b", 64) ||
				json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&chunk) != nil || chunk.Validate() != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			snapshots <- chunk
			w.WriteHeader(http.StatusNoContent)
		case "/model-measurements":
			var measurement runtimecontract.ModelMeasurement
			if json.NewDecoder(r.Body).Decode(&measurement) != nil || measurement.Validate() != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			measurements <- measurement
			w.WriteHeader(http.StatusNoContent)
		case "/v1/chat/completions":
			raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			requests <- raw
			writeV2FixtureReply(w)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer endpoint.Close()
	home := t.TempDir()
	server := startV2FixtureWithEnvironment(t, binary, home, home, filepath.Join(home, "data"), endpoint.URL+"/v1",
		[]string{"KODEX_MODEL_MEASUREMENT_URL=" + endpoint.URL + "/model-measurements"})
	session := newV2FixtureSession(t, ctx, server.Client)
	task := Input{ID: "msg_modelinputfixture", Text: publicMarker, Delivery: DeliverySteer}
	for _, field := range fields {
		task.Text += " " + field + "=" + secretMarker
	}
	if _, err := server.Client.ExecuteV2Turn(ctx, session, home, task, nil); err != nil {
		t.Fatal(err)
	}
	var actual []byte
	var snapshot runtimecontract.ModelInputChunk
	var observed runtimecontract.ModelMeasurement
	select {
	case actual = <-requests:
	case <-ctx.Done():
		t.Fatal("model request was not observed")
	}
	select {
	case snapshot = <-snapshots:
	case <-ctx.Done():
		t.Fatal("diagnostic input was not observed")
	}
	select {
	case observed = <-measurements:
	case <-ctx.Done():
		t.Fatal("related model request measurement was not observed")
	}
	for _, field := range fields {
		assignment := []byte(field + "=" + secretMarker)
		if !bytes.Contains(actual, assignment) {
			t.Fatalf("fixture assignment missing on provider request for %s", field)
		}
		actual = bytes.ReplaceAll(actual, assignment, []byte("[REDACTED]"))
	}
	digest := sha256.Sum256(snapshot.Content)
	var expected, stored any
	if snapshot.RequestRef != observed.Ref || snapshot.Phase != observed.Phase || snapshot.Status != "CAPTURED" ||
		snapshot.SHA256 != hex.EncodeToString(digest[:]) || !bytes.Contains(snapshot.Content, []byte(publicMarker)) ||
		bytes.Contains(snapshot.Content, []byte(secretMarker)) || json.Unmarshal(actual, &expected) != nil ||
		json.Unmarshal(snapshot.Content, &stored) != nil {
		t.Fatal("model capture identity, shape, integrity or masking did not match")
	}
	canonicalActual, _ := json.Marshal(expected)
	canonicalStored, _ := json.Marshal(stored)
	if !bytes.Equal(canonicalActual, canonicalStored) {
		t.Fatal("sanitized snapshot differs from the exact serialized request")
	}
}

// TestNativeV2ConfiguredReasoningEffortEmitsHTTPValue checks the actual OpenCode Chat Completions body for two owner-approved choices.
// TestNativeV2ConfiguredReasoningEffortEmitsHTTPValue проверяет тело реального запроса OpenCode Chat Completions для двух вариантов, разрешённых установкой.
func TestNativeV2ConfiguredReasoningEffortEmitsHTTPValue(t *testing.T) {
	binary := qualifiedV2Binary(t)
	for _, effort := range []string{"low", "high"} {
		t.Run(effort, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			requests := make(chan string, 8)
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				var request struct {
					Model     string `json:"model"`
					Reasoning string `json:"reasoning_effort"`
				}
				if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&request) != nil || request.Model != "synthetic" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				requests <- request.Reasoning
				writeV2FixtureReply(w)
			}))
			defer endpoint.Close()
			home := t.TempDir()
			server := startV2Fixture(t, binary, home, home, endpoint.URL+"/v1", func(config map[string]any) {
				provider := config["providers"].(map[string]any)["fixture"].(map[string]any)
				model := provider["models"].(map[string]any)["synthetic"].(map[string]any)
				model["settings"] = map[string]any{"reasoningEffort": effort}
			})
			session := newV2FixtureSession(t, ctx, server.Client)
			input := Input{ID: "msg_reasoningeffortfixture", Text: "Return the word ready.", Delivery: DeliverySteer}
			if _, err := server.Client.ExecuteV2Turn(ctx, session, home, input, nil); err != nil {
				t.Fatal(err)
			}
			select {
			case observed := <-requests:
				if observed != effort {
					t.Fatalf("HTTP reasoning effort = %q, want %q", observed, effort)
				}
			case <-ctx.Done():
				t.Fatal("model request was not observed")
			}
		})
	}
}

// TestNativeV2ResponsesReasoningEffort checks the closed deployment profile and the exact HTTP value sent by the pinned Responses adapter.
// TestNativeV2ResponsesReasoningEffort проверяет закрытый профиль установки и точное HTTP-значение закреплённого адаптера Responses.
func TestNativeV2ResponsesReasoningEffort(t *testing.T) {
	binary := qualifiedV2Binary(t)
	for _, effort := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		t.Run(effort, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			requests := make(chan string, 8)
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				var request struct {
					Model     string `json:"model"`
					Reasoning struct {
						Effort string `json:"effort"`
					} `json:"reasoning"`
					ChatReasoning string `json:"reasoning_effort"`
				}
				if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&request) != nil || request.Model != "synthetic" || request.ChatReasoning != "" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				requests <- request.Reasoning.Effort
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, `data: {"type":"response.created","response":{"id":"resp_fixture","status":"in_progress","output":[]}}`+"\n\n"+
					`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_fixture","type":"message","role":"assistant","content":[]}}`+"\n\n"+
					`data: {"type":"response.output_text.delta","item_id":"msg_fixture","output_index":0,"content_index":0,"delta":"ready"}`+"\n\n"+
					`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"msg_fixture","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ready","annotations":[]}]}}`+"\n\n"+
					`data: {"type":"response.completed","response":{"id":"resp_fixture","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}`+"\n\n")
			}))
			defer endpoint.Close()
			profile := runtimecontract.ModelProviderConfiguration{
				Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git",
				SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp",
				ProviderID: "fixture", BaseURL: "https://fixture.example.invalid/v1", AddressCIDRs: []string{"192.0.2.40/32"},
				API: runtimecontract.ModelAPIResponses,
				Models: []runtimecontract.ModelProviderModel{{ID: "synthetic", ContextWindowTokens: 32768, MaximumOutputTokens: 1024,
					ReasoningEffort: &runtimecontract.ModelReasoningEffortPolicy{AllowedEfforts: []string{effort}, DefaultEffort: effort}}},
			}
			modelURL := endpoint.URL + "/v1"
			transport, err := json.Marshal(map[string]any{
				"provider_id": profile.ProviderID, "base_url": modelURL, "api": profile.API, "route_kind": "DIRECT", "model_id": "synthetic",
				"inference_cache": map[string]any{"mechanism": "NONE", "namespace": "", "no_reuse": false},
			})
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			server := startV2FixtureWithEnvironment(t, binary, home, home, filepath.Join(home, "data"), modelURL,
				[]string{"KODEX_MODEL_TRANSPORT=" + string(transport)}, func(config map[string]any) {
					provider := config["providers"].(map[string]any)[profile.ProviderID].(map[string]any)
					provider["package"] = profile.AdapterPackage()
					model := provider["models"].(map[string]any)["synthetic"].(map[string]any)
					model["settings"] = map[string]any{"reasoningEffort": effort}
				})
			session := newV2FixtureSession(t, ctx, server.Client)
			input := Input{ID: "msg_responseseffortfixture", Text: "Return the word ready.", Delivery: DeliverySteer}
			result, err := server.Client.ExecuteV2Turn(ctx, session, home, input, nil)
			select {
			case observed := <-requests:
				if observed != effort {
					t.Fatalf("HTTP reasoning.effort = %q, want %q", observed, effort)
				}
			default:
				t.Fatalf("Responses request was not observed: %v", err)
			}
			if err != nil || result.FinalText != "ready" {
				t.Fatalf("Responses fixture did not finish: %v", err)
			}
			if err := profile.ValidateRuntimePreferences("synthetic", "", effort, runtimecontract.ReasoningSupported); err != nil {
				t.Fatalf("deployment profile rejected the verified Responses effort: %v", err)
			}
		})
	}
}
