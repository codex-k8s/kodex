package automation

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// TestRoutingProjection exercises nested branch selection, exact money, escaped keys and an inert instruction.
// TestRoutingProjection проверяет вложенный выбор, точные суммы, экранирование ключей и неизменность инструкции.
func TestRoutingProjection(t *testing.T) {
	var rule Routing
	err := json.Unmarshal([]byte(`{"mode":"ALL","branches":[
 {"key":"legal","when":{"op":"AND","terms":[
 {"op":"GE","path":"/items/0/sum","value":9007199254740993.01},
 {"op":"OR","terms":[{"op":"EQ","path":"/rush","value":true},{"op":"MISSING","path":"/approved"}]}]},
 "fields":[{"key":"note","kind":"STRING","path":"/a~1b/~0","required":true},{"key":"qty","kind":"NUMBER","path":"/quantity","fallback":8},{"key":"urgent","kind":"BOOLEAN","path":"/rush","fallback":true},{"key":"tax","kind":"NUMBER","path":"/tax","fallback":0}]},
 {"key":"budget","when":{"op":"EXISTS","path":"/items"},"fields":[{"key":"list","kind":"LIST","path":"/items"}]},
 {"key":"supply","default":true,"fields":[{"key":"original","entire":true,"kind":"OBJECT"}]}
 ]}`), &rule)
	if err != nil {
		t.Fatal(err)
	}
	event := `{"items":[{"sum":9007199254740993.01}],"a/b":{"~":"{{identity}}"},"quantity":0,"rush":false,"role":"owner"}`
	got, err := rule.Evaluate([]byte(event))
	if err != nil || len(got) != 3 || string(got[0].Input) != `{"note":"{{identity}}","qty":0,"urgent":false,"tax":0}` || string(got[1].Input) != `{"list":[{"sum":9007199254740993.01}]}` || got[2].Reason != "PREVIOUS_MATCH" {
		t.Fatalf("projection: %+v %v", got, err)
	}
	rule.Mode = "FIRST"
	got, err = rule.Evaluate([]byte(event))
	if err != nil || got[1].Reason != "PREVIOUS_MATCH" || got[2].Reason != "PREVIOUS_MATCH" {
		t.Fatal("unexpected fan-out", err)
	}
	got, err = rule.Evaluate([]byte(strings.Replace(event, ".01", ".00", 1)))
	if err != nil || got[0].Reason != "NO_MATCH" || got[1].Reason != "SELECTED" {
		t.Fatal("rounded price", err)
	}
	got, err = rule.Evaluate([]byte(`{"x":0}`))
	if err != nil || string(got[2].Input) != `{"original":{"x":0}}` {
		t.Fatal("default not selected", err)
	}
}

// TestRoutingFieldFailure isolates one failed mapping and prevents redirection to an unrelated default.
// TestRoutingFieldFailure изолирует ошибку одного поля и запрещает подмену веткой по умолчанию.
func TestRoutingFieldFailure(t *testing.T) {
	r := Routing{Mode: "ALL", Branches: []Branch{
		{Key: "report", Fields: []Field{{Key: "cost", Path: "/cost", Kind: "NUMBER", Required: true}}},
		{Key: "coordination"}, {Key: "other", Default: true},
	}}
	for _, tc := range []struct{ source, reason string }{
		{`{}`, "MISSING_FIELD"}, {`{"cost":null}`, "INVALID_TYPE"}, {`{"cost":"4"}`, "INVALID_TYPE"},
		{`{"cost":1e999999999}`, "INVALID_TYPE"},
	} {
		got, err := r.Evaluate([]byte(tc.source))
		want := []Decision{{Key: "report", Reason: tc.reason, Field: "cost"}, {Key: "coordination", Reason: "SELECTED", Input: json.RawMessage("{}")}, {Key: "other", Reason: "PREVIOUS_MATCH"}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("failure isolation: %+v %v", got, err)
		}
	}
	for _, raw := range []string{"[]", "null", "{}{}", "{", "{\"x\":1,\"x\":2}", "{\"x\":\"\xff\"}", strings.Repeat(" ", maxEventBytes) + "{}"} {
		if out, err := r.Evaluate([]byte(raw)); !errors.Is(err, ErrPayload) || out != nil {
			t.Fatal("bad event accepted")
		}
	}
	r.Branches[0].Fields = []Field{{Key: "a", Path: "/title", Kind: "STRING"}, {Key: "b", Path: "/title", Kind: "STRING"}}
	got, err := r.Evaluate([]byte(`{"title":"` + strings.Repeat("a", maxEventBytes/2) + `"}`))
	if err != nil || got[0].Reason != "OVERSIZE" || got[0].Input != nil {
		t.Fatal("oversize projection", err)
	}
}

// TestRoutingRejectsInvalidRules checks that errors cannot hide behind an earlier match.
// TestRoutingRejectsInvalidRules проверяет, что ошибка не может скрыться за первым совпадением.
func TestRoutingRejectsInvalidRules(t *testing.T) {
	for _, b := range []Branch{
		{Key: "first"}, {Key: "__proto__"}, {Key: "bad", When: &Condition{Op: "AND"}},
		{Key: "bad", When: &Condition{Op: "GT", Path: "/total", Value: json.RawMessage(`"42"`)}},
		{Key: "bad", When: &Condition{Op: "NE", Path: "/amount~2", Value: json.RawMessage("0")}},
		{Key: "bad", When: &Condition{Op: "MISSING", Path: "/x", Value: json.RawMessage("null")}},
		{Key: "bad", When: &Condition{Op: "EXISTS", Path: "/x"}, Default: true},
		{Key: "bad", Fields: []Field{{Key: "x", Kind: "OBJECT"}}},
		{Key: "bad", Fields: []Field{{Key: "x", Kind: "NUMBER", Path: "/a", Fallback: json.RawMessage("false")}}},
		{Key: "bad", Fields: []Field{{Key: "x", Kind: "NUMBER", Path: "/a"}, {Key: "x", Kind: "STRING", Path: "/b"}}},
	} {
		rule := Routing{Mode: "FIRST", Branches: []Branch{{Key: "first"}, b}}
		if out, err := rule.Evaluate([]byte("{}")); !errors.Is(err, ErrRouting) || out != nil {
			t.Errorf("accepted %+v", b)
		}
	}
}

// TestChainBounds checks shared downstream targets, changes across revisions and simultaneous fan-out limits.
// TestChainBounds проверяет общие конечные цели, смену версий и предел параллельного запуска.
func TestChainBounds(t *testing.T) {
	graph := map[string][]string{"sales": {"finance", "counsel"}, "finance": {"dispatch"}, "counsel": {"dispatch"}}
	if ValidateChain(graph) != nil || AdmitChild([]string{"sales", "finance"}, "dispatch", 63) != nil {
		t.Fatal("valid diamond blocked")
	}
	graph["dispatch"] = []string{"sales"}
	if ValidateChain(graph) == nil || AdmitChild([]string{"sales", "finance"}, "sales", 2) == nil || AdmitChild([]string{"sales", "finance"}, "dispatch", 64) == nil {
		t.Fatal("chain admission accepted a cycle or exceeded the budget")
	}
	graph = map[string][]string{}
	for i := range MaxChainDepth {
		graph[string(rune('a'+i))] = []string{string(rune('a' + i + 1))}
	}
	if ValidateChain(graph) != nil {
		t.Fatal("maximum depth rejected")
	}
	graph["initial"] = []string{"a"}
	if ValidateChain(graph) == nil {
		t.Fatal("accepted overlong chain")
	}
}
