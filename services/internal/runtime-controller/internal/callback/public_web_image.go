package callback

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	_ "golang.org/x/image/webp"
)

// publicWebImage holds the original, bounded bytes until the final lease check succeeds.
// publicWebImage удерживает исходные байты ограниченного размера до успешной повторной проверки аренды.
type publicWebImage struct {
	media string
	body  []byte
}

// webImage permits a bound workspace writer to fetch one image through the same public GET policy as the text reader.
// webImage разрешает исполнителю с правом записи загрузить изображение через ту же политику публичного GET, что и для текста.
func (server *Server) webImage(writer http.ResponseWriter, request *http.Request, leaseRef string) {
	input, ok := server.authorize(request, leaseRef)
	if !ok || request.URL.Path != "/v1/executions/"+input.LeaseRef+"/web-image" {
		http.NotFound(writer, request)
		return
	}
	if !runtimecontract.RuntimeWebImageAvailable(input) || server.config.PublicWebReader == nil {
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
	target, err := publicWebReadTarget(arguments)
	if err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	result, err := fetchAuthorizedWeb(server, request.Context(), input, target, "image/jpeg, image/png, image/webp, image/gif", readPublicWebImage)
	switch {
	case errors.Is(err, errPublicWebDenied):
		writer.WriteHeader(http.StatusForbidden)
	case errors.Is(err, errPublicWebContent):
		writer.WriteHeader(http.StatusUnprocessableEntity)
	case err != nil:
		writer.WriteHeader(http.StatusBadGateway)
	default:
		writePublicWebImage(writer, result)
	}
}

// writePublicWebImage emits only the verified media type, exact length, digest and unmodified body.
// writePublicWebImage передаёт только проверенный тип, размер, дайджест и неизменённое содержимое.
func writePublicWebImage(writer http.ResponseWriter, result publicWebImage) {
	sum := sha256.Sum256(result.body)
	writer.Header().Set("Content-Type", result.media)
	writer.Header().Set("Content-Length", strconv.Itoa(len(result.body)))
	writer.Header().Set("X-Kodex-SHA256", hex.EncodeToString(sum[:]))
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = writer.Write(result.body)
}

// readPublicWebImage matches the declared type against the signature and bounded raster geometry without expanding pixels.
// readPublicWebImage проверяет заявленный тип, сигнатуру и допустимую геометрию растра без распаковки пикселей.
func readPublicWebImage(response *http.Response) (publicWebImage, error) {
	defer response.Body.Close()
	if len(response.Header.Values("Content-Type")) != 1 || response.ContentLength > runtimecontract.MaxWebImageBytes {
		return publicWebImage{}, errPublicWebContent
	}
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil {
		return publicWebImage{}, errPublicWebContent
	}
	switch media {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
	default:
		return publicWebImage{}, errPublicWebContent
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, runtimecontract.MaxWebImageBytes+1))
	if err != nil {
		return publicWebImage{}, errPublicWebUnavailable
	}
	if len(body) > runtimecontract.MaxWebImageBytes || http.DetectContentType(body) != media {
		return publicWebImage{}, errPublicWebContent
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || "image/"+format != media || config.Width <= 0 || config.Height <= 0 || config.Width > 64_000_000/config.Height {
		return publicWebImage{}, errPublicWebContent
	}
	return publicWebImage{media: media, body: body}, nil
}
