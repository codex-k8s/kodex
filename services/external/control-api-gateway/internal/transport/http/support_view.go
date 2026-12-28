package httptransport

import (
	"net/http"
	"net/url"
	"regexp"

	"google.golang.org/grpc/metadata"
)

// supportViewReference bounds the opaque view locator before forwarding it as RPC metadata.
// supportViewReference ограничивает непрозрачную ссылку просмотра перед передачей через метаданные RPC.
var supportViewReference = regexp.MustCompile(`^sv_[A-Za-z0-9_-]{5,93}$`)

// bindSupportView forwards a single expected view after browser authentication. Images and downloads
// can use a GET query parameter instead of the header. Only the owner may resolve the effective actor.
// bindSupportView передаёт единственное ожидаемое состояние после проверки браузера. Для изображений
// и скачивания можно передать параметр GET вместо заголовка. Субъекта определяет только владелец данных.
func bindSupportView(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refs := r.Header.Values("X-Kodex-Support-View")
		if r.URL.RawQuery != "" {
			query, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil || (query.Has("supportViewRef") && r.Method != http.MethodGet) {
				writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
				return
			}
			refs = append(refs, query["supportViewRef"]...)
		}
		if len(refs) > 0 {
			if len(refs) != 1 || !supportViewReference.MatchString(refs[0]) {
				writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			r = r.WithContext(metadata.AppendToOutgoingContext(r.Context(), "x-kodex-support-view", refs[0]))
		}
		next.ServeHTTP(w, r)
	})
}
