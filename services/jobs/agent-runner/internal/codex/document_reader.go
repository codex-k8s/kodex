package codex

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
)

// documentReader is a fixed offline converter. Neither the file name nor model instructions are executable.
// documentReader — фиксированный обработчик без сети. Имя файла и инструкции модели не исполняются.
//
//go:embed document_reader.py
var documentReader string

// documentPart carries a bounded page or worksheet from the untrusted conversion process.
// documentPart возвращает ограниченную страницу или лист из недоверенного процесса преобразования.
type documentPart struct {
	Text string `json:"text"`
	Page int    `json:"page"`
	PNG  []byte `json:"png"`
}

// supportsImageInput pins the verified direct Chat Completions routes, never a lookalike custom alias.
// supportsImageInput принимает только проверенные прямые маршруты Chat Completions, без пользовательских псевдонимов.
func supportsImageInput(input model.Input) bool {
	p := input.ModelProvider
	if p == nil || (p.API != "" && p.API != runtimecontract.ModelAPIChatCompletions) || (p.RouteKind != "" && p.RouteKind != "DIRECT") ||
		(input.Model != "glm-5.3-flash" && input.Model != "glm-5.3-flashx") {
		return false
	}
	return p.ProviderID == "zai-coding-plan" && p.BaseURL == "https://api.z.ai/api/coding/paas/v4" ||
		p.ProviderID == "zai" && p.BaseURL == "https://api.z.ai/api/paas/v4"
}

// documentCommand confines parsers to read-only software and disposable memory, with no inherited secrets,
// runtime mounts, network, executable names or arguments selected by the sender.
// documentCommand оставляет обработчикам только программы для чтения и временную память. Нет сети,
// секретов, томов запуска и выбора исполняемой команды или аргументов отправителем.
func documentCommand(ctx context.Context, ext string, vision bool) *exec.Cmd {
	args := []string{"--unshare-all", "--unshare-user", "--disable-userns", "--die-with-parent", "--new-session", "--clearenv"}
	for _, dir := range []string{"/usr", "/etc/fonts", "/etc/libreoffice", "/var/lib/libreoffice", "/var/spool/libreoffice"} {
		args = append(args, "--ro-bind", dir, dir)
	}
	args = append(args, "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64", "--symlink", "usr/bin", "/bin",
		"--proc", "/proc", "--dev", "/dev", "--size", "134217728", "--tmpfs", "/tmp", "--chdir", "/tmp",
		"--setenv", "PATH", "/usr/bin:/bin", "--setenv", "LC_ALL", "C.UTF-8", "--setenv", "HOME", "/tmp", "--setenv", "OMP_THREAD_LIMIT", "1",
		"/usr/bin/python3", "-ISB", "-c", documentReader, ext, strconv.FormatBool(vision))
	cmd := exec.CommandContext(ctx, "/usr/bin/bwrap", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	return cmd
}

// materializeDocument checks the authorized original and selects native image delivery or isolated extraction.
// The output belongs to the provider context only. The original remains the immutable chat attachment.
// materializeDocument проверяет допущенный оригинал, передаёт изображение напрямую или читает в изоляции.
// Результат нужен только для контекста модели. В чате остаётся закреплённый оригинал.
func materializeDocument(ctx context.Context, name, media string, data []byte, vision bool) ([]native.Attachment, error) {
	if !runtimecontract.ValidNativeAttachment(name, media, data) {
		return nil, native.ErrUnsupportedAttachment
	}
	typ, _, _ := mime.ParseMediaType(media)
	if strings.HasPrefix(typ, "text/") || typ == "application/json" || vision && strings.HasPrefix(typ, "image/") {
		file, err := native.NewAttachment(name, typ, data)
		if err != nil {
			return nil, err
		}
		return []native.Attachment{file}, nil
	}
	ext := strings.ToLower(path.Ext(name))
	if typ == "image/gif" || typ == "image/webp" {
		return nil, native.ErrUnsupportedAttachment
	}
	read, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := documentCommand(read, ext, vision)
	cmd.Stdin = bytes.NewReader(data)
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, errOpenCodeAttachment
	}
	const maxResult = 12 << 20
	raw, readErr := io.ReadAll(io.LimitReader(pipe, maxResult+1))
	defer clear(raw)
	if readErr != nil || len(raw) > maxResult {
		cancel()
	}
	if cmd.Wait() != nil || readErr != nil || len(raw) > maxResult {
		return nil, errOpenCodeAttachment
	}
	var parts []documentPart
	if json.Unmarshal(raw, &parts) != nil || len(parts) == 0 || len(parts) > 128 {
		return nil, errOpenCodeAttachment
	}
	var text strings.Builder
	var files []native.Attachment
	for _, part := range parts {
		if len(part.PNG) != 0 {
			if !vision || part.Page < 1 || part.Page > 48 || part.Text != "" {
				return nil, errOpenCodeAttachment
			}
			pageName := fmt.Sprintf("%s-p%d.png", name, part.Page)
			if len(pageName) > 255 {
				pageName = fmt.Sprintf("page-%d.png", part.Page)
			}
			page, err := native.NewAttachment(pageName, "image/png", part.PNG)
			if err != nil {
				return nil, err
			}
			files = append(files, page)
			continue
		}
		if part.Text == "" || part.Page != 0 || text.Len()+len(part.Text) > 256<<10 {
			return nil, errOpenCodeAttachment
		}
		text.WriteString(part.Text)
		text.WriteString("\n\n")
	}
	if text.Len() == 0 {
		return nil, errOpenCodeAttachment
	}
	file, err := native.NewAttachment(name, "text/plain", []byte(text.String()))
	if err != nil {
		return nil, err
	}
	return append([]native.Attachment{file}, files...), nil
}
