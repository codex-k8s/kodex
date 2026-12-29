package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// gitSourceBody provides synthetic Git source intent with a connection-version pin, exact
// repository ref, path and YAML format for local HTTP tests.
// gitSourceBody задаёт синтетическое намерение Git source с версией подключения, точными
// repository ref, путём и форматом YAML для локальных HTTP-тестов.
const gitSourceBody = `{"connectionRef":"conn_fixture01","expectedConnectionVersion":7,"repositoryRef":"owner/repository","refName":"refs/heads/main","path":"kodex/source.yaml","contentFormat":"YAML"}`

// gitSourceFixture builds a Git-managed configuration with versioned queued source metadata and
// source editability flags for role images.
// gitSourceFixture создаёт конфигурацию под управлением Git с версионированными метаданными
// ожидающего источника и признаками редактирования исходника образа роли.
func gitSourceFixture(kind cp.ManagedConfigurationKind) *cp.ManagedConfigurationSet {
	configuration, revision := managedFixture()
	configuration.Kind = kind
	if kind == cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_ROLE_IMAGE {
		configuration.SourceEditable = proto.Bool(true)
		revision.SourceAvailable = proto.Bool(true)
	}
	configuration.Version = 4
	configuration.ManagedBy = cp.ManagedConfigurationOwner_MANAGED_CONFIGURATION_OWNER_GIT
	configuration.Source = "mcsrc_fixture01"
	configuration.CurrentRevision = revision
	configuration.GitSource = &cp.ManagedConfigurationGitSource{Ref: configuration.Source, Version: 2, Generation: 3, ConnectionRef: "conn_fixture01", ProviderKey: "github", RepositoryRef: "owner/repository", RefName: "refs/heads/main", Path: "kodex/source.yaml", State: cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_QUEUED}
	return configuration
}

// gitSourceHandler wires generated query and command clients to the shared catalog recorder for
// Git-source HTTP tests.
// gitSourceHandler связывает generated query- и command-клиенты с общей заглушкой записи запросов
// каталога для HTTP-тестов Git source.
func gitSourceHandler(client *catalogRPCRecorder) http.Handler {
	return generated.Handler(&Server{control: &controlplaneclient.Client{Query: cp.NewPlatformQueryServiceClient(client), Command: cp.NewPlatformCommandServiceClient(client)}})
}

// gitSourceRoute describes one configure or refresh route, its managed kind, synthetic input and
// typed protobuf response constructor.
// gitSourceRoute описывает один маршрут настройки либо обновления, вид конфигурации, синтетический
// ввод и конструктор типизированного protobuf-ответа.
type gitSourceRoute struct {
	path, method, body string
	kind               cp.ManagedConfigurationKind
	response           func(*cp.ManagedConfigurationSet) proto.Message
}

// gitSourceRoutes enumerates dedicated configure and refresh RPC cases for role-image and
// integration-definition Git sources.
// gitSourceRoutes перечисляет отдельные RPC настройки и обновления Git sources для образов роли и
// определений интеграций.
func gitSourceRoutes() []gitSourceRoute {
	return []gitSourceRoute{
		{"role-image", "ConfigureRoleImageGitSource", gitSourceBody, cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_ROLE_IMAGE, func(c *cp.ManagedConfigurationSet) proto.Message {
			return &cp.ConfigureRoleImageGitSourceResponse{Configuration: c}
		}},
		{"role-image", "RefreshRoleImageGitSource", "", cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_ROLE_IMAGE, func(c *cp.ManagedConfigurationSet) proto.Message {
			return &cp.RefreshRoleImageGitSourceResponse{Configuration: c}
		}},
		{"integration-definition", "ConfigureIntegrationDefinitionGitSource", gitSourceBody, cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_INTEGRATION_DEFINITION, func(c *cp.ManagedConfigurationSet) proto.Message {
			return &cp.ConfigureIntegrationDefinitionGitSourceResponse{Configuration: c}
		}},
		{"integration-definition", "RefreshIntegrationDefinitionGitSource", "", cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_INTEGRATION_DEFINITION, func(c *cp.ManagedConfigurationSet) proto.Message {
			return &cp.RefreshIntegrationDefinitionGitSourceResponse{Configuration: c}
		}},
	}
}

// url builds the configuration Git-source route, appending the refresh suffix for cases without a
// configure body.
// url собирает маршрут Git source конфигурации и добавляет суффикс refresh для сценариев без тела
// настройки.
func (value gitSourceRoute) url() string {
	result := "/api/v1/" + value.path + "-configurations/mcfg_fixture01/git-source"
	if value.body == "" {
		result += "/refresh"
	}
	return result
}

// TestGitSourceCommandsPreserveExactIntentAndSafeMetadata checks dedicated command mapping,
// separate version pins and idempotency with safe queued receipts, ETags and no private source
// content.
// TestGitSourceCommandsPreserveExactIntentAndSafeMetadata проверяет отдельные команды, независимые
// версии и идемпотентность с безопасными квитанциями QUEUED, ETag и отсутствием внутреннего
// содержимого источника.
func TestGitSourceCommandsPreserveExactIntentAndSafeMetadata(t *testing.T) {
	for _, route := range gitSourceRoutes() {
		t.Run(route.method, func(t *testing.T) {
			client := &catalogRPCRecorder{response: route.response(gitSourceFixture(route.kind))}
			w := httptest.NewRecorder()
			gitSourceHandler(client).ServeHTTP(w, managedTestRequest("POST", route.url(), route.body))
			if w.Code != 200 || !strings.HasSuffix(client.method, "/"+route.method) {
				t.Fatalf("command mapping failed: %d", w.Code)
			}
			request := client.request.(interface {
				GetConfigurationRef() string
				GetMutation() *cp.MutationContext
			})
			if request.GetConfigurationRef() != "mcfg_fixture01" || request.GetMutation().GetExpectedVersion() != 3 || request.GetMutation().GetIdempotencyKey() != "managed-fixture-01" {
				t.Fatal("configuration OCC or idempotency lost")
			}
			if route.body != "" {
				input := client.request.(interface {
					GetSource() *cp.ManagedConfigurationGitSourceInput
				}).GetSource()
				if input.ConnectionRef != "conn_fixture01" || input.ExpectedConnectionVersion != 7 || input.RepositoryRef != "owner/repository" || input.RefName != "refs/heads/main" || input.Path != "kodex/source.yaml" || input.ContentFormat != "YAML" {
					t.Fatal("source intent changed")
				}
			}
			var result generated.ManagedConfigurationSummary
			if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.GitSource == nil || result.GitSource.Generation != 3 || result.GitSource.State != "QUEUED" || result.GitSource.FailureCode != nil || w.Header().Get("ETag") != "\"4\"" || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("safe source receipt lost")
			}
			for _, forbidden := range []string{"TYPE_остается", `"content":`, "credential", "workRef", "lease", "definitionPackage"} {
				if strings.Contains(w.Body.String(), forbidden) {
					t.Fatal("private source content leaked")
				}
			}
		})
	}
}

// TestGitSourceCommandsRejectInvalidInputBeforeRPC checks mutation headers, safe connection
// versions, repository/ref/path syntax, content formats and unknown credential fields before RPC.
// TestGitSourceCommandsRejectInvalidInputBeforeRPC проверяет заголовки изменения, безопасные
// версии подключения, синтаксис repository/ref/path, форматы содержимого и неизвестные поля
// учётных данных до RPC.
func TestGitSourceCommandsRejectInvalidInputBeforeRPC(t *testing.T) {
	for _, route := range gitSourceRoutes() {
		for _, header := range []string{"If-Match", "Idempotency-Key"} {
			client := &catalogRPCRecorder{}
			r := managedTestRequest("POST", route.url(), route.body)
			r.Header.Del(header)
			w := httptest.NewRecorder()
			gitSourceHandler(client).ServeHTTP(w, r)
			if w.Code != 400 || client.method != "" {
				t.Fatal("missing mutation boundary reached RPC")
			}
		}
		if route.body == "" {
			continue
		}
		for _, replacement := range []struct{ old, new string }{
			{`"expectedConnectionVersion":7`, `"expectedConnectionVersion":0`}, {`"expectedConnectionVersion":7`, `"expectedConnectionVersion":9007199254740992`}, {`"expectedConnectionVersion":7`, `"expectedConnectionVersion":1.5`},
			{`"contentFormat":"YAML"`, `"contentFormat":"TOML"`}, {`"contentFormat":"YAML"`, `"contentFormat":"TEXT"`}, {`"connectionRef":"conn_fixture01"`, `"connectionRef":"bad!"`},
			{`"path":"kodex/source.yaml"`, `"path":"../source.yaml"`}, {`"path":"kodex/source.yaml"`, `"path":"/source.yaml"`}, {`"path":"kodex/source.yaml"`, `"path":"a//source.yaml"`},
			{`"refName":"refs/heads/main"`, `"refName":"main.lock"`}, {`"refName":"refs/heads/main"`, `"refName":"main..other"`}, {`"repositoryRef":"owner/repository"`, `"repositoryRef":"` + strings.Repeat("я", 129) + `"`},
			{`"contentFormat":"YAML"`, `"contentFormat":"YAML","credentialValue":"fixture-not-a-secret"`},
		} {
			client := &catalogRPCRecorder{}
			w := httptest.NewRecorder()
			gitSourceHandler(client).ServeHTTP(w, managedTestRequest("POST", route.url(), strings.Replace(route.body, replacement.old, replacement.new, 1)))
			if w.Code != 400 || client.method != "" {
				t.Fatal("invalid source input reached RPC")
			}
		}
	}
}

// TestGitSourceCommandsPreserveSafeRPCErrors checks concrete gRPC-to-HTTP error mapping for each
// source command without exposing private upstream details.
// TestGitSourceCommandsPreserveSafeRPCErrors проверяет конкретное отображение ошибок gRPC в HTTP
// для каждой команды источника без раскрытия внутренних подробностей upstream.
func TestGitSourceCommandsPreserveSafeRPCErrors(t *testing.T) {
	for _, route := range gitSourceRoutes() {
		for code, want := range map[codes.Code]int{codes.InvalidArgument: 400, codes.Unauthenticated: 401, codes.PermissionDenied: 403, codes.NotFound: 404, codes.AlreadyExists: 409, codes.Aborted: 412, codes.FailedPrecondition: 409, codes.Unavailable: 503, codes.DeadlineExceeded: 504} {
			client := &catalogRPCRecorder{failure: status.Error(code, "private upstream details")}
			w := httptest.NewRecorder()
			gitSourceHandler(client).ServeHTTP(w, managedTestRequest("POST", route.url(), route.body))
			if w.Code != want || strings.Contains(w.Body.String(), "private upstream details") {
				t.Fatalf("RPC error mapping failed: %s %d", code, w.Code)
			}
		}
	}
}

// TestGitSourceCommandsRejectUnboundReceipt checks that foreign configuration identity or kind,
// unchanged version and missing Git-source metadata reject command receipts.
// TestGitSourceCommandsRejectUnboundReceipt проверяет отказ квитанциям команды при чужом
// идентификаторе либо виде конфигурации, неизменившейся версии и отсутствии метаданных Git source.
func TestGitSourceCommandsRejectUnboundReceipt(t *testing.T) {
	for _, route := range gitSourceRoutes() {
		for _, change := range []func(*cp.ManagedConfigurationSet){
			func(c *cp.ManagedConfigurationSet) { c.Ref = "mcfg_other01" },
			func(c *cp.ManagedConfigurationSet) {
				c.Kind = cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_SYSTEM_STT
			},
			func(c *cp.ManagedConfigurationSet) { c.Version = 3 },
			func(c *cp.ManagedConfigurationSet) { c.GitSource = nil },
		} {
			c := gitSourceFixture(route.kind)
			change(c)
			client := &catalogRPCRecorder{response: route.response(c)}
			w := httptest.NewRecorder()
			gitSourceHandler(client).ServeHTTP(w, managedTestRequest("POST", route.url(), route.body))
			if w.Code != 502 {
				t.Fatal("unbound command receipt accepted")
			}
		}
	}
}

// TestGitSourceHistoryRejectsForeignOrMalformedPage checks history rejection for foreign
// configurations, inconsistent totals, repeated revisions and oversized cursors without exposing
// source metadata.
// TestGitSourceHistoryRejectsForeignOrMalformedPage проверяет отказ истории с чужой конфигурацией,
// противоречивым числом строк, повтором ревизий и чрезмерным курсором без выдачи метаданных
// источника.
func TestGitSourceHistoryRejectsForeignOrMalformedPage(t *testing.T) {
	for _, change := range []func(*cp.ListManagedConfigurationHistoryResponse){
		func(r *cp.ListManagedConfigurationHistoryResponse) { r.Configuration.Ref = "mcfg_other01" },
		func(r *cp.ListManagedConfigurationHistoryResponse) { r.Total = 0 },
		func(r *cp.ListManagedConfigurationHistoryResponse) {
			r.Total = 2
			r.Revisions = append(r.Revisions, proto.Clone(r.Revisions[0]).(*cp.ManagedConfigurationRevision))
		},
		func(r *cp.ListManagedConfigurationHistoryResponse) {
			r.Page = &cp.PageInfo{NextPageToken: strings.Repeat("x", 513)}
		},
	} {
		c := gitSourceFixture(cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_ROLE_IMAGE)
		response := &cp.ListManagedConfigurationHistoryResponse{Configuration: c, Revisions: []*cp.ManagedConfigurationRevision{c.CurrentRevision}, Total: 1}
		change(response)
		client := &catalogRPCRecorder{response: response}
		w := httptest.NewRecorder()
		gitSourceHandler(client).ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/managed-configurations/mcfg_fixture01/revisions", nil))
		if w.Code != 502 || strings.Contains(w.Body.String(), "mcsrc_fixture01") {
			t.Fatal("invalid history snapshot exposed")
		}
	}
}

// TestGitSourceReadbackPreservesStatesAndPins checks accepted commit and revision pins through
// every known source state in catalog and history, keeping catalog content private.
// TestGitSourceReadbackPreservesStatesAndPins проверяет принятые commit и revision pins для всех
// известных состояний источника в каталоге и истории со скрытием содержимого в каталоге.
func TestGitSourceReadbackPreservesStatesAndPins(t *testing.T) {
	for state := cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_QUEUED; state <= cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_DETACHED; state++ {
		configuration := gitSourceFixture(cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_ROLE_IMAGE)
		source := configuration.GitSource
		source.State = state
		source.AcceptedCommitSha = strings.Repeat("a", 40)
		source.AcceptedContentSha256 = strings.Repeat("b", 64)
		source.AcceptedRevisionRef = "mrev_accepted01"
		source.SyncedAt = configuration.UpdatedAt
		configuration.SourceRevision = source.AcceptedCommitSha
		if state == cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_DETACHED {
			configuration.ManagedBy = cp.ManagedConfigurationOwner_MANAGED_CONFIGURATION_OWNER_UI
		}
		if state == cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_SYNC_BLOCKED {
			source.FailureCode = cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_CREDENTIAL_REJECTED
		}
		for _, history := range []bool{false, true} {
			client := &catalogRPCRecorder{}
			url := "/api/v1/managed-configurations"
			if history {
				client.response = &cp.ListManagedConfigurationHistoryResponse{Configuration: configuration, Revisions: []*cp.ManagedConfigurationRevision{configuration.CurrentRevision}, Total: 1}
				url += "/mcfg_fixture01/revisions"
			} else {
				client.response = &cp.ListManagedConfigurationsResponse{Configurations: []*cp.ManagedConfigurationSet{configuration}, Total: 1}
			}
			w := httptest.NewRecorder()
			gitSourceHandler(client).ServeHTTP(w, httptest.NewRequest("GET", url, nil))
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"acceptedCommitSha":"`+source.AcceptedCommitSha+`"`) || !strings.Contains(w.Body.String(), `"acceptedRevisionRef":"mrev_accepted01"`) {
				t.Fatal("source projection lost accepted pins")
			}
			if !history && strings.Contains(w.Body.String(), `"content":`) {
				t.Fatal("catalog leaked source content")
			}
		}
	}
}

// TestGitSourceReadbackRejectsMalformedProjection checks rejection of unknown source states,
// invalid ownership or versions, incomplete pins and contradictory failure metadata.
// TestGitSourceReadbackRejectsMalformedProjection проверяет отказ неизвестным состояниям
// источника, некорректному владению либо версиям, неполным pins и противоречивым метаданным
// ошибки.
func TestGitSourceReadbackRejectsMalformedProjection(t *testing.T) {
	for name, change := range map[string]func(*cp.ManagedConfigurationSet){
		"unknown state": func(c *cp.ManagedConfigurationSet) { c.GitSource.State = cp.ManagedConfigurationSourceState(99) },
		"zero state":    func(c *cp.ManagedConfigurationSet) { c.GitSource.State = 0 },
		"zero version":  func(c *cp.ManagedConfigurationSet) { c.GitSource.Version = 0 },
		"bad provider":  func(c *cp.ManagedConfigurationSet) { c.GitSource.ProviderKey = "unknown" },
		"wrong owner": func(c *cp.ManagedConfigurationSet) {
			c.ManagedBy = cp.ManagedConfigurationOwner_MANAGED_CONFIGURATION_OWNER_UI
		},
		"missing ready pins": func(c *cp.ManagedConfigurationSet) {
			c.GitSource.State = cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_READY
		},
		"partial pin": func(c *cp.ManagedConfigurationSet) {
			c.GitSource.AcceptedCommitSha = strings.Repeat("a", 40)
			c.SourceRevision = c.GitSource.AcceptedCommitSha
		},
		"unexpected failure": func(c *cp.ManagedConfigurationSet) {
			c.GitSource.FailureCode = cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_UNAVAILABLE
		},
		"missing failure": func(c *cp.ManagedConfigurationSet) {
			c.GitSource.State = cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_SYNC_BLOCKED
		},
		"mismatched source": func(c *cp.ManagedConfigurationSet) { c.Source = "mcsrc_other01" },
	} {
		t.Run(name, func(t *testing.T) {
			c := gitSourceFixture(cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_ROLE_IMAGE)
			change(c)
			client := &catalogRPCRecorder{response: &cp.ListManagedConfigurationsResponse{Configurations: []*cp.ManagedConfigurationSet{c}, Total: 1}}
			w := httptest.NewRecorder()
			gitSourceHandler(client).ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/managed-configurations", nil))
			if w.Code != 502 || strings.Contains(w.Body.String(), "mcsrc_fixture01") {
				t.Fatal("malformed source projection exposed")
			}
		})
	}
}

// TestIntegrationGitPreviewRoutes checks the exact queue and apply RPC bindings and rejects a
// response that assigns the wrong accepted revision.
// TestIntegrationGitPreviewRoutes проверяет точные RPC подготовки и применения и отклоняет
// ответ с другой принятой ревизией.
func TestIntegrationGitPreviewRoutes(t *testing.T) {
	const (
		base       = "/api/v1/integration-definition-configurations/mcfg_fixture01/git-source"
		previewRef = "mcswork_fixture_12"
	)
	sha := strings.Repeat("a", 40)
	kind := cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_INTEGRATION_DEFINITION
	configuration := gitSourceFixture(kind)
	source := configuration.GitSource
	source.RefName = sha
	source.PreviewConfigurationVersion = configuration.Version
	configuration.ManagedBy = cp.ManagedConfigurationOwner_MANAGED_CONFIGURATION_OWNER_UI
	configuration.Source = "control-center"
	body := strings.Replace(gitSourceBody, "refs/heads/main", sha, 1)
	body = strings.TrimSuffix(body, "}") + `,"previewOnly":true}`
	client := &catalogRPCRecorder{response: &cp.ConfigureIntegrationDefinitionGitSourceResponse{Configuration: configuration}}
	recorder := httptest.NewRecorder()
	gitSourceHandler(client).ServeHTTP(recorder, managedTestRequest("POST", base, body))
	if recorder.Code != http.StatusOK || recorder.Header().Get("ETag") != `"4"` ||
		client.method != cp.PlatformCommandService_ConfigureIntegrationDefinitionGitSource_FullMethodName ||
		!client.request.(*cp.ConfigureIntegrationDefinitionGitSourceRequest).GetPreviewOnly() {
		t.Fatalf("preview queued with wrong transport contract: %d", recorder.Code)
	}
	source.PreviewConfigurationVersion = 0
	source.State = cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_READY
	source.AcceptedCommitSha = sha
	source.AcceptedContentSha256 = strings.Repeat("b", 64)
	source.AcceptedRevisionRef = configuration.CurrentRevision.Ref
	configuration.CurrentRevision.State = cp.ManagedConfigurationState_MANAGED_CONFIGURATION_STATE_PUBLISHED
	configuration.CurrentRevision.PublishedAt = configuration.UpdatedAt
	source.SyncedAt = configuration.UpdatedAt
	configuration.Source = source.Ref
	configuration.SourceRevision = sha
	configuration.ManagedBy = cp.ManagedConfigurationOwner_MANAGED_CONFIGURATION_OWNER_GIT
	client = &catalogRPCRecorder{response: &cp.ApplyIntegrationDefinitionGitSourcePreviewResponse{Configuration: configuration}}
	recorder = httptest.NewRecorder()
	gitSourceHandler(client).ServeHTTP(recorder, managedTestRequest("POST", base+"/preview/"+previewRef+"/apply", ""))
	if recorder.Code != http.StatusOK || client.method != cp.PlatformCommandService_ApplyIntegrationDefinitionGitSourcePreview_FullMethodName {
		t.Fatalf("preview apply sent to wrong operation: %d", recorder.Code)
	}
	request := client.request.(*cp.ApplyIntegrationDefinitionGitSourcePreviewRequest)
	if request.GetConfigurationRef() != configuration.Ref || request.GetPreviewRef() != previewRef ||
		request.GetMutation().GetExpectedVersion() != 3 || request.GetMutation().GetIdempotencyKey() != "managed-fixture-01" {
		t.Fatal("preview apply lost exact command preconditions")
	}
	source.AcceptedRevisionRef = "mrev_different_revision"
	recorder = httptest.NewRecorder()
	gitSourceHandler(client).ServeHTTP(recorder, managedTestRequest("POST", base+"/preview/"+previewRef+"/apply", ""))
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("foreign published revision accepted: %d", recorder.Code)
	}
}

// TestIntegrationGitCatalog validates the index-only response, cache visibility on source failure,
// scoped selection request and the digest join with the reviewed manifest.
// TestIntegrationGitCatalog проверяет ответ с индексом без манифеста, сохранённый снимок при сбое,
// команду выбора из конкретного каталога и сверку дайджеста просмотренного манифеста.
func TestIntegrationGitCatalog(t *testing.T) {
	configuration := gitSourceFixture(cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_INTEGRATION_DEFINITION)
	configuration.ManagedBy = cp.ManagedConfigurationOwner_MANAGED_CONFIGURATION_OWNER_UI
	configuration.Source = "control-center"
	source := configuration.GitSource
	source.RefName = strings.Repeat("a", 40)
	source.Path = "kodex-catalog.v1.json"
	source.PreviewConfigurationVersion = configuration.Version
	source.State = cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_PREVIEW_READY
	item := &cp.IntegrationGitCatalogEntry{Key: "synthetic", Version: "1.0.0", Path: "integration.json", Sha256: strings.Repeat("b", 64)}
	source.Catalog = &cp.IntegrationGitCatalog{Ref: "mcswork_index", CommitSha: source.RefName, RawContentSha256: strings.Repeat("c", 64), Entries: []*cp.IntegrationGitCatalogEntry{item}}
	result, err := managedGitSourceView(configuration)
	if err != nil || result.Catalog == nil || result.Preview != nil || len(result.Catalog.Entries) != 1 || result.Catalog.Entries[0].Version != item.Version {
		t.Fatalf("catalog response: %v", err)
	}
	source.Catalog.Entries = append(source.Catalog.Entries, item)
	if _, err := managedGitSourceView(configuration); err == nil {
		t.Fatal("duplicate catalog entry accepted")
	}
	source.Catalog.Entries = source.Catalog.Entries[:1]
	source.RefName = strings.Repeat("d", 40)
	if _, err := managedGitSourceView(configuration); err == nil {
		t.Fatal("stale catalog treated as ready")
	}
	source.State = cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_SYNC_BLOCKED
	source.FailureCode = cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_CREDENTIAL_REJECTED
	if result, err := managedGitSourceView(configuration); err != nil || result.Catalog == nil || result.Catalog.CommitSha != source.Catalog.CommitSha {
		t.Fatalf("missing retained snapshot: %v", err)
	}
	source.RefName = source.Catalog.CommitSha
	source.State = cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_QUEUED
	source.FailureCode = 0
	source.Path = item.Path
	body := strings.NewReplacer("refs/heads/main", source.RefName, "kodex/source.yaml", item.Path, "YAML", "JSON").Replace(gitSourceBody)
	body = strings.TrimSuffix(body, "}") + `,"previewOnly":true,"catalogRef":"mcswork_index"}`
	client := &catalogRPCRecorder{response: &cp.ConfigureIntegrationDefinitionGitSourceResponse{Configuration: configuration}}
	recorder := httptest.NewRecorder()
	gitSourceHandler(client).ServeHTTP(recorder, managedTestRequest("POST", "/api/v1/integration-definition-configurations/mcfg_fixture01/git-source", body))
	if recorder.Code != http.StatusOK || client.request.(*cp.ConfigureIntegrationDefinitionGitSourceRequest).GetCatalogRef() != source.Catalog.Ref {
		t.Fatalf("lost catalog selection: %d", recorder.Code)
	}
	source.State = cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_PREVIEW_READY
	source.Preview = &cp.IntegrationGitSourcePreview{Ref: "mcswork_file", CommitSha: source.RefName, RawContentSha256: item.Sha256, CanonicalContentSha256: strings.Repeat("e", 64), PackageKey: item.Key, PackageVersion: item.Version}
	if _, err := managedGitSourceView(configuration); err != nil {
		t.Fatalf("valid candidate rejected: %v", err)
	}
	source.Preview.RawContentSha256 = source.Preview.CanonicalContentSha256
	if _, err := managedGitSourceView(configuration); err == nil {
		t.Fatal("foreign content admitted")
	}
	configuration.ManagedBy = cp.ManagedConfigurationOwner_MANAGED_CONFIGURATION_OWNER_GIT
	configuration.Source, configuration.SourceRevision = source.Ref, source.RefName
	source.PreviewConfigurationVersion, source.Preview = 0, nil
	source.State = cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_SYNC_BLOCKED
	source.FailureCode = cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_CREDENTIAL_REJECTED
	source.AcceptedRevisionRef, source.SyncedAt = configuration.CurrentRevision.Ref, configuration.UpdatedAt
	source.AcceptedCommitSha, source.AcceptedContentSha256 = source.RefName, item.Sha256
	if result, err := managedGitSourceView(configuration); err != nil || result.Catalog == nil || result.Preview != nil {
		t.Fatalf("historical index lost after publication: %v", err)
	}
	for _, field := range []*string{&source.Path, &source.AcceptedContentSha256, &source.AcceptedRevisionRef, &source.Catalog.CommitSha} {
		original := *field
		*field = strings.Repeat("f", len(original))
		if _, err := managedGitSourceView(configuration); err == nil {
			t.Fatal("historical index accepted outside its original file")
		}
		*field = original
	}
}
