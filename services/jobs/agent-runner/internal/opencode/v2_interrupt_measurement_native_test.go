package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// TestNativeV2InterruptedMeasurement interrupts the pinned engine after a real streamed
// delta, then checks the HTTP measurement and final turn outcome independently.
// TestNativeV2InterruptedMeasurement прерывает закреплённый движок после первого фрагмента
// потока и отдельно проверяет измерение запроса и окончательный исход хода.
func TestNativeV2InterruptedMeasurement(t *testing.T) {
	binary := qualifiedV2Binary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)

	var calls, reports atomic.Int32
	started, stopped := make(chan struct{}), make(chan struct{})
	measurement := make(chan bool, 1)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/model-inputs":
			w.WriteHeader(http.StatusNoContent)
		case "/model-measurements":
			var event struct {
				Outcome      string `json:"outcome"`
				Failure      string `json:"failure"`
				CancelSource string `json:"cancel_source"`
				DurationMS   *int64 `json:"duration_ms"`
				TTFTMS       *int64 `json:"ttft_ms"`
				MaxGapMS     *int64 `json:"max_gap_ms"`
			}
			if reports.Add(1) != 1 {
				w.WriteHeader(http.StatusConflict)
				return
			}
			measurement <- json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&event) == nil &&
				event.Outcome == "CANCELLED" && event.Failure == "" &&
				(event.CancelSource == "CONSUMER" || event.CancelSource == "SDK") &&
				event.DurationMS != nil && event.TTFTMS != nil && event.MaxGapMS != nil &&
				*event.DurationMS >= *event.TTFTMS && *event.TTFTMS >= 0 &&
				*event.MaxGapMS == *event.DurationMS-*event.TTFTMS
			w.WriteHeader(http.StatusNoContent)
		case "/v1/chat/completions":
			if calls.Add(1) != 1 {
				w.WriteHeader(http.StatusConflict)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"synthetic\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"first\"},\"finish_reason\":null}]}\n\n")
			w.(http.Flusher).Flush()
			close(started)
			select {
			case <-r.Context().Done():
				close(stopped)
			case <-ctx.Done():
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer endpoint.Close()
	defer cancel()
	home := t.TempDir()
	server := startV2FixtureWithEnvironment(t, binary, home, home, filepath.Join(home, "data"), endpoint.URL+"/v1",
		[]string{"KODEX_MODEL_REQUEST_SECONDS=10", "KODEX_MODEL_FIRST_DELTA_SECONDS=5", "KODEX_MODEL_IDLE_SECONDS=5", "KODEX_MODEL_MEASUREMENT_URL=" + endpoint.URL + "/model-measurements"})
	session := newV2FixtureSession(t, ctx, server.Client)
	task := Input{ID: "msg_interruptmeasurement", Text: "synthetic", Delivery: DeliverySteer}
	done := make(chan error, 1)
	go func() {
		_, err := server.Client.ExecuteV2Turn(ctx, session, home, task, nil)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("request did not start")
	}
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for received := false; !received; {
		select {
		case <-tick.C:
			message, err := server.Client.latestV2Message(ctx, "/api/session/"+session+"/message", "assistant")
			if err != nil {
				continue
			}
			if text, readErr := replyText(message); readErr == nil && text == "first" {
				received = true
			}
		case <-ctx.Done():
			t.Fatal("streamed delta not observed")
		case <-done:
			t.Fatal("turn ended before interrupt")
		}
	}
	if err := server.Client.InterruptAndWait(ctx, session); err != nil {
		t.Fatal("native interruption did not settle", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrTurnInterrupted) {
			t.Fatal("unexpected turn outcome", err)
		}
	case <-ctx.Done():
		t.Fatal("turn did not finish")
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("provider request did not close")
	}
	select {
	case valid := <-measurement:
		if !valid {
			t.Fatal("invalid cancellation measurement")
		}
	case <-ctx.Done():
		t.Fatal("missing cancellation measurement")
	}
	if calls.Load() != 1 || reports.Load() != 1 {
		t.Fatal("unexpected retry or duplicate measurement")
	}
}
