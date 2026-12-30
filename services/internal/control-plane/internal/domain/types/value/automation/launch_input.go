package automation

import (
	"encoding/json"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
)

// LaunchInput decodes only projected fields. Runtime transmits input as protobuf Struct,
// so every number must preserve its decimal value through a JSON/double/JSON round trip.
// LaunchInput читает только выбранные поля. Исполнение передаёт ввод через protobuf Struct,
// поэтому все числа должны сохранить десятичное значение при переходе JSON → double → JSON.
func LaunchInput(raw []byte) (map[string]any, string) {
	var input map[string]any
	if len(raw) > 64<<10 || internalrpcauth.DecodeStrictJSON(raw, &input) != nil || input == nil {
		return nil, "INVALID_INPUT"
	}
	if _, ok := runtimeValue(input); !ok {
		return nil, "NUMBER_PRECISION"
	}
	return input, ""
}

// runtimeValue normalizes the private tree in place, rejecting an entire mapping when even a
// nested list or object would otherwise silently change the amount or identifier.
// runtimeValue приводит собственное дерево к формату исполнения и отклоняет весь набор,
// если даже во вложенном массиве или объекте незаметно изменились бы сумма либо идентификатор.
func runtimeValue(v any) (any, bool) {
	switch item := v.(type) {
	case json.Number:
		original, ok := decimal(item)
		if !ok {
			return nil, false
		}
		n, err := item.Float64()
		if err != nil {
			return nil, false
		}
		encoded, err := json.Marshal(n)
		if err != nil {
			return nil, false
		}
		restored, ok := decimal(json.Number(encoded))
		return n, ok && original.Cmp(restored) == 0
	case map[string]any:
		for k, child := range item {
			normalized, ok := runtimeValue(child)
			if !ok {
				return nil, false
			}
			item[k] = normalized
		}
	case []any:
		for i, child := range item {
			normalized, ok := runtimeValue(child)
			if !ok {
				return nil, false
			}
			item[i] = normalized
		}
	}
	return v, true
}
