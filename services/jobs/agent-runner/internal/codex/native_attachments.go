package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
)

// errOpenCodeAttachment keeps file names, bytes and native server response bodies out of diagnostics.
// errOpenCodeAttachment сохраняет имена, байты и ответы native server вне диагностических данных.
var errOpenCodeAttachment = errors.New("OpenCode attachment delivery was rejected")

// readNativeAttachments revalidates current access through local owner-authorized bridge before
// preparing provider input from the exact selected file revision.
// readNativeAttachments обновляет допуск через bridge, затем формирует inline части. Исходная ревизия файла неизменна.
func readNativeAttachments(ctx context.Context, input model.Input, bridgeURL, localToken string) ([]native.Attachment, error) {
	if input.AttachmentSetRef == "" {
		return nil, nil
	}
	bridge, err := url.Parse(bridgeURL)
	if err != nil || bridge.Scheme != "http" || bridge.Hostname() != "127.0.0.1" || len(localToken) != 64 ||
		bridge.User != nil || bridge.RawQuery != "" || bridge.ForceQuery || bridge.Fragment != "" {
		return nil, errOpenCodeAttachment
	}
	client := filetransfer.NewClient(&http.Transport{})
	defer client.CloseIdleConnections()
	var attachments []native.Attachment
	var total int64
	workspace := useWorkingCopies(input)
	for _, artifact := range input.InputArtifacts {
		if artifact.Scope != runtimecontract.AttachmentScopeInput || artifact.AttachmentSetRef != input.AttachmentSetRef {
			continue
		}
		if artifact.SizeBytes < 1 || !workspace && artifact.SizeBytes > native.MaximumAttachmentBytes-total {
			return nil, native.ErrUnsupportedAttachment
		}
		total += artifact.SizeBytes
		fileURL := *bridge
		fileURL.Path = "/v1/executions/" + input.LeaseRef + "/artifacts/" + artifact.Ref
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL.String(), nil)
		if err != nil {
			return nil, errOpenCodeAttachment
		}
		request.Header.Set("Authorization", "Bearer "+localToken)
		attachment, err := fetchNativeAttachment(client, request, artifact, supportsImageInput(input), workspace)
		if err != nil {
			return nil, err
		}
		attachments = append(attachments, attachment...)
	}
	return attachments, nil
}

// fetchNativeAttachment verifies owner-returned metadata and content before returning bytes to the model adapter.
// fetchNativeAttachment проверяет метаданные и байты ответа владельца до передачи их адаптеру модели.
func fetchNativeAttachment(client *http.Client, request *http.Request, artifact runtimecontract.RunnerInputArtifact, vision, workspace bool) ([]native.Attachment, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, errOpenCodeAttachment
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != artifact.MediaType ||
		response.Header.Get("X-Kodex-Artifact-Digest") != artifact.Digest || response.ContentLength != artifact.SizeBytes {
		return nil, errOpenCodeAttachment
	}
	if workspace {
		digest := sha256.New()
		written, err := io.Copy(digest, io.LimitReader(response.Body, artifact.SizeBytes+1))
		if err != nil || written != artifact.SizeBytes || "sha256:"+hex.EncodeToString(digest.Sum(nil)) != artifact.Digest {
			return nil, errOpenCodeAttachment
		}
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, artifact.SizeBytes+1))
	defer clear(data)
	digest := sha256.Sum256(data)
	if err != nil || int64(len(data)) != artifact.SizeBytes || "sha256:"+hex.EncodeToString(digest[:]) != artifact.Digest {
		return nil, errOpenCodeAttachment
	}
	return materializeDocument(request.Context(), artifact.FileName, artifact.MediaType, data, vision)
}

// useWorkingCopies avoids converting files into model input only for a bound persistent workspace
// with verified editable copies, command execution and an explicit expanded policy.
// useWorkingCopies исключает преобразование файлов во вход модели лишь при закреплённой рабочей
// области с проверенными копиями, доступным исполнителем и явно расширенным режимом команд.
func useWorkingCopies(input model.Input) bool {
	return !input.WorkMessagePump && input.WorkspaceStorage != nil && input.WorkspaceStorage.ValidateForInput(input) == nil &&
		input.EnvironmentPolicy.Resources.WorkspaceCommands.Expanded() && runtimecontract.RuntimeWorkspaceExecutorAvailable(input)
}
