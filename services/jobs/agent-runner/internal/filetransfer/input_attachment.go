package filetransfer

import (
	"net/http"
	"slices"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// NativeAttachmentRequest resolves only an attachment in the current turn's exact signed input;
// the owner callback rechecks live access, digest and object version before transferring bytes.
// NativeAttachmentRequest разрешает лишь вложение текущего подписанного хода. Владелец повторно сверяет права и версию.
func NativeAttachmentRequest(input runtimecontract.RunnerInput, request *http.Request) (runtimecontract.RunnerInputArtifact, error) {
	if request == nil || request.URL == nil || request.Method != http.MethodGet ||
		request.ContentLength > 0 || len(request.TransferEncoding) > 0 ||
		request.URL.RawQuery != "" || request.URL.ForceQuery || request.URL.RawPath != "" || request.URL.IsAbs() ||
		input.AttachmentSetRef == "" || !reference.MatchString(input.LeaseRef) ||
		input.Mode != runtimecontract.RunnerModeTurn || input.LeaseFence == "" || input.LeaseGeneration < 1 ||
		!slices.Contains(input.Capabilities, runtimecontract.ArtifactCapability) {
		return runtimecontract.RunnerInputArtifact{}, errDescriptor
	}
	prefix := "/v1/executions/" + input.LeaseRef + "/artifacts/"
	ref, ok := strings.CutPrefix(request.URL.Path, prefix)
	if !ok || !reference.MatchString(ref) || !strings.HasPrefix(ref, "art_") {
		return runtimecontract.RunnerInputArtifact{}, errDescriptor
	}
	for _, artifact := range input.InputArtifacts {
		if artifact.Ref == ref && artifact.Scope == runtimecontract.AttachmentScopeInput &&
			artifact.AttachmentSetRef == input.AttachmentSetRef && artifact.Provenance == "CURRENT_TURN" {
			return artifact, nil
		}
	}
	return runtimecontract.RunnerInputArtifact{}, errDescriptor
}

// UseWorkingCopies avoids converting files into model input only for a bound persistent workspace
// with verified editable copies, command execution and an explicit expanded policy.
// UseWorkingCopies исключает преобразование файлов во вход модели лишь при закреплённой рабочей
// области с проверенными копиями, доступным исполнителем и явно расширенным режимом команд.
func UseWorkingCopies(input runtimecontract.RunnerInput) bool {
	return !input.WorkMessagePump && input.WorkspaceStorage != nil && input.WorkspaceStorage.ValidateForInput(input) == nil &&
		input.EnvironmentPolicy.Resources.WorkspaceCommands.Expanded() && runtimecontract.RuntimeWorkspaceExecutorAvailable(input)
}

// ExceedsInlineBudget keeps a large set of originals in the file catalog. The callback
// verifies current access and the exact object bytes even when no data URI is sent.
// ExceedsInlineBudget оставляет крупные оригиналы в файловом каталоге. Владелец
// перепроверяет права и байты конкретной версии даже без вставки данных в запрос.
func ExceedsInlineBudget(input runtimecontract.RunnerInput) bool {
	if input.AttachmentSetRef == "" {
		return false
	}
	remaining := int64(runtimecontract.MaximumNativeAttachmentBytes)
	for _, file := range input.InputArtifacts {
		if file.Scope == runtimecontract.AttachmentScopeInput && file.AttachmentSetRef == input.AttachmentSetRef {
			if file.SizeBytes < 1 || file.SizeBytes > remaining {
				return true
			}
			remaining -= file.SizeBytes
		}
	}
	return false
}
