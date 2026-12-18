package boundary

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestArtifactUploadDeadlineScope checks exact routes, transport length and credential expiry after normal browser admission.
// TestArtifactUploadDeadlineScope проверяет точные маршруты, длину и сроки полномочий после штатной проверки браузера.
func TestArtifactUploadDeadlineScope(t *testing.T) {
	t.Parallel()
	// project identifies the upload route in the synthetic browser session.
	// project задаёт маршрут загрузки для синтетической сессии браузера.
	const project = "/api/v1/projects/prj_fixture01/artifacts"
	for _, tc := range []struct {
		name, method, path string
		length             int64
		want               time.Duration
	}{
		{"project", "POST", project, MaximumArtifactBytes, 5 * time.Minute},
		{"organization", "POST", "/api/v1/artifacts", 1, 5 * time.Minute},
		{"session", "POST", project, 1, time.Minute},
		{"caller", "POST", project, 1, 2 * time.Second},
		{"negative", "POST", project, -1, 5 * time.Second},
		{"empty", "POST", project, 0, 5 * time.Second},
		{"oversize", "POST", project, MaximumArtifactBytes + 1, 5 * time.Second},
		{"read", "GET", project, 1, 5 * time.Second},
		{"suffix", "POST", project + "/archive", 1, 5 * time.Second},
		{"avatar", "PUT", "/api/v1/projects/prj_fixture01/agents/agt_fixture01/avatar", 1, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			csrf, claims, principal := revocationSessionFixture()
			req := authenticatedRequest(tc.method, csrf)
			req.URL.Path, req.ContentLength = tc.path, tc.length
			if tc.name == "session" {
				principal.ExpiresAt = time.Now().Add(tc.want)
			}
			if tc.name == "caller" {
				ctx, cancel := context.WithTimeout(req.Context(), tc.want)
				defer cancel()
				req = req.WithContext(ctx)
			}
			security := testBoundary(t, &fakeOIDCVerifier{principal: principal}, &fakeSessionStore{claims: claims})
			w := httptest.NewRecorder()
			security.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				end, ok := r.Context().Deadline()
				if !ok || time.Until(end) > tc.want || time.Until(end) < tc.want-time.Second {
					t.Errorf("unexpected request budget %v", time.Until(end))
				}
				w.WriteHeader(http.StatusNoContent)
			})).ServeHTTP(w, req)
			if w.Code != http.StatusNoContent {
				t.Fatalf("status: %d", w.Code)
			}
		})
	}
}

// TestArtifactUploadReadDeadlines uses real TLS streams to check progress past ReadTimeout and rejection of an idle sender.
// TestArtifactUploadReadDeadlines проверяет на настоящем TLS продолжение передачи после ReadTimeout и отказ при простое отправителя.
func TestArtifactUploadReadDeadlines(t *testing.T) {
	for _, name := range []string{"http1", "http2", "idle"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			csrf, claims, principal := revocationSessionFixture()
			security := testBoundary(t, &fakeOIDCVerifier{principal: principal}, &fakeSessionStore{claims: claims})
			security.timeout = 300 * time.Millisecond
			received := make(chan error, 1)
			handler := security.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if (r.ProtoMajor == 2) != (name == "http2") {
					t.Error("wrong protocol")
				}
				payload, err := io.ReadAll(r.Body)
				if err == nil && string(payload) != "12345" {
					t.Errorf("unexpected bytes %d", len(payload))
				}
				received <- err
				w.WriteHeader(http.StatusNoContent)
			}))
			server := httptest.NewUnstartedServer(handler)
			server.EnableHTTP2 = name == "http2"
			server.Config.ReadTimeout = security.timeout
			server.StartTLS()
			defer server.Close()
			client := server.Client()
			client.Timeout = 3 * time.Second
			data, writer := io.Pipe()
			defer writer.Close()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/api/v1/artifacts", data)
			if err != nil {
				t.Fatal(err)
			}
			req.ContentLength = 5
			req.Header = authenticatedRequest(http.MethodPost, csrf).Header
			done := make(chan error, 1)
			go func() {
				response, err := client.Do(req)
				if response != nil {
					_ = response.Body.Close()
				}
				done <- err
			}()
			for _, chunk := range strings.Split("12345", "") {
				if _, err := io.WriteString(writer, chunk); err != nil {
					t.Fatal(err)
				}
				if name == "idle" {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if name != "idle" {
				_ = writer.Close()
			}
			select {
			case err := <-received:
				if name == "idle" && !errors.Is(err, os.ErrDeadlineExceeded) || name != "idle" && err != nil {
					t.Fatalf("unexpected read result: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("body read was not bounded")
			}
			_ = writer.Close()
			if err := <-done; name != "idle" && err != nil {
				t.Fatal(err)
			}
		})
	}
}
