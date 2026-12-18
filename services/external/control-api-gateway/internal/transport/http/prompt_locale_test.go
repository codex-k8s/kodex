package httptransport

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/grpc/metadata"
)

// TestPromptLocaleMiddleware checks request isolation and ensures that fallback languages
// and arbitrary HTTP input never enter the metadata used to build a prompt.
// TestPromptLocaleMiddleware проверяет изоляцию запросов и исключает попадание запасной
// локали и произвольных HTTP-данных в метаданные для построения промпта.
func TestPromptLocaleMiddleware(t *testing.T) {
	server := &Server{}
	for _, test := range []struct {
		values []string
		want   string
	}{
		{[]string{"ru"}, "ru"}, {nil, ""}, {[]string{"en"}, "en"}, {[]string{"ru", "en"}, ""}, {[]string{"de"}, ""}, {[]string{"ru, en;q=0.1"}, ""},
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/runs", nil)
		request.Header.Set("X-Kodex-UI-Locale", "ru")
		for _, value := range test.values {
			request.Header.Add("Accept-Language", value)
		}
		request = request.WithContext(metadata.AppendToOutgoingContext(request.Context(), "test-key", "preserved"))
		calls := 0
		server.localizationMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			calls++
			md, _ := metadata.FromOutgoingContext(r.Context())
			got := md.Get("x-kodex-ui-locale")
			if test.want == "" && len(got) != 0 || test.want != "" && (len(got) != 1 || got[0] != test.want) || len(md.Get("test-key")) != 1 {
				t.Fatal("locale hint missing, duplicated or accepted from an unsupported header")
			}
		})).ServeHTTP(httptest.NewRecorder(), request)
		original, _ := metadata.FromOutgoingContext(request.Context())
		if calls != 1 || len(original.Get("x-kodex-ui-locale")) != 0 {
			t.Fatal("original request context was modified")
		}
	}
}
