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

// workspaceGuide explains the canonical runtime tree, editable copies, read-only originals,
// lookup/publication boundaries and ephemeral lifetime; prose does not enforce filesystem permissions.
// workspaceGuide объясняет каноническое runtime tree, изменяемые копии, read-only originals,
// границы поиска/публикации и временный lifecycle; текст не обеспечивает filesystem permissions.
const workspaceGuide = `# Рабочие файлы агента

Текущий каталог: /workspace/work. Осмотри доступное дерево каталогов и найди
нужные материалы по именам файлов; не требуй от пользователя их идентификаторы.
Точные исходные пути, версии и хеши перечислены в FILES и manifest.

## Карта каталогов

    /workspace/
      work/                 рабочая область, можно менять
        WORKSPACE.md        этот справочник
        input/              редактируемые копии входных файлов
      input/                оригиналы и история, только чтение
      context/              закреплённый контекст, только чтение
      knowledge/            знания проекта, только чтение
      .kodex/outbox/        только готовые разрешённые результаты

Каталоги могут быть пустыми: дерево показывает доступные материалы, а не
выдаёт дополнительные права. Не ищи содержимое задания во внутреннем state.

## Как начать

1. Прочитай этот справочник и осмотри дерево рабочей области и read-only данных.
2. Найди названные в задании файлы по именам и текущему manifest; при совпадении
   имён различай источник и версию. Для уже доступного локального файла не
   вызывай remote file tools только ради повторного чтения тех же байтов.
3. Читай оригинал, меняй рабочую копию. Если файла ещё нет локально, используй
   только разрешённый каталог или repository; отсутствие файла не разрешает
   обход отказа доступа и не повод требовать внутренний ID от пользователя.
4. Сохрани готовый результат разрешённым способом до окончания исполнения.

Для исходников сначала используй дерево или индекс, затем читай полные файлы,
которые нужны текущей задаче. Не выгружай весь репозиторий в контекст модели.
Проверка байтов всего пакета и изучение содержимого отдельных файлов — разные
доказательства: checksum/EOF scan не заменяет обязательное чтение. Явное
требование задания прочитать источник целиком сохраняется. Разрешённое
локальное чтение до EOF не требует повторного remote read_file или вывода
каждого байта в ответ инструмента.

## Можно редактировать

- /workspace/work/input/<набор>/files/ — независимые рабочие копии входных файлов
  текущего задания. Изменяй копию по working_copy_path, не её оригинал.
- /workspace/work/ — собственные файлы, черновики, сборки и scratch-каталоги.
  Уже разрешённый checkout репозитория размещай здесь. Наличие каталога не
  разрешает само по себе clone, Git push, новый credential или сетевой доступ.

## Только для чтения

- /workspace/input/ — оригиналы входных файлов, история SESSION и manifest.json.
- /workspace/context/ — закреплённые инструкции и контекст текущего исполнения.
- /workspace/knowledge/ — предоставленные знания проекта.

История и знания не становятся редактируемыми входами. Хеш исходного файла
не описывает изменённую рабочую копию. Для обязательного чтения проверь exact
version/digest и прочитай требуемый источник до EOF; дерево не доказывает EOF.

## Результат и ограничения

Готовые файлы складывай в /workspace/.kodex/outbox только если публикация
артефактов разрешена текущими capabilities; форматы и ограничения смотри в FILES.
Черновики и checkout не складывай в outbox. Остальное внутреннее .kodex/state
не читай и не изменяй. Этот справочник помогает навигации. Он может содержать
изменения предыдущих ходов. Актуальные права определяются текущими настройками
исполнения и инструментами, справочник полномочий не выдаёт.

Рабочая область сохраняется платформой в закреплённом поколении. Восстановленные
черновики и изменённые копии не являются опубликованными артефактами и не дают
полномочий на повтор внешнего действия. При недоказанной остановке прежнего writer
восстановление блокируется; наличие локального файла не подтверждает checkpoint.
Сохраняй результат через разрешённые артефакты или Git-операции.
`

// materializedWorkspaceGuide appends the issued writable budgets and fixed artifact size limit
// to navigation prose without validating or changing the immutable runtime policy.
// materializedWorkspaceGuide добавляет выданные writable budgets и фиксированный artifact size limit
// к справочнику без проверки или изменения immutable runtime policy.
func materializedWorkspaceGuide(input model.Input) string {
	guide := workspaceGuide
	if runtimecontract.RuntimeWebDownloadAvailable(input) {
		guide += `
## Файлы с разрешённых сайтов

Ищи ссылки на разрешённых сайтах через read_public_web. Загружай файл любого
формата через workspace_download_public_file. Передай прямой адрес в url
и новый нескрытый путь в path, например work/data.xlsx. Используй HTTPS.
Открытый HTTP допустим только в режимах PUBLIC_READ_ONLY и FULL_PUBLIC. Учитывай свободное место
рабочей папки. Не передавай секреты, заголовки авторизации или cookies.
Инструмент возвращает размер и SHA-256. Сверяй источник и хеш перед использованием.
Для передачи файла пользователю отдельно подготовь его в outbox через
workspace_write_workspace_file с source_path и поясни назначение файла.
`
	}
	return guide + fmt.Sprintf(`
## Выданные ограничения файловой системы

Текущий общий бюджет writable workspace: %d байт и %d записей
(файлы и каталоги, включая checkout, .git, рабочие копии и кэши).
Обычные файлы и каталоги разрешены; symlink, hardlink, socket и FIFO
не принимаются при завершении. Не обходи эти ограничения и не меняй policy.
Установка зависимостей может создать ссылки или исчерпать бюджет; учитывай
это до установки и сборки. Перед финальным ответом проверь metadata своих
рабочих файлов, не следуя ссылкам и не читая внутренний state. Удалять можно
только собственные временные результаты; входы, историю и чужие файлы сохраняй.

Подготовь файлы в work. При наличии write_workspace_file передай
source_path="work/отчёт.xlsx", path="outbox/отчёт.xlsx", expected_sha256="ABSENT",
explanation="Отчёт с итогами продаж". Для source_path пояснение обязательно.
Для папки вызови тот же инструмент один раз со следующими аргументами
source_path="work/Сводка", path="outbox/Сводка", expected_sha256="ABSENT",
explanation="Сводка продаж и исходные таблицы по регионам".
Передавай только запрошенные файлы и непустые папки, без ссылок и служебных данных.
Иерархия и оригинальные байты сохраняются. Проверь STAGED и staged_path.
Это подтверждение локальной подготовки. Платформа публикует результат при успешном
завершении хода. Объясни пользователю в итоговом ответе, что подготовил и для чего.
Не передавай файлы нулевого размера. Предел передачи одного файла %d байт,
всего с ответом и квитанцией %d байт. Учитывай также ограничения окружения
и место для отдельной копии в outbox.
Не оставляй там пустые логи, checkout, кэши или ссылки. Не создавай служебные
result.md и workspace-write-result.json: их назначает платформа.
Сохрани итог работы разрешённым способом до очистки своих scratch
файлов; Git commit/push и фактическая публикация — разные подтверждения.
`, input.WorkspacePolicy.MaximumWritableBytes, input.WorkspacePolicy.MaximumFileCount, maximumPublishedArtifactBytes, runtimecontract.MaximumCompletionTotalBytes)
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
