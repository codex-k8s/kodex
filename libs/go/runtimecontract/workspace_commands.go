package runtimecontract

import (
	"errors"
	"slices"
)

const (
	// WorkspaceCommandsCorporate requires exact membership in the selected image tools.
	// WorkspaceCommandsCorporate требует точного совпадения с выбранными программами образа.
	WorkspaceCommandsCorporate = "CORPORATE"
	// WorkspaceCommandsYOLO admits direct program names without an inventory requirement.
	// WorkspaceCommandsYOLO разрешает прямой запуск по имени без обязательной инвентаризации.
	WorkspaceCommandsYOLO = "YOLO"
	// WorkspaceCommandsDenylist excludes exact direct names, with no claims about subprocesses.
	// WorkspaceCommandsDenylist исключает прямой запуск по точному имени без гарантий для потомков.
	WorkspaceCommandsDenylist = "DENYLIST"
)

// RuntimeWorkspaceCommands is part of the immutable resource policy. Absence preserves
// the previous selected-program semantics and the exact historical resource digest.
// RuntimeWorkspaceCommands входит в неизменяемую политику ресурсов. Отсутствие сохраняет
// прежний список выбранных программ и точный исторический дайджест ресурсов.
type RuntimeWorkspaceCommands struct {
	Mode           string   `json:"mode"`
	DeniedCommands []string `json:"denied_commands,omitempty"`
}

// ValidWorkspaceCommandName rejects paths, options and shell syntax before image lookup.
// ValidWorkspaceCommandName исключает пути, флаги и синтаксис оболочки до поиска в образе.
func ValidWorkspaceCommandName(name string) bool {
	return runtimeToolCommandPattern.MatchString(name)
}

// Valid enforces the closed union. A denylist cannot be empty or contain duplicate or
// ambiguous names. No absent or unknown mode can authorize unrestricted execution.
// Valid проверяет закрытое объединение. Список запретов непустой, без повторов и
// неоднозначных имён. Отсутствующий либо неизвестный режим не даёт свободный запуск.
func (policy *RuntimeWorkspaceCommands) Valid() bool {
	if policy == nil {
		return true
	}
	switch policy.Mode {
	case WorkspaceCommandsCorporate, WorkspaceCommandsYOLO:
		return len(policy.DeniedCommands) == 0
	case WorkspaceCommandsDenylist:
		if len(policy.DeniedCommands) == 0 || len(policy.DeniedCommands) > 128 {
			return false
		}
		seen := make(map[string]bool, len(policy.DeniedCommands))
		for _, name := range policy.DeniedCommands {
			if !ValidWorkspaceCommandName(name) || seen[name] {
				return false
			}
			seen[name] = true
		}
		return true
	default:
		return false
	}
}

// normalizedWorkspaceCommands detaches and sorts immutable selectors before hashing.
// normalizedWorkspaceCommands копирует и сортирует селекторы до расчёта дайджеста.
func normalizedWorkspaceCommands(policy *RuntimeWorkspaceCommands, managed bool) (*RuntimeWorkspaceCommands, error) {
	if policy == nil {
		return nil, nil
	}
	if !managed || !policy.Valid() {
		return nil, errors.New("runtime workspace command policy is invalid")
	}
	copyPolicy := *policy
	copyPolicy.DeniedCommands = slices.Clone(policy.DeniedCommands)
	slices.Sort(copyPolicy.DeniedCommands)
	return &copyPolicy, nil
}

// Expanded reports whether a valid explicit mode can select a program outside the image inventory.
// Expanded сообщает, разрешает ли явный корректный режим выбирать программу вне инвентаря образа.
func (policy *RuntimeWorkspaceCommands) Expanded() bool {
	return policy != nil && policy.Valid() && policy.Mode != WorkspaceCommandsCorporate
}

// Allows applies the same direct-call rule in the runner and executor. The selected names
// are supplied by the trusted role. This predicate grants no filesystem or network access.
// Allows применяет одно правило прямого запуска в runner и исполнителе. Выбранные имена
// передаёт доверенная роль. Проверка не открывает доступ к файлам или сети.
func (policy *RuntimeWorkspaceCommands) Allows(command string, selected []string) bool {
	if !ValidWorkspaceCommandName(command) || !policy.Valid() {
		return false
	}
	if policy == nil || policy.Mode == WorkspaceCommandsCorporate {
		return slices.Contains(selected, command)
	}
	return !slices.Contains(policy.DeniedCommands, command)
}

// RuntimeWorkspaceExecutorAvailable requires a valid managed turn and either selected
// commands or an explicitly expanded policy. It drives the Pod, readiness and MCP catalog.
// RuntimeWorkspaceExecutorAvailable требует допущенного хода с выбранными командами
// либо явным расширенным режимом. Определяет состав Pod, готовность и каталог MCP.
func RuntimeWorkspaceExecutorAvailable(input RunnerInput) bool {
	policy := input.EnvironmentPolicy.Resources.WorkspaceCommands
	return RuntimeWorkspaceToolsAvailable(input) && input.EnvironmentPolicy.Resources.WorkspaceCommandsPermitted() && policy.Valid() && (policy.Expanded() || len(input.EnvironmentTools) > 0)
}

// RuntimeWorkspaceSelectedCommands copies the ordered tool names without expanding them.
// RuntimeWorkspaceSelectedCommands копирует имена программ по порядку без расширения списка.
func RuntimeWorkspaceSelectedCommands(input RunnerInput) []string {
	if !input.EnvironmentPolicy.Resources.WorkspaceCommandsPermitted() {
		return []string{}
	}
	commands := make([]string, 0, len(input.EnvironmentTools))
	for _, tool := range input.EnvironmentTools {
		commands = append(commands, tool.Command)
	}
	return commands
}
