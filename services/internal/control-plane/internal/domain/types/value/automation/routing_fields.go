package automation

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
)

// literal accepts a small, unambiguous JSON constant. It never evaluates expressions supplied in strings.
// literal принимает небольшую однозначную константу JSON. Выражения из строк не исполняются.
func literal(raw json.RawMessage) (any, bool) {
	var value any
	if len(raw) == 0 || len(raw) > 8192 || !utf8.Valid(raw) || internalrpcauth.DecodeStrictJSON(raw, &value) != nil {
		return nil, false
	}
	return value, true
}

// decimal parses bounded JSON numbers exactly, including currency and IDs larger than 53 bits.
// decimal точно разбирает ограниченные числа JSON, включая деньги и идентификаторы шире 53 бит.
func decimal(value json.Number) (*big.Rat, bool) {
	s := value.String()
	if len(s) > 128 {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		power, err := strconv.ParseInt(s[i+1:], 10, 16)
		if err != nil || power > 128 || power < -128 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(s)
}

// valid rejects combinations that could silently turn a comparison into an unconditional match.
// valid исключает сочетания параметров, способные незаметно превратить сравнение в безусловный выбор.
func (c Condition) valid(depth int, budget *int) bool {
	if depth > 4 || *budget <= 0 {
		return false
	}
	*budget--
	if c.Op == "AND" || c.Op == "OR" {
		if len(c.Terms) == 0 || c.Path != "" || len(c.Value) != 0 {
			return false
		}
		for _, term := range c.Terms {
			if !term.valid(depth+1, budget) {
				return false
			}
		}
		return true
	}
	if _, ok := pointer(c.Path); !ok || len(c.Terms) != 0 {
		return false
	}
	switch c.Op {
	case "MISSING", "EXISTS":
		return len(c.Value) == 0
	case "EQ", "NE", "LT", "LE", "GT", "GE":
		v, ok := literal(c.Value)
		if !ok {
			return false
		}
		switch typed := v.(type) {
		case json.Number:
			_, ok = decimal(typed)
			return ok
		case string, bool, nil:
			return c.Op == "EQ" || c.Op == "NE"
		}
	}
	return false
}

// matches compares same-type scalars only. A missing operand cannot satisfy inequality.
// matches сравнивает скалярные значения одного типа. Отсутствие поля не удовлетворяет неравенству.
func (c Condition) matches(document map[string]any) bool {
	if c.Op == "AND" || c.Op == "OR" {
		all := c.Op == "AND"
		for _, term := range c.Terms {
			if term.matches(document) != all {
				return !all
			}
		}
		return all
	}
	got, found := lookup(document, c.Path)
	if c.Op == "MISSING" {
		return !found
	}
	if !found || c.Op == "EXISTS" {
		return found
	}
	want, _ := literal(c.Value)
	var cmp int
	switch x := want.(type) {
	case json.Number:
		y, ok := got.(json.Number)
		if !ok {
			return false
		}
		left, ok := decimal(y)
		if !ok {
			return false
		}
		right, ok := decimal(x)
		if !ok {
			return false
		}
		cmp = left.Cmp(right)
	case string:
		y, ok := got.(string)
		if !ok {
			return false
		}
		cmp = strings.Compare(y, x)
	case bool:
		y, ok := got.(bool)
		if !ok {
			return false
		}
		if x != y {
			cmp = 1
		}
	case nil:
		if got != nil {
			cmp = 1
		}
	default:
		return false
	}
	switch c.Op {
	case "EQ":
		return cmp == 0
	case "NE":
		return cmp != 0
	case "GT":
		return cmp > 0
	case "GE":
		return cmp >= 0
	case "LT":
		return cmp < 0
	case "LE":
		return cmp <= 0
	}
	return false
}

// valid requires explicit opt-in for the full input and type-checks defaults before publication.
// valid требует явного выбора полного ввода и проверяет типы значений по умолчанию до публикации.
func (f Field) valid() bool {
	if f.Entire {
		return f.Path == "" && f.Kind == "OBJECT" && len(f.Fallback) == 0
	}
	if _, ok := pointer(f.Path); !ok {
		return false
	}
	switch f.Kind {
	case "STRING", "NUMBER", "BOOLEAN", "LIST", "OBJECT":
		if len(f.Fallback) == 0 {
			return true
		}
		v, ok := literal(f.Fallback)
		return ok && f.accepts(v)
	}
	return false
}

// accepts refuses implicit conversions, including numeric strings in price fields.
// accepts запрещает неявное преобразование, включая строковые числа в полях цены.
func (f Field) accepts(v any) bool {
	switch item := v.(type) {
	case string:
		return f.Kind == "STRING"
	case bool:
		return f.Kind == "BOOLEAN"
	case json.Number:
		_, ok := decimal(item)
		return f.Kind == "NUMBER" && ok
	case []any:
		return f.Kind == "LIST"
	case map[string]any:
		return f.Kind == "OBJECT"
	}
	return false
}

// project limits repeated references as it builds the output instead of allocating an expanded event first.
// project ограничивает повторные ссылки по мере записи, избегая предварительного выделения памяти под развёрнутое событие.
func (b Branch) project(document map[string]any) Decision {
	var result bytes.Buffer
	result.WriteByte('{')
	for _, f := range b.Fields {
		value, ok := lookup(document, f.Path)
		if f.Entire {
			value, ok = document, true
		}
		if !ok && len(f.Fallback) > 0 {
			value, ok = literal(f.Fallback)
		}
		if !ok && !f.Required {
			continue
		}
		d := Decision{Key: b.Key, Field: f.Key}
		if !ok {
			d.Reason = "MISSING_FIELD"
			return d
		}
		if !f.accepts(value) {
			d.Reason = "INVALID_TYPE"
			return d
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			d.Reason = "INVALID_TYPE"
			return d
		}
		if result.Len() > 1 {
			result.WriteByte(',')
		}
		result.WriteString(strconv.Quote(f.Key))
		result.WriteByte(':')
		if result.Len()+len(encoded)+1 > maxEventBytes {
			d.Reason = "OVERSIZE"
			return d
		}
		result.Write(encoded)
	}
	result.WriteByte('}')
	return Decision{Key: b.Key, Reason: "SELECTED", Input: result.Bytes()}
}
