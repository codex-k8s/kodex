package callback

import (
	"net/http"
	"testing"
	"time"
)

// TestProgressDeadline accepts one canonical controller timestamp and ignores old, malformed,
// duplicated and conflicting headers without parsing any response body.
// TestProgressDeadline допускает один канонический срок контроллера и игнорирует старый ответ,
// ошибочные и повторяющиеся заголовки без разбора тела ответа.
func TestProgressDeadline(t *testing.T) {
	limit := time.Date(2027, 1, 1, 9, 58, 22, 123456789, time.UTC)
	value := limit.Format(time.RFC3339Nano)
	const name = "X-Kodex-Turn-Deadline"
	if !progressDeadline(http.Header{name: []string{value}}).Equal(limit) {
		t.Fatal("valid deadline missing")
	}
	for _, values := range [][]string{nil, {""}, {"not-a-time"}, {value, value}, {value, "invalid"}, {value[:len(value)-1] + "+00:00"}, {"2027-01-01T09:58:22.0Z"}} {
		if !progressDeadline(http.Header{name: values}).IsZero() {
			t.Fatal("untrusted deadline accepted")
		}
	}
}
