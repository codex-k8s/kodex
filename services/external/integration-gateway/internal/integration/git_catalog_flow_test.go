package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/credentialfs"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/external/integration-gateway/internal/integrationfixture"
	"google.golang.org/protobuf/proto"
)

// TestGitCatalogFlowGateway accepts only disposable owner claims over private pipes. Git objects,
// credential projections and both TLS peers live in this process for one complete installation.
// TestGitCatalogFlowGateway принимает по закрытым каналам только одноразовые задания владельца.
// Git-объекты, проекция реквизитов и оба сервера TLS существуют в процессе для одной установки.
func TestGitCatalogFlowGateway(t *testing.T) {
	visibility := os.Getenv("KODEX_TEST_GIT_CATALOG_VISIBILITY")
	if visibility != "private" && visibility != "public" {
		t.Skip("requires TestGitCatalogFlowComponent")
	}
	adapter := testAdapter(t)
	pkg := adapter.definitions["synthetic"]
	read, ok := pkg.Capability("synthetic.journal.read")
	if !ok {
		t.Fatal("missing journal operation")
	}
	files := map[string][]byte{}
	var entries []integrationpackage.CatalogEntry
	for _, path := range []string{"previous.json", "integration.json"} {
		if path == "integration.json" {
			pkg.Metadata.Version = "3.1.2"
			pkg.Spec.Capabilities = []integrationpackage.Capability{read}
		}
		raw, err := json.Marshal(pkg)
		if err != nil {
			t.Fatal(err)
		}
		files[path] = raw
		digest := sha256.Sum256(raw)
		entries = append(entries, integrationpackage.CatalogEntry{Key: pkg.Metadata.Key, Version: pkg.Metadata.Version, Path: path, SHA256: hex.EncodeToString(digest[:])})
	}
	index, err := json.Marshal(map[string]any{"schema": integrationpackage.CatalogSchema, "entries": entries})
	if err != nil {
		t.Fatal(err)
	}
	files[integrationpackage.CatalogPath] = index
	server, commit, status, reads := selectedCatalogProvider(t, visibility == "private", files)
	adapter.githubBaseURL, adapter.githubHTTPClient = mustParseURL(t, server.URL+"/"), server.Client()
	journal := integrationfixture.NewHandler(integrationfixture.NewStore())
	journal.SetReady(true)
	var calls atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/journals/reviewed-git" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected journal request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls.Add(1)
		journal.ServeHTTP(w, r)
	}))
	defer target.Close()
	adapter.syntheticBaseURL, adapter.syntheticClient = mustParseURL(t, target.URL), target.Client()
	decoder, encoder := json.NewDecoder(io.LimitReader(os.Stdin, 8<<20)), json.NewEncoder(os.Stdout)
	if err := encoder.Encode(commit); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"discover", "select", "index", "manifest", "health", "offline", "invoke"} {
		var wire []byte
		if err := decoder.Decode(&wire); err != nil || len(wire) == 0 {
			t.Fatal("missing claim at " + stage)
		}
		const denied = cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_ACCESS_DENIED
		var response any
		switch stage {
		case "discover", "select", "health":
			var claim cp.IntegrationConnectionTestClaim
			if proto.Unmarshal(wire, &claim) != nil {
				t.Fatal("invalid health claim")
			}
			request := RequestFromTest(&claim)
			if stage == "health" {
				if request.DefinitionKey != "synthetic" || request.Credential != nil {
					t.Fatal("invalid journal credential")
				}
				if _, err := adapter.Test(t.Context(), request); err != nil || calls.Load() != 1 {
					t.Fatalf("journal health: %v", err)
				}
				response = true
				break
			}
			if stage == "discover" {
				if request.Credential == nil {
					t.Fatal("missing service credential")
				}
				key, ok := strings.CutPrefix(request.Credential.SecretRef, exactCredentialSecretPrefix)
				root := t.TempDir()
				if !ok || !filepath.IsLocal(key) || key != filepath.Base(key) || os.WriteFile(filepath.Join(root, key), []byte("source-fixture-token"), 0o440) != nil {
					t.Fatal("invalid test credential projection")
				}
				adapter.credentials, err = credentialfs.New(root)
				if err != nil {
					t.Fatal(err)
				}
			}
			_, observation, err := adapter.TestSharedGitHubConnection(t.Context(), request)
			if err != nil {
				t.Fatalf("GitHub %s: %v", stage, err)
			}
			response = observation
		case "index", "manifest", "offline":
			var work cp.ManagedConfigurationSourceWork
			if proto.Unmarshal(wire, &work) != nil || work.RefName != commit || work.RepositoryRef != "acme/repo" {
				t.Fatal("invalid source pins")
			}
			if stage == "offline" {
				status.Store(http.StatusForbidden)
			}
			result, err := adapter.ReadConfigurationSource(t.Context(), &work)
			if stage == "offline" {
				if err == nil || ConfigurationSourceFailure(err) != denied || len(result.Content) != 0 || reads.Load() != 2 {
					t.Fatal("source access was not revoked")
				}
				response = ConfigurationSourceFailure(err)
				break
			}
			if err != nil || result.CommitSHA != commit || string(result.Content) != string(files[work.Path]) {
				t.Fatalf("read %s: %v", stage, err)
			}
			response = result
		case "invoke":
			var claim cp.IntegrationInvocationClaim
			if proto.Unmarshal(wire, &claim) != nil || claim.GetOperation() != "synthetic.journal.read" || claim.GetCredentialRevision() != nil {
				t.Fatal("invalid invocation scope")
			}
			result, err := adapter.Execute(t.Context(), RequestFromInvocation(&claim))
			if err != nil || calls.Load() != 2 || reads.Load() != 2 || status.Load() != http.StatusForbidden {
				t.Fatalf("offline journal execution: %v", err)
			}
			response = result
		}
		if err := encoder.Encode(response); err != nil {
			t.Fatal(err)
		}
	}
}
