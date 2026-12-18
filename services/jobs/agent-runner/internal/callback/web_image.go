package callback

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// webImageRequest keeps the untrusted target in the JSON body of the fixed execution callback.
// webImageRequest передаёт недоверенный адрес только в теле запроса к заданному контроллеру.
type webImageRequest struct {
	URL string `json:"url"`
}

// OpenWebImage opens a single execution-bound image stream without forwarding any model
// headers. A successful response still requires a size, signature and digest check at the sink.
// OpenWebImage открывает поток изображения текущего исполнения без заголовков модели.
// После проверки ответа получатель сверяет размер, сигнатуру и хеш при записи.
func (client *Client) OpenWebImage(ctx context.Context, input model.Input, raw string) (filetransfer.WebImage, error) {
	var empty filetransfer.WebImage
	target, err := runtimecontract.ParseRuntimeWebReadURL(raw)
	if err != nil || !runtimecontract.RuntimeWebImageAvailable(input) || !runtimecontract.RuntimeWebAccessAllowsGET(input.EnvironmentPolicy.Network.WebAccess, target) || client.files == nil {
		return empty, filetransfer.ErrImageDenied
	}
	response, err := client.boundCallbackRequest(ctx, input, "web-image", webImageRequest{URL: target.String()})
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
		return empty, filetransfer.ErrImageDenied
	case http.StatusUnprocessableEntity:
		return empty, filetransfer.ErrImageFormat
	case http.StatusOK:
	default:
		return empty, errors.New("web image callback unavailable")
	}
	// digestHeader declares the controller's lowercase SHA-256 over the unmodified response body.
	// digestHeader содержит SHA-256 исходных байтов ответа в нижнем регистре от контроллера.
	const digestHeader = "X-Kodex-SHA256"
	h := response.Header
	media := h.Get("Content-Type")
	digest := h.Get(digestHeader)
	_, err = hex.DecodeString(digest)
	if len(h.Values(digestHeader)) != 1 || err != nil || len(digest) != 64 || strings.ToLower(digest) != digest ||
		len(h.Values("Content-Type")) != 1 || len(h.Values("Content-Length")) != 1 || h.Get("Content-Length") != strconv.FormatInt(response.ContentLength, 10) ||
		response.ContentLength < 1 || response.ContentLength > runtimecontract.MaxWebImageBytes || len(response.TransferEncoding) != 0 || len(response.Trailer) != 0 ||
		len(h.Values("Content-Encoding")) != 0 || response.Uncompressed {
		return empty, errors.New("invalid web image callback response")
	}
	switch media {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		valid = true
		return filetransfer.WebImage{Body: response.Body, MediaType: media, Size: response.ContentLength, Digest: digest}, nil
	default:
		return empty, filetransfer.ErrImageFormat
	}
}
