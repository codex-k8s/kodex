package integrationpackage

import (
	"maps"
	"regexp"
	"strings"
)

// FieldText supplies optional display strings for one locale. It carries no input values and
// never changes the canonical field key, allowed options or credential-delivery contract.
// FieldText задаёт необязательные тексты для одного языка. Он не содержит значений ввода и
// не меняет канонический ключ, допустимые варианты либо правила передачи учётных данных.
type FieldText struct {
	Label        string            `yaml:"label,omitempty" json:"label,omitempty"`
	Help         string            `yaml:"help,omitempty" json:"help,omitempty"`
	Placeholder  string            `yaml:"placeholder,omitempty" json:"placeholder,omitempty"`
	OptionLabels map[string]string `yaml:"optionLabels,omitempty" json:"optionLabels,omitempty"`
}

// fieldLocale matches lowercase language tags such as en and pt-br with optional subtags.
// fieldLocale принимает строчные языковые теги, такие как en и pt-br, с необязательными частями.
var fieldLocale = regexp.MustCompile(`^[a-z]{2}(?:-[a-z0-9]{2,8}){0,2}$`)

// validLocalizedFieldText bounds plain display text and permits labels only for actual options.
// validLocalizedFieldText ограничивает простой текст и разрешает подписи только существующих вариантов.
func validLocalizedFieldText(localized map[string]FieldText, allowed map[string]struct{}) bool {
	if len(localized) > 12 {
		return false
	}
	for locale, value := range localized {
		if !fieldLocale.MatchString(locale) || !validFieldPresentation(value.Label, 120) ||
			!validFieldPresentation(value.Help, 500) || !validFieldPresentation(value.Placeholder, 300) ||
			value.Label == "" && value.Help == "" && value.Placeholder == "" && len(value.OptionLabels) == 0 ||
			len(value.OptionLabels) > len(allowed) {
			return false
		}
		for key, label := range value.OptionLabels {
			if _, exists := allowed[key]; !exists || label == "" || !validFieldPresentation(label, 120) {
				return false
			}
		}
	}
	return true
}

// validFieldPresentation checks a single-line metadata string without changing the saved text.
// validFieldPresentation проверяет однострочные метаданные без изменения сохранённого текста.
func validFieldPresentation(value string, limit int) bool {
	return validDisplayText(value, limit) && !strings.ContainsAny(value, "\x00\r\n") &&
		(value == "" || strings.TrimSpace(value) != "")
}

// CloneLocalizedFieldText detaches both map levels from an immutable package snapshot.
// CloneLocalizedFieldText отделяет оба уровня отображения от неизменяемого снимка пакета.
func CloneLocalizedFieldText(localized map[string]FieldText) map[string]FieldText {
	if len(localized) == 0 {
		return nil
	}
	result := make(map[string]FieldText, len(localized))
	for locale, value := range localized {
		value.OptionLabels = maps.Clone(value.OptionLabels)
		result[locale] = value
	}
	return result
}
