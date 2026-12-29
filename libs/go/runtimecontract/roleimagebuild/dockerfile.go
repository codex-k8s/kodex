// Package roleimagebuild defines the Dockerfile source accepted by recipe storage and BuildKit.
// Package roleimagebuild определяет исходный Dockerfile, допустимый в рецепте и сборщике.
package roleimagebuild

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/moby/buildkit/frontend/dockerfile/command"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
)

const (
	// PublicRunnerRepository names the sole public alias of a locally mirrored standard runner.
	// PublicRunnerRepository задаёт единственное публичное имя стандартного runner в локальном зеркале.
	PublicRunnerRepository = "ghcr.io/codex-k8s/kodex/agent-runner"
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
	// mirroredRunner matches only the canonical promoted runner repository and its exact digest.
	// mirroredRunner принимает только канонический путь опубликованного runner с точным дайджестом.
	mirroredRunner = regexp.MustCompile(`^[a-z0-9][a-z0-9.:-]*/kodex/agent-runner@(sha256:[a-f0-9]{64})$`)
	// stageAlias follows BuildKit's stage-name grammar after case normalization.
	// stageAlias повторяет грамматику имён этапов BuildKit после приведения регистра.
	stageAlias = regexp.MustCompile(`^[a-z][a-z0-9._-]*$`)
)

// Source preserves the exact owner text and locates the last stage for platform finalization.
// Source сохраняет точный исходник владельца и местоположение последней стадии для завершения сборки.
type Source struct {
	text, alias    string
	lastLine       int
	stageCount     int
	mirror, public string
	publicLines    []int
}

// PublicRunnerPin maps an exact local repository pin to a possible alias without granting access.
// PublicRunnerPin выводит возможное публичное имя из точной локальной пары, не предоставляя прав.
func PublicRunnerPin(pinnedImage string) string {
	match := mirroredRunner.FindStringSubmatch(pinnedImage)
	if len(match) != 2 || match[1] == "sha256:"+strings.Repeat("0", 64) {
		return ""
	}
	return PublicRunnerRepository + "@" + match[1]
}

// localStage limits copy and mount references to earlier owner stages, never to external images.
// localStage допускает ссылки копирования и монтирования только на прежние стадии владельца.
func localStage(value string, aliases map[string]bool, current string, count int) bool {
	if index, err := strconv.Atoi(value); err == nil {
		return index >= 0 && index < count-1 && strconv.Itoa(index) == value
	}
	name := strings.ToLower(value)
	return name != current && aliases[name]
}

// localStageFlags rejects external or ambiguous sources before passing the instruction to BuildKit.
// localStageFlags отклоняет внешние и неоднозначные источники до передачи инструкции в BuildKit.
func localStageFlags(flags []string, aliases map[string]bool, current string, count int) bool {
	for _, flag := range flags {
		key, value, _ := strings.Cut(flag, "=")
		switch strings.ToLower(key) {
		case "--from":
			if !localStage(value, aliases, current, count) {
				return false
			}
		case "--mount":
			if strings.ContainsAny(value, "\\\"$") {
				return false
			}
			for option := range strings.SplitSeq(value, ",") {
				name, from, _ := strings.Cut(option, "=")
				if strings.EqualFold(strings.TrimSpace(name), "from") && !localStage(from, aliases, current, count) {
					return false
				}
			}
		}
	}
	return true
}

// ParseSource validates a Dockerfile against the exact server-pinned image. A later stage can
// also inherit a preceding named stage. No owner stage can shadow the platform's stage names.
// ParseSource проверяет Dockerfile относительно точного закреплённого образа. Поздняя стадия может
// наследовать предыдущую именованную стадию. Имена стадий платформы зарезервированы.
func ParseSource(source, pinnedImage string) (Source, error) {
	return ParseCatalogSource(source, pinnedImage, "")
}

// ParseCatalogSource accepts the approved public alias only for the exact standard mirror pin.
// Only parsed FROM lines in the generated copy are mapped to that mirror.
// ParseCatalogSource допускает публичное имя только для точной привязки зеркала стандартной базы.
// На зеркало переводятся только разобранные строки FROM в копии для сборки.
func ParseCatalogSource(source, pinnedImage, public string) (Source, error) {
	if public != "" && public != PublicRunnerPin(pinnedImage) {
		return Source{}, ErrSource
	}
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
	if err != nil || len(result.Warnings) != 0 || len(result.AST.Children) < 2 {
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
	validated := Source{text: source, mirror: pinnedImage}
	for _, node := range nodes {
		if !strings.EqualFold(node.Value, command.From) {
			if strings.EqualFold(node.Value, command.Onbuild) {
				// Отложенные инструкции исполняются при следующем наследовании стадии.
				if node.Next == nil || len(node.Next.Children) != 1 {
					return Source{}, ErrSource
				}
				node = node.Next.Children[0]
				if strings.EqualFold(node.Value, command.From) || strings.EqualFold(node.Value, command.Onbuild) {
					return Source{}, ErrSource
				}
			}
			if !localStageFlags(node.Flags, aliases, validated.alias, validated.stageCount) {
				return Source{}, ErrSource
			}
			continue
		}
		image := node.Next
		if len(node.Flags) > 0 || image == nil {
			return Source{}, ErrSource
		}
		if image.Value != pinnedImage && !aliases[strings.ToLower(image.Value)] {
			if public == "" || image.Value != public || node.StartLine != node.EndLine {
				return Source{}, ErrSource
			}
			validated.public = public
			validated.publicLines = append(validated.publicLines, node.StartLine-1)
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
	if alias == "" || len(source.publicLines) > 0 {
		lines := strings.Split(text, "\n")
		for _, line := range source.publicLines {
			lines[line] = strings.Replace(lines[line], source.public, source.mirror, 1)
		}
		if alias == "" {
			alias = "kodex-user-rootfs"
			lines[source.lastLine-1] += " AS " + alias
		}
		text = strings.Join(lines, "\n")
	}
	return text, alias, source.stageCount > 1
}
