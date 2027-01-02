package automation

import "testing"

// TestLaunchInput protects literal strings and detects precision loss at any nested depth.
// TestLaunchInput защищает строковые литералы и выявляет потерю точности внутри вложенных значений.
func TestLaunchInput(t *testing.T) {
	input, reason := LaunchInput([]byte(`{"amount":17.10,"limit":1e4,"id":"9007199254740993","title":"{{.task}}","ok":false}`))
	if reason != "" || input["amount"] != 17.1 || input["limit"] != float64(10000) || input["id"] != "9007199254740993" || input["title"] != "{{.task}}" || input["ok"] != false {
		t.Fatal("valid values changed")
	}
	for _, raw := range []string{`{"id":9007199254740993}`, `{"values":[0,{"amount":17.000000000000001}]}`, `{"n":1e50000}`} {
		if result, code := LaunchInput([]byte(raw)); result != nil || code != "NUMBER_PRECISION" {
			t.Fatal("lossy number admitted")
		}
	}
	for _, raw := range []string{"null", "[]", "{}{}", `{"x":1,"x":1}`} {
		if result, code := LaunchInput([]byte(raw)); result != nil || code != "INVALID_INPUT" {
			t.Fatal("ambiguous input admitted")
		}
	}
}
