package runtimecontract

import (
	"strings"
	"testing"
)

// TestResultFolderContract checks nested duplicate names, path collisions, alias denial and quota accounting.
// TestResultFolderContract проверяет совпадение имён в разных папках, конфликты путей, запреты и квоты.
func TestResultFolderContract(t *testing.T) {
	files := []RunnerArtifact{{FolderPath: "Сводка №1/А", FileName: "result.md", Content: []byte("A")}, {FolderPath: "Сводка №1/Б", FileName: "result.md", Content: []byte("B")}}
	if ValidateResultTree(files, true, "Отчёт") != nil || ValidateResultTree(files, false, "Отчёт") == nil || ValidateResultTree(files, true, "  ") == nil {
		t.Fatal("invalid folder admission")
	}
	for _, invalid := range []string{"", "..", "a/../b", "/a", "a//b", "a/", "a/./b", "a\\b", "a\rb", "a\x00b", strings.Repeat("a/", 16) + "a", strings.Repeat("a", 256)} {
		if ValidResultFolder(invalid) {
			t.Fatal("invalid path accepted")
		}
	}
	for _, collision := range []RunnerArtifact{files[0], {FileName: "Сводка №1"}, {FolderPath: "Сводка №1", FileName: "А"}, {FolderPath: "Сводка №1/А/result.md", FileName: "a"}} {
		if ValidateResultTree(append(files, collision), true, "done") == nil {
			t.Fatal("ambiguous path accepted")
		}
	}
	limits := RuntimeWorkspaceLimits{MaxFiles: 100, MaxBytes: 1 << 24, ResultCount: 1}
	if limits.Validate() != nil || limits.ValidateResults(files) == nil {
		t.Fatal("nested receipt names were excluded from limits")
	}
}
