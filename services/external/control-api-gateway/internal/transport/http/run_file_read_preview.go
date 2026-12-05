package httptransport

import (
	"net/http"
	"strings"
	"unicode/utf8"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// PreviewRunFileRead validates the public coordinates before forwarding them to the domain owner.
// The fragment is private and must not enter any HTTP cache.
// PreviewRunFileRead проверяет публичные ссылки перед передачей владельцу данных.
// Фрагмент приватный и не должен сохраняться в HTTP-кеше.
func (server *Server) PreviewRunFileRead(w http.ResponseWriter, r *http.Request, runRef generated.RunRef, eventRef generated.OpaqueRef) {
	w.Header().Set("Cache-Control", "no-store")
	if !strings.HasPrefix(runRef, "run_") || len(runRef) > 96 || !opaqueHTTPReference.MatchString(runRef) ||
		!strings.HasPrefix(eventRef, "evt_") || len(eventRef) > 96 || !opaqueHTTPReference.MatchString(eventRef) {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	response, err := server.control.Query.PreviewRunFileRead(r.Context(), &cp.PreviewRunFileReadRequest{RunRef: runRef, EventRef: eventRef})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	page, ok := runFileReadPreviewView(response, runRef, eventRef)
	if !ok {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// runFileReadPreviewView verifies the owner response coordinates and bounded UTF-8 before
// projecting only the three public fields. A zero-byte fragment at EOF is valid.
// runFileReadPreviewView проверяет ссылки и размер UTF-8 в ответе владельца и выдаёт три
// публичных поля. Пустой фрагмент в конце файла допустим.
func runFileReadPreviewView(response *cp.PreviewRunFileReadResponse, runRef, eventRef string) (generated.RunFileReadPreview, bool) {
	if response == nil || response.GetRunRef() != runRef || response.GetEventRef() != eventRef {
		return generated.RunFileReadPreview{}, false
	}
	name, revision, text := response.GetFileName(), response.GetFileRevision(), response.GetText()
	if name == "" || len(name) > 255*utf8.UTFMax || !utf8.ValidString(name) ||
		utf8.RuneCountInString(name) > 255 || strings.ContainsRune(name, 0) ||
		revision < 1 || revision > runtimecontract.MaximumFileReadPageInteger ||
		len(text) > runtimecontract.MaximumFileReadPageBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return generated.RunFileReadPreview{}, false
	}
	return generated.RunFileReadPreview{FileName: name, FileRevision: revision, Text: text}, true
}
