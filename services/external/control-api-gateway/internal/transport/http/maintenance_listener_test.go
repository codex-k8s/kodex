package httptransport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestMaintenanceListener verifies exact paths and the additional write precondition without bypassing the application.
// TestMaintenanceListener проверяет точные пути и условие записи без обхода обработчика приложения.
func TestMaintenanceListener(t *testing.T) {
	stamp := strings.Repeat("a", 64)
	for _, test := range []struct {
		method, path, window string
		want                 int
	}{
		{"GET", "", "", 204}, {"GET", "?all=true", "", 404}, {"GET", "/backups", stamp, 404},
		{"POST", "/backups", stamp, 204}, {"POST", "/availability", stamp, 204}, {"POST", "/backups", "", 403},
		{"POST", "/availability", strings.Repeat("g", 64), 403}, {"POST", "/backups/", stamp, 404}, {"POST", "/maintenance", stamp, 404},
	} {
		req := httptest.NewRequest(test.method, "/api/v1/administration"+test.path, nil)
		req.Header.Set("X-Kodex-Maintenance-Window", test.window)
		if maintenanceWindow(req) != "" {
			t.Fatal("untrusted header on regular route")
		}
		out := httptest.NewRecorder()
		MaintenanceOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if maintenanceWindow(r) != test.window {
				t.Fatal("window not forwarded")
			}
			w.WriteHeader(http.StatusNoContent)
		})).ServeHTTP(out, req)
		if out.Code != test.want {
			t.Fatalf("%s %s: %d", test.method, test.path, out.Code)
		}
	}
}
