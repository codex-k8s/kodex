package opencode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestNativeV2MessagesThinkingBudget observes the actual managed Messages request and confirms its streamed reply.
// TestNativeV2MessagesThinkingBudget сверяет фактический управляемый запрос Messages и его потоковый ответ.
func TestNativeV2MessagesThinkingBudget(t *testing.T) {
	binary := qualifiedV2Binary(t)
	for _, test := range []struct {
		overlay string
		budget  int
	}{{"model_thinking_budget_tokens = 1024\n", 1024}, {"", 2048}} {
		t.Run(strconv.Itoa(test.budget), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			requests := make(chan [2]int, 8)
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				var request struct {
					Model     string `json:"model"`
					MaxTokens int    `json:"max_tokens"`
					Thinking  struct {
						Type   string `json:"type"`
						Budget int    `json:"budget_tokens"`
					} `json:"thinking"`
				}
				if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&request) != nil || request.Model != "synthetic" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if request.Thinking.Type == "enabled" {
					requests <- [2]int{request.Thinking.Budget, request.MaxTokens}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w,
					`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"msg_fixture","type":"message","role":"assistant","model":"synthetic","content":[],"usage":{"input_tokens":10,"output_tokens":0}}}`+"\n\n"+
						`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`+"\n\n"+
						`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ready"}}`+"\n\n"+
						`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`+"\n\n"+
						`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":1}}`+"\n\n"+
						`event: message_stop`+"\n"+`data: {"type":"message_stop"}`+"\n\n")
			}))
			defer endpoint.Close()
			ceiling := int32(2048)
			profile := runtimecontract.ModelProviderConfiguration{
				Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40),
				Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp",
				ProviderID: "fixture", BaseURL: "https://fixture.example.invalid/v1", AddressCIDRs: []string{"192.0.2.40/32"}, API: runtimecontract.ModelAPIMessages,
				Models: []runtimecontract.ModelProviderModel{{ID: "synthetic", ContextWindowTokens: 32768, MaximumOutputTokens: 4096, ThinkingBudgetTokens: &ceiling}},
			}
			budget, err := profile.ResolveRuntimeThinkingBudget("synthetic", test.overlay)
			if err != nil || budget == nil || profile.ValidateRuntimePreferences("synthetic", test.overlay, "", runtimecontract.ReasoningUnsupported) != nil {
				t.Fatal("Messages budget did not resolve from its exact installation ceiling", err)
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
					provider := config["providers"].(map[string]any)["fixture"].(map[string]any)
					provider["package"] = profile.AdapterPackage()
					model := provider["models"].(map[string]any)["synthetic"].(map[string]any)
					model["settings"] = map[string]any{"thinking": map[string]any{"type": "enabled", "budgetTokens": *budget}}
					model["limit"] = map[string]int{"context": 32768, "output": 4096}
				})
			session := newV2FixtureSession(t, ctx, server.Client)
			result, err := server.Client.ExecuteV2Turn(ctx, session, home, Input{ID: "msg_thinkingbudgetfixture", Text: "Return the word ready.", Delivery: DeliverySteer}, nil)
			if err != nil || result.FinalText != "ready" {
				t.Fatalf("Messages fixture did not finish: %v", err)
			}
			select {
			case observed := <-requests:
				if observed != [2]int{test.budget, 4096} {
					t.Fatalf("HTTP thinking.budget_tokens/max_tokens = %v, want %d/4096", observed, test.budget)
				}
			default:
				t.Fatal("Messages request with enabled thinking was not observed")
			}
		})
	}
}
