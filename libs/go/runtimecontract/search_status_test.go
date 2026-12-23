package runtimecontract

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSearchStatusProjection checks measured outcomes, strict failure codes and contradictory history entries.
// TestSearchStatusProjection проверяет подтверждённые итоги, точные коды отказов и противоречивые записи истории.
func TestSearchStatusProjection(t *testing.T) {
	for _, test := range []struct {
		status, results, errors string
		valid                   bool
	}{
		{"MATCH", "[{}]", "[]", true},
		{"NO_MATCH", "[]", "[]", true},
		{"PARTIAL", "[{}]", `[["bing images","timeout"]]`, true},
		{"PARTIAL", "[]", `[["yandex","proxy error"]]`, true},
		{"UNAVAILABLE", "[]", `[["bing","unavailable"]]`, true},
		{"MATCH", "[]", "[]", false},
		{"NO_MATCH", "[{}]", "[]", false},
		{"NO_MATCH", "[]", `[["bing images","timeout"]]`, false},
		{"PARTIAL", "[{}]", "[]", false},
		{"UNAVAILABLE", "[{}]", `[["bing","timeout"]]`, false},
		{"UNAVAILABLE", "[]", "[]", false},
		{"NEVER", "[]", "[]", false},
	} {
		fields := map[string]any{"grantVersion": "1", "connectionVersion": "1"}
		appendSearchResponse(fields, searchCapability, `{"results":`+test.results+`,"unresponsive_engines":`+test.errors+`,"search_status":"`+test.status+`","attempts":[{"engine":"NEVER"}]}`)
		raw, err := json.Marshal(fields)
		var wire map[string]any
		if err != nil || json.Unmarshal(raw, &wire) != nil || strings.Contains(string(raw), "NEVER") || !ValidSearchActivity(searchCapability, wire) || (fields["searchStatus"] == test.status) != test.valid {
			t.Fatalf("unexpected search projection for %s", test.status)
		}
		if test.valid && test.errors != "[]" && fields["engineFailures"] == nil {
			t.Fatal("missing failure code")
		}
		wire["searchStatus"] = test.status
		if ValidSearchActivity(searchCapability, wire) != test.valid {
			t.Fatal("history verification differs from projection")
		}
	}
}
