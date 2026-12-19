package runtimecontract

import (
	"encoding/json"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// UserActivityKey names an initiator-only extension, excluded from notification payloads.
// UserActivityKey обозначает расширение для инициатора, исключённое из уведомлений.
const UserActivityKey = "userActivity"

// activityMask replaces sensitive text before it reaches any durable transport.
// activityMask заменяет закрытые данные до отправки по любому сохраняемому каналу.
const activityMask = "•••"

// activitySecret detects authentication material, personal addresses, private files and connection strings.
// activitySecret распознаёт реквизиты, личные адреса, закрытые файлы и строки подключения.
var activitySecret = regexp.MustCompile(`(?i)(?:authorization|bearer\b|\bbasic\s+[a-z0-9+/=]+|cookie|secret|token|password|passwd|passphrase|парол|секрет|токен|credential|private|api[-_ ]?key|access[-_ ]?key|signature|(?:client|signing|session|ssh)[-_ ]?key|\.env\b|\.ssh|\.netrc|\.npmrc|\.pem\b|\.p12\b|\.key\b|id_rsa|id_ed25519|kubeconfig|-----BEGIN|gh[pousr]_|github_pat_|glpat-|sk-[a-z0-9_-]+|AKIA[A-Z0-9]{16}|eyJ[a-z0-9_-]+\.|\S+@\S+|(?:postgres(?:ql)?|mysql|redis|amqp|mongodb|ftp)\S*://|(?:^|[\s"'])-(?:p|u|H)[^\s]*[\s"']|(?:^|[^a-z0-9])(?:auth|pwd|key|dsn|pat|sig)[\s"']*[:=])`)

// activityLongValue guards opaque credentials even in otherwise unlabelled text.
// activityLongValue защищает непрозрачные реквизиты даже в тексте без названий полей.
var activityLongValue = regexp.MustCompile(`[a-zA-Z0-9_+/=-]{48,}`)

// activityInputPath matches the generated directory components and numbered prefix of an attachment.
// activityInputPath распознаёт сгенерированные каталоги и номер вложения в рабочей папке.
var activityInputPath = regexp.MustCompile(`(^|[^a-zA-Z0-9_+/=-])(/workspace/)?(work/)?input/(aset_[a-zA-Z0-9_-]{24})/files(/([0-9]{4,}-)?)?\b`)

// activityCommandStart matches a new command in a script or its JSON receipt, excluding line continuations.
// activityCommandStart выделяет начало команды в скрипте или квитанции JSON, исключая продолжения строк.
const activityCommandStart = `(^|^\{"arguments":\["-l?c","|[^\\][;\n]|[^\\]\\n)([ \t]*)`

// activityMkdirParents identifies the directory flag without allowing arbitrary -p options.
// activityMkdirParents распознаёт флаг создания каталогов, не разрешая произвольные параметры -p.
var activityMkdirParents = regexp.MustCompile(activityCommandStart + `(mkdir[ \t]+)-p([ \t]+[[:alnum:]_./\p{L}])`)

// activityFindName admits literal globs in argv and their JSON representation.
// activityFindName допускает простые маски имён в аргументах и их представлении JSON.
const activityFindName = `-name[ \t]+(?:'[[:alnum:]_.*?\p{L}-]+'|\\?"[[:alnum:]_.*?\p{L}-]+\\?"|[[:alnum:]_.\p{L}-]+)[ \t]+`

// activityFindFormat accepts only plain selectors before the format switch.
// activityFindFormat допускает только простые селекторы перед ключом формата.
var activityFindFormat = regexp.MustCompile(activityCommandStart +
	`(find[ \t]+[[:alnum:]_./-]+[ \t]+(?:-type[ \t]+[df][ \t]+)?` +
	`(?:` + activityFindName + `|\\{1,2}\([ \t]+` + activityFindName + `(?:-o[ \t]+` + activityFindName + `)*\\{1,2}\)[ \t]+)?)-printf[ \t]`)

// activityFindLabel recognizes a quoted, literal command label without substitutions.
// activityFindLabel распознаёт подпись команды в кавычках без подстановок.
var activityFindLabel = regexp.MustCompile(activityCommandStart + `(echo[ \t]+\\?"[[:alnum:]\p{L} =_.()]*find )-printf([[:alnum:]\p{L} =_.()]*\\?")`)

// activitySensitive always checks the original for named secrets. Only the opaque-value heuristic
// treats the input directory components separately, retaining the entire untrusted file name.
// activitySensitive всегда проверяет исходник на явные секреты. Только при поиске непрозрачных
// значений компоненты пути проверяются раздельно, а недоверенное имя файла сохраняется целиком.
func activitySensitive(value string) bool {
	// У mkdir флаг -p не принимает пароль. Заменяем только этот флаг для проверки,
	// оставляя все пути, остальные параметры и последующие команды под фильтром.
	if strings.Contains(value, "-p") {
		value = activityMkdirParents.ReplaceAllString(value, "${1}${2}${3}--parents${4}")
		value = activityFindFormat.ReplaceAllString(value, "${1}${2}${3}printf ")
		value = activityFindLabel.ReplaceAllString(value, "${1}${2}${3}printf ${4}")
	}
	if activitySecret.MatchString(value) {
		return true
	}
	if !activityLongValue.MatchString(value) {
		return false
	}
	if !strings.Contains(value, "input/aset_") {
		return true
	}
	return activityLongValue.MatchString(activityInputPath.ReplaceAllString(value, "${1}${2}${3}input.${4}.files.${6}."))
}

// activityLink isolates HTTP addresses before removing queries, fragments and user information.
// activityLink выделяет HTTP-адреса перед удалением параметров, фрагментов и реквизитов.
var activityLink = regexp.MustCompile(`(?i)https?://[^\s<>"'\x60\\)\]]+`)

// activityAssignment recognizes standalone one-line secrets in a stream of otherwise public lines.
// activityAssignment распознаёт отдельные строки с реквизитами среди открытых строк вывода.
var activityAssignment = regexp.MustCompile(`(?i)^\s*[a-z0-9._-]+\s*[:=]\s*[a-z0-9_+/.-]+(?:\s+[a-z0-9_+/=.-]+)?\s*$`)

// activityText filters complete values before clipping. Ambiguous multiline credentials close the whole value.
// activityText очищает целые значения до сокращения. Неоднозначные многострочные реквизиты скрывают всё значение.
func activityText(value string) string {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, func(r rune) bool { return !unicode.IsPrint(r) && r != '\n' && r != '\t' && r != '\r' }) {
		return activityMask
	}
	value = strings.ReplaceAll(value, "\r", "")
	value = activityLink.ReplaceAllStringFunc(value, func(raw string) string {
		target, _, _ := strings.Cut(raw, "?")
		target, _, _ = strings.Cut(target, "#")
		if strings.ContainsAny(target, "@%") || activitySensitive(target) {
			return activityMask
		}
		return target
	})
	if !activitySensitive(value) {
		return value
	}
	// В многострочном выводе сохраняем соседние записи только у однозначных
	// однострочных присваиваний. Ключи и неоднозначные фрагменты скрываем целиком.
	if strings.Contains(value, "-----") {
		return activityMask
	}
	lines := strings.Split(value, "\n")
	for index, line := range lines {
		if !activitySensitive(line) {
			continue
		}
		if !activityAssignment.MatchString(line) || strings.HasSuffix(strings.TrimSpace(line), "\\") {
			return activityMask
		}
		lines[index] = activityMask
	}
	return strings.Join(lines, "\n")
}

// ActivityJSON serializes selected input or response fields as text, masking private subtrees first.
// ActivityJSON выводит выбранные параметры или результат текстом после сокрытия закрытых поддеревьев.
func ActivityJSON(value any) string {
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > 1<<20 {
		return activityMask
	}
	var decoded any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if decoder.Decode(&decoded) != nil {
		return activityMask
	}
	var text strings.Builder
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(activityFields(decoded, 0)) != nil {
		return activityMask
	}
	return strings.TrimSuffix(text.String(), "\n")
}

// activityFields masks sensitive fields and entire argument lists containing an authentication switch.
// activityFields скрывает закрытые поля и списки аргументов с параметрами авторизации.
func activityFields(value any, depth int) any {
	if depth > 16 {
		return activityMask
	}
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if activitySensitive(key) || closedString(strings.ToLower(key), "headers", "env", "cursor", "base64", "payload", "raw", "key", "auth", "pwd", "dsn", "pat", "sig") {
				delete(v, key)
				v[activityMask] = activityMask
				continue
			}
			v[key] = activityFields(child, depth+1)
		}
	case []any:
		for i, child := range v {
			if arg, ok := child.(string); ok && (activitySensitive(arg) || arg == "-p" || arg == "-u" || arg == "-H") {
				return activityMask
			}
			v[i] = activityFields(child, depth+1)
		}
	case string:
		return activityText(v)
	}
	return value
}

// activityCell matches one complete, quoted opaque value in tabular program output.
// activityCell находит отдельную непрозрачную ячейку в кавычках в табличном выводе программы.
var activityCell = regexp.MustCompile(`'[a-zA-Z0-9_+/=-]{48,}'|"[a-zA-Z0-9_+/=-]{48,}"`)

// activityChecksumField isolates an opaque sha256sum field so the file path still undergoes all checks.
// activityChecksumField отделяет непрозрачное поле sha256sum, сохраняя все проверки пути файла.
var activityChecksumField = regexp.MustCompile(`(?m)^[a-fA-F0-9]{64}( [ *])`)

// AddUserActivity stores a bounded projection alongside the legacy receipt. Each stream gets space
// even when a large request or response would otherwise consume the entire transport budget.
// AddUserActivity записывает ограниченную проекцию рядом с квитанцией. Каждому потоку остаётся место
// даже при запросе или ответе больше транспортного ограничения.
func AddUserActivity(parameters map[string]any, fields map[string]any, budget int) {
	if len(fields) == 0 {
		return
	}
	detail := maps.Clone(fields)
	size := 0
	for key, v := range detail {
		if text, ok := v.(string); ok {
			safe := text
			if (key == "stdout" || key == "stderr") && !activitySecret.MatchString(text) {
				safe = activityChecksumField.ReplaceAllString(text, activityMask+"${1}")
				safe = activityCell.ReplaceAllStringFunc(safe, func(cell string) string {
					return cell[:1] + activityMask + cell[len(cell)-1:]
				})
			}
			detail[key] = activityText(safe)
			if len(text) > budget {
				detail["truncated"] = true
			}
			if key != "grantVersion" && key != "connectionVersion" {
				size += len(text)
			}
		}
	}
	detail["originalBytes"] = size
	parameters[UserActivityKey] = detail
	for {
		raw, err := json.Marshal(parameters)
		if err != nil {
			break
		}
		if len(raw) <= budget {
			return
		}
		key := ""
		longest := ""
		for _, name := range []string{"response", "request", "stdout", "stderr", "error"} {
			if text, _ := detail[name].(string); len(text) > len(longest) {
				key, longest = name, text
			}
		}
		if longest == "" {
			break
		}
		end := len(longest) - min((len(longest)+1)/2, len(raw)-budget+16)
		for end > 0 && !utf8.RuneStart(longest[end]) {
			end--
		}
		detail[key] = activityText(longest[:end])
		detail["truncated"] = true
	}
	delete(parameters, UserActivityKey)
}

// ValidUserActivity checks the restricted field set and rejects premature results and unmasked data.
// ValidUserActivity проверяет состав полей и отклоняет преждевременный результат и открытые реквизиты.
func ValidUserActivity(value any, running, streams, integration bool) bool {
	fields, ok := value.(map[string]any)
	if !ok || len(fields) == 0 {
		return false
	}
	for key, v := range fields {
		if key == "originalBytes" && boundedInteger(v, 0, 1<<30) {
			continue
		}
		if key == "truncated" && v == true {
			continue
		}
		text, ok := v.(string)
		if !ok || len(text) > 4096 || activityText(text) != text {
			return false
		}
		switch key {
		case "request":
		case "response", "error":
			if running {
				return false
			}
		case "stdout", "stderr":
			if running || !streams {
				return false
			}
		case "grantVersion", "connectionVersion":
			n, err := strconv.ParseInt(text, 10, 64)
			if !integration || err != nil || n < 1 || strconv.FormatInt(n, 10) != text {
				return false
			}
		default:
			return false
		}
	}
	return !integration || fields["grantVersion"] != nil && fields["connectionVersion"] != nil
}
