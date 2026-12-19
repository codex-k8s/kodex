package prompt

import (
	_ "embed"
	"strings"
)

// employeeRU is the editable Russian source, inserted as literal data when advising assistants.
// employeeRU содержит редактируемый русский исходник, передаваемый помощникам как буквальные данные.
//
//go:embed employee.ru.tmpl
var employeeRU string

// employeeEN is the English counterpart with the same variables and task position.
// employeeEN содержит английский вариант с теми же переменными и положением задания.
//
//go:embed employee.en.tmpl
var employeeEN string

// EmployeeTemplate returns an unrendered draft. Selection grants no capabilities or bindings.
// EmployeeTemplate возвращает исходник черновика без выдачи возможностей и привязок.
func EmployeeTemplate(locale string) string {
	if locale == "ru" {
		return strings.TrimSpace(employeeRU)
	}
	return strings.TrimSpace(employeeEN)
}

// EmployeeTemplateForActor matches the editable UI draft when the initiator supplied a locale.
// A background job or an older client uses the project language without persisting a preference.
// EmployeeTemplateForActor выбирает тот же исходник, что и редактор при известном языке инициатора.
// Фоновый запуск либо старый клиент использует язык проекта без записи новой настройки.
func EmployeeTemplateForActor(locale, projectLocale string) string {
	return EmployeeTemplate(editorLanguage(locale, projectLocale))
}

// editorLanguage selects one language for both the editable source and its sample data.
// editorLanguage выбирает общий язык для исходника в редакторе и демонстрационных данных.
func editorLanguage(locale, projectLocale string) string {
	if locale == "ru" || locale == "en" {
		return locale
	}
	return projectLocale
}
