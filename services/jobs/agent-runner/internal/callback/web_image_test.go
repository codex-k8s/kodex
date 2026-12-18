package callback

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
)

// TestWebImageBinding permits only the private TLS execution path. It checks the signed scope,
// closed request shape, body ownership, safe error classes and strict response headers.
// TestWebImageBinding допускает только закрытый TLS-канал исполнения. Проверяет полномочия,
// точную форму запроса, ответственность за поток, безопасные ошибки и заголовки ответа.
func TestWebImageBinding(t *testing.T) {
	input := validWarmTurnFixture()
	input.WorkspaceAccess = "workspace-write"
	input.AssistantScope = runtimecontract.AssistantScopeNone
	input.Capabilities = []string{runtimecontract.ArtifactCapability}
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	policy.ManagedWorkspace = true
	policy.Network.WebAccess = runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessAllowlistReadOnly, Rules: []runtimecontract.RuntimeWebAccessRule{
		{DomainPattern: "example.com", Protocol: "HTTPS", Port: 443, HTTPMethods: []string{"GET"}},
	}}
	var err error
	input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
	if err != nil || !runtimecontract.RuntimeWebImageAvailable(input) {
		t.Fatal("web image profile unavailable", err)
	}
	const target = "https://example.com/image.jpg?a=NEVER&b=2"
	const data = "\xff\xd8\xffimage"
	sum := sha256.Sum256([]byte(data))
	digest := hex.EncodeToString(sum[:])
	for _, scenario := range []string{"exact", "absent", "denied", "unsupported", "unexpected", "redirect", "duplicate", "encoding", "bad-digest", "missing", "upper", "oversize", "wrong-media", "chunked", "nil-client", "disabled", "wrong-domain"} {
		t.Run(scenario, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body map[string]any
				if r.Method != http.MethodPost || r.URL.Path != "/v1/executions/"+input.LeaseRef+"/web-image" || r.URL.RawQuery != "" || r.URL.ForceQuery ||
					r.Header.Get("Authorization") != "Bearer synthetic-ticket" || r.Header.Get("X-Kodex-Callback-Method") != "web-image" ||
					r.Header.Get("X-Kodex-Execution-Binding-Digest") != input.ExecutionBindingDigest || r.Header.Get("Accept-Encoding") != "identity" ||
					r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&body) != nil || body["url"] != target || len(body) != 1 {
					t.Error("image request escaped execution binding")
				}
				w.Header().Set("Content-Type", "image/jpeg")
				w.Header().Set("X-Kodex-SHA256", digest)
				switch scenario {
				case "denied":
					http.Error(w, "NEVER", http.StatusForbidden)
					return
				case "unsupported":
					http.Error(w, "NEVER", http.StatusUnprocessableEntity)
					return
				case "unexpected":
					http.Error(w, "NEVER", http.StatusServiceUnavailable)
					return
				case "redirect":
					http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
					return
				case "duplicate":
					w.Header().Add("X-Kodex-SHA256", digest)
				case "encoding":
					w.Header().Set("Content-Encoding", "gzip")
				case "bad-digest":
					w.Header().Set("X-Kodex-SHA256", strings.Repeat("x", 64))
				case "upper":
					w.Header().Set("X-Kodex-SHA256", strings.ToUpper(digest))
				case "missing":
					w.Header().Del("X-Kodex-SHA256")
				case "oversize":
					w.Header().Set("Content-Length", strconv.Itoa(runtimecontract.MaxWebImageBytes+1))
				case "wrong-media":
					w.Header().Set("Content-Type", "image/svg+xml")
				case "chunked":
					w.(http.Flusher).Flush()
				}
				_, _ = io.WriteString(w, data)
			}))
			defer server.Close()
			base, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			client := &Client{http: server.Client(), base: base, files: filetransfer.NewClient(server.Client().Transport.(*http.Transport)), token: "synthetic-ticket"}
			defer client.Close()
			value, raw := input, target
			expectedCalls := int32(1)
			switch scenario {
			case "absent":
				raw = ""
				expectedCalls = 0
			case "disabled":
				value.Capabilities = nil
				expectedCalls = 0
			case "nil-client":
				client.files = nil
				expectedCalls = 0
			case "wrong-domain":
				raw = "https://other.invalid/image.jpg"
				expectedCalls = 0
			}
			image, err := client.OpenWebImage(t.Context(), value, raw)
			if calls.Load() != expectedCalls {
				t.Fatal("invalid number of controller calls", calls.Load())
			}
			if scenario == "exact" {
				if err != nil || image.MediaType != "image/jpeg" || image.Digest != digest || image.Size != int64(len(data)) {
					t.Fatal("unexpected image descriptor", err)
				}
				got, readErr := io.ReadAll(image.Body)
				if image.Body.Close() != nil || readErr != nil || string(got) != data {
					t.Fatal("incorrect image stream")
				}
			} else if err == nil || image.Body != nil || strings.Contains(err.Error(), "NEVER") || scenario == "denied" && !errors.Is(err, filetransfer.ErrImageDenied) || scenario == "unsupported" && !errors.Is(err, filetransfer.ErrImageFormat) {
				t.Fatal("untrusted response exposed data")
			}
		})
	}
}
