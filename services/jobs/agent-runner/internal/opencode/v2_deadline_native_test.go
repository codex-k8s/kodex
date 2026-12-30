package opencode

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// TestNativeV2RequestDeadline verifies both provider timeout units against the pinned engine
// and checks that the seven-day settings and runner environment allow a real streamed reply.
// TestNativeV2RequestDeadline сверяет единицы обоих сроков в закреплённом движке
// и получение потокового ответа с семисуточной настройкой и окружением исполнителя.
func TestNativeV2RequestDeadline(t *testing.T) {
	binary := qualifiedV2Binary(t)
	for _, phase := range []string{"full", "headers", "stream", "request", "first", "idle", "rate", "rate_twice"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			seconds, expected := "604800", time.Second
			if phase == "request" {
				seconds, expected = "5", 5*time.Second
			}
			var calls atomic.Int32
			observed := make(chan time.Duration, 1)
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/chat/completions" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				count := calls.Add(1)
				if phase == "rate_twice" || phase == "rate" && count == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = io.WriteString(w, `{"error":{"message":"Rate limit","type":"rate_limit_error"}}`)
					return
				}
				if count > 1 || phase == "full" {
					writeV2FixtureReply(w)
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				if phase == "stream" || phase == "first" || phase == "idle" {
					w.Header().Set("Content-Type", "text/event-stream")
					if phase == "idle" {
						_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"delta\"}}]}\n\n")
					}
					_, _ = io.WriteString(w, ": fixture\n\n")
					w.(http.Flusher).Flush()
				}
				started := time.Now()
				select {
				case <-r.Context().Done():
					observed <- time.Since(started)
				case <-time.After(expected + 4*time.Second):
					observed <- 0
					writeV2FixtureReply(w)
				}
			}))
			defer endpoint.Close()
			env := []string{"KODEX_MODEL_REQUEST_SECONDS=" + seconds}
			if phase == "first" || phase == "idle" {
				env = append(env, "KODEX_MODEL_FIRST_DELTA_SECONDS=1", "KODEX_MODEL_IDLE_SECONDS=1")
			}
			home := t.TempDir()
			server := startV2FixtureWithEnvironment(t, binary, home, home, filepath.Join(home, "data"), endpoint.URL+"/v1",
				env, func(configuration map[string]any) {
					provider := configuration["providers"].(map[string]any)["fixture"].(map[string]any)
					settings := map[string]any{"headerTimeout": 604800000, "chunkTimeout": 604800000}
					for key, value := range provider["settings"].(map[string]string) {
						settings[key] = value
					}
					if phase == "headers" {
						settings["headerTimeout"] = 1000
					}
					if phase == "stream" {
						settings["chunkTimeout"] = 1000
					}
					provider["settings"] = settings
				})
			session := newV2FixtureSession(t, ctx, server.Client)
			task := Input{ID: "msg_deadlinefixture", Text: "synthetic", Delivery: DeliverySteer}
			_, err := server.Client.ExecuteV2Turn(ctx, session, home, task, nil)
			t.Logf("Обращений к провайдеру %d, успешный ход %t", calls.Load(), err == nil)
			if calls.Load() == 0 || ctx.Err() != nil {
				t.Fatalf("no bounded fixture interaction: %v", err)
			}
			if phase == "rate" || phase == "rate_twice" {
				if calls.Load() != 2 || (err == nil) != (phase == "rate") {
					t.Fatal("rate limit retry did not respect the single attempt budget")
				}
				return
			}
			if calls.Load() != 1 {
				t.Fatal("ambiguous request was retried")
			}
			if phase == "full" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("unfinished response accepted as a completed turn")
			}
			select {
			case elapsed := <-observed:
				t.Logf("Ожидаемый срок %v, соединение закрыто через %v", expected, elapsed)
				if elapsed < expected-700*time.Millisecond || elapsed > expected+3*time.Second {
					t.Fatalf("request was not cancelled near the configured limit: %v", elapsed)
				}
			case <-ctx.Done():
				t.Fatal("missing provider cancellation")
			}
		})
	}
}
