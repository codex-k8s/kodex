package codex

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// errOpenCodeAttachment keeps file names and private response bodies out of diagnostics.
// errOpenCodeAttachment исключает имена файлов и закрытые ответы из диагностики.
var errOpenCodeAttachment = errors.New("workspace attachment verification failed")

// verifyWorkspaceInputs rechecks selected versions after initialization without sending file data to the model.
// verifyWorkspaceInputs перепроверяет версии после подготовки рабочей области без передачи данных модели.
func verifyWorkspaceInputs(ctx context.Context, input model.Input, bridgeURL, localToken string) error {
	if input.AttachmentSetRef == "" {
		return nil
	}
	bridge, err := url.Parse(bridgeURL)
	if err != nil || bridge.Scheme != "http" || bridge.Hostname() != "127.0.0.1" || len(localToken) != 64 ||
		bridge.User != nil || bridge.RawQuery != "" || bridge.ForceQuery || bridge.Fragment != "" {
		return errOpenCodeAttachment
	}
	client := filetransfer.NewClient(&http.Transport{})
	defer client.CloseIdleConnections()
	for _, artifact := range input.InputArtifacts {
		if artifact.Scope != runtimecontract.AttachmentScopeInput || artifact.AttachmentSetRef != input.AttachmentSetRef {
			continue
		}
		fileURL := *bridge
		fileURL.Path = "/v1/executions/" + input.LeaseRef + "/artifacts/" + artifact.Ref
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL.String(), nil)
		if err != nil {
			return errOpenCodeAttachment
		}
		request.Header.Set("Authorization", "Bearer "+localToken)
		response, err := client.Do(request)
		if err != nil {
			return errOpenCodeAttachment
		}
		closeErr := response.Body.Close()
		if closeErr != nil || response.StatusCode != http.StatusNoContent || artifact.Digest == "" || response.Header.Get("X-Kodex-Artifact-Digest") != artifact.Digest {
			return errOpenCodeAttachment
		}
	}
	return nil
}
