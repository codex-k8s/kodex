package opencode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestNativeV2MessagesThinkingBudget observes the actual managed Messages request and confirms its streamed reply.
// TestNativeV2MessagesThinkingBudget сверяет фактический управляемый запрос Messages и его потоковый ответ.
func TestNativeV2MessagesThinkingBudget(t *testing.T) {
	binary := qualifiedV2Binary(t)
	for _, budget := range []int{1024, 2048} {
		t.Run(strconv.Itoa(budget), func(t *testing.T) {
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
			modelURL := endpoint.URL + "/v1"
			transport, err := json.Marshal(map[string]any{
				"provider_id": "fixture", "base_url": modelURL, "api": "MESSAGES", "route_kind": "DIRECT", "model_id": "synthetic",
				"inference_cache": map[string]any{"mechanism": "NONE", "namespace": "", "no_reuse": false},
			})
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			server := startV2FixtureWithEnvironment(t, binary, home, home, filepath.Join(home, "data"), modelURL,
				[]string{"KODEX_MODEL_TRANSPORT=" + string(transport)}, func(config map[string]any) {
					provider := config["providers"].(map[string]any)["fixture"].(map[string]any)
					provider["package"] = "@opencode/ai/providers/anthropic"
					model := provider["models"].(map[string]any)["synthetic"].(map[string]any)
					model["settings"] = map[string]any{"thinking": map[string]any{"type": "enabled", "budgetTokens": budget}}
					model["limit"] = map[string]int{"context": 32768, "output": 4096}
				})
			session := newV2FixtureSession(t, ctx, server.Client)
			result, err := server.Client.ExecuteV2Turn(ctx, session, home, Input{ID: "msg_thinkingbudgetfixture", Text: "Return the word ready.", Delivery: DeliverySteer}, nil)
			if err != nil || result.FinalText != "ready" {
				t.Fatalf("Messages fixture did not finish: %v", err)
			}
			select {
			case observed := <-requests:
				if observed != [2]int{budget, 4096} {
					t.Fatalf("HTTP thinking.budget_tokens/max_tokens = %v, want %d/4096", observed, budget)
				}
			default:
				t.Fatal("Messages request with enabled thinking was not observed")
			}
		})
	}
}
