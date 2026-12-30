// Package hooks maps two exact HTTPS requests to the protected owner without interpreting event JSON.
// Пакет hooks передаёт два точных HTTPS-запроса защищённому владельцу без разбора JSON события.
package hooks

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// maxEvent bounds the exact signed bytes before calling the owner.
	// maxEvent ограничивает подписанные байты до обращения к владельцу.
	maxEvent = 256 << 10
	// maxPart matches the maximum binary response to one authenticated file request.
	// maxPart совпадает с предельным двоичным ответом на один подписанный запрос файла.
	maxPart = 512 << 10
	// jsonType disallows alternate encodings of signed bytes.
	// jsonType исключает альтернативные кодировки подписанных байтов.
	jsonType = "application/json"
)

var (
	// endpointPath rejects query strings, escaping, nested paths and ambiguous separators.
	// endpointPath исключает параметры, экранирование, вложенные пути и неоднозначные разделители.
	endpointPath = regexp.MustCompile("^/api/v1/hooks/([A-Za-z0-9_-]{22,96})$")
	// filePath extracts only opaque identifiers from a canonical delivery path.
	// filePath извлекает только непрозрачные идентификаторы из канонического пути доставки.
	filePath = regexp.MustCompile("^/api/v1/hooks/files/([A-Za-z0-9_-]{8,128})/([A-Za-z0-9_-]{8,128})$")
	// identifier bounds the idempotency key before matching it with the signed ID.
	// identifier ограничивает ключ идемпотентности до сравнения с подписанным идентификатором.
	identifier = regexp.MustCompile("^[A-Za-z0-9_-]{8,128}$")
	// lowerDigest fixes the encoding of both the MAC and the complete file digest.
	// lowerDigest закрепляет кодировку подписи и дайджеста полного файла.
	lowerDigest = regexp.MustCompile("^[0-9a-f]{64}$")
)

// handler takes the trusted public origin and client exclusively from the service composition root.
// handler получает доверенный публичный адрес и клиент исключительно при сборке сервиса.
type handler struct {
	owner   cp.InteractionWorkServiceClient
	origin  string
	ready   *serviceruntime.Readiness
	timeout time.Duration
}

// partRequest fixes field order for reproducing the exact MAC input on the owner side.
// partRequest закрепляет порядок полей для точного восстановления подписанных данных на стороне владельца.
type partRequest struct {
	Offset int64 `json:"offset"`
	Limit  int32 `json:"limit"`
}

// single returns an empty value for absent or duplicated mandatory headers.
// single возвращает пустое значение для отсутствующего или повторного обязательного заголовка.
func single(headers http.Header, name string) string {
	values := headers.Values(name)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

// signature validates only framing. The owner checks authenticity, timestamp and replay in the source scope.
// signature проверяет только формат. Подлинность, свежесть и повтор в области источника проверяет владелец.
func signature(headers http.Header, origin string) *cp.AutomationSignature {
	id, ts, mac := single(headers, "X-Kodex-Delivery"), single(headers, "X-Kodex-Timestamp"), single(headers, "X-Kodex-Signature")
	stamp, err := strconv.ParseInt(ts, 10, 64)
	digest, found := strings.CutPrefix(mac, "v1=")
	if !identifier.MatchString(id) || single(headers, "Idempotency-Key") != id || err != nil || stamp <= 0 || strconv.FormatInt(stamp, 10) != ts || !found || !lowerDigest.MatchString(digest) {
		return nil
	}
	decoded, _ := hex.DecodeString(digest)
	return &cp.AutomationSignature{DeliveryId: id, TimestampSeconds: stamp, Signature: decoded, Origin: origin}
}

// ServeHTTP validates the exact target before reading a bounded body. No client authority or URL is forwarded.
// ServeHTTP проверяет точный адрес до ограниченного чтения тела. Полномочия и URL от клиента не передаются.
func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	event, file := endpointPath.FindStringSubmatch(r.RequestURI), filePath.FindStringSubmatch(r.RequestURI)
	if r.TLS == nil || "https://"+r.Host != h.origin || (event == nil && file == nil) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if ready, _ := h.ready.Ready(); !ready {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if single(r.Header, "Content-Type") != jsonType || len(r.Header.Values("Content-Encoding")) != 0 || len(r.Trailer) != 0 {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	sig := signature(r.Header, h.origin)
	if sig == nil || file != nil && sig.DeliveryId != file[1] {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	limit := int64(maxEvent)
	if file != nil {
		limit = 64
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if _, exceeded := errors.AsType[*http.MaxBytesError](err); exceeded {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil || len(data) == 0 || len(r.Trailer) != 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	if file != nil {
		h.download(ctx, w, file[2], data, sig)
		return
	}
	out, err := h.owner.ReceiveAutomationEvent(ctx, &cp.ReceiveAutomationEventRequest{EndpointRef: event[1], Signature: sig, BodyJson: data})
	if err != nil {
		w.WriteHeader(ownerStatus(err))
		return
	}
	if !identifier.MatchString(out.GetEventRef()) {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", jsonType)
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(struct {
		EventRef  string `json:"eventRef"`
		Duplicate bool   `json:"duplicate"`
	}{out.EventRef, out.Duplicate})
}

// download requires byte-identical canonical input and checks the owner's response before exposing any bytes.
// download требует побайтового совпадения с канонической записью и проверяет ответ владельца до выдачи байтов.
func (h handler) download(ctx context.Context, w http.ResponseWriter, file string, data []byte, sig *cp.AutomationSignature) {
	var part partRequest
	if json.Unmarshal(data, &part) != nil || part.Offset < 0 || part.Limit <= 0 || part.Limit > maxPart {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	canonical, _ := json.Marshal(part)
	if !bytes.Equal(canonical, data) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out, err := h.owner.DownloadAutomationFile(ctx, &cp.DownloadAutomationFileRequest{DeliveryId: sig.DeliveryId, FileRef: file, Signature: sig, Offset: part.Offset, Limit: part.Limit})
	if err != nil {
		w.WriteHeader(ownerStatus(err))
		return
	}
	typ, _, parseErr := mime.ParseMediaType(out.GetMediaType())
	if parseErr != nil || !strings.Contains(typ, "/") || len(out.MediaType) > 256 || strings.IndexFunc(out.MediaType, func(r rune) bool { return r < 32 || r > 126 }) >= 0 ||
		!lowerDigest.MatchString(out.Sha256) || out.Size < part.Offset || int64(len(out.Content)) != min(int64(part.Limit), out.Size-part.Offset) {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(out.Content)))
	w.Header().Set("X-Kodex-File-Size", strconv.FormatInt(out.Size, 10))
	w.Header().Set("X-Kodex-File-SHA256", out.Sha256)
	w.Header().Set("X-Kodex-File-Media-Type", out.MediaType)
	_, _ = w.Write(out.Content)
}

// ownerStatus translates closed error classes only. Diagnostic text and owner details never enter HTTP.
// ownerStatus переводит только закрытые классы ошибок. Текст диагностики и подробности владельца не попадают в HTTP.
func ownerStatus(err error) int {
	switch status.Code(err) {
	case codes.InvalidArgument:
		return http.StatusBadRequest
	case codes.Unauthenticated:
		return http.StatusUnauthorized
	case codes.PermissionDenied:
		return http.StatusForbidden
	case codes.NotFound:
		return http.StatusNotFound
	case codes.Aborted, codes.AlreadyExists, codes.FailedPrecondition:
		return http.StatusConflict
	case codes.OutOfRange:
		return http.StatusRequestedRangeNotSatisfiable
	case codes.ResourceExhausted:
		return http.StatusTooManyRequests
	default:
		return http.StatusServiceUnavailable
	}
}
