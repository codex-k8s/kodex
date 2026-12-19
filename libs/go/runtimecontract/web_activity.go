package runtimecontract

import (
	"maps"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// privateWebValue excludes credential syntax, opaque identifiers and accidental signed URL data.
// privateWebValue отбрасывает признаки ключей, непрозрачные идентификаторы и подписанные ссылки.
var privateWebValue = regexp.MustCompile("(?i)(?:token|secret|passw|authorization|signature|credential|bearer|cookie|api[-_ ]?key|sk-|gh[pousr]_|[a-z0-9_-]{24,}|[=:?#@%])")

// PublicWebActivity projects a parsed origin, safe path and human search terms only. It never
// forwards the full query string, redirect policy or raw authorization data.
// PublicWebActivity оставляет проверенный источник, безопасный путь и поисковый запрос.
// Полная строка параметров, правила редиректов и данные авторизации не передаются.
func PublicWebActivity(raw string) map[string]any {
	fields := map[string]any{"method": RuntimeHTTPMethodGet}
	target, err := ParsePublicWebURL(raw)
	if err != nil {
		return fields
	}
	target.RawQuery = ""
	target.ForceQuery = false
	if privateWebValue.MatchString(target.Path) || len(target.Path) > 512 {
		target.Path = "/"
		target.RawPath = ""
	}
	fields["url"] = target.String()
	return fields
}

// PublicWebParameters adds a readable search term separately from the normalized URL.
// PublicWebParameters добавляет читаемую поисковую фразу отдельно от нормализованного адреса.
func PublicWebParameters(raw string) map[string]any {
	fields := PublicWebActivity(raw)
	target, err := ParsePublicWebURL(raw)
	if err != nil {
		return fields
	}
	query := target.Query()
	for _, key := range []string{"q", "srsearch", "search", "query", "text"} {
		if term := query.Get(key); validPublicSearch(term) {
			fields["search"] = term
			break
		}
	}
	return fields
}

// validPublicSearch rejects empty, opaque, control and path-shaped values before persistence.
// validPublicSearch отклоняет пустые, непрозрачные, управляющие значения и пути до записи.
func validPublicSearch(value string) bool {
	return value != "" && len(value) <= 512 && !privateWebValue.MatchString(value) && !strings.ContainsAny(value, "/\\") && !strings.ContainsFunc(value, unicode.IsControl)
}

// ValidPublicWebActivity rechecks projected fields and terminal evidence on the owner boundary.
// ValidPublicWebActivity повторно проверяет поля и итог на стороне владельца истории.
func ValidPublicWebActivity(fields map[string]any, result string) bool {
	raw, _ := fields["url"].(string)
	expected := PublicWebActivity(raw)
	if term, ok := fields["search"].(string); ok && validPublicSearch(term) && expected["url"] != nil {
		expected["search"] = term
	}
	if !maps.EqualFunc(expected, fields, func(a, b any) bool { v, ok := b.(string); return ok && a == v }) {
		return false
	}
	switch result {
	case "", "PUBLIC_WEB_INPUT_INVALID", "PUBLIC_WEB_DENIED", "PUBLIC_WEB_CONTENT_UNSUPPORTED", "PUBLIC_WEB_TEXT_TOO_LARGE", "PUBLIC_WEB_UNAVAILABLE":
		return true
	}
	media, n, ok := strings.Cut(result, " · ")
	if !ok || (media != "application/json" && media != "text/html" && media != "text/plain" && media != "text/markdown") {
		return false
	}
	size, err := strconv.Atoi(strings.TrimSuffix(n, " B"))
	return err == nil && size >= 0 && size <= 32<<10 && n == strconv.Itoa(size)+" B"
}
