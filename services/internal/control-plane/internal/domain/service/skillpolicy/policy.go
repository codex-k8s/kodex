// Package skillpolicy проверяет структуру Skill без подмены malware scan.
package skillpolicy

import (
	"bytes"
	"errors"
	"io"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/artifactpolicy"
	"go.yaml.in/yaml/v3"
)

// MaximumManifestBytes bounds the complete SKILL.md body to two hundred fifty-six KiB before
// frontmatter and instruction parsing.
// MaximumManifestBytes ограничивает полный body SKILL.md двумястами пятьюдесятью шестью KiB до
// parsing frontmatter и инструкций.
const MaximumManifestBytes = 256 << 10

// MaximumBashSourceBytes aligns published Bash sources with the native skill reader limit.
// MaximumBashSourceBytes согласует размер опубликованного исходника Bash с лимитом чтения навыка.
const MaximumBashSourceBytes = 256 << 10

// ErrInvalid marks rejected skill paths or manifest structure with one fixed runtime error
// independent of untrusted content.
// ErrInvalid обозначает отклонённые пути skill либо структуру manifest одной фиксированной
// runtime-ошибкой, независимой от непроверенного содержимого.
var ErrInvalid = errors.New("invalid skill bundle structure")

// Manifest contains only the known YAML name and description fields extracted from bounded
// SKILL.md frontmatter rather than execution permissions.
// Manifest содержит только известные YAML поля имени и описания из ограниченного frontmatter
// SKILL.md вместо полномочий исполнения.
type Manifest struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// ValidatePaths requires exactly named root SKILL.md among up to one hundred twenty-eight
// canonical relative paths, rejecting case-folded duplicates, overlaps of files and directories,
// hidden/traversal segments and unsupported extensions. Bash sources are scoped to scripts.
// ValidatePaths требует точно названный корневой SKILL.md среди не более ста двадцати восьми
// канонических относительных путей. Отклоняет совпадения без учёта регистра, пересечения файлов
// и каталогов, скрытые сегменты, traversal и неподдерживаемые расширения. Исходники Bash разрешены внутри scripts.
func ValidatePaths(paths []string) error {
	if len(paths) == 0 || len(paths) > 128 {
		return ErrInvalid
	}
	seen := make(map[string]bool, len(paths))
	manifest := false
	for _, name := range paths {
		if name == "" || len(name) > 240 || !utf8.ValidString(name) || strings.ContainsAny(name, "\\\x00\n\r:") || path.IsAbs(name) || path.Clean(name) != name || name == "." || name == ".." || strings.HasPrefix(name, "../") {
			return ErrInvalid
		}
		for _, part := range strings.Split(name, "/") {
			if strings.TrimSpace(part) != part || strings.HasPrefix(part, ".") {
				return ErrInvalid
			}
		}
		key := strings.ToLower(name)
		if seen[key] {
			return ErrInvalid
		}
		seen[key] = true
		if key == "skill.md" {
			if name != "SKILL.md" {
				return ErrInvalid
			}
			manifest = true
		} else {
			switch strings.ToLower(path.Ext(name)) {
			case ".md", ".txt", ".json", ".csv", ".png", ".jpg", ".jpeg", ".webp":
			case ".sh":
				if !IsBashSourcePath(name) {
					return ErrInvalid
				}
			default:
				return ErrInvalid
			}
		}
	}
	if !manifest {
		return ErrInvalid
	}
	for name := range seen {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if seen[parent] {
				return ErrInvalid
			}
		}
	}
	return nil
}

// IsBashSourcePath identifies a script by the exact scripts directory and case-insensitive
// extension after the caller has checked the canonical bundle path.
// IsBashSourcePath распознаёт скрипт по точному каталогу scripts и расширению без учёта регистра
// после проверки канонического пути пакета вызывающим кодом.
func IsBashSourcePath(name string) bool {
	return strings.HasPrefix(name, "scripts/") && strings.EqualFold(path.Ext(name), ".sh")
}

// ValidateBashSource checks the bounded, immutable bytes as plain UTF-8 text without NUL and
// retains the ordinary executable/active-content quarantine before malware scanning. A UTF-8
// BOM cannot hide an executable signature from inspection and the source bytes are unchanged.
// ValidateBashSource проверяет ограниченные неизменяемые байты как обычный UTF-8 текст без NUL
// и сохраняет штатный карантин исполняемого и активного содержимого перед антивирусной проверкой.
// UTF-8 BOM не скрывает сигнатуру при проверке, исходные байты остаются неизменными.
func ValidateBashSource(name string, body []byte) error {
	if len(body) > MaximumBashSourceBytes {
		return ErrInvalid
	}
	verdict := artifactpolicy.Inspect(name, "text/plain", bytes.TrimPrefix(body, []byte("\ufeff")))
	if verdict.ScanState != artifactpolicy.ScanClean || verdict.MediaType != "text/plain" {
		return ErrInvalid
	}
	return nil
}

// ParseManifest bounds UTF-8 content without NUL, normalizes CRLF and requires one known-field
// YAML frontmatter plus nonblank instructions, returning bounded name/description without
// executing the body.
// ParseManifest ограничивает UTF-8 содержимое без NUL, нормализует CRLF и требует один YAML
// frontmatter с известными полями и непустые инструкции, возвращая ограниченные имя и описание без
// исполнения body.
func ParseManifest(body []byte) (Manifest, error) {
	if len(body) > MaximumManifestBytes || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return Manifest{}, ErrInvalid
	}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return Manifest{}, ErrInvalid
	}
	end := strings.Index(text[4:], "\n---\n")
	if end < 0 {
		return Manifest{}, ErrInvalid
	}
	header := text[4 : 4+end]
	instructions := text[4+end+5:]
	if strings.TrimSpace(instructions) == "" {
		return Manifest{}, ErrInvalid
	}
	decoder := yaml.NewDecoder(strings.NewReader(header))
	decoder.KnownFields(true)
	var manifest Manifest
	if decoder.Decode(&manifest) != nil {
		return Manifest{}, ErrInvalid
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return Manifest{}, ErrInvalid
	}
	if strings.TrimSpace(manifest.Name) == "" || len([]rune(manifest.Name)) > 160 || strings.TrimSpace(manifest.Description) == "" || len([]rune(manifest.Description)) > 2000 {
		return Manifest{}, ErrInvalid
	}
	return manifest, nil
}
