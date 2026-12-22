package opencode

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// InstallCurrentInstructions writes one bounded read-only current owner materialization outside
// the workspace and native export. The caller supplies the fresh private provider HOME and adds
// the absolute path to the managed V2 hook; user tasks never enter this channel.
// InstallCurrentInstructions пишет ограниченную read-only материализацию текущего owner вне
// workspace и native export. Caller передаёт свежий private provider HOME и добавляет абсолютный
// путь управляемому V2 hook; пользовательские задачи в этот канал не попадают.
func InstallCurrentInstructions(home, instructions string) (string, error) {
	return installCurrentText(home, "current-instructions.md", instructions)
}

// InstallCurrentMemory holds approved memory as ephemeral model context in the private HOME.
// InstallCurrentMemory хранит одобренную память как временный контекст модели в приватном HOME.
func InstallCurrentMemory(home, contextText string) (string, error) {
	return installCurrentText(home, "current-memory.txt", contextText)
}

// InstallCurrentRuntime keeps the active policy projection in the private, per-process HOME.
// InstallCurrentRuntime хранит проекцию действующих прав в приватном HOME одного процесса.
func InstallCurrentRuntime(home, facts string) (string, error) {
	return installCurrentText(home, "current-runtime.json", facts)
}

// InstallCurrentSkills registers only verified bundles from the turn's own revision.
// InstallCurrentSkills регистрирует проверенные наборы навыков из ревизии текущего хода.
func InstallCurrentSkills(home, catalog string) (string, error) {
	return installCurrentText(home, "current-skills.json", catalog)
}

// installCurrentText writes one bounded immutable UTF-8 projection without replacing a file.
// installCurrentText сохраняет ограниченную проекцию UTF-8 и запрещает замену файла.
func installCurrentText(home, name, instructions string) (string, error) {
	info, err := os.Lstat(home)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 || !filepath.IsAbs(home) || filepath.Clean(home) != home ||
		len(instructions) > 10<<20 || !utf8.ValidString(instructions) || strings.ContainsRune(instructions, 0) {
		return "", ErrProtocol
	}
	path := filepath.Join(home, name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if err != nil {
		return "", ErrProtocol
	}
	if file.Chmod(0o400) != nil {
		file.Close()
		return "", ErrProtocol
	}
	_, writeErr := io.WriteString(file, instructions)
	syncErr, closeErr := file.Sync(), file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return "", ErrProtocol
	}
	return path, nil
}
