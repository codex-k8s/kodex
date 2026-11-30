package integration

import (
	"errors"
	"io"
	"net/http"
	"testing"
)

// TestConfluenceInlineSelectionRejectsAmbiguity covers exact text, hidden macro content and persisted marker identity.
// TestConfluenceInlineSelectionRejectsAmbiguity проверяет точный текст, содержимое макросов и сохранённый маркер.
func TestConfluenceInlineSelectionRejectsAmbiguity(t *testing.T) {
	for _, test := range []struct {
		name, body, quote, marker string
		want                      bool
	}{
		{"plain", "<p>Use A &amp; B now.</p>", "A & B", "", true},
		{"duplicate", "<p>same words</p><p>same words</p>", "same words", "", false},
		{"split", "<p>same <strong>words</strong></p>", "same words", "", false},
		{"macro", "<ac:structured-macro><p>same words</p></ac:structured-macro>", "same words", "", false},
		{"malformed", "<p>same words</li>", "same words", "", false},
		{"marked", `<p><ac:inline-comment-marker ac:ref="fixture">same words</ac:inline-comment-marker></p>`, "same words", "fixture", true},
		{"wrong marker", `<p><ac:inline-comment-marker ac:ref="another">same words</ac:inline-comment-marker></p>`, "same words", "fixture", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if actual := confluenceInlineSelection(test.body, test.quote, test.marker); actual != test.want {
				t.Fatalf("selection validation = %t, want %t", actual, test.want)
			}
		})
	}
}

// TestConfluenceInlineWriteRejectsStaleVersionAndDoesNotReplay verifies no POST on stale input and one POST on lost acknowledgment.
// TestConfluenceInlineWriteRejectsStaleVersionAndDoesNotReplay проверяет отсутствие POST при устаревшей версии и одну попытку при потерянном подтверждении.
func TestConfluenceInlineWriteRejectsStaleVersionAndDoesNotReplay(t *testing.T) {
	for _, stale := range []bool{true, false} {
		adapter := testAdapter(t)
		credential := testCredential(t, adapter, "synthetic-server-token")
		input := atlassianServerInput(confluenceInlineCreate)
		if stale {
			input["expected_version"] = 1
		}
		request := atlassianServerInvocation(t, adapter, confluenceServerDefinition, confluenceInlineCreate, input, credential)
		writes := 0
		adapter.providerHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPost {
				writes++
				return nil, io.ErrUnexpectedEOF
			}
			return atlassianServerResponse(t, request, r), nil
		})}
		_, err := adapter.Execute(t.Context(), request)
		var unknown *UnknownOutcomeError
		if err == nil || stale && (writes != 0 || errors.As(err, &unknown)) || !stale && (writes != 1 || !errors.As(err, &unknown)) {
			t.Fatalf("stale=%t writes=%d result=%v", stale, writes, err)
		}
	}
}
