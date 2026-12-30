package integration

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/external/integration-gateway/internal/integrationfixture"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestConfigurationSourceSelectedCatalog uses the current shared GitHub scope and two isolated TLS
// services to verify a pinned index, an executable read-only revision and loss of source access.
// TestConfigurationSourceSelectedCatalog использует актуальную область общего подключения GitHub и два
// изолированных сервиса TLS для проверки индекса, версии только для чтения и отзыва доступа к источнику.
func TestConfigurationSourceSelectedCatalog(t *testing.T) {
	for _, visibility := range []string{"private", "public"} {
		t.Run(visibility, func(t *testing.T) {
			adapter := testAdapter(t)
			work := sourceWorkFixture(t, adapter, "github")
			def := adapter.definitions["github"]
			work.DefinitionVersion, work.DefinitionDigest = def.Metadata.Version, def.Digest
			work.DefinitionPackage, _ = json.Marshal(def)
			work.PublicConfiguration, _ = structpb.NewStruct(map[string]any{
				"scope_kind": "SELECTED", "service_identity": "synthetic-service", "repositories": `[{"id":17,"full_name":"acme/repo"}]`})
			work.Kind = cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_INTEGRATION_DEFINITION
			work.Path = integrationpackage.CatalogPath
			current := adapter.definitions["synthetic"]
			read, ok := current.Capability("synthetic.journal.read")
			if !ok {
				t.Fatal("synthetic read capability missing")
			}
			current.Metadata.Version = "3.1.2"
			current.Spec.Capabilities = []integrationpackage.Capability{read}
			manifest, _ := json.Marshal(current)
			digest := sha256.Sum256(manifest)
			entry := integrationpackage.CatalogEntry{Key: current.Metadata.Key, Version: current.Metadata.Version, Path: "package.json", SHA256: hex.EncodeToString(digest[:])}
			index, _ := json.Marshal(map[string]any{"schema": integrationpackage.CatalogSchema, "entries": []integrationpackage.CatalogEntry{entry}})
			server, commit, status, reads := selectedCatalogProvider(t, visibility == "private", map[string][]byte{work.Path: index, entry.Path: manifest})
			work.RefName = commit
			adapter.githubBaseURL, adapter.githubHTTPClient = mustParseURL(t, server.URL+"/"), server.Client()
			catalog, err := adapter.ReadConfigurationSource(t.Context(), work)
			if err != nil || catalog.CommitSHA != work.RefName {
				t.Fatalf("read catalog: %v", err)
			}
			entries, err := integrationpackage.ParseCatalog(catalog.Content)
			if err != nil || len(entries) != 1 || entries[0] != entry {
				t.Fatalf("verify catalog: %v", err)
			}
			work.Path = entries[0].Path
			result, err := adapter.ReadConfigurationSource(t.Context(), work)
			if err != nil || result.ContentSHA256 != entry.SHA256 || result.CommitSHA != catalog.CommitSHA || reads.Load() != 2 {
				t.Fatalf("read pinned package: %v", err)
			}
			pkg, _, err := integrationpackage.NormalizeManagedRevision(result.Content, integrationpackage.OriginGit, adapter.definitions)
			if err != nil || pkg.Metadata.Key != entry.Key || pkg.Metadata.Version != entry.Version {
				t.Fatalf("normalize selected package: %v", err)
			}
			journal := integrationfixture.NewHandler(integrationfixture.NewStore())
			journal.SetReady(true)
			target := httptest.NewTLSServer(journal)
			defer target.Close()
			adapter.syntheticBaseURL, adapter.syntheticClient = mustParseURL(t, target.URL), target.Client()
			for code, expected := range map[int32]cp.ManagedConfigurationSourceFailure{
				http.StatusUnauthorized: cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_CREDENTIAL_REJECTED,
				http.StatusForbidden:    cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_ACCESS_DENIED,
				http.StatusNotFound:     cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_NOT_FOUND,
				http.StatusBadGateway:   cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_UNAVAILABLE,
				http.StatusOK:           cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_ACCESS_DENIED,
			} {
				status.Store(code)
				denied, err := adapter.ReadConfigurationSource(t.Context(), work)
				if err == nil || len(denied.Content) != 0 || reads.Load() != 2 || ConfigurationSourceFailure(err) != expected {
					t.Errorf("revoked source, status %d: got %v, want %v", code, ConfigurationSourceFailure(err), expected)
				}
			}
			response, err := adapter.Execute(t.Context(), invocationRequest(t, pkg, read.Key, map[string]any{}, nil))
			if err != nil || response.Summary != `{"count":0,"journal":"main"}` {
				t.Fatalf("execute installed package with source disabled: %v", err)
			}
		})
	}
}

// selectedCatalogProvider exposes only authenticated metadata and exact immutable blobs on loopback.
// Status 200 with no membership models revocation without failure of the account itself.
// selectedCatalogProvider открывает на локальном адресе только защищённые метаданные и неизменяемые файлы.
// Ответ 200 без членства моделирует отзыв доступа к репозиторию при действующей учётной записи.
func selectedCatalogProvider(t *testing.T, private bool, files map[string][]byte) (*httptest.Server, string, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var status, reads atomic.Int32
	repoDir := t.TempDir()
	gitFixtureRun(t, repoDir, nil, "init", "--bare", "--quiet")
	var treeInput strings.Builder
	blobs := map[string][]byte{}
	var entries []map[string]any
	for name, content := range files {
		sha := gitFixtureRun(t, repoDir, content, "hash-object", "-w", "--stdin")
		fmt.Fprintf(&treeInput, "100644 blob %s\t%s\n", sha, name)
		entries = append(entries, map[string]any{"path": name, "mode": "100644", "type": "blob", "sha": sha, "size": len(content)})
		blobs["/repos/acme/repo/git/blobs/"+sha] = []byte(gitFixtureRun(t, repoDir, nil, "cat-file", "blob", sha))
	}
	tree := gitFixtureRun(t, repoDir, []byte(treeInput.String()), "mktree")
	commit := gitFixtureRun(t, repoDir, nil, "commit-tree", tree, "-m", "Catalog fixture")
	repo := map[string]any{"id": 17, "private": private, "name": "repo", "full_name": "acme/repo", "owner": map[string]any{"id": 8, "login": "acme", "type": "Organization"}, "permissions": map[string]bool{"pull": true}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer source-fixture-token" {
			t.Error("unexpected source method or authorization")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		write := json.NewEncoder(w)
		switch r.URL.Path {
		case "/user":
			if code := status.Load(); code >= 400 {
				w.WriteHeader(int(code))
				_, _ = w.Write([]byte(`{"message":"fixture denied"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":7,"login":"synthetic-service"}`))
		case "/user/repos":
			if status.Load() == http.StatusOK {
				_, _ = w.Write([]byte("[]"))
				return
			}
			_ = write.Encode([]any{repo})
		case "/repos/acme/repo":
			_ = write.Encode(repo)
		case "/repos/acme/repo/commits/" + commit:
			_, _ = w.Write([]byte(commit))
		case "/repos/acme/repo/git/commits/" + commit:
			_ = write.Encode(map[string]any{"sha": commit, "tree": map[string]string{"sha": tree}})
		case "/repos/acme/repo/git/trees/" + tree:
			_ = write.Encode(map[string]any{"sha": tree, "tree": entries})
		default:
			content, ok := blobs[r.URL.Path]
			if !ok {
				t.Error("source read outside selected repository or commit")
				http.NotFound(w, r)
				return
			}
			reads.Add(1)
			_ = write.Encode(map[string]any{"sha": strings.TrimPrefix(r.URL.Path, "/repos/acme/repo/git/blobs/"), "encoding": "base64", "size": len(content), "content": base64.StdEncoding.EncodeToString(content)})
		}
	}))
	t.Cleanup(server.Close)
	return server, commit, &status, &reads
}

// TestConfigurationSourcePermissionFailures keeps a temporary credential projection and an
// exhausted rate limit retryable while rejecting unusable credentials and invalid provider data.
// TestConfigurationSourcePermissionFailures отличает ожидание реквизитов и временный лимит
// запросов от окончательного отказа в доступе и повреждённого ответа поставщика.
func TestConfigurationSourcePermissionFailures(t *testing.T) {
	for _, test := range []struct {
		failure SafeError
		want    cp.ManagedConfigurationSourceFailure
	}{
		{SafeError{Code: "INTEGRATION_CREDENTIAL_UNAVAILABLE", Transient: true}, cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_UNAVAILABLE},
		{SafeError{Code: "INTEGRATION_RATE_LIMITED", ProviderHTTPStatus: http.StatusForbidden}, cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_UNAVAILABLE},
		{SafeError{Code: "INTEGRATION_CREDENTIAL_UNAVAILABLE"}, cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_CREDENTIAL_REJECTED},
		{SafeError{Code: "INTEGRATION_RESPONSE_INVALID"}, cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_RESPONSE_INVALID},
	} {
		if got := ConfigurationSourceFailure(sourcePermissionFailure(&test.failure)); got != test.want {
			t.Errorf("source failure for %s: got %v, want %v", test.failure.Code, got, test.want)
		}
	}
}

// TestConfigurationSourceGitHubRateLimit checks that throttling during a file read remains
// retryable by the owner while a plain 403 stops the attempt without exposing any content.
// TestConfigurationSourceGitHubRateLimit проверяет, что после ограничения частоты при чтении
// файла владелец может повторить запрос, а обычный запрет завершает попытку без выдачи данных.
func TestConfigurationSourceGitHubRateLimit(t *testing.T) {
	adapter := testAdapter(t)
	for _, test := range []struct {
		header, value string
		want          cp.ManagedConfigurationSourceFailure
	}{
		{"X-RateLimit-Remaining", "0", cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_UNAVAILABLE},
		{"Retry-After", "90", cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_UNAVAILABLE},
		{"X-RateLimit-Remaining", "7", cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_ACCESS_DENIED},
	} {
		var calls atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.Header().Set(test.header, test.value)
			http.Error(w, "file unavailable", http.StatusForbidden)
		}))
		adapter.githubBaseURL, adapter.githubHTTPClient = mustParseURL(t, server.URL+"/"), server.Client()
		reader := configurationSourceReader{adapter: adapter, credential: []byte("fixture")}
		result, err := reader.readGitHub(t.Context(), map[string]string{"owner": "acme", "repository": "repo"}, &cp.ManagedConfigurationSourceWork{RefName: strings.Repeat("a", 40)})
		server.Close()
		if err == nil || ConfigurationSourceFailure(err) != test.want || calls.Load() != 1 || len(result.Content) != 0 {
			t.Errorf("GitHub source %s=%s: got %v after %d requests, want %v", test.header, test.value, ConfigurationSourceFailure(err), calls.Load(), test.want)
		}
	}
}
