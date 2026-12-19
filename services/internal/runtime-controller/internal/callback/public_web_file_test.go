package callback

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestPublicWebFileRelease checks revocation after streaming and refusal at any redirect.
// TestPublicWebFileRelease проверяет отзыв после передачи потока и отказ на каждом переходе.
func TestPublicWebFileRelease(t *testing.T) {
	target, err := runtimecontract.ParsePublicWebURL("http://example.com/doc")
	if err != nil {
		t.Fatal(err)
	}
	data := strings.Repeat("x", 16<<20) + "\x00"
	sum := sha256.Sum256([]byte(data))
	for _, deny := range []int{0, 1, 2, 3} {
		checks, gets := 0, 0
		started := false
		writer := httptest.NewRecorder()
		result, err := followPublicWebRead(t.Context(), target, func(r *http.Response) (string, error) {
			return streamPublicFile(writer, r, int64(len(data)), &started)
		}, func(_ context.Context, address *url.URL) error {
			checks++
			if checks == deny {
				return errPublicWebDenied
			}
			return nil
		}, func(_ context.Context, address *url.URL) (*http.Response, error) {
			gets++
			if gets == 1 {
				return testWebResponse(address, http.StatusFound, "", "", "https://images.example.com/data"), nil
			}
			r := testWebResponse(address, http.StatusOK, "", data, "")
			r.ContentLength = -1
			return r, nil
		})
		if deny != 0 {
			if !errors.Is(err, errPublicWebDenied) || result != "" || gets != deny-1 || started != (deny == 3) {
				t.Fatalf("invalid release after denial %d", deny)
			}
			continue
		}
		if err != nil || checks != 3 || gets != 2 || !started || result != hex.EncodeToString(sum[:]) || writer.Body.Len() != len(data) {
			t.Fatal("incorrect file stream", err)
		}
	}
}

// TestPublicWebFileRejectsContent withholds the digest for partial, encoded or oversized bodies.
// TestPublicWebFileRejectsContent проверяет отсутствие хеша у неполного, кодированного или слишком большого ответа.
func TestPublicWebFileRejectsContent(t *testing.T) {
	for _, fixture := range []string{"oversize", "stream", "partial", "range", "encoding"} {
		t.Run(fixture, func(t *testing.T) {
			r := testWebResponse(nil, http.StatusOK, "text/html", "<html>", "")
			limit := int64(6)
			r.ContentLength = limit
			switch fixture {
			case "oversize":
				r.ContentLength = 7
			case "stream":
				r.ContentLength = -1
				limit = 5
			case "partial":
				r.Body = io.NopCloser(strings.NewReader("a"))
			case "range":
				r.Header.Set("Content-Range", "bytes 0-5/30")
			case "encoding":
				r.Header.Set("Content-Encoding", "gzip")
			}
			started := false
			w := httptest.NewRecorder()
			digest, err := streamPublicFile(w, r, limit, &started)
			if err == nil || digest != "" || int64(w.Body.Len()) > limit {
				t.Fatal("invalid body released")
			}
		})
	}
}

// TestPublicWebFileRoute rejects an unbound operation and a valid turn without web permission before proxy access.
// TestPublicWebFileRoute отсекает неподтверждённую операцию и ход без сетевого разрешения до обращения к прокси.
func TestPublicWebFileRoute(t *testing.T) {
	manager, _, input, _, ticket := providerCredentialRefreshRouteFixture(t)
	server := &Server{manager: manager, config: Config{PublicWebReader: &PublicWebReader{}}}
	for _, method := range []string{"delivery-artifact", "web-file"} {
		request := httptest.NewRequest(http.MethodPost, "/v1/executions/"+input.LeaseRef+"/web-file", strings.NewReader(`{"url":"https://example.com/test"}`))
		request.Header.Set("Authorization", "Bearer "+ticket)
		bindTestExecutionHeaders(request, input, method)
		response := httptest.NewRecorder()
		server.route(response, request)
		expected := http.StatusForbidden
		if method != "web-file" {
			expected = http.StatusNotFound
		}
		if response.Code != expected || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("incorrect denial status %d", response.Code)
		}
	}
}
