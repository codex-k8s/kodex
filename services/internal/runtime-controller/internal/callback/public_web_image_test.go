package callback

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestPublicWebImageRelease covers redirect denial, revocation after GET and the exact binary response.
// TestPublicWebImageRelease проверяет запрет перехода, отзыв после GET и передачу исходных байтов.
func TestPublicWebImageRelease(t *testing.T) {
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	target, err := runtimecontract.ParseRuntimeWebReadURL("https://example.com/image")
	if err != nil {
		t.Fatal(err)
	}
	for _, deny := range []int{0, 1, 2, 3} {
		checks, gets := 0, 0
		result, err := followPublicWebRead(t.Context(), target, readPublicWebImage, func(_ context.Context, address *url.URL) error {
			checks++
			if checks == deny {
				return errPublicWebDenied
			}
			return nil
		}, func(_ context.Context, address *url.URL) (*http.Response, error) {
			gets++
			if gets == 1 {
				return testWebResponse(address, http.StatusFound, "", "", "https://images.example.com/raster"), nil
			}
			return testWebResponse(address, http.StatusOK, "image/png", raw.String(), ""), nil
		})
		if deny != 0 {
			if !errors.Is(err, errPublicWebDenied) || len(result.body) != 0 || gets != deny-1 {
				t.Fatalf("release after denial %d", deny)
			}
			continue
		}
		writer := httptest.NewRecorder()
		writePublicWebImage(writer, result)
		digest := sha256.Sum256(raw.Bytes())
		if err != nil || checks != 3 || gets != 2 || writer.Header().Get("Content-Type") != "image/png" || writer.Header().Get("Content-Length") != strconv.Itoa(raw.Len()) || writer.Header().Get("X-Kodex-SHA256") != hex.EncodeToString(digest[:]) || !bytes.Equal(writer.Body.Bytes(), raw.Bytes()) {
			t.Fatal("incorrect image release", err)
		}
	}
}

// TestPublicWebImageRejectsContent checks both declared and streaming sizes, ambiguous headers and masquerading data.
// TestPublicWebImageRejectsContent проверяет объявленный и потоковый размер, неоднозначные заголовки и подложные данные.
func TestPublicWebImageRejectsContent(t *testing.T) {
	for _, fixture := range []string{"duplicate", "oversize", "stream", "svg", "html", "broken", "mismatch", "geometry"} {
		t.Run(fixture, func(t *testing.T) {
			r := testWebResponse(nil, http.StatusOK, "image/jpeg", "<html>", "")
			switch fixture {
			case "duplicate":
				r.Header.Add("Content-Type", "image/png")
			case "oversize":
				r.ContentLength = runtimecontract.MaxWebImageBytes + 1
			case "stream":
				r.ContentLength = -1
				r.Body = io.NopCloser(bytes.NewReader(make([]byte, runtimecontract.MaxWebImageBytes+1)))
			case "svg":
				r.Header.Set("Content-Type", "image/svg+xml")
			case "broken":
				r.Body = io.NopCloser(strings.NewReader("\xff\xd8\xff"))
			case "mismatch":
				r.Body = io.NopCloser(strings.NewReader("GIF89a\x01\x00\x01\x00\x00\x00\x00"))
			case "geometry":
				r.Header.Set("Content-Type", "image/gif")
				r.Body = io.NopCloser(strings.NewReader("GIF89a\xff\xff\xff\xff\x00\x00\x00"))
			}
			if result, err := readPublicWebImage(r); !errors.Is(err, errPublicWebContent) || len(result.body) != 0 {
				t.Fatal("unsupported content accepted")
			}
		})
	}
}

// TestPublicWebImageRoute rejects an unbound operation and a valid turn without web permission before proxy access.
// TestPublicWebImageRoute отсекает неподтверждённую операцию и ход без сетевого разрешения до обращения к прокси.
func TestPublicWebImageRoute(t *testing.T) {
	manager, _, input, _, ticket := providerCredentialRefreshRouteFixture(t)
	server := &Server{manager: manager, config: Config{PublicWebReader: &PublicWebReader{}}}
	for _, method := range []string{"delivery-artifact", "web-image"} {
		request := httptest.NewRequest(http.MethodPost, "/v1/executions/"+input.LeaseRef+"/web-image", strings.NewReader(`{"url":"https://example.com/test"}`))
		request.Header.Set("Authorization", "Bearer "+ticket)
		bindTestExecutionHeaders(request, input, method)
		response := httptest.NewRecorder()
		server.route(response, request)
		expected := http.StatusForbidden
		if method != "web-image" {
			expected = http.StatusNotFound
		}
		if response.Code != expected || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("incorrect denial status %d", response.Code)
		}
	}
}
