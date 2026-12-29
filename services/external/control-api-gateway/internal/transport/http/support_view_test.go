package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// TestSupportViewBinding rejects ambiguous view hints and forwards only a single expected reference.
// TestSupportViewBinding отклоняет неоднозначные подсказки и передаёт только одну ожидаемую ссылку.
func TestSupportViewBinding(t *testing.T) {
	const ref = "sv_live_view"
	const query = "?supportViewRef=" + ref
	for _, tc := range []struct {
		method, path, hint string
		expected           int
	}{
		{"GET", "", ref, 200}, {"GET", query, "", 200}, {"GET", query, ref, 400}, {"GET", query + "&supportViewRef=" + ref, "", 400},
		{"GET", "?supportViewRef=", "", 400}, {"POST", query, "", 400}, {"GET", "", "usr_other", 400},
	} {
		r := httptest.NewRequest(tc.method, "/api/v1/files"+tc.path, nil)
		if tc.hint != "" {
			r.Header.Set("X-Kodex-Support-View", tc.hint)
		}
		w := httptest.NewRecorder()
		bindSupportView(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			md, _ := metadata.FromOutgoingContext(r.Context())
			if values := md.Get("x-kodex-support-view"); len(values) != 1 || values[0] != ref || w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal("missing protected view binding")
			}
		})).ServeHTTP(w, r)
		if w.Code != tc.expected {
			t.Fatalf("binding %s %s: %d", tc.method, tc.path, w.Code)
		}
	}
}

// TestSupportBootstrapAndReset distinguishes active bootstrap from the original user and permits
// only a typed owner signal to request an immediate browser reset.
// TestSupportBootstrapAndReset различает активный просмотр и исходного пользователя, разрешая
// немедленный сброс браузера только по типизированному ответу владельца данных.
func TestSupportBootstrapAndReset(t *testing.T) {
	for _, ref := range []string{"", "sv_live_view"} {
		w := httptest.NewRecorder()
		new(Server).writeBootstrapState(w, httptest.NewRequest("GET", "/api/v1/bootstrap", nil), &cp.BootstrapState{SupportViewRef: ref})
		var data map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatalf("bootstrap status %d", w.Code)
		}
		got, exists := data["supportViewRef"]
		if exists != (ref != "") || (exists && got != ref) {
			t.Fatal("bootstrap view mismatch")
		}
	}
	for _, domain := range []string{"kodex.control-plane", "other"} {
		denied, err := status.New(codes.PermissionDenied, "denied").WithDetails(&errdetails.ErrorInfo{Domain: domain, Reason: "SUPPORT_VIEW_CHANGED"})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		writeRPCProblem(w, denied.Err())
		if w.Code != 403 || (w.Header().Get("X-Kodex-Support-Ended") == "1") != (domain == "kodex.control-plane") {
			t.Fatal("wrong reset marker")
		}
	}
}
