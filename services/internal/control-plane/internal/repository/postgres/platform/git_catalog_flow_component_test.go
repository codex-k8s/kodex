package platform

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	transport "github.com/codex-k8s/kodex/services/internal/control-plane/internal/transport/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// gitCatalogGateway transports disposable worker claims through pipes to the actual adapter.
// gitCatalogGateway передаёт одноразовые задания по каналам в процесс настоящего адаптера.
type gitCatalogGateway struct {
	send    *json.Encoder
	receive *json.Decoder
	commit  string
}

// TestGitCatalogFlowComponent isolates the two repository visibilities in fresh databases.
// Each run includes actual discovery, selection, publication, offline use and grant revocation.
// TestGitCatalogFlowComponent разделяет открытый и закрытый репозитории по одноразовым БД.
// Каждый прогон включает поиск, выбор, публикацию, работу без Git и отзыв права.
func TestGitCatalogFlowComponent(t *testing.T) {
	binary := os.Getenv("KODEX_TEST_GIT_CATALOG_GATEWAY")
	if binary == "" {
		t.Skip("requires the disposable integration gateway test binary")
	}
	for _, visibility := range []string{"private", "public"} {
		t.Run(visibility, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			pool := newIsolatedAssistantComponentPool(t, ctx)
			defer pool.Close()
			repository := newSyntheticRuntimeComponentRepository(t, ctx, pool, currentGitHubComponent(t))
			prepareObservedWarmFixture(t, ctx, repository)
			service, err := platformservice.New(repository, platformservice.WithCredentialMaterializer(&personalCredentialComponentMaterializer{}))
			if err != nil {
				t.Fatal(err)
			}
			owner, _, worker := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
			directory := t.TempDir()
			if !filepath.IsAbs(binary) || os.Chmod(directory, 0o700) != nil {
				t.Fatal("invalid fixture paths")
			}
			child := exec.CommandContext(ctx, binary, "-test.run=^TestGitCatalogFlowGateway$", "-test.timeout=110s")
			child.Dir = directory
			child.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + directory, "TMPDIR=" + directory, "GOMAXPROCS=2", "KODEX_TEST_GIT_CATALOG_VISIBILITY=" + visibility}
			input, err := child.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				input.Close()
				if err := child.Wait(); err != nil && !t.Failed() {
					t.Errorf("gateway lifecycle: %v", err)
				}
			}()
			gateway := &gitCatalogGateway{send: json.NewEncoder(input), receive: json.NewDecoder(io.LimitReader(output, 8<<20))}
			if gateway.receive.Decode(&gateway.commit) != nil || len(gateway.commit) != 40 {
				t.Fatal("gateway did not initialize a Git fixture")
			}
			connection := gateway.connect(t, ctx, service, owner, worker, visibility == "private")
			testIntegrationGitSourcePreview(t, ctx, repository, service, owner, worker, connection, gateway)
		})
	}
}

// exchange sends exactly one protobuf claim and receives its result without serializing credentials.
// exchange передаёт одно задание protobuf и получает его результат без сериализации значений реквизитов.
func (g *gitCatalogGateway) exchange(t *testing.T, claim proto.Message, result any) {
	t.Helper()
	wire, err := proto.Marshal(claim)
	if err != nil || len(wire) == 0 || g.send.Encode(wire) != nil {
		t.Fatal("send gateway claim")
	}
	if err := g.receive.Decode(result); err != nil {
		t.Fatalf("gateway rejected %T: %v", claim, err)
	}
}

// connect discovers the actual service scope, selects a single repository and verifies the new binding.
// connect получает область служебного подключения, выбирает один репозиторий и проверяет новую привязку.
func (g *gitCatalogGateway) connect(t *testing.T, ctx context.Context, service *platformservice.Service, owner, worker value.Principal, private bool) entity.IntegrationConnection {
	t.Helper()
	execute := newComponentCommandExecutor(t, ctx, service, "catalog-flow-")
	created := execute(command.CreateConnection, owner, "create", nil, command.ConnectionInput{DefinitionKey: "github", Name: "Catalog Git", CredentialPolicy: entity.IntegrationCredentialProjectShared, PublicConfiguration: map[string]any{"scope_kind": "ALL_ACCESSIBLE", "service_identity": "synthetic-service"}}).Connection
	configurer := owner
	configurer.Permission = "platform.command.integrations.configure-credential"
	connection, err := service.ConfigureIntegrationCredential(ctx, configurer, value.Mutation{IdempotencyKey: "catalog-flow-credential", ExpectedVersion: &created.Version}, created.Ref, []byte("source-fixture-token"))
	if err != nil {
		t.Fatal(err)
	}
	probe := func(key string, page int32) {
		t.Helper()
		tester := owner
		tester.Permission = "platform.command.integrations.test"
		execute(command.TestConnection, tester, key+"-start", &connection.Version, command.ConnectionInput{Ref: connection.Ref, GitHubDiscoveryPage: page})
		worker.Permission = "platform.runtime.integration-tests.claim"
		claims, err := service.ClaimIntegrationConnectionTests(ctx, worker, "catalog-gateway", 1)
		if err != nil || len(claims) != 1 || stringMap(claims[0], "connectionRef") != connection.Ref {
			t.Fatalf("claim %s: %v", key, err)
		}
		claim := claims[0]
		var proof struct {
			Discovery       *integrationpackage.GitHubDiscoveryPage
			SelectionDigest string
		}
		g.exchange(t, transport.CastIntegrationConnectionTestClaim(claim), &proof)
		if page > 0 && (proof.Discovery == nil || len(proof.Discovery.Items) != 1 || proof.Discovery.Items[0].Private != private || proof.Discovery.Items[0].FullName != "acme/repo") || page == 0 && proof.SelectionDigest == "" {
			t.Fatal("missing source visibility or selection evidence")
		}
		worker.Permission = "platform.runtime.integration-tests.complete"
		connection = *execute(command.CompleteConnectionTest, worker, key+"-finish", nil, command.IntegrationConnectionTestInput{TestRef: stringMap(claim, "testRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), Success: true, GitHubDiscovery: proof.Discovery, GitHubSelectionDigest: proof.SelectionDigest}).Connection
		if connection.State != "CONNECTED" {
			t.Fatalf("%s source state: %s", key, connection.State)
		}
	}
	probe("discover", 1)
	editor := owner
	editor.Permission = "platform.command.integrations.update"
	connection = *execute(command.UpdateConnection, editor, "scope", &connection.Version, command.ConnectionInput{Ref: connection.Ref, Name: connection.Name, PublicConfiguration: map[string]any{"scope_kind": "SELECTED", "service_identity": "synthetic-service", "repositories": `[{"id":17,"full_name":"acme/repo"}]`}}).Connection
	probe("verify", 0)
	return connection
}

// source maps the owner's exact lease and descriptor to the private source work message.
// source переводит фактическую аренду и дескриптор владельца в закрытое сообщение чтения источника.
func (g *gitCatalogGateway) source(t *testing.T, w entity.ManagedConfigurationSourceWork) *cp.ManagedConfigurationSourceWork {
	t.Helper()
	config, err := structpb.NewStruct(w.PublicConfiguration)
	if err != nil {
		t.Fatal(err)
	}
	l, c := w.Lease, w.CredentialRevision
	return &cp.ManagedConfigurationSourceWork{
		Lease:     &cp.ManagedConfigurationSourceLease{WorkRef: l.WorkRef, SourceGeneration: l.SourceGeneration, Attempt: l.Attempt, ClaimGeneration: l.ClaimGeneration, Claimant: l.Claimant, Fence: l.Fence, ExpiresAt: timestamppb.New(l.ExpiresAt)},
		SourceRef: w.SourceRef, ConfigurationRef: w.ConfigurationRef, Kind: cp.ManagedConfigurationKind(cp.ManagedConfigurationKind_value["MANAGED_CONFIGURATION_KIND_"+w.Kind]), ConnectionRef: w.ConnectionRef, ConnectionVersion: w.ConnectionVersion,
		DefinitionKey: w.DefinitionKey, DefinitionVersion: w.DefinitionVersion, DefinitionDigest: w.DefinitionDigest, DefinitionPackage: w.DefinitionPackage, PublicConfiguration: config,
		CredentialRevision: &cp.IntegrationCredentialRevision{Ref: c.Ref, Revision: c.Revision, SecretRef: c.SecretRef, SecretUid: c.SecretUID, SecretResourceVersion: c.SecretResourceVersion, ContentSha256: c.ContentSHA256},
		RepositoryRef:      w.RepositoryRef, RefName: w.RefName, Path: w.Path, PreviousCommitSha: w.PreviousCommitSHA, ContentFormat: w.ContentFormat, MaximumContentBytes: w.MaximumContentBytes, Deadline: timestamppb.New(w.Deadline), PreviewOnly: w.PreviewOnly,
	}
}

// fetch returns only bytes and commit evidence produced by the gateway for the exact lease.
// fetch возвращает только байты и доказательства коммита, полученные шлюзом для данной аренды.
func (g *gitCatalogGateway) fetch(t *testing.T, w entity.ManagedConfigurationSourceWork) port.ConfigurationSourceCompletion {
	t.Helper()
	var reply struct {
		CommitSHA, ContentSHA256 string
		Content                  []byte
		Ancestry                 cp.ManagedConfigurationSourceAncestry
	}
	g.exchange(t, g.source(t, w), &reply)
	return port.ConfigurationSourceCompletion{Lease: w.Lease, CommitSHA: reply.CommitSHA, ContentSHA256: reply.ContentSHA256, Content: reply.Content, Ancestry: strings.TrimPrefix(reply.Ancestry.String(), "MANAGED_CONFIGURATION_SOURCE_ANCESTRY_")}
}

// selectVersion requests the pinned index and selects the exact reviewed entry returned by the owner.
// selectVersion запрашивает закреплённый индекс и выбирает точную проверенную запись из ответа владельца.
func (g *gitCatalogGateway) selectVersion(t *testing.T, ctx context.Context, service *platformservice.Service, owner, worker value.Principal, input command.ManagedConfigurationGitSourceInput, version *int64, entry integrationpackage.CatalogEntry) command.ManagedConfigurationGitSourceInput {
	t.Helper()
	input.RepositoryRef = "acme/repo"
	input.Path = integrationpackage.CatalogPath
	if _, err := service.Execute(ctx, command.Command{Kind: command.ConfigureIntegrationDefinitionGitSource, Principal: owner, Mutation: value.Mutation{ExpectedVersion: version, IdempotencyKey: "flow-index"}, Payload: input}); err != nil {
		t.Fatal(err)
	}
	worker.Permission = "platform.configuration-sources.work.claim"
	work, err := service.ClaimConfigurationSourceWork(ctx, worker, "catalog-gateway", 1)
	if err != nil || len(work) != 1 || work[0].Path != input.Path {
		t.Fatalf("index claim: %v", err)
	}
	worker.Permission = "platform.configuration-sources.work.complete"
	if _, err := service.CompleteConfigurationSourceWork(ctx, worker, g.fetch(t, work[0])); err != nil {
		t.Fatal(err)
	}
	set, _, _, _, err := service.ListManagedConfigurationHistory(ctx, owner, input.ConfigurationRef, query.Page{Size: 20})
	if err != nil || set.CurrentRevision != nil || set.GitSource == nil || set.GitSource.Catalog == nil || len(set.GitSource.Catalog.Entries) != 2 || set.GitSource.Catalog.Entries[1] != entry {
		t.Fatalf("missing exact catalog version: %v", err)
	}
	*version = set.Version
	input.Path = entry.Path
	input.CatalogRef = set.GitSource.Catalog.Ref
	return input
}

// verifyOffline requires the exact access failure before the owner can mark the source unavailable.
// verifyOffline требует точный отказ доступа до перехода источника в недоступное состояние.
func (g *gitCatalogGateway) verifyOffline(t *testing.T, w entity.ManagedConfigurationSourceWork) {
	t.Helper()
	var failure cp.ManagedConfigurationSourceFailure
	g.exchange(t, g.source(t, w), &failure)
	if failure != cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_ACCESS_DENIED {
		t.Fatal("unexpected source failure")
	}
}

// verifyHealth requires an actual TLS probe of the newly bound package before marking it connected.
// verifyHealth требует реальной проверки через TLS перед подтверждением нового подключения.
func (g *gitCatalogGateway) verifyHealth(t *testing.T, claim map[string]any) {
	t.Helper()
	var ok bool
	g.exchange(t, transport.CastIntegrationConnectionTestClaim(claim), &ok)
	if !ok {
		t.Fatal("journal probe failed")
	}
}

// invoke preserves the adapter's actual receipt and response when completing the fenced operation.
// invoke сохраняет настоящую квитанцию и ответ адаптера при завершении операции по аренде.
func (g *gitCatalogGateway) invoke(t *testing.T, claim map[string]any) command.IntegrationInvocationInput {
	t.Helper()
	var result struct {
		Summary string
		Receipt struct{ EffectKey, InputDigest, ProviderEffectRef, ResponseDigest string }
	}
	g.exchange(t, transport.CastIntegrationInvocationClaim(claim), &result)
	if result.Summary != `{"count":0,"journal":"reviewed-git"}` {
		t.Fatal("unexpected canonical journal result")
	}
	if result.Receipt.ProviderEffectRef != "synthetic-journal:reviewed-git" ||
		result.Receipt.EffectKey != stringMap(claim, "effectKey") || result.Receipt.InputDigest != stringMap(claim, "inputDigest") {
		t.Fatal("unexpected gateway receipt")
	}
	return command.IntegrationInvocationInput{ResultSummary: result.Summary, EffectKey: result.Receipt.EffectKey, InputDigest: result.Receipt.InputDigest, ProviderEffectRef: result.Receipt.ProviderEffectRef, ResponseDigest: result.Receipt.ResponseDigest}
}
