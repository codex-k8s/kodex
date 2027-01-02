// Package redaction removes recognizable credentials from diagnostic and preview projections.
// Package redaction убирает распознаваемые реквизиты из диагностики и предпросмотра.
package redaction

import (
	"regexp"
	"slices"
	"strings"
)

// formedPromptSecrets matches inline authentication and common standalone credentials.
// formedPromptSecrets распознаёт реквизиты в строках аутентификации и распространённые отдельные токены.
var formedPromptSecrets = regexp.MustCompile(`(?i)\b(?:(?:Bearer|Basic)\s+[A-Za-z0-9._~+\/=:-]+|sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{12,})\b`)

// formedPromptPrivateKey consumes complete and truncated PEM blocks before assignments can strip their opening markers.
// formedPromptPrivateKey удаляет полные и оборванные блоки PEM до того, как обработка присваиваний уберёт начало блока.
var formedPromptPrivateKey = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)

// formedCredentialName includes environment variable prefixes without treating every identifier as a secret.
// formedCredentialName учитывает префиксы переменных окружения только для известных типов реквизитов.
const formedCredentialName = `(?:[a-z][a-z0-9_]{0,62}_)?(?:authorization|proxy[ ._-]?authorization|cookie|set[ ._-]?cookie|(?:x[ ._-]?)?api[ ._-]?key|(?:(?:access|refresh|bot|session|id)[ ._-]?)?token|password|passwd|(?:client[ ._-]?)?secret|secret[ ._-]?access[ ._-]?key|private[ ._-]?key|credentials?|signature|kodex[ ._-]?diagnostic[ ._-]?secret)`

// formedCredentialField recognizes a complete field name in the historical structured projection.
// formedCredentialField распознаёт полное имя поля в исторической структурированной проекции.
var formedCredentialField = regexp.MustCompile(`(?i)^` + formedCredentialName + `$`)

// formedQuotedCredential honors escaped quotes and masks truncated strings through the end of the field.
// formedQuotedCredential учитывает экранированные кавычки и скрывает оборванные строки до конца поля.
const formedQuotedCredential = `(?:"(?:[^"\\]|\\[\s\S])*(?:"|\\?$)|'(?:[^'\\]|\\[\s\S])*(?:'|\\?$))`

// formedPromptAssignment matches plain assignments outside URLs so adjacent public query parameters survive.
// formedPromptAssignment распознаёт присваивания вне ссылок, сохраняя соседние открытые параметры URL.
var formedPromptAssignment = regexp.MustCompile(`(?i)(^|[^?&\w])` + formedCredentialName + `\s*[:=]\s*(?:(?:Bearer|Basic)\s+)?(?:` + formedQuotedCredential + `|(?:\[REDACTED\]|[^\s,;}\]]+))`)

// formedPromptJWT matches compact signed tokens copied without an authorization label.
// formedPromptJWT распознаёт компактные подписанные токены, скопированные без пометки авторизации.
var formedPromptJWT = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)

// formedPromptQuotedSecrets masks credentials rendered in JSON or fenced JSON text.
// formedPromptQuotedSecrets маскирует реквизиты в отрендеренном JSON и текстовых блоках JSON.
var formedPromptQuotedSecrets = regexp.MustCompile(`(?i)(["']` + formedCredentialName + `["']\s*:\s*)` + formedQuotedCredential)

// formedPromptCookieLine removes the complete credential list from a copied cookie header.
// formedPromptCookieLine удаляет весь список реквизитов из скопированного заголовка cookie.
var formedPromptCookieLine = regexp.MustCompile(`(?i)\b(?:cookie|set[-_ ]cookie)\s*:[ \t]*(?:` + formedQuotedCredential + `)?[^\r\n]*`)

// formedPromptURLSecrets removes signed URL values and inline data from projected template text.
// formedPromptURLSecrets удаляет значения из подписанных ссылок и встроенное содержимое в тексте шаблонов.
var formedPromptURLSecrets = regexp.MustCompile(`(?i)([?&][^\s&=#]*(?:signature|credential|token|private[._-]?key|api[._-]?key|passw(?:or)?d|secret|authorization|cookie)[^\s&=#]*=)[^\s&#"'<>]+|\bdata:[^;,\s]+(?:;[^,\s]+)?,[^\s"'<>]+`)

// Text preserves surrounding prose while removing recognizable credential and binary values.
// Text сохраняет текст вокруг распознаваемых реквизитов и двоичных значений.
func Text(text string) string {
	text = formedPromptPrivateKey.ReplaceAllString(text, "[REDACTED]")
	text = formedPromptQuotedSecrets.ReplaceAllString(text, `${1}"[REDACTED]"`)
	text = formedPromptCookieLine.ReplaceAllString(text, "[REDACTED]")
	text = formedPromptAssignment.ReplaceAllString(text, "${1}[REDACTED]")
	text = formedPromptSecrets.ReplaceAllString(text, "[REDACTED]")
	text = formedPromptJWT.ReplaceAllString(text, "[REDACTED]")
	return formedPromptURLSecrets.ReplaceAllString(text, "${1}[REDACTED]")
}

// Project masks sensitive keys and recognizable credential text inside a historical projection.
// Project маскирует чувствительные ключи и распознаваемые реквизиты в исторической проекции.
func Project(value any) any {
	switch decoded := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(decoded))
		for key, child := range decoded {
			redactedKey := Text(key)
			name := strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(key))
			if formedCredentialField.MatchString(key) || slices.Contains([]string{"authorization", "proxyauthorization", "cookie", "setcookie", "apikey", "xapikey", "token", "bottoken", "accesstoken", "refreshtoken", "sessiontoken", "idtoken", "password", "passwd", "clientsecret", "secret", "privatekey", "credential", "credentials", "signature", "kodexdiagnosticsecret"}, name) {
				result[redactedKey] = "[REDACTED]"
				continue
			}
			result[redactedKey] = Project(child)
		}
		return result
	case []any:
		result := make([]any, len(decoded))
		for index, child := range decoded {
			result[index] = Project(child)
		}
		return result
	case string:
		return Text(decoded)
	default:
		return decoded
	}
}
