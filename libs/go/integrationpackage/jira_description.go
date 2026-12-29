package integrationpackage

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// JiraDescriptionUpdate identifies the single-field Server/DC operation under mandatory per-effect approval.
// JiraDescriptionUpdate обозначает изменение одного поля Server/DC с обязательным согласованием каждой записи.
const JiraDescriptionUpdate = "jira.issue.description.update"

// jiraUnsupportedMarkdown rejects common Markdown-only syntax instead of guessing its Jira representation.
// jiraUnsupportedMarkdown отклоняет типовые конструкции Markdown без попытки угадать разметку Jira.
var jiraUnsupportedMarkdown = regexp.MustCompile("(?m)(^\\s*#{2,6}\\s|^\\s*\\|?\\s*:?-{3,}:?\\s*\\||\\]\\(|```|~~~|\\*\\*\\S|^\\s*[0-9]+\\.\\s)")

// JiraDescriptionLimit requires an explicit project-specific renderer and a measured instance limit.
// JiraDescriptionLimit требует явно выбранный редактор проекта и проверенный предел экземпляра.
func JiraDescriptionLimit(configuration map[string]string) int {
	limit, err := strconv.Atoi(configuration["description_limit"])
	if err != nil || limit < 1 || limit > 999999 || strconv.Itoa(limit) != configuration["description_limit"] || configuration["description_renderer"] != "WIKI" || configuration["scope_kind"] == "INSTANCE" || !jiraProjectKey.MatchString(configuration["project_key"]) {
		return 0
	}
	return limit
}

// ValidJiraWikiDescription admits only deliberate Jira Wiki source within the configured limit.
// No normalization, template execution or automatic Markdown conversion occurs.
// ValidJiraWikiDescription принимает исходный текст Jira Wiki в пределах настроенной длины.
// Нет нормализации, исполнения шаблонов или автоматического преобразования Markdown.
func ValidJiraWikiDescription(text string, limit int) bool {
	if strings.TrimSpace(text) == "" || len(text) > 16384 || !utf8.ValidString(text) || jiraUnsupportedMarkdown.MatchString(text) || strings.ContainsAny(text, "{}<>") {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return false
		}
		limit--
		if r > 0xffff {
			limit--
		}
	}
	return limit >= 0
}
