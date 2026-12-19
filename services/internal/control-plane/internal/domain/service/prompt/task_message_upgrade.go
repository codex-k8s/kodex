package prompt

import (
	"slices"
	"strings"
	"text/template/parse"
)

// UpgradeTaskMessage upgrades a legacy first-message template only when its task is implicit
// or occupies a single direct, unconditional action. Revalidating the result rejects additional,
// conditional and transformed references. Offsets refer to source bytes, including UTF-8 text.
// UpgradeTaskMessage переносит прежний шаблон первого сообщения только при неявном задании либо
// единственной прямой безусловной вставке. Повторная проверка отсекает дополнительные, условные
// и преобразованные ссылки. Смещения отсчитываются в байтах исходника, включая текст UTF-8.
func UpgradeTaskMessage(source string) (string, bool) {
	if len(Validate(source, Catalog())) != 0 || HasTaskMessage(source) {
		return source, false
	}
	parsed, err := parseTemplate(source)
	if err != nil || len(parsed.Templates()) != 1 {
		return source, false
	}
	next := PrepareInstructions(source)
	if next == source {
		for _, node := range parsed.Tree.Root.Nodes {
			action, ok := node.(*parse.ActionNode)
			if !ok || len(action.Pipe.Decl) != 0 || len(action.Pipe.Cmds) != 1 {
				continue
			}
			command := action.Pipe.Cmds[0]
			if command.String() != ".task" && command.String() != `slot "PURPOSE"` && command.String() != "slot `PURPOSE`" {
				continue
			}
			start := int(command.Position())
			end := strings.Index(source[start:], "}}")
			if end < 0 {
				return source, false
			}
			body := strings.TrimRight(strings.TrimSuffix(source[start:start+end], "-"), " \t\r\n")
			next = source[:start] + "task_message" + source[start+len(body):]
			break
		}
	}
	if !HasTaskMessage(next) || len(Validate(next, Catalog())) != 0 {
		return source, false
	}
	return next, true
}

// FirstMessageTemplate normalizes an explicit legacy task reference only for a newly
// selected source. Its immutable ref and digest still identify the published bytes.
// FirstMessageTemplate преобразует явную прежнюю ссылку на задачу только при новом
// выборе источника. Его ссылка и хеш сохраняют привязку к опубликованным байтам.
func FirstMessageTemplate(source string) (string, error) {
	if !strings.Contains(source, ".task") {
		return source, nil
	}
	if len(source) > 100000 {
		return "", ErrInvalid
	}
	parsed, err := parseTemplate(source)
	if err != nil {
		return "", ErrInvalid
	}
	if !slices.Contains(templateVariableReferences(parsed), "task") {
		return source, nil
	}
	next, upgraded := UpgradeTaskMessage(source)
	if !upgraded {
		return "", ErrInvalid
	}
	return next, nil
}
