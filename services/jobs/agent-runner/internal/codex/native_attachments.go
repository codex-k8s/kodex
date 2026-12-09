package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
)

// errOpenCodeAttachment keeps file names, bytes and native server response bodies out of diagnostics.
// errOpenCodeAttachment сохраняет имена, байты и ответы native server вне диагностических данных.
var errOpenCodeAttachment = errors.New("OpenCode attachment delivery was rejected")

// readNativeAttachments revalidates current access through local owner-authorized bridge before
// building native inline parts. Media types require signed model capability, so this path exposes UTF-8 text.
// readNativeAttachments обновляет допуск через bridge, затем формирует inline части. Без закреплённой media capability передаётся UTF-8 текст.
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
	for _, artifact := range input.InputArtifacts {
		if artifact.Scope != runtimecontract.AttachmentScopeInput || artifact.AttachmentSetRef != input.AttachmentSetRef {
			continue
		}
		if artifact.SizeBytes < 1 || artifact.SizeBytes > native.MaximumAttachmentBytes-total ||
			strings.HasPrefix(artifact.MediaType, "image/") || artifact.MediaType == "application/pdf" {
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
		attachment, err := fetchNativeAttachment(client, request, artifact)
		if err != nil {
			return nil, err
		}
		attachments = append(attachments, attachment)
	}
	return attachments, nil
}

// fetchNativeAttachment verifies owner-returned metadata and content before returning bytes to the model adapter.
// fetchNativeAttachment проверяет метаданные и байты ответа владельца до передачи их адаптеру модели.
func fetchNativeAttachment(client *http.Client, request *http.Request, artifact runtimecontract.RunnerInputArtifact) (native.Attachment, error) {
	response, err := client.Do(request)
	if err != nil {
		return native.Attachment{}, errOpenCodeAttachment
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != artifact.MediaType ||
		response.Header.Get("X-Kodex-Artifact-Digest") != artifact.Digest || response.ContentLength != artifact.SizeBytes {
		return native.Attachment{}, errOpenCodeAttachment
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, artifact.SizeBytes+1))
	defer clear(data)
	digest := sha256.Sum256(data)
	if err != nil || int64(len(data)) != artifact.SizeBytes || "sha256:"+hex.EncodeToString(digest[:]) != artifact.Digest {
		return native.Attachment{}, errOpenCodeAttachment
	}
	// The catalog MIME is still required on the transfer. Native attachment parsing receives a text
	// projection so a mismatch or unsupported binary cannot silently become model input.
	// MIME каталога проверен при передаче. Native adapter принимает только допустимое текстовое представление.
	return native.NewAttachment(artifact.FileName, "text/plain", data)
}
