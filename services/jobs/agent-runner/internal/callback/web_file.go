package callback

import (
	"context"
	"errors"
	"net/http"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// webFileRequest keeps the untrusted target in the JSON body of the fixed execution callback.
// webFileRequest передаёт недоверенный адрес только в теле запроса к заданному контроллеру.
type webFileRequest struct {
	URL     string `json:"url"`
	Package string `json:"package,omitempty"`
}

// OpenWebFile opens a single execution-bound file stream without forwarding any model
// headers. A successful response still requires a quota and digest check at the sink.
// OpenWebFile открывает поток файла текущего исполнения без заголовков модели.
// После проверки ответа получатель сверяет квоту и хеш при записи.
func (client *Client) OpenWebFile(ctx context.Context, input model.Input, raw string, routes ...string) (filetransfer.WebFile, error) {
	var empty filetransfer.WebFile
	target, err := runtimecontract.ParsePublicWebURL(raw)
	if err != nil || !runtimecontract.RuntimeWebDownloadAvailable(input) || !runtimecontract.RuntimeWebAccessAllowsGET(input.EnvironmentPolicy.Network.WebAccess, target) || client.files == nil {
		return empty, filetransfer.ErrDownloadDenied
	}
	request := webFileRequest{URL: target.String()}
	if len(routes) > 0 {
		ecosystem, _ := runtimecontract.WorkspacePackageRoute(routes[0])
		if len(routes) != 1 || ecosystem == "" || !runtimecontract.RuntimeWorkspacePackageAllowed(input, ecosystem, target) {
			return empty, filetransfer.ErrDownloadDenied
		}
		request.Package = routes[0]
	}
	response, err := client.boundCallbackRequest(ctx, input, "web-file", request)
	if err != nil {
		return empty, err
	}
	valid := false
	defer func() {
		if !valid {
			_ = response.Body.Close()
		}
	}()
	switch response.StatusCode {
	case http.StatusForbidden:
		return empty, filetransfer.ErrDownloadDenied
	case http.StatusUnprocessableEntity:
		return empty, filetransfer.ErrDownloadContent
	case http.StatusOK:
	default:
		return empty, errors.New("web file callback unavailable")
	}
	h := response.Header
	if len(h.Values("Content-Type")) != 1 || h.Get("Content-Type") != "application/octet-stream" || len(h.Values("Content-Encoding")) != 0 || response.Uncompressed ||
		len(h.Values(runtimecontract.WebFileDigestTrailer)) != 0 || response.ContentLength != -1 || len(h.Values("Content-Length")) != 0 {
		return empty, errors.New("invalid web file callback response")
	}
	valid = true
	return filetransfer.WebFile{Body: response.Body, Digest: func() string {
		trailer := response.Trailer
		if len(trailer) != 1 || len(trailer.Values(runtimecontract.WebFileDigestTrailer)) != 1 {
			return ""
		}
		return trailer.Get(runtimecontract.WebFileDigestTrailer)
	}}, nil
}
