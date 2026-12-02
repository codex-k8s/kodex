// Package roleimagebuild defines the Dockerfile source accepted by recipe storage and BuildKit.
// Package roleimagebuild определяет исходный Dockerfile, допустимый в рецепте и сборщике.
package roleimagebuild

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/moby/buildkit/frontend/dockerfile/command"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
)

const (
	// MaximumSourceBytes bounds the exact Dockerfile text saved with a recipe.
	// MaximumSourceBytes ограничивает точный текст Dockerfile, сохранённый с рецептом.
	MaximumSourceBytes = 256 << 10
	// MaximumGeneratedBytes also allows the platform's pinned BuildKit instructions.
	// MaximumGeneratedBytes учитывает добавленные платформой инструкции сборки.
	MaximumGeneratedBytes = 264 << 10
)

var (
	// ErrSource covers invalid Dockerfile structure or an unexpected base without revealing source.
	// ErrSource обозначает недопустимую структуру или неожиданную базу без раскрытия исходника.
	ErrSource = errors.New("role image Dockerfile is invalid")
	// stageAlias follows BuildKit's stage-name grammar after case normalization.
	// stageAlias повторяет грамматику имён этапов BuildKit после приведения регистра.
	stageAlias = regexp.MustCompile(`^[a-z][a-z0-9._-]*$`)
)

// Source preserves the exact owner text and locates the last stage for platform finalization.
// Source сохраняет точный исходник владельца и местоположение последней стадии для завершения сборки.
type Source struct {
	text, alias string
	lastLine    int
	stageCount  int
}

// ParseSource validates a Dockerfile against the exact server-pinned image. A later stage can
// also inherit a preceding named stage. No owner stage can shadow the platform's stage names.
// ParseSource проверяет Dockerfile относительно точного закреплённого образа. Поздняя стадия может
// наследовать предыдущую именованную стадию. Имена стадий платформы зарезервированы.
func ParseSource(source, pinnedImage string) (Source, error) {
	if source == "" || pinnedImage == "" || len(source) > MaximumSourceBytes ||
		!utf8.ValidString(source) || strings.ContainsAny(source, "\x00\r\uFEFF") {
		return Source{}, ErrSource
	}
	for _, directive := range []string{"syntax", "escape", "check"} {
		if _, _, _, present := parser.ParseDirective(directive, []byte(source)); present {
			return Source{}, ErrSource
		}
	}
	// A parseable final stage proves the following platform instructions start outside a continuation or heredoc.
	result, err := parser.Parse(strings.NewReader(source + "\nFROM " + pinnedImage + " AS kodex-boundary\n"))
	if err != nil || len(result.AST.Children) < 2 {
		return Source{}, ErrSource
	}
	nodes := result.AST.Children
	boundary := nodes[len(nodes)-1]
	if boundary.StartLine != strings.Count(source, "\n")+2 || !strings.EqualFold(boundary.Value, command.From) {
		return Source{}, ErrSource
	}
	nodes = nodes[:len(nodes)-1]
	if !strings.EqualFold(nodes[0].Value, command.From) {
		return Source{}, ErrSource
	}
	aliases := make(map[string]bool)
	validated := Source{text: source}
	for _, node := range nodes {
		if !strings.EqualFold(node.Value, command.From) {
			continue
		}
		image := node.Next
		if len(node.Flags) > 0 || image == nil || image.Value != pinnedImage && !aliases[strings.ToLower(image.Value)] {
			return Source{}, ErrSource
		}
		var alias string
		if as := image.Next; as != nil {
			if !strings.EqualFold(as.Value, "as") || as.Next == nil || as.Next.Next != nil {
				return Source{}, ErrSource
			}
			alias = strings.ToLower(as.Next.Value)
			if !stageAlias.MatchString(alias) || aliases[alias] || alias == "trusted-runtime" || strings.HasPrefix(alias, "kodex-") {
				return Source{}, ErrSource
			}
			aliases[alias] = true
		}
		validated.alias, validated.lastLine = alias, node.EndLine
		validated.stageCount++
	}
	return validated, nil
}

// FinalStage reserves a name for the last owner stage in the rendered copy, preserving the
// saved text. The caller can place platform stages after multiple owner stages to preserve indices.
// FinalStage задаёт имя последней стадии в сборочной копии, сохраняя исходный текст. После
// нескольких стадий владельца можно добавлять стадии платформы без изменения исходных индексов.
func (source Source) FinalStage() (text, alias string, multiStage bool) {
	text, alias = source.text, source.alias
	if alias == "" {
		alias = "kodex-user-rootfs"
		lines := strings.Split(text, "\n")
		lines[source.lastLine-1] += " AS " + alias
		text = strings.Join(lines, "\n")
	}
	return text, alias, source.stageCount > 1
}
