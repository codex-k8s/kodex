package boundary

import (
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// MaximumArtifactBytes binds the extended upload budget to the byte ceiling enforced by HTTP forwarding.
	// MaximumArtifactBytes связывает увеличенный срок загрузки с пределом передачи данных в HTTP.
	MaximumArtifactBytes = 512 << 20

	// artifactUploadTimeout covers transfer, inspection and storage within the authenticated request lifetime.
	// artifactUploadTimeout ограничивает передачу, проверку и хранение файла в пределах срока полномочий запроса.
	artifactUploadTimeout = 5 * time.Minute
)

// isArtifactUpload selects only the two exact POST routes with a supported non-empty body after authentication and CSRF.
// isArtifactUpload выбирает после проверки личности и CSRF только два точных маршрута POST с допустимым непустым телом.
func isArtifactUpload(request *http.Request) bool {
	if request.Method != http.MethodPost || request.ContentLength <= 0 || request.ContentLength > MaximumArtifactBytes {
		return false
	}
	if request.URL.Path == "/api/v1/artifacts" {
		return true
	}
	remainder, found := strings.CutPrefix(request.URL.Path, "/api/v1/projects/")
	if !found {
		return false
	}
	reference, suffix, found := strings.Cut(remainder, "/")
	return found && suffix == "artifacts" && validOpaqueProjectReference(reference)
}

// artifactUploadBody keeps the original close path and bounds each blocking read by both the idle and request deadlines.
// artifactUploadBody сохраняет исходное закрытие тела и ограничивает ожидание каждого чтения сроками простоя и запроса.
type artifactUploadBody struct {
	io.ReadCloser
	controller *http.ResponseController
	idle       time.Duration
	deadline   time.Time
}

// Read renews only the socket read budget, never the overall deadline, and refuses to read without a native bound.
// Read продлевает только ожидание чтения сокета в пределах общего срока и отклоняет чтение без транспортного ограничения.
func (body *artifactUploadBody) Read(buffer []byte) (int, error) {
	end := time.Now().Add(body.idle)
	if body.deadline.Before(end) {
		end = body.deadline
	}
	if err := body.controller.SetReadDeadline(end); err != nil {
		return 0, err
	}
	return body.ReadCloser.Read(buffer)
}
