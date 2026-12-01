package integration

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestConfluenceReplyKeepsExactThread qualifies inline readback, mismatched parents and one write on lost receipts.
// TestConfluenceReplyKeepsExactThread проверяет чтение inline-ответа, отказ чужого родителя и одну запись при потере квитанции.
func TestConfluenceReplyKeepsExactThread(t *testing.T) {
	for _, scenario := range []struct {
		name, location, fault string
		wantPosts             int
		unknown               bool
	}{
		{"inline success", "inline", "", 1, false},
		{"wrong page", "footer", "page", 0, false},
		{"wrong comment kind", "footer", "kind", 0, false},
		{"wrong inline thread", "inline", "thread", 1, true},
		{"lost footer reply", "footer", "lost", 1, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			adapter := testAdapter(t)
			credential := testCredential(t, adapter, "synthetic-server-token")
			input := atlassianServerInput(confluenceCommentReply)
			input["location"] = scenario.location
			request := atlassianServerInvocation(t, adapter, confluenceServerDefinition, confluenceCommentReply, input, credential)
			posts := 0
			adapter.providerHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodPost {
					posts++
					if scenario.fault == "lost" {
						return nil, io.ErrUnexpectedEOF
					}
				}
				response := atlassianServerResponse(t, request, r)
				var altered any
				switch {
				case scenario.fault == "thread" && strings.HasSuffix(r.URL.Path, "/commentId"):
					altered = 106
				case scenario.fault == "page" && strings.HasSuffix(r.URL.Path, "/content/103"):
					altered = confluenceServerCommentFixture("103", "107", "<p>Wrong page</p>")
				case scenario.fault == "kind" && strings.HasSuffix(r.URL.Path, "/content/103"):
					comment := confluenceServerCommentFixture("103", "101", "<p>Wrong kind</p>")
					comment["extensions"] = map[string]string{"location": "inline"}
					altered = comment
				}
				if altered != nil {
					_ = response.Body.Close()
					body, _ := json.Marshal(altered)
					response.Body = io.NopCloser(strings.NewReader(string(body)))
				}
				return response, nil
			})}
			_, err := adapter.Execute(t.Context(), request)
			var unknown *UnknownOutcomeError
			if posts != scenario.wantPosts || (err == nil) != (scenario.fault == "") || errors.As(err, &unknown) != scenario.unknown {
				t.Fatalf("reply posts=%d err=%v", posts, err)
			}
		})
	}
}
