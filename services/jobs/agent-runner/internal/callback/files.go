package callback

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// ServeCatalogFile validates the catalog route and enforces a downstream write deadline, then rebuilds a ticket-authenticated upstream request without caller headers or URL authority. After validating metadata it streams and hashes the body, aborting partial responses on mismatch; upstream controller owns spool/owner verification.
// ServeCatalogFile проверяет маршрут каталога и требует срок записи клиенту, затем заново строит upstream-запрос с ticket без заголовков и URL authority вызывающего. После проверки метаданных передаёт и хеширует тело, прерывая частичный ответ при несовпадении; проверка spool/владельца принадлежит controller.
func (client *Client) ServeCatalogFile(writer http.ResponseWriter, request *http.Request, input model.Input) {
	expected, err := filetransfer.CatalogRequest(input, request)
	if err != nil {
		http.NotFound(writer, request)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), filetransfer.TotalTimeout)
	defer cancel()
	control := http.NewResponseController(writer)
	deadline, _ := ctx.Deadline()
	if err := control.SetWriteDeadline(deadline); err != nil {
		http.Error(writer, "runtime file response deadline is unavailable", http.StatusServiceUnavailable)
		return
	}
	defer control.SetWriteDeadline(time.Time{})
	endpoint := *client.base
	endpoint.Path, endpoint.RawPath, endpoint.RawQuery = request.URL.Path, "", request.URL.RawQuery
	outbound, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		http.Error(writer, "runtime file request is invalid", http.StatusBadGateway)
		return
	}
	outbound.Header.Set("Authorization", "Bearer "+client.token)
	bindExecutionHeaders(outbound, input, "artifact")
	outbound.Header.Set("Accept", "application/octet-stream")
	response, err := client.files.Do(outbound)
	if err != nil {
		http.Error(writer, "runtime file download is unavailable", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		http.Error(writer, "runtime file download was rejected", http.StatusBadGateway)
		return
	}
	if response.ContentLength < 0 || response.ContentLength > runtimecontract.MaximumArtifactTransferBytes || response.Header.Get("X-Kodex-Artifact-Digest") != expected || response.Header.Get("Content-Type") == "" {
		http.Error(writer, "runtime file response is invalid", http.StatusBadGateway)
		return
	}
	writer.Header().Set("Content-Length", strconv.FormatInt(response.ContentLength, 10))
	writer.Header().Set("Content-Type", response.Header.Get("Content-Type"))
	writer.Header().Set("X-Kodex-Artifact-Digest", expected)
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(writer, hash), io.LimitReader(response.Body, response.ContentLength+1))
	if err != nil || written != response.ContentLength || "sha256:"+hex.EncodeToString(hash.Sum(nil)) != expected {
		panic(http.ErrAbortHandler)
	}
}

// ServeNativeAttachment verifies owner access and the exact stream. The bridge returns only the digest.
// ServeNativeAttachment сверяет допуск владельца и точный поток. Мост возвращает только дайджест.
func (client *Client) ServeNativeAttachment(writer http.ResponseWriter, request *http.Request, input model.Input) {
	artifact, err := filetransfer.NativeAttachmentRequest(input, request)
	if err != nil || artifact.SizeBytes < 1 || artifact.SizeBytes > runtimecontract.MaximumInputArtifactBytes {
		http.NotFound(writer, request)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), filetransfer.TotalTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	control := http.NewResponseController(writer)
	if err := control.SetWriteDeadline(deadline); err != nil {
		http.Error(writer, "runtime file response deadline is unavailable", http.StatusServiceUnavailable)
		return
	}
	defer control.SetWriteDeadline(time.Time{})
	if err := client.WriteArtifact(ctx, input, artifact, io.Discard); err != nil {
		http.Error(writer, "workspace attachment validation failed", http.StatusBadGateway)
		return
	}
	writer.Header().Set("X-Kodex-Artifact-Digest", artifact.Digest)
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(http.StatusNoContent)
}
