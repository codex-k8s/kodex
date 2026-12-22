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
