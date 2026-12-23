package codex

import (
	"encoding/json"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// currentRuntimeFacts selects data from the verified revision, independently of owner-authored
// instructions and message history. The native hook intersects these facts with actual tools.
// currentRuntimeFacts выбирает данные проверенной ревизии отдельно от инструкций владельца
// и истории сообщений. Нативный обработчик сверяет их с фактическим каталогом инструментов.
func currentRuntimeFacts(input model.Input) (string, error) {
	search, reader := runtimecontract.RuntimeWebIntegrationKeys(input.IntegrationGrants)
	facts := map[string]any{"search": search, "reader": reader}
	if runtimecontract.RuntimeWebReaderAvailable(input) {
		facts["web_mode"] = input.EnvironmentPolicy.Network.WebAccess.Mode
	}
	if runtimecontract.RuntimeWorkspaceToolsAvailable(input) {
		resources := input.EnvironmentPolicy.Resources
		rights := resources.EffectiveWorkspacePermissions()
		facts["permissions"] = rights
		facts["max_bytes"] = input.WorkspacePolicy.MaximumWritableBytes
		facts["max_entries"] = input.WorkspacePolicy.MaximumFileCount
		if rights.Read || rights.Create || rights.Update || rights.Remove || rights.PublishFiles || rights.PublishFolders {
			facts["work"] = runtimecontract.RuntimeWorkspaceWorkingRoot
		}
		if rights.PublishFiles || rights.PublishFolders {
			outbox, ok := runtimecontract.ManagedWorkspacePath(input, "outbox")
			if !ok {
				return "", ErrRuntimeProfile
			}
			facts["outbox"] = outbox
			facts["max_file_bytes"] = maximumPublishedArtifactBytes
			facts["max_completion_bytes"] = runtimecontract.MaximumCompletionTotalBytes
			facts["limits"] = resources.WorkspaceLimits
		}
		if runtimecontract.RuntimeWorkspaceExecutorAvailable(input) {
			facts["command_policy"] = resources.WorkspaceCommands
			facts["timeout_seconds_max"] = resources.CommandTimeoutSeconds()
		}
		if rights.Read && filetransfer.UseWorkingCopies(input) {
			paths := []string{}
			for _, artifact := range input.InputArtifacts {
				if artifact.Scope != runtimecontract.AttachmentScopeInput {
					continue
				}
				if input.AttachmentSetRef == "" || input.AttachmentSetRef != artifact.AttachmentSetRef || artifact.Provenance != "CURRENT_TURN" {
					return "", ErrRuntimeProfile
				}
				original, err := runtimecontract.ArtifactWorkspacePath(input.AttachmentSetRef, artifact)
				if err != nil {
					return "", ErrRuntimeProfile
				}
				selector := "work" + strings.TrimPrefix(original, runtimecontract.RuntimeWorkspaceRoot)
				if _, ok := runtimecontract.ManagedWorkspacePath(input, selector); !ok {
					return "", ErrRuntimeProfile
				}
				paths = append(paths, selector)
			}
			facts["initial_inputs"] = paths
		}
	}
	encoded, err := json.Marshal(facts)
	return string(encoded), err
}
