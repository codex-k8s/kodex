package runtimecontract

import "strings"

// WorkspaceToolGit mediates repository transport without exposing a bundle or credentials.
// WorkspaceToolGit выполняет обмен с репозиторием без выдачи пакета или учётных данных.
const WorkspaceToolGit = "workspace_git"

// WorkspaceGitOperation identifies the six reserved operations even when a grant is unusable.
// WorkspaceGitOperation выделяет шесть закрытых операций даже при недействительном разрешении.
func WorkspaceGitOperation(operation string) bool {
	provider, action, found := strings.Cut(operation, ".git.")
	return found && closedString(provider, "github", "gitlab") && closedString(action, "fetch", "push", "propose")
}

// RuntimeWorkspaceGitGrant resolves a single pinned grant and the local command policy.
// RuntimeWorkspaceGitGrant проверяет однозначность разрешения и политику локальных команд.
func RuntimeWorkspaceGitGrant(input RunnerInput, connection, operation string) string {
	if connection == "" || !WorkspaceGitOperation(operation) || !RuntimeWorkspaceCommandAllowed(input, "git") {
		return ""
	}
	provider, action, _ := strings.Cut(operation, ".git.")
	risk, cli := "WRITE", "gh"
	if provider == "gitlab" {
		risk, cli = "SENSITIVE", "glab"
	}
	if action == "fetch" {
		risk = "READ"
	}
	if action == "propose" && !RuntimeWorkspaceCommandAllowed(input, cli) {
		return ""
	}
	ref := ""
	for _, grant := range input.IntegrationGrants {
		if grant.Operation != operation || grant.ConnectionRef != connection {
			continue
		}
		if ref != "" || grant.Ref == "" || grant.GrantVersion < 1 || grant.ConnectionVersion < 1 ||
			grant.Operation != grant.CapabilityKey || grant.DefinitionKey != provider || grant.Risk != risk ||
			!sha256Pattern.MatchString(grant.DefinitionDigest) || !closedString(grant.ApprovalPolicy, "NONE", "HUMAN_EACH_EFFECT", "HUMAN_SCOPED") ||
			action == "fetch" && grant.ApprovalPolicy != "NONE" ||
			provider == "github" && action != "fetch" && grant.ApprovalPolicy == "NONE" {
			return ""
		}
		ref = grant.Ref
	}
	return ref
}

// RuntimeWorkspaceGitTransfer enables only the dedicated byte channel of an admitted fetch or push.
// RuntimeWorkspaceGitTransfer разрешает закрытую передачу данных только для допущенного чтения или публикации.
func RuntimeWorkspaceGitTransfer(input RunnerInput, ref, action string) bool {
	for _, grant := range input.IntegrationGrants {
		if (ref == "" || grant.Ref == ref) && (strings.HasSuffix(grant.Operation, ".git.fetch") || strings.HasSuffix(grant.Operation, ".git.push")) && (action == "" || strings.HasSuffix(grant.Operation, ".git."+action)) && RuntimeWorkspaceGitGrant(input, grant.ConnectionRef, grant.Operation) != "" {
			return true
		}
	}
	return false
}
