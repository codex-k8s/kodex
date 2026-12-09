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
	task := Input{ID: "msg_modelinputfixture", Text: publicMarker + " KODEX_DIAGNOSTIC_SECRET=" + secretMarker, Delivery: DeliverySteer}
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
	actual = bytes.ReplaceAll(actual, []byte("KODEX_DIAGNOSTIC_SECRET="+secretMarker), []byte("[REDACTED]"))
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
