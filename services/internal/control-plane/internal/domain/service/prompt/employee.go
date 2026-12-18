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
