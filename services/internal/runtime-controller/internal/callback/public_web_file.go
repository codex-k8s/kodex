package callback

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// webFile permits a bound workspace writer to fetch one file through the same public GET policy as the text reader.
// webFile разрешает исполнителю с правом записи загрузить файл через ту же политику публичного GET, что и для текста.
func (server *Server) webFile(writer http.ResponseWriter, request *http.Request, leaseRef string) {
	input, ok := server.authorize(request, leaseRef)
	if !ok || request.URL.Path != "/v1/executions/"+input.LeaseRef+"/web-file" {
		http.NotFound(writer, request)
		return
	}
	if !runtimecontract.RuntimeWebDownloadAvailable(input) || server.config.PublicWebReader == nil {
		writer.WriteHeader(http.StatusForbidden)
		return
	}
	defer request.Body.Close()
	var arguments map[string]any
	raw, err := io.ReadAll(io.LimitReader(request.Body, (8<<10)+1))
	if err != nil || len(raw) > 8<<10 || internalrpcauth.DecodeStrictJSON(raw, &arguments) != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	ecosystem, accept := "", "*/*"
	if raw, supplied := arguments["package"]; supplied {
		route, _ := raw.(string)
		ecosystem, accept = runtimecontract.WorkspacePackageRoute(route)
		if ecosystem == "" {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		delete(arguments, "package")
	}
	target, err := publicWebReadTarget(arguments)
	if err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	started := false
	digest, err := fetchAuthorizedWeb(server, request.Context(), input, target, server.config.FileTransferTimeout, accept, ecosystem, func(response *http.Response) (string, error) {
		return streamPublicFile(writer, response, input.WorkspacePolicy.MaximumWritableBytes, &started)
	})
	if started {
		// EOF without this trailer cannot commit a file, even after a successful HTTP status.
		// Без этого завершающего поля файл не может быть установлен даже после успешного статуса HTTP.
		if err == nil && request.Context().Err() == nil {
			writer.Header().Set(runtimecontract.WebFileDigestTrailer, digest)
		}
		return
	}
	switch {
	case errors.Is(err, errPublicWebDenied):
		writer.WriteHeader(http.StatusForbidden)
	case errors.Is(err, errPublicWebContent):
		writer.WriteHeader(http.StatusUnprocessableEntity)
	default:
		writer.WriteHeader(http.StatusBadGateway)
	}
}

// streamPublicFile copies opaque bytes to the private runner without trusting upstream metadata.
// Only a complete response may produce a digest for the subsequent owner check.
// streamPublicFile передаёт исходные байты закрытому исполнителю без доверия метаданным сайта.
// Только полный ответ даёт хеш для последующей проверки владельцем.
func streamPublicFile(writer http.ResponseWriter, response *http.Response, limit int64, started *bool) (string, error) {
	defer response.Body.Close()
	if limit < 1 || limit > runtimecontract.RuntimeWorkspaceWritableBytes || response.ContentLength > limit ||
		response.Uncompressed || len(response.Header.Values("Content-Encoding")) != 0 || len(response.Header.Values("Content-Range")) != 0 {
		return "", errPublicWebContent
	}
	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Trailer", runtimecontract.WebFileDigestTrailer)
	*started = true
	writer.WriteHeader(http.StatusOK)
	h := sha256.New()
	limited := &io.LimitedReader{R: response.Body, N: limit}
	n, err := io.Copy(io.MultiWriter(writer, h), limited)
	if err != nil || response.ContentLength >= 0 && n != response.ContentLength {
		return "", errPublicWebUnavailable
	}
	if limited.N == 0 {
		var extra [1]byte
		if _, err := io.ReadFull(response.Body, extra[:]); err != io.EOF {
			return "", errPublicWebContent
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
