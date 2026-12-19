package callback

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestFollowPublicWebReadAuthorizesEveryHopAndRelease checks the exact order of owner reads and HTTPS actions.
// TestFollowPublicWebReadAuthorizesEveryHopAndRelease проверяет точный порядок проверок владельца и HTTPS-запросов.
func TestFollowPublicWebReadAuthorizesEveryHopAndRelease(t *testing.T) {
	first, err := runtimecontract.ParseRuntimeWebReadURL("https://example.com/first")
	if err != nil {
		t.Fatal(err)
	}
	var sequence []string
	result, err := followPublicWebRead(t.Context(), first, readPublicWebText, func(_ context.Context, address *url.URL) error {
		sequence = append(sequence, "authorize "+address.String())
		return nil
	}, func(_ context.Context, address *url.URL) (*http.Response, error) {
		sequence = append(sequence, "GET "+address.String())
		if address.Path == "/first" {
			return testWebResponse(address, http.StatusFound, "", "", "/final"), nil
		}
		return testWebResponse(address, http.StatusOK, "text/markdown; charset=utf-8", "# Synthetic page", ""), nil
	})
	if err != nil || result.Content != "# Synthetic page" || result.MediaType != "text/markdown" {
		t.Fatalf("public web read failed: %+v, %v", result, err)
	}
	if !reflect.DeepEqual(sequence, []string{
		"authorize https://example.com/first", "GET https://example.com/first",
		"authorize https://example.com/final", "GET https://example.com/final",
		"authorize https://example.com/final",
	}) {
		t.Fatalf("wrong authority order: %v", sequence)
	}
}

// TestFollowPublicWebReadClosesDeniedPaths verifies that denial prevents HTTP traffic or prevents releasing a revoked response.
// TestFollowPublicWebReadClosesDeniedPaths проверяет остановку HTTP-запроса при отказе и закрытие выдачи после отзыва.
func TestFollowPublicWebReadClosesDeniedPaths(t *testing.T) {
	tests := []struct {
		name        string
		denyAt      int
		location    string
		wantChecks  int
		wantFetches int
	}{
		{name: "initial denial", denyAt: 1, wantChecks: 1},
		{name: "redirect denied before request", denyAt: 2, location: "https://example.org/final", wantChecks: 2, wantFetches: 1},
		{name: "redirect refuses downgrade", location: "http://example.com/final", wantChecks: 1, wantFetches: 1},
		{name: "redirect rejects private address", location: "https://127.0.0.1/final", wantChecks: 1, wantFetches: 1},
		{name: "revoke before releasing response", denyAt: 2, wantChecks: 2, wantFetches: 1},
	}
	for _, step := range tests {
		t.Run(step.name, func(t *testing.T) {
			target, err := runtimecontract.ParseRuntimeWebReadURL("https://example.com/first")
			if err != nil {
				t.Fatal(err)
			}
			checks, fetches := 0, 0
			result, err := followPublicWebRead(t.Context(), target, readPublicWebText, func(_ context.Context, _ *url.URL) error {
				checks++
				if checks == step.denyAt {
					return errPublicWebDenied
				}
				return nil
			}, func(_ context.Context, address *url.URL) (*http.Response, error) {
				fetches++
				if step.location != "" {
					return testWebResponse(address, http.StatusFound, "", "", step.location), nil
				}
				return testWebResponse(address, http.StatusOK, "text/plain", "retained until current access check", ""), nil
			})
			if !errors.Is(err, errPublicWebDenied) || result.Content != "" || checks != step.wantChecks || fetches != step.wantFetches {
				t.Fatalf("unexpected denial result: %+v, %v, checks=%d fetches=%d", result, err, checks, fetches)
			}
		})
	}
}

// TestFollowPublicWebReadBoundsRedirectChain verifies that an allowed destination cannot exceed the redirect budget.
// TestFollowPublicWebReadBoundsRedirectChain проверяет, что разрешённый адрес не может превысить бюджет перенаправлений.
func TestFollowPublicWebReadBoundsRedirectChain(t *testing.T) {
	target, err := runtimecontract.ParseRuntimeWebReadURL("https://example.com/loop")
	if err != nil {
		t.Fatal(err)
	}
	checks, fetches := 0, 0
	result, err := followPublicWebRead(t.Context(), target, readPublicWebText, func(_ context.Context, _ *url.URL) error {
		checks++
		return nil
	}, func(_ context.Context, address *url.URL) (*http.Response, error) {
		fetches++
		return testWebResponse(address, http.StatusFound, "", "", "/loop"), nil
	})
	if !errors.Is(err, errPublicWebContent) || result.Content != "" ||
		checks != publicWebReadRedirects+1 || fetches != checks {
		t.Fatalf("unexpected redirect budget result: %v, checks=%d fetches=%d", err, checks, fetches)
	}
}

// TestPublicWebTextRejectsUnsupportedResponse checks the maximum bytes after decoding and the supported text boundary.
// TestPublicWebTextRejectsUnsupportedResponse проверяет предел декодированных байтов и допустимый текстовый формат.
func TestPublicWebTextRejectsUnsupportedResponse(t *testing.T) {
	tests := []struct{ name, mediaType, body string }{
		{"unsupported type", "application/octet-stream", "synthetic"},
		{"unsupported charset", "text/html; charset=iso-8859-1", "synthetic"},
		{"invalid encoding", "text/plain", string([]byte{0xff})},
		{"binary marker", "text/plain", "visible\x00binary"},
	}
	for _, step := range tests {
		t.Run(step.name, func(t *testing.T) {
			response := testWebResponse(nil, http.StatusOK, step.mediaType, step.body, "")
			response.ContentLength = -1
			result, err := readPublicWebText(response)
			if !errors.Is(err, errPublicWebContent) || result.Content != "" {
				t.Fatalf("unexpected content result: %v", err)
			}
		})
	}
	for _, length := range []int64{-1, publicWebReadBytes + 1} {
		response := testWebResponse(nil, http.StatusOK, "text/html", strings.Repeat("x", publicWebReadBytes+1), "")
		response.ContentLength = length
		result, err := readPublicWebText(response)
		if !errors.Is(err, errPublicWebSize) || result.Content != "" ||
			safeToolCallResult(runtimecontract.PublicWebReadTool, result, err) != "PUBLIC_WEB_TEXT_TOO_LARGE" {
			t.Fatalf("unexpected oversize result: %v", err)
		}
	}
	if safeToolCallResult(runtimecontract.PublicWebReadTool, publicWebText{Content: "private response"}, nil) != "" ||
		safeToolCallResult(runtimecontract.PublicWebReadTool, publicWebText{}, errPublicWebDenied) != "PUBLIC_WEB_DENIED" {
		t.Fatal("web result was unexpectedly projected into the audit")
	}
}

// testWebResponse builds a synthetic response with the request needed for relative redirects.
// testWebResponse создаёт синтетический ответ с исходным запросом для относительных перенаправлений.
func testWebResponse(target *url.URL, code int, mediaType, body, location string) *http.Response {
	header := make(http.Header)
	if mediaType != "" {
		header.Set("Content-Type", mediaType)
	}
	if location != "" {
		header.Set("Location", location)
	}
	return &http.Response{StatusCode: code, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: &http.Request{URL: target}}
}
