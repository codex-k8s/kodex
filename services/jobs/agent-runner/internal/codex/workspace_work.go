package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	workspacepolicy "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
)

// errWorkingDirectory is the fixed unsafe-workspace sentinel, intentionally excluding raw paths/errors.
// errWorkingDirectory — фиксированный unsafe-workspace sentinel без сырых paths/errors.
var errWorkingDirectory = errors.New("runtime working directory is unsafe")

// workspaceGuideName names the navigation document inside the writable work tree.
// workspaceGuideName задаёт имя справочника в редактируемом рабочем каталоге.
const workspaceGuideName = "WORKSPACE.md"

// materializedWorkspaceGuide is a persistent navigation aid, never the active permission
// snapshot. Old copies may have been edited and are never injected into the model context.
// materializedWorkspaceGuide служит справочником и не определяет текущие права.
// Ранее сохранённые копии могут быть изменены и не вставляются в контекст модели.
func materializedWorkspaceGuide(input model.Input) string {
	return fmt.Sprintf(`# Рабочая область сессии

Действующие права, каталог инструментов, пути вложений и квоты доступны
в kodex_current_runtime текущего запроса. Эта памятка сохраняется между
ходами и может быть изменена.

В инструментах пути отсчитываются от work. Рабочий каталог программ — %s.
Программы видят рабочие копии. Вложения отдельных сообщений указаны в их
манифестах. Право чтения текста не включает автоматический разбор документов.
После восстановления содержимое рабочей папки может отличаться от оригиналов.

Для передачи файла или папки при наличии соответствующего права
workspace_write_workspace_file принимает source_path внутри work,
path с одним именем внутри outbox, expected_sha256 со значением ABSENT
и непустое explanation. STAGED означает подготовку локального снимка.
Публикация проводится при успешном завершении хода. Черновики и изменённые
копии не являются опубликованными артефактами и не дают
полномочий на повтор внешнего действия.

Для файловой системы разрешены обычные файлы и каталоги. Ссылки, сокеты
и именованные каналы при завершении не принимаются.
`, workingDirectory(input))
}

// workingDirectory joins the supplied root with the canonical working-root basename;
// it computes a path only and does not validate, create or authorize that directory.
// workingDirectory соединяет переданный root с basename канонического working root;
// она лишь вычисляет путь, не проверяя, не создавая и не разрешая доступ к каталогу.
func workingDirectory(input model.Input) string {
	return filepath.Join(input.WorkspaceRoot, filepath.Base(runtimecontract.RuntimeWorkspaceWorkingRoot))
}

// PrepareBoundWorkingDirectory builds the guide and current editable inputs before the provider starts.
// The trusted initializer must already hold the owner's writer acknowledgment and have materialized the originals.
// PrepareBoundWorkingDirectory создаёт справочник и рабочие копии до старта провайдера.
// Доверенный инициализатор уже должен получить подтверждение владельца и материализовать оригиналы.
func PrepareBoundWorkingDirectory(ctx context.Context, input model.Input) error {
	if os.Geteuid() != 10001 || input.WorkspaceRoot != runtimecontract.RuntimeWorkspaceRoot ||
		input.WorkMessagePump || input.WorkspaceStorage == nil || !runtimecontract.RuntimeWorkspaceToolsAvailable(input) || input.WorkspaceStorage.ValidateForInput(input) != nil {
		return errWorkingDirectory
	}
	if _, err := workspacepolicy.ReadBoundWriterAcknowledgement(input); err != nil {
		return errWorkingDirectory
	}
	if _, err := runtimecontract.BuildWorkspaceAttachmentManifest(input.AttachmentSets, input.InputArtifacts); err != nil {
		return errWorkingDirectory
	}
	lock, err := workspacepolicy.Lock(ctx, input.WorkspaceRoot)
	if err != nil {
		return errWorkingDirectory
	}
	defer lock.Close()
	workFD, err := workspacepolicy.OpenBoundWorkDirectory(int(lock.Fd()), input)
	if err != nil {
		return errWorkingDirectory
	}
	directory := os.NewFile(uintptr(workFD), "runtime-work")
	defer directory.Close()
	root, err := os.OpenRoot(workingDirectory(input))
	if err != nil {
		return errWorkingDirectory
	}
	defer root.Close()
	rootInfo, rootErr := root.Stat(".")
	openedInfo, openedErr := directory.Stat()
	if rootErr != nil || openedErr != nil || !os.SameFile(rootInfo, openedInfo) {
		return errWorkingDirectory
	}
	return preparePersistentWorkingTree(ctx, input, root, directory, 10001)
}

// writeVerifiedWorkingInput streams a pinned original from offset zero while checking size, digest,
// owner, access mode and stable inode metadata. The caller only publishes a verified staged copy.
// writeVerifiedWorkingInput читает закреплённый оригинал с начала, сверяя размер, дайджест,
// владельца, режим доступа и неизменность inode. Вызывающий публикует только проверенную копию.
func writeVerifiedWorkingInput(target io.Writer, source *os.File, before os.FileInfo, artifact runtimecontract.RunnerInputArtifact, sourceUID uint32) error {
	stat, ok := before.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != sourceUID || stat.Nlink != 1 || before.Mode().Perm() != 0o440 || before.Size() != artifact.SizeBytes {
		return errWorkingDirectory
	}
	digest := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(target, digest), io.LimitReader(source, artifact.SizeBytes+1))
	after, statErr := source.Stat()
	var afterStat *syscall.Stat_t
	if statErr == nil {
		afterStat, _ = after.Sys().(*syscall.Stat_t)
	}
	if copyErr != nil || written != artifact.SizeBytes || statErr != nil || afterStat == nil ||
		!os.SameFile(before, after) || before.Size() != after.Size() || stat.Mtim != afterStat.Mtim || stat.Ctim != afterStat.Ctim ||
		"sha256:"+hex.EncodeToString(digest.Sum(nil)) != artifact.Digest {
		return errWorkingDirectory
	}
	return nil
}
