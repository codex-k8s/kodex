package skillpolicy

import (
	"strings"
	"testing"
)

// TestValidatePaths checks documentation, assets and Bash sources under the exact scripts directory,
// rejecting alternate roots, traversal, hidden paths, case collisions and unsupported file types.
// TestValidatePaths проверяет документацию, файлы и исходники Bash в точном каталоге scripts,
// отклоняя другие корни, traversal, скрытые пути, коллизии регистра и неподдерживаемые типы.
func TestValidatePaths(t *testing.T) {
	for _, paths := range [][]string{{"SKILL.md"}, {"SKILL.md", "references/design.md", "assets/icon.png"},
		{"SKILL.md", "scripts/run.sh", "scripts/helpers/report.SH"}} {
		if err := ValidatePaths(paths); err != nil {
			t.Fatalf("valid paths rejected: %v", err)
		}
	}
	for _, paths := range [][]string{nil, {"notes.md"}, {"skill.md"}, {"SKILL.md", "SKILL.md"}, {"SKILL.md", "../secret.txt"}, {"SKILL.md", "/secret.txt"}, {"SKILL.md", "a/../secret.txt"}, {"SKILL.md", ".git/config"}, {"SKILL.md", "a\\file.txt"}, {"SKILL.md", "page.html"}, {"SKILL.md", "a.txt", "A.txt"}, {"SKILL.md", " folder/a.txt"}, {"SKILL.md", "a\x00.txt"},
		{"SKILL.md", "run.sh"}, {"SKILL.md", "Scripts/run.sh"}, {"SKILL.md", "assets/scripts/run.sh"},
		{"SKILL.md", "scripts/../run.sh"}, {"SKILL.md", "scripts/.hidden/run.sh"}, {"SKILL.md", "scripts//run.sh"},
		{"SKILL.md", "scripts/run.sh", "scripts/RUN.SH"}, {"SKILL.md", "scripts/run.py"},
		{"SKILL.md", "scripts/sub.sh", "scripts/sub.sh/child.sh"}, {"SKILL.md", "scripts/Sub.sh/child.sh", "scripts/sub.sh"}} {
		if ValidatePaths(paths) == nil {
			t.Fatalf("unsafe paths accepted: %q", paths)
		}
	}
}

// TestValidateBashSource checks the byte limit, UTF-8 and quarantine for a source submitted under
// scripts, including clean non-text artifacts supplied under a script name.
// TestValidateBashSource проверяет размер, UTF-8 и карантин исходника в scripts, включая чистые
// нетекстовые артефакты, переданные под именем скрипта.
func TestValidateBashSource(t *testing.T) {
	valid := []byte("# Отчёт\nprintf '%s\\n' 'ok'\n")
	for _, source := range [][]byte{valid, []byte(strings.Repeat("#", MaximumBashSourceBytes))} {
		if err := ValidateBashSource("scripts/nested/report.SH", source); err != nil {
			t.Fatalf("valid source rejected: %v", err)
		}
	}
	for _, source := range [][]byte{
		[]byte("#!/usr/bin/env bash\nprintf 'ok\\n'\n"), []byte("\ufeff#!/bin/bash\n"), []byte("MZ source"), []byte("\x7fELF source"),
		[]byte("printf '\xff'\n"), []byte("text\x00tail"), []byte("%PDF-1.4\n%%EOF\n"),
		[]byte("\x89PNG\r\n\x1a\n"), []byte(strings.Repeat("#", MaximumBashSourceBytes+1)),
	} {
		if ValidateBashSource("scripts/report.sh", source) == nil {
			t.Fatalf("unsupported source accepted: %.120q", source)
		}
	}
}

// TestParseManifest checks LF/CRLF manifests parse identically while missing metadata/body,
// duplicate/unknown fields, malformed YAML, NUL and oversized input fail.
// TestParseManifest проверяет одинаковый parsing LF/CRLF manifest и отказ отсутствующим metadata
// либо body, повторным и неизвестным полям, повреждённому YAML, NUL и превышению размера.
func TestParseManifest(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		input := strings.ReplaceAll("---\nname: Example\ndescription: Safe documentation\n---\nRead these instructions.\n", "\n", newline)
		manifest, err := ParseManifest([]byte(input))
		if err != nil || manifest.Name != "Example" {
			t.Fatalf("valid manifest: %v", err)
		}
	}
	for _, input := range []string{
		"No frontmatter", "---\nname: Test\n---\nBody", "---\nname: Test\ndescription: Desc\n---\n  ",
		"---\nname: Test\nname: Override\ndescription: Desc\n---\nBody",
		"---\nname: [broken\ndescription: Desc\n---\nBody",
		"---\nname: Test\ndescription: Desc\npermissions: admin\n---\nBody",
		"---\nname: Test\ndescription: Desc\n---\nBody\x00",
		strings.Repeat("x", MaximumManifestBytes+1),
	} {
		if _, err := ParseManifest([]byte(input)); err == nil {
			t.Fatalf("invalid manifest accepted: %.100q", input)
		}
	}
}
