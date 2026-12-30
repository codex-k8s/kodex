package automation

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
)

// ErrRouting rejects a whole invalid rule before evaluating any of its branches.
// ErrRouting отклоняет всё неверное правило до вычисления его веток.
var ErrRouting = errors.New("invalid automation rule")

// ErrPayload identifies a malformed or unbounded event without disclosing its contents.
// ErrPayload обозначает неверное или слишком большое событие без раскрытия его содержимого.
var ErrPayload = errors.New("invalid automation event")

// branchKey confines persisted identifiers to literal keys, never paths or expressions.
// branchKey ограничивает сохраняемые идентификаторы простыми именами без путей и выражений.
var branchKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)

// maxEventBytes bounds both the source and each materialized input before storage.
// maxEventBytes ограничивает размер источника и каждого подготовленного ввода до записи.
const maxEventBytes = 256 << 10

// Routing is the pure decision part shared by preview, receipt and terminal event handling.
// Routing содержит общие для предпросмотра, приёма и завершения правила выбора без побочных эффектов.
type Routing struct {
	Mode     string   `json:"mode"`
	Branches []Branch `json:"branches"`
}

// Branch associates a stable local key with a filter and an explicit field projection.
// Branch связывает постоянный локальный ключ с отбором и явным набором полей.
type Branch struct {
	Key     string     `json:"key"`
	Default bool       `json:"default,omitempty"`
	When    *Condition `json:"when,omitempty"`
	Fields  []Field    `json:"fields,omitempty"`
}

// Condition is either a bounded AND/OR group or a single type-preserving comparison.
// Condition задаёт ограниченную группу И/ИЛИ либо одно сравнение с сохранением типа.
type Condition struct {
	Op    string          `json:"op"`
	Path  string          `json:"path,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
	Terms []Condition     `json:"terms,omitempty"`
}

// Field maps one pointer or the explicitly selected entire event to one literal input key.
// Field связывает один путь или явно выбранное целое событие с одним именем поля ввода.
type Field struct {
	Key      string          `json:"key"`
	Path     string          `json:"path,omitempty"`
	Entire   bool            `json:"entire,omitempty"`
	Kind     string          `json:"kind"`
	Required bool            `json:"required,omitempty"`
	Fallback json.RawMessage `json:"fallback,omitempty"`
}

// Decision records one branch outcome. An invalid projection never returns partial data.
// Decision хранит результат одной ветки. Ошибка сопоставления исключает частичную выдачу данных.
type Decision struct {
	Key    string          `json:"key"`
	Reason string          `json:"reason"`
	Field  string          `json:"field,omitempty"`
	Input  json.RawMessage `json:"input,omitempty"`
}

// RuleKey validates keys used by both branch declarations and their separate target bindings.
// RuleKey проверяет ключи как в описании ветки, так и в отдельной привязке цели.
func RuleKey(key string) bool {
	return branchKey.MatchString(key) && key != "constructor" && key != "prototype"
}

// Validate checks every branch including dormant fallbacks and caps evaluation cost.
// Validate проверяет все ветки, включая неактивные запасные, и ограничивает стоимость расчёта.
func (rule Routing) Validate() error {
	if (rule.Mode != "FIRST" && rule.Mode != "ALL") || len(rule.Branches) < 1 || len(rule.Branches) > 16 {
		return ErrRouting
	}
	seen := make(map[string]bool)
	budget := 128
	for i, b := range rule.Branches {
		if !RuleKey(b.Key) || seen[b.Key] || len(b.Fields) > 64 || (b.Default && (i != len(rule.Branches)-1 || b.When != nil || i == 0)) {
			return ErrRouting
		}
		seen[b.Key] = true
		if b.When != nil && !b.When.valid(0, &budget) {
			return ErrRouting
		}
		used := make(map[string]bool)
		for _, f := range b.Fields {
			if !RuleKey(f.Key) || used[f.Key] || !f.valid() {
				return ErrRouting
			}
			used[f.Key] = true
		}
	}
	return nil
}

// Evaluate applies ordered filters to a strict JSON object. Bad field mappings affect only the selected branch.
// Evaluate применяет фильтры по порядку к строгому объекту JSON. Ошибка поля затрагивает только выбранную ветку.
func (rule Routing) Evaluate(data []byte) ([]Decision, error) {
	if err := rule.Validate(); err != nil {
		return nil, err
	}
	var document map[string]any
	if len(data) > maxEventBytes || !utf8.Valid(data) || internalrpcauth.DecodeStrictJSON(data, &document) != nil || document == nil {
		return nil, ErrPayload
	}
	out := make([]Decision, 0, len(rule.Branches))
	matched := false
	for _, b := range rule.Branches {
		decision := Decision{Key: b.Key, Reason: "NO_MATCH"}
		switch {
		case matched && (b.Default || rule.Mode == "FIRST"):
			decision.Reason = "PREVIOUS_MATCH"
		case b.When == nil || b.When.matches(document):
			matched = true
			decision = b.project(document)
		}
		out = append(out, decision)
	}
	return out, nil
}

// pointer splits a JSON pointer before unescaping, keeping escaped slashes inside their own key.
// pointer делит путь JSON до снятия экранирования, сохраняя экранированную косую черту в ключе.
func pointer(path string) ([]string, bool) {
	if !strings.HasPrefix(path, "/") || len(path) > 512 || !utf8.ValidString(path) {
		return nil, false
	}
	parts := strings.Split(path[1:], "/")
	if len(parts) > 16 {
		return nil, false
	}
	for i, s := range parts {
		for j := 0; j < len(s); j++ {
			if s[j] == '~' {
				j++
				if j >= len(s) || (s[j] != '0' && s[j] != '1') {
					return nil, false
				}
			}
		}
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
	}
	return parts, true
}

// lookup differentiates absent values from null, false and zero, without interpreting field contents.
// lookup различает отсутствие значения, null, false и ноль без интерпретации содержимого полей.
func lookup(document map[string]any, path string) (any, bool) {
	parts, ok := pointer(path)
	if !ok {
		return nil, false
	}
	var item any = document
	for _, key := range parts {
		switch node := item.(type) {
		case map[string]any:
			if item, ok = node[key]; !ok {
				return nil, false
			}
		case []any:
			index, err := strconv.ParseUint(key, 10, 31)
			if err != nil || (len(key) > 1 && key[0] == '0') || int(index) >= len(node) {
				return nil, false
			}
			item = node[index]
		default:
			return nil, false
		}
	}
	return item, true
}
