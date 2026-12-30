package runtimecontract

import (
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// WorkspaceExecutorMode selects the isolated secret-free command container.
	// WorkspaceExecutorMode выбирает isolated command container без секретов.
	WorkspaceExecutorMode = "runtime-workspace-executor"
	// WorkspaceExecutorSocket is shared only between trusted role and executor.
	// WorkspaceExecutorSocket разделяют только trusted role и executor.
	WorkspaceExecutorSocket = "/run/kodex/workspace/authority/executor.sock"
	// WorkspaceQuiescenceTimeoutSeconds bounds the trusted role's stopped-command handshake.
	// WorkspaceQuiescenceTimeoutSeconds ограничивает handshake роли об остановке команд.
	WorkspaceQuiescenceTimeoutSeconds = 10
	// WorkspaceExecutorDrainSeconds retains only QUIESCE after cancellation: the existing
	// synchronous-result window plus the role handshake, within the unchanged Pod grace.
	// WorkspaceExecutorDrainSeconds оставляет после отмены только QUIESCE: существующее
	// окно синхронного результата плюс handshake роли внутри прежнего Pod grace.
	WorkspaceExecutorDrainSeconds = MaximumSynchronousMCPToolTimeoutSeconds + WorkspaceQuiescenceTimeoutSeconds
	// WorkspaceCommandChildMode installs kernel filesystem restrictions before exec.
	// WorkspaceCommandChildMode ставит kernel filesystem restrictions до exec.
	WorkspaceCommandChildMode = "runtime-workspace-command"
	// WorkspacePolicyTool is the owner-owned readiness marker and current policy read. Its explicit
	// primary-catalog binding prevents legacy MCP-only runners from silently accepting this profile.
	// WorkspacePolicyTool — серверный marker готовности и чтение актуальной политики. Явная привязка
	// в основном каталоге не позволяет старому MCP-only runner молча принять этот профиль.
	WorkspacePolicyTool = "get_workspace_policy"
	// WorkspaceToolList exposes bounded discovery inside the execution's own mutable tree.
	// WorkspaceToolList открывает ограниченное перечисление собственной рабочей копии исполнения.
	WorkspaceToolList = "list_workspace_files"
	// WorkspaceToolRead reads local source bytes; admitted platform files keep their separate VFS tools.
	// WorkspaceToolRead читает локальный код; допущенные файлы платформы сохраняют отдельные VFS tools.
	WorkspaceToolRead = "read_workspace_file"
	// WorkspaceToolWrite changes local bytes, without publishing an artifact or a repository commit.
	// WorkspaceToolWrite меняет локальные bytes без публикации артефакта либо commit в репозиторий.
	WorkspaceToolWrite = "write_workspace_file"
	// WorkspaceToolMkdir creates a new directory below work, subject to the same entry budget.
	// WorkspaceToolMkdir создаёт каталог внутри work в пределах общей квоты объектов.
	WorkspaceToolMkdir = "create_workspace_directory"
	// WorkspaceToolRemove deletes a single versioned file or empty directory inside work.
	// WorkspaceToolRemove удаляет одну проверенную версию файла или пустой каталог внутри work.
	WorkspaceToolRemove = "remove_workspace_entry"
	// WorkspaceToolDownload saves an authorized public GET into a new local file.
	// WorkspaceToolDownload сохраняет разрешённый публичный GET в новый локальный файл.
	WorkspaceToolDownload = "download_public_file"
	// WorkspaceToolInstall obtains a versioned package and dependencies in a new local directory.
	// WorkspaceToolInstall устанавливает версию пакета и зависимости в новый локальный каталог.
	WorkspaceToolInstall = "install_workspace_package"
	// WorkspaceToolExecute selects an owner-published environment command, never a provider shell.
	// WorkspaceToolExecute выбирает опубликованную команду окружения, не shell процесса провайдера.
	WorkspaceToolExecute = "run_workspace_tool"
	// WorkspaceToolCheckout materializes one immutable authorized repository snapshot.
	// WorkspaceToolCheckout материализует одну неизменяемую разрешённую рабочую копию репозитория.
	WorkspaceToolCheckout = "checkout_repository"
)

// RuntimeWorkspaceToolsAvailable derives optional local-tool eligibility from a complete turn's
// immutable coordinates and artifact capability. It is not current owner admission, a file handle,
// a sandbox or permission to publish an external effect; every consumer must retain those checks.
// RuntimeWorkspaceToolsAvailable выводит допуск опциональных локальных tools из координат
// неизменного хода и artifact capability. Это не свежий допуск владельца, файловый handle,
// sandbox либо разрешение внешней записи; каждый consumer обязан сохранить эти проверки.
func RuntimeWorkspaceToolsAvailable(input RunnerInput) bool {
	return input.EnvironmentPolicy.ManagedWorkspace && input.EnvironmentPolicy.Resources.WorkspaceCommands.Valid() && input.Mode == RunnerModeTurn && input.Provider == "opencode" &&
		input.ModelProvider != nil && input.ModelProvider.Validate() == nil &&
		input.ModelProvider.Engine == "opencode" &&
		input.AssistantScope == AssistantScopeNone && input.WorkspaceAccess == "workspace-write" && input.ProjectRef != "" &&
		input.LeaseRef != "" && input.LeaseFence != "" && input.LeaseGeneration > 0 &&
		sha256Pattern.MatchString(input.InputDigest) && sha256Pattern.MatchString(input.RuntimeRevisionDigest) &&
		slices.Contains(input.Capabilities, ArtifactCapability) && input.WorkspacePolicy.Validate() == nil
}

// RuntimeWorkspaceCommandAllowed evaluates the owner-issued policy for one executable name,
// without parsing arguments or granting the subprocess any additional permissions.
// RuntimeWorkspaceCommandAllowed применяет политику владельца к одному имени программы,
// не разбирая аргументы и не выдавая дочернему процессу дополнительных прав.
func RuntimeWorkspaceCommandAllowed(input RunnerInput, command string) bool {
	return RuntimeWorkspaceExecutorAvailable(input) && input.EnvironmentPolicy.Resources.WorkspaceCommands.Allows(command, RuntimeWorkspaceSelectedCommands(input))
}

// RuntimeWorkspaceCheckoutAvailable requires a complete tree/file/commit grant trio on the same
// Connection. Immutable catalog membership only advertises the tool: the gateway must recheck
// personal credentials, current grants, repository scope and exact SHA for every actual read.
// RuntimeWorkspaceCheckoutAvailable требует полный набор tree/file/commit grants одного
// Connection. Неизменный каталог лишь показывает tool: gateway повторно проверяет личные
// credentials, текущие grants, область репозитория и точный SHA при каждом настоящем чтении.
func RuntimeWorkspaceCheckoutAvailable(input RunnerInput) bool {
	if !RuntimeWorkspaceToolsAvailable(input) || !input.EnvironmentPolicy.Resources.EffectiveWorkspacePermissions().Create {
		return false
	}
	connections := map[struct {
		ref, definition string
		version         int64
	}]map[string]bool{}
	for _, grant := range input.IntegrationGrants {
		if grant.ConnectionRef == "" || grant.Ref == "" || grant.GrantVersion < 1 || grant.ConnectionVersion < 1 ||
			grant.DefinitionKey != "gitlab" || !sha256Pattern.MatchString(grant.DefinitionDigest) ||
			grant.Risk != "READ" || grant.Operation != grant.CapabilityKey ||
			!slices.Contains([]string{"gitlab.repository.tree.list", "gitlab.repository.file.read", "gitlab.commit.read"}, grant.Operation) {
			continue
		}
		pin := struct {
			ref, definition string
			version         int64
		}{grant.ConnectionRef, grant.DefinitionDigest, grant.ConnectionVersion}
		if connections[pin] == nil {
			connections[pin] = map[string]bool{}
		}
		connections[pin][grant.Operation] = true
	}
	for _, operations := range connections {
		if len(operations) == 3 {
			return true
		}
	}
	return false
}

// RuntimeWorkspaceToolNames describes the separate job-owned local MCP catalog. It deliberately
// does not extend the controller-owned RuntimeMCPToolNames catalog or its binding digest.
// RuntimeWorkspaceToolNames описывает отдельный локальный MCP-каталог, принадлежащий job.
// Функция намеренно не расширяет каталог RuntimeMCPToolNames контроллера и его binding digest.
func RuntimeWorkspaceToolNames(input RunnerInput) []string {
	if !RuntimeWorkspaceToolsAvailable(input) {
		return nil
	}
	permissions := input.EnvironmentPolicy.Resources.EffectiveWorkspacePermissions()
	names := []string{}
	if permissions.Read {
		names = append(names, WorkspaceToolList, WorkspaceToolRead)
	}
	if permissions.Create || permissions.Update || permissions.PublishFiles || permissions.PublishFolders {
		names = append(names, WorkspaceToolWrite)
	}
	if permissions.Create && input.EnvironmentPolicy.Resources.WorkspacePermissions != nil {
		names = append(names, WorkspaceToolMkdir)
	}
	if permissions.Remove {
		names = append(names, WorkspaceToolRemove)
	}
	if RuntimeWebDownloadAvailable(input) {
		names = append(names, WorkspaceToolDownload)
	}
	if RuntimeWorkspacePackageAllowed(input, PackagePython, nil) || RuntimeWorkspacePackageAllowed(input, PackageNode, nil) {
		names = append(names, WorkspaceToolInstall)
	}
	if RuntimeWorkspaceExecutorAvailable(input) {
		names = append(names, WorkspaceToolExecute)
	}
	if RuntimeWorkspaceCheckoutAvailable(input) {
		names = append(names, WorkspaceToolCheckout)
	}
	for _, grant := range input.IntegrationGrants {
		if RuntimeWorkspaceGitGrant(input, grant.ConnectionRef, grant.Operation) != "" {
			names = append(names, WorkspaceToolGit)
			break
		}
	}
	return names
}

// ManagedWorkspacePath resolves canonical tool-relative work/outbox names against the existing
// workspace policy. The result is a lexical selector only: consumers must use descriptor-relative
// confined I/O, quotas and writer fencing, and must never turn it into an unchecked pathname open.
// ManagedWorkspacePath разрешает канонические имена work/outbox по существующей workspace policy.
// Результат — лишь лексический selector: consumers обязаны использовать ограниченный I/O через
// descriptors, квоты и writer fencing, а не открывать полученный путь без дополнительных проверок.
func ManagedWorkspacePath(input RunnerInput, relative string) (string, bool) {
	if !RuntimeWorkspaceToolsAvailable(input) || relative == "" || len(relative) > 1024 ||
		!utf8.ValidString(relative) || path.IsAbs(relative) || path.Clean(relative) != relative ||
		strings.ContainsRune(relative, '\\') || strings.ContainsFunc(relative, unicode.IsControl) {
		return "", false
	}
	var resolved string
	switch {
	case relative == "work" || strings.HasPrefix(relative, "work/"):
		resolved = RuntimeWorkspaceRoot + "/" + relative
	case relative == "outbox" || strings.HasPrefix(relative, "outbox/"):
		if strings.Count(relative, "/") > 1 {
			return "", false
		}
		resolved = RuntimeWorkspaceRoot + "/.kodex/" + relative
	default:
		return "", false
	}
	access, _ := input.WorkspacePolicy.AccessForPath(resolved)
	if access != RuntimeWorkspaceWritable {
		return "", false
	}
	return resolved, true
}
