package runtimecontract

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TextReviewCapability allows proposing an exact answer, without resolving gates or writing externally.
// TextReviewCapability разрешает предложить точный ответ без принятия решений или внешних записей.
const TextReviewCapability = "platform.gate.request"

// TextReviewTool identifies the sole managed selector of a chat answer for human review.
// TextReviewTool обозначает единственный управляемый выбор ответа чата для согласования человеком.
const TextReviewTool = "request_text_review"

// RuntimeTextReviewAvailable advertises the tool only for an explicitly equipped project employee.
// RuntimeTextReviewAvailable показывает инструмент только сотруднику проекта с явным назначением.
func RuntimeTextReviewAvailable(input RunnerInput) bool {
	return input.Mode == RunnerModeTurn && input.AssistantScope == AssistantScopeNone && input.ProjectRef != "" &&
		input.TurnRef != "" && slices.Contains(input.Capabilities, TextReviewCapability)
}

// TextReviewSelection carries only a selector and a short purpose. The owner resolves the actual text.
// TextReviewSelection содержит только выбор сообщения и короткую цель. Текст определяет владелец данных.
type TextReviewSelection struct {
	Purpose, Source string
	First, Last     int
}

// ParseTextReviewSelection rejects partial ranges, arbitrary text replacements and external identifiers.
// ParseTextReviewSelection отклоняет неполный диапазон, подмену текста и внешние идентификаторы.
func ParseTextReviewSelection(input map[string]any) (TextReviewSelection, bool) {
	var s TextReviewSelection
	s.Purpose, _ = input["purpose"].(string)
	s.Source, _ = input["source"].(string)
	if !utf8.ValidString(s.Purpose) || utf8.RuneCountInString(s.Purpose) > 240 || strings.TrimSpace(s.Purpose) == "" ||
		strings.IndexFunc(s.Purpose, unicode.IsControl) >= 0 || strings.HasPrefix(s.Purpose, "i18n:") ||
		(s.Source != "CURRENT_FINAL" && s.Source != "PREVIOUS_FINAL") {
		return TextReviewSelection{}, false
	}
	if len(input) == 2 {
		return s, true
	}
	first, _ := input["first_line"].(string)
	last, _ := input["last_line"].(string)
	s.First, _ = strconv.Atoi(first)
	s.Last, _ = strconv.Atoi(last)
	return s, len(input) == 4 && s.First >= 1 && s.Last >= s.First && s.Last <= 65536 &&
		strconv.Itoa(s.First) == first && strconv.Itoa(s.Last) == last
}
