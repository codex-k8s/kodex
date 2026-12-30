package integration

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// TestGitHubReviewLargeIdentifierRoundtrip preserves a review ID above signed 32-bit range, full body/state/commit and effect reference across create/read/list fixture operations.
// RU: TestGitHubReviewLargeIdentifierRoundtrip сохраняет review ID выше signed 32-bit диапазона, полный body/state/commit и effect reference при create/read/list операциях оснастки.
func TestGitHubReviewLargeIdentifierRoundtrip(t *testing.T) {
	for _, operation := range []string{"github.pull_request.review.create", "github.pull_request.review.read", "github.pull_request.review.list"} {
		t.Run(operation, func(t *testing.T) {
			adapter := testAdapter(t)
			credential := testCredential(t, adapter, "fixture-token")
			input := map[string]any{"pull_request_number": 1799}
			expectedMethod, expectedPath := "GET", "/repos/acme/repo/pulls/1799/reviews"
			if strings.HasSuffix(operation, "create") {
				input["event"] = "COMMENT"
				input["sha"] = strings.Repeat("a", 40)
				expectedMethod = "POST"
			}
			if strings.HasSuffix(operation, "read") {
				input["review_id"] = int64(5436151248)
				expectedPath += "/5436151248"
			}
			body := strings.Repeat("a", 1800)
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != expectedMethod || r.URL.Path != expectedPath {
					t.Error("review method or exact resource changed")
				}
				w.Header().Set("Content-Type", "application/json")
				review := fmt.Sprintf(`{"id":5436151248,"body":"%s","state":"COMMENTED","commit_id":"%s"}`, body, strings.Repeat("a", 40))
				if strings.HasSuffix(operation, "list") {
					review = "[" + review + "]"
				}
				_, _ = io.WriteString(w, review)
			}))
			defer server.Close()
			adapter.githubBaseURL = mustParseURL(t, server.URL+"/")
			adapter.githubHTTPClient = server.Client()
			request := invocationRequest(t, adapter.definitions["github"], operation, input, credential)
			result, err := adapter.Execute(t.Context(), request)
			if err != nil || calls != 1 {
				t.Fatalf("review result err=%v calls=%d", err, calls)
			}
			var review githubReviewView
			if strings.HasSuffix(operation, "list") {
				var page struct {
					Items string `json:"items"`
					Count int    `json:"count"`
				}
				var reviews []githubReviewView
				if json.Unmarshal([]byte(result.Summary), &page) != nil || page.Count != 1 || json.Unmarshal([]byte(page.Items), &reviews) != nil || len(reviews) != 1 {
					t.Fatal("review list projection changed")
				}
				review = reviews[0]
			} else if json.Unmarshal([]byte(result.Summary), &review) != nil {
				t.Fatal("invalid review projection")
			}
			if review.ID != 5436151248 || review.Body != body || review.State != "COMMENTED" || review.CommitID != strings.Repeat("a", 40) || result.Receipt.ResponseDigest == "" {
				t.Fatal("review identity or receipt lost")
			}
			if !strings.HasSuffix(operation, "list") && result.Receipt.ProviderEffectRef != "github-review:5436151248" {
				t.Fatal("provider effect identity changed")
			}
		})
	}
}

// TestGitHubReviewUnsafeIdentifierRemainsUnknownWithoutRetry injects a mutation reply ID outside the safe output-number range and requires one POST with UNKNOWN response_validation, not retry or false success.
// RU: TestGitHubReviewUnsafeIdentifierRemainsUnknownWithoutRetry подставляет mutation reply ID вне безопасного числового диапазона и требует один POST с UNKNOWN response_validation вместо повтора либо ложного успеха.
func TestGitHubReviewUnsafeIdentifierRemainsUnknownWithoutRetry(t *testing.T) {
	adapter := testAdapter(t)
	credential := testCredential(t, adapter, "fixture-token")
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "POST" {
			t.Error("unexpected recovery request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":9007199254740992,"body":"","state":"COMMENTED","commit_id":"abc"}`)
	}))
	defer server.Close()
	adapter.githubBaseURL = mustParseURL(t, server.URL+"/")
	adapter.githubHTTPClient = server.Client()
	request := invocationRequest(t, adapter.definitions["github"], "github.pull_request.review.create", map[string]any{"pull_request_number": 1799, "sha": "abc", "event": "COMMENT"}, credential)
	_, err := adapter.Execute(t.Context(), request)
	var unknown *UnknownOutcomeError
	if !errors.As(err, &unknown) || unknown.stage != "response_validation" || calls != 1 {
		t.Fatalf("unsafe response changed boundary err=%v calls=%d", err, calls)
	}
}

// TestGitHubReviewLinks exercises scoped review operations with the native SDK and in-memory transport.
// It binds the URL to the exact review and never retries a write or discloses a partial page.
// TestGitHubReviewLinks проводит операции рецензирования через SDK и транспорт в памяти.
// Сверяет ссылку с точной рецензией, исключает повтор записи и выдачу неполной страницы.
func TestGitHubReviewLinks(t *testing.T) {
	url := "https://github.com/acme/repo/pull/3#pullrequestreview-5708140672"
	body := strings.Repeat("Проверено. ", 180)
	for _, action := range []string{"create", "read", "list"} {
		t.Run(action, func(t *testing.T) {
			fixture := pdlcGitHub{t: t, head: strings.Repeat("a", 40), push: true}
			input := map[string]any{"pull_request_number": 3}
			method, path := "GET", "/repos/acme/repo/pulls/3/reviews"
			switch action {
			case "create":
				input["event"], input["sha"], input["body"] = "COMMENT", fixture.head, body
				method = "POST"
			case "read":
				input["review_id"] = int64(5708140672)
				path += "/5708140672"
			}
			adapter, request := fixture.session("reviewer", "github.pull_request.review."+action, input)
			if action == "create" {
				request.ApprovalPolicy = "HUMAN_SCOPED"
			}
			link, calls := url, 0
			observedBody, observedState, observedHead := body, "COMMENTED", fixture.head
			adapter.githubHTTPClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != path {
					return fixture.serve(r)
				}
				calls++
				if r.Method != method || r.URL.Scheme != "https" || r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer fixture-reviewer" {
					t.Fatal("unexpected review request")
				}
				result := map[string]any{"id": int64(5708140672), "state": observedState, "body": observedBody, "commit_id": observedHead, "html_url": link, "url": "https://api.github.com/reviews/other"}
				var reply any = result
				if action == "list" {
					reply = []any{map[string]any{"id": 7, "state": "COMMENTED", "body": "First", "commit_id": fixture.head, "html_url": "https://github.com/acme/repo/pull/3#pullrequestreview-7"}, result}
				}
				raw, err := json.Marshal(reply)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{Request: r, StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
			})
			if action == "create" {
				unapproved := request
				unapproved.ApprovalPolicy = "NONE"
				if _, err := adapter.Execute(t.Context(), unapproved); err == nil || calls != 0 {
					t.Fatal("unapproved write reached GitHub")
				}
				for _, field := range []*string{&observedBody, &observedState, &observedHead} {
					original := *field
					*field = "changed"
					calls = 0
					result, err := adapter.Execute(t.Context(), request)
					if calls != 1 || !IsUnknownOutcome(err) || result.Summary != "" || result.Receipt.ProviderEffectRef != "" {
						t.Fatal("changed review confirmed or retried", err)
					}
					*field = original
				}
			}
			for _, bad := range []string{"", url + "?token=unexpected", strings.Replace(url, "https:", "http:", 1), strings.Replace(url, "github.com", "github.com.example.org", 1), strings.Replace(url, "github.com", "other@github.com", 1), strings.Replace(url, "repo/", "other/", 1), strings.Replace(url, "pull/3", "pull/4", 1), url + "0", strings.Replace(url, "3#", "%33#", 1)} {
				link, calls = bad, 0
				result, err := adapter.Execute(t.Context(), request)
				var unknown *UnknownOutcomeError
				var safe *SafeError
				if calls != 1 || result.Summary != "" || result.Receipt.ProviderEffectRef != "" ||
					action == "create" && (!errors.As(err, &unknown) || unknown.stage != "response_validation") ||
					action != "create" && (!errors.As(err, &safe) || safe.Code != "INTEGRATION_RESPONSE_INVALID") {
					t.Fatalf("invalid review response: calls=%d err=%v", calls, err)
				}
			}
			for _, historical := range []bool{false, true} {
				link, calls = url, 0
				wantURL := url
				if historical {
					previous, ok := integrationpackage.ResolveShippedRevision(adapter.definitions["github"], "6.5.0", "6a404eba08a820759d68b67e44eef1a3750743f6505491428b56e5d979340545")
					if !ok {
						t.Fatal("missing historical GitHub contract")
					}
					raw, err := json.Marshal(previous)
					if err != nil {
						t.Fatal(err)
					}
					request.DefinitionPackage, request.DefinitionVersion, request.DefinitionDigest = raw, previous.Metadata.Version, previous.Digest
					wantURL = ""
				}
				result, err := adapter.Execute(t.Context(), request)
				if err != nil || calls != 1 || result.Receipt.ResponseDigest != fmt.Sprintf("%x", sha256.Sum256([]byte(result.Summary))) {
					t.Fatalf("review receipt lost: historical=%t calls=%d err=%v", historical, calls, err)
				}
				var got githubReviewView
				if action == "list" {
					var page struct {
						Items  string `json:"items"`
						Number int    `json:"pull_request_number"`
						Count  int    `json:"count"`
					}
					var items []githubReviewView
					if json.Unmarshal([]byte(result.Summary), &page) != nil || page.Count != 2 || json.Unmarshal([]byte(page.Items), &items) != nil || len(items) != 2 ||
						!historical && page.Number != 3 || historical && page.Number != 0 {
						t.Fatal("review page lost identity")
					}
					got = items[1]
				} else if json.Unmarshal([]byte(result.Summary), &got) != nil || result.Receipt.ProviderEffectRef != "github-review:5708140672" {
					t.Fatal("invalid review receipt")
				}
				if got.ID != 5708140672 || got.Body != body || got.State != "COMMENTED" || got.CommitID != fixture.head || got.URL != wantURL || historical && strings.Contains(result.Summary, "url") {
					t.Fatal("review projection changed")
				}
			}
		})
	}
}
