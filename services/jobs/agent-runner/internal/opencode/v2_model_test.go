package opencode

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// TestBindV2TurnModel verifies the exact native call order. No write can precede an idle, empty
// inbox and an uncertain result must never cause another attempt or a replacement session.
// TestBindV2TurnModel проверяет порядок вызовов. Запись требует простоя и пустой очереди.
// Неопределённый результат не должен приводить к повтору или созданию другой сессии.
func TestBindV2TurnModel(t *testing.T) {
	old := `{"data":{"id":"ses_one","location":{"directory":"/work"},"model":{"id":"prior","providerID":"synthetic"}}}`
	current := strings.Replace(old, "prior", "fixture", 1)
	pending := `{"data":[{"type":"user","sessionID":"ses_one","id":"msg_` + strings.Repeat("a", 64) + `"}]}`
	calls := []string{
		"GET /api/session/ses_one",
		"POST /api/experimental/session/ses_one/wait",
		"GET /api/session/ses_one/inbox",
		"POST /api/session/ses_one/model",
		"GET /api/session/ses_one",
	}
	for _, tc := range []struct {
		name, first, inbox string
		writeStatus        int
		after              string
		wantCalls          int
		wantErr            error
	}{
		{"same", current, "", 0, "", 1, nil},
		{"other session", strings.Replace(old, "ses_one", "ses_other", 1), "", 0, "", 1, ErrCheckpoint},
		{"other location", strings.Replace(old, "/work", "/other", 1), "", 0, "", 1, ErrCheckpoint},
		{"missing model", strings.Replace(old, "prior", "", 1), "", 0, "", 1, ErrCheckpoint},
		{"missing provider", strings.Replace(old, "synthetic", "", 1), "", 0, "", 1, ErrCheckpoint},
		{"pending work", old, pending, 0, "", 3, ErrCheckpoint},
		{"unknown inbox", old, "{}", 0, "", 3, ErrProtocol},
		{"lost reply", old, `{"data":[]}`, 0, "", 4, ErrUnavailable},
		{"unexpected status", old, `{"data":[]}`, http.StatusOK, "", 4, ErrProtocol},
		{"stale readback", old, `{"data":[]}`, http.StatusNoContent, old, 5, ErrCheckpoint},
		{"foreign readback", old, `{"data":[]}`, http.StatusNoContent, strings.Replace(current, "synthetic", "other", 1), 5, ErrCheckpoint},
		{"confirmed", old, `{"data":[]}`, http.StatusNoContent, current, 5, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var count atomic.Int32
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				step := int(count.Add(1)) - 1
				if step >= tc.wantCalls || r.Method+" "+r.URL.RequestURI() != calls[step] {
					t.Errorf("unexpected native call at index %d", step)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				switch step {
				case 0:
					io.WriteString(w, tc.first)
				case 1:
					w.WriteHeader(http.StatusNoContent)
				case 2:
					io.WriteString(w, tc.inbox)
				case 3:
					var body map[string]map[string]string
					if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || len(body["model"]) != 2 ||
						body["model"]["id"] != "fixture" || body["model"]["providerID"] != "synthetic" {
						t.Error("model update differs from pinned selection")
					}
					if tc.writeStatus == 0 {
						panic(http.ErrAbortHandler)
					}
					w.WriteHeader(tc.writeStatus)
				case 4:
					io.WriteString(w, tc.after)
				}
			})
			err := client.BindV2TurnModel(t.Context(), syntheticV2Session(), "/work")
			if !errors.Is(err, tc.wantErr) || int(count.Load()) != tc.wantCalls {
				t.Fatalf("got %v after %d calls, want %v after %d", err, count.Load(), tc.wantErr, tc.wantCalls)
			}
		})
	}
}
