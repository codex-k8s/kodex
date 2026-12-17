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
	for _, phase := range []string{"full", "headers", "stream", "request"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			seconds, expected := "604800", time.Second
			if phase == "request" {
				seconds, expected = "5", 5*time.Second
			}
			var seen atomic.Bool
			observed := make(chan time.Duration, 1)
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/chat/completions" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if seen.Swap(true) || phase == "full" {
					writeV2FixtureReply(w)
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				if phase == "stream" {
					w.Header().Set("Content-Type", "text/event-stream")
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
			home := t.TempDir()
			server := startV2FixtureWithEnvironment(t, binary, home, home, filepath.Join(home, "data"), endpoint.URL+"/v1",
				[]string{"KODEX_MODEL_REQUEST_SECONDS=" + seconds}, func(configuration map[string]any) {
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
			if !seen.Load() || ctx.Err() != nil {
				t.Fatalf("no bounded fixture interaction: %v", err)
			}
			if phase == "full" {
				if err != nil {
					t.Fatal(err)
				}
				return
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
