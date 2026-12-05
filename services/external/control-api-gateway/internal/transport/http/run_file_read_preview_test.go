package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestRunFileReadPreviewRoute verifies the exact route coordinates, bounded owner response and
// cache prohibition for success, denial and each invalid owner readback.
// TestRunFileReadPreviewRoute проверяет точные ссылки маршрута, предел ответа владельца и
// запрет кеширования при успехе, отказе и каждом неверном ответе владельца.
func TestRunFileReadPreviewRoute(t *testing.T) {
	const run, event = "run_fixture01", "evt_fixture01"
	const path = "/api/v1/runs/" + run + "/events/" + event + "/file-read-preview"
	for _, tc := range []struct {
		name, path string
		change     func(*cp.PreviewRunFileReadResponse)
		rpcStatus  codes.Code
		want       int
	}{
		{name: "private exact page", want: http.StatusOK},
		{name: "empty EOF", change: func(response *cp.PreviewRunFileReadResponse) { response.Text = "" }, want: http.StatusOK},
		{name: "wrong run", change: func(response *cp.PreviewRunFileReadResponse) { response.RunRef = "run_other01" }, want: http.StatusBadGateway},
		{name: "wrong event", change: func(response *cp.PreviewRunFileReadResponse) { response.EventRef = "evt_other01" }, want: http.StatusBadGateway},
		{name: "255 Unicode characters in name", change: func(response *cp.PreviewRunFileReadResponse) {
			response.FileName = strings.Repeat("ж", 251) + ".txt"
		}, want: http.StatusOK},
		{name: "oversized file name", change: func(response *cp.PreviewRunFileReadResponse) {
			response.FileName = strings.Repeat("ж", 252) + ".txt"
		}, want: http.StatusBadGateway},
		{name: "zero revision", change: func(response *cp.PreviewRunFileReadResponse) { response.FileRevision = 0 }, want: http.StatusBadGateway},
		{name: "UTF-8 byte limit", change: func(response *cp.PreviewRunFileReadResponse) {
			response.Text = strings.Repeat("ж", runtimecontract.MaximumFileReadPageBytes/2+1)
		}, want: http.StatusBadGateway},
		{name: "not text", change: func(response *cp.PreviewRunFileReadResponse) { response.Text = "\x00" }, want: http.StatusBadGateway},
		{name: "revoked owner access", rpcStatus: codes.NotFound, want: http.StatusNotFound},
		{name: "wrong event locator kind", path: "/api/v1/runs/" + run + "/events/agt_fixture01/file-read-preview", want: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := &cp.PreviewRunFileReadResponse{RunRef: run, EventRef: event, FileName: "заметка.txt", FileRevision: 7, Text: "Проверенный текст\n"}
			if tc.change != nil {
				tc.change(response)
			}
			client := &catalogRPCRecorder{response: response}
			if tc.rpcStatus != codes.OK {
				client.failure = status.Error(tc.rpcStatus, "fixture denial")
			}
			recorder := httptest.NewRecorder()
			requestPath := tc.path
			if requestPath == "" {
				requestPath = path
			}
			catalogTestHandler(client).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, requestPath, nil))
			if recorder.Code != tc.want || recorder.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status or protected cache directive: status=%d cache=%q", recorder.Code, recorder.Header().Get("Cache-Control"))
			}
			if tc.want == http.StatusBadRequest {
				if client.request != nil {
					t.Fatal("invalid locator reached owner")
				}
				return
			}
			request, ok := client.request.(*cp.PreviewRunFileReadRequest)
			if client.method != cp.PlatformQueryService_PreviewRunFileRead_FullMethodName || !ok || request.GetRunRef() != run || request.GetEventRef() != event {
				t.Fatal("request coordinates changed in the gateway")
			}
			if tc.want != http.StatusOK {
				if strings.Contains(recorder.Body.String(), "Проверенный") || strings.Contains(recorder.Body.String(), "заметка") {
					t.Fatal("invalid upstream content entered the problem body")
				}
				return
			}
			var public generated.RunFileReadPreview
			if json.Unmarshal(recorder.Body.Bytes(), &public) != nil || public.FileName != response.FileName || public.FileRevision != 7 || public.Text != response.Text {
				t.Fatal("public page projection differs from verified owner response")
			}
		})
	}
}
