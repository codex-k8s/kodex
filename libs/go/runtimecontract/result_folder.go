package runtimecontract

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidResultFolder validates unescaped, relative VFS segments before any filesystem or owner write.
// ValidResultFolder проверяет исходные относительные части пути VFS до записи файлов или метаданных владельцем.
func ValidResultFolder(folder string) bool {
	if folder == "" || len(folder) > 512 || strings.Count(folder, "/") >= 16 {
		return false
	}
	for _, part := range strings.Split(folder, "/") {
		if !validResultName(part) {
			return false
		}
	}
	return true
}

// validResultName keeps one original UTF-8 component without normalization or path aliases.
// validResultName сохраняет одну исходную часть UTF-8 без нормализации или неоднозначности пути.
func validResultName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 && utf8.ValidString(name) && strings.TrimSpace(name) == name && !strings.ContainsAny(name, "/\\") && !strings.ContainsFunc(name, unicode.IsControl)
}

// ValidateResultTree rejects duplicate leaves and file/directory collisions in either order.
// Folder publication requires a successful turn and a user-facing explanation.
// ValidateResultTree отклоняет дубликаты и конфликты файлов с каталогами в любом порядке.
// Для публикации папки требуется успешный ход с пояснением для пользователя.
func ValidateResultTree(files []RunnerArtifact, success bool, summary string) error {
	invalid := errors.New("invalid result tree")
	if len(files) > MaximumCompletionFiles {
		return invalid
	}
	leaves := make(map[string]bool, len(files))
	folders := make(map[string]bool)
	for _, file := range files {
		name := file.FileName
		if !validResultName(name) {
			return invalid
		}
		if folder := file.FolderPath; folder != "" {
			if !success || strings.TrimSpace(summary) == "" || !ValidResultFolder(folder) {
				return invalid
			}
			name = folder + "/" + name
			for folder != "" && !folders[folder] {
				if leaves[folder] {
					return invalid
				}
				folders[folder] = true
				end := strings.LastIndexByte(folder, '/')
				if end < 0 {
					break
				}
				folder = folder[:end]
			}
		}
		if leaves[name] || folders[name] {
			return invalid
		}
		leaves[name] = true
	}
	return nil
}
