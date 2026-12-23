package opencode

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestEarlierReplies checks the delivered boundary across pages and excludes previous turns and private parts.
// TestEarlierReplies проверяет границу доставки между страницами, исключая прошлые ходы и закрытые части.
func TestEarlierReplies(t *testing.T) {
	const history = `[{"id":"msg_first","type":"assistant","time":{"created":2,"completed":4},"finish":"stop","content":[{"type":"reasoning","text":"hidden"},{"type":"text","text":"first"}]},{"type":"user","id":"msg_start","time":{"created":1}},{"type":"assistant","id":"msg_old","finish":"stop"}]`
	for _, tt := range []struct {
		name, previous, answer string
		admitted, ok           bool
	}{
		{"confirmed", history, "final", true, true},
		{"unconfirmed", history, "final", false, false},
		{"changed", history, "changed", true, false},
		{"replay", strings.Replace(history, "msg_first", "msg_end", 1), "final", true, false},
		{"partial", strings.Replace(history, "stop", "length", 1), "final", true, false},
		{"old", strings.Replace(history, "msg_start", "msg_other", 1), "final", true, false},
		{"compacted", strings.Replace(history, "assistant", "compaction", 1), "final", true, false},
		{"different execution", strings.Replace(history, "assistant", "idle", 1), "final", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/api/session/ses_1/message" || r.URL.Query().Get("limit") != "16" {
					t.Error("unexpected request")
				}
				switch {
				case r.URL.Query().Get("order") == "desc" && !r.URL.Query().Has("cursor"):
					_, _ = fmt.Fprint(w, `{"data":[{"type":"idle","outcome":"succeeded","time":{"created":9}},{"type":"assistant","id":"msg_end","finish":"stop","time":{"created":6,"completed":8},"content":[{"type":"text","text":"final"}]},{"type":"user","id":"msg_queue","time":{"created":5}}],"cursor":{"next":"x+/="}}`)
				case r.URL.Query().Get("cursor") == "x+/=" && !r.URL.Query().Has("order"):
					_, _ = fmt.Fprintf(w, `{"data":%s}`, tt.previous)
				default:
					t.Error("unexpected pagination")
				}
			})
			got := client.EarlierReplies(t.Context(), "ses_1", "msg_start", tt.answer, map[string]bool{"msg_queue": tt.admitted})
			if tt.ok && (len(got) != 1 || got[0].ID != "msg_first" || got[0].Text != "first") || !tt.ok && len(got) != 0 {
				t.Errorf("unexpected settled answer count %d", len(got))
			}
		})
	}
}

// TestStepReplies confines live output to one completed public reply for the addressed input.
// TestStepReplies ограничивает живую выдачу завершённым публичным ответом на адресное уточнение.
func TestStepReplies(t *testing.T) {
	const history = `{"data":[{"id":"msg_answer","type":"assistant","time":{"created":2,"completed":4},"finish":"tool-calls","content":[{"type":"reasoning","text":"hidden"},{"type":"text","text":"public"},{"type":"tool","text":"private"}]},{"type":"user","id":"msg_question","time":{"created":1}}]}`
	for _, change := range [][2]string{{"public", "public"}, {"tool-calls", "stop"}, {"msg_question", "msg_other"}, {"completed", "pending"}, {"reasoning", "tool"}, {"user", "compaction"}} {
		client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/api/session/ses_1/message" {
				t.Error("wrong boundary")
			}
			_, _ = fmt.Fprint(w, strings.Replace(history, change[0], change[1], 1))
		})
		waiting := map[string]bool{"msg_question": true}
		got := client.StepReplies(t.Context(), "ses_1", waiting)
		if change[0] == "public" || change[0] == "reasoning" {
			if len(got) != 1 || got[0].Text != "public" || got[0].InputID != "msg_question" {
				t.Fatal("missing public reply")
			}
			delete(waiting, got[0].InputID)
			if len(client.StepReplies(t.Context(), "ses_1", waiting)) > 0 {
				t.Fatal("reply replay")
			}
		} else if len(got) != 0 {
			t.Fatal("unconfirmed reply")
		}
	}
}
