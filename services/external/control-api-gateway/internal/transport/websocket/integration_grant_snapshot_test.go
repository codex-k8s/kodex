package websockettransport

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc"
)

// integrationSnapshotPages tracks owner page sizes and supplies complete synthetic records and cursors.
// integrationSnapshotPages фиксирует запрошенные размеры страниц и возвращает целые синтетические записи и курсоры владельца.
type integrationSnapshotPages struct {
	grpc.ClientConnInterface
	definitions []*cp.IntegrationDefinition
	connections []*cp.IntegrationConnection
	pageSizes   []int32
}

// Invoke serves the two integration catalogs without making network calls or truncating record fields.
// Invoke выдаёт два каталога интеграций без сетевых запросов и усечения полей записей.
func (pages *integrationSnapshotPages) Invoke(_ context.Context, method string, input, output any, _ ...grpc.CallOption) error {
	switch response := output.(type) {
	case *cp.ListIntegrationDefinitionsResponse:
		size := input.(*cp.ListIntegrationDefinitionsRequest).GetPage().GetPageSize()
		pages.pageSizes = append(pages.pageSizes, size)
		count := min(int(size), len(pages.definitions))
		response.Definitions = pages.definitions[:count]
		response.Page = &cp.PageInfo{}
		if count < len(pages.definitions) {
			response.Page.NextPageToken = pages.definitions[count-1].Key
		}
	case *cp.ListIntegrationConnectionsResponse:
		size := input.(*cp.ListIntegrationConnectionsRequest).GetPage().GetPageSize()
		pages.pageSizes = append(pages.pageSizes, size)
		count := min(int(size), len(pages.connections))
		response.Connections = pages.connections[:count]
		response.Page = &cp.PageInfo{}
		if count < len(pages.connections) {
			response.Page.NextPageToken = pages.connections[count-1].Ref
		}
	default:
		return fmt.Errorf("unexpected owner read %s", method)
	}
	return nil
}

// TestIntegrationSnapshotReducesWholePages protects bootstrap and deltas against combined frame overflow while retaining owner pagination and complete records.
// TestIntegrationSnapshotReducesWholePages защищает bootstrap и delta от переполнения общего кадра с сохранением пагинации владельца и целых записей.
func TestIntegrationSnapshotReducesWholePages(t *testing.T) {
	for _, kind := range []generated.PlatformResourceKind{generated.PlatformResourceKindIntegrationConnection, generated.PlatformResourceKindIntegrationGrant} {
		t.Run(string(kind), func(t *testing.T) {
			pages := &integrationSnapshotPages{}
			content := strings.Repeat("x", maximumFrameBytes/60)
			for i := range 50 {
				key := fmt.Sprintf("integration-%02d", i)
				pages.definitions = append(pages.definitions, &cp.IntegrationDefinition{Key: key, Name: key, Version: 1, Description: content})
				pages.connections = append(pages.connections, &cp.IntegrationConnection{
					Ref: fmt.Sprintf("int_fixture_%02d", i), DefinitionKey: key, Version: 1, Name: content,
					CredentialPolicy: cp.IntegrationCredentialPolicy_INTEGRATION_CREDENTIAL_POLICY_INITIATOR_REQUIRED,
				})
			}
			multiplexer := &sessionMultiplexer{server: &Server{query: cp.NewPlatformQueryServiceClient(pages)}, ctx: t.Context(), localize: func(code string) string { return code }}
			frame, err := multiplexer.boundedPlatformSnapshot(generated.PlatformSnapshotEnvelope{Kind: kind, Cursor: 123})
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(frame)
			if err != nil || len(encoded) > maximumFrameBytes || frame.Cursor != 123 {
				t.Fatal("invalid bounded frame or cursor")
			}
			if !reflect.DeepEqual(pages.pageSizes, []int32{50, 50, 25, 25}) {
				t.Fatalf("unexpected page sizes: %v", pages.pageSizes)
			}
			definitions, connections := frame.Snapshot.Definitions, frame.Snapshot.Connections
			if len(definitions.Definitions) != 25 || len(connections.Connections) != 25 ||
				*definitions.Page.NextPageToken != pages.definitions[24].Key || *connections.Page.NextPageToken != pages.connections[24].Ref ||
				definitions.Definitions[24].Description != content || connections.Connections[24].Name != content {
				t.Fatal("adaptation lost owner content or pagination")
			}
		})
	}
}

// integrationGrantSnapshotFixture builds synthetic connected integration/grant metadata matching the owner projection shape, with fixed parent/version pins and a supplied agent recipient; it does not issue an executable grant.
// integrationGrantSnapshotFixture создаёт тестовую metadata подключённой интеграции и grant в форме проекции владельца с фиксированными версиями и переданным получателем; исполняемый grant не выдаётся.
func integrationGrantSnapshotFixture(t *testing.T, recipient string) map[string]any {
	t.Helper()
	// This is the shape emitted by the CP caster after attachConnection, not an actual connection attachment.
	// Это форма, которую CP caster выдаёт после attachConnection, а не настоящее подключение интеграции.
	response := &cp.ListIntegrationConnectionsResponse{Connections: []*cp.IntegrationConnection{{
		CredentialPolicy: cp.IntegrationCredentialPolicy_INTEGRATION_CREDENTIAL_POLICY_PROJECT_SHARED,
		Ref:              "con_fixture01", Version: 12, DefinitionKey: "context7", DefinitionVersion: "1.0",
		Name: "Context7", State: cp.ConnectionState_CONNECTION_STATE_CONNECTED,
		Grants: []*cp.IntegrationGrant{{
			Ref: "igr_fixture01", Version: 1, ConnectionVersion: 12,
			AgentRef: recipient, CapabilityKey: "context7.docs.query", TargetName: "Assistant", Enabled: true,
			Risk: "READ", TypedRisk: cp.IntegrationRisk_INTEGRATION_RISK_READ,
			ApprovalPolicy: cp.IntegrationApprovalPolicy_INTEGRATION_APPROVAL_POLICY_NONE,
			ResourceScope:  &cp.IntegrationResourceScope{Kind: cp.IntegrationResourceKind_INTEGRATION_RESOURCE_KIND_HTTPS_RESOURCE},
		}},
	}}}
	connections, err := projectSnapshotPart(response, func(value string) string { return value })
	if err != nil {
		t.Fatal("connection snapshot projection failed")
	}
	definitions, err := projectSnapshotPart(&cp.ListIntegrationDefinitionsResponse{}, func(value string) string { return value })
	if err != nil {
		t.Fatal("definition snapshot projection failed")
	}
	return map[string]any{"definitions": definitions, "connections": connections}
}

// TestIntegrationGrantSnapshotAcceptsPublicSystemAndProjectGrant preserves declared grant/connection versions, enabled state and recipient identity for both snapshot kinds and synthetic system/project agents, without proving runtime permission.
// TestIntegrationGrantSnapshotAcceptsPublicSystemAndProjectGrant сохраняет объявленные версии grant и подключения, enabled и личность получателя обоих видов снимков для тестовых системного и проектного агентов без доказательства runtime-разрешения.
func TestIntegrationGrantSnapshotAcceptsPublicSystemAndProjectGrant(t *testing.T) {
	for _, recipient := range []string{"agt_systemfixture", "agt_projectfixture"} {
		for _, kind := range []string{"INTEGRATION_CONNECTION", "INTEGRATION_GRANT"} {
			t.Run(recipient+"/"+kind, func(t *testing.T) {
				snapshot, err := typedPlatformSnapshot(kind, integrationGrantSnapshotFixture(t, recipient))
				if err != nil {
					t.Fatalf("public grant snapshot rejected: %v", err)
				}
				if snapshot.Connections == nil || len(snapshot.Connections.Connections) != 1 {
					t.Fatal("typed connection snapshot was lost")
				}
				connection := snapshot.Connections.Connections[0]
				if connection.Version != 12 || len(connection.Grants) != 1 || connection.Grants[0].AgentRef == nil || *connection.Grants[0].AgentRef != recipient || connection.Grants[0].Version != 1 || !connection.Grants[0].Enabled {
					t.Fatal("typed parent pin or recipient identity changed")
				}
			})
		}
	}
}

// TestIntegrationGrantSnapshotStillRejectsUndeclaredNestedFields rejects added internal version/authority/credential fields inside public grant JSON instead of silently accepting them through the generated payload schema.
// TestIntegrationGrantSnapshotStillRejectsUndeclaredNestedFields отклоняет добавленные внутренние поля версии, полномочий и credentials внутри публичного grant JSON вместо молчаливого принятия generated-схемой.
func TestIntegrationGrantSnapshotStillRejectsUndeclaredNestedFields(t *testing.T) {
	for _, field := range []string{"connectionVersion", "unknownAuthority", "credentialValue"} {
		t.Run(field, func(t *testing.T) {
			value := integrationGrantSnapshotFixture(t, "agt_systemfixture")
			connections := value["connections"].(map[string]any)["connections"].([]any)
			grant := connections[0].(map[string]any)["grants"].([]any)[0].(map[string]any)
			grant[field] = "synthetic-private-marker"
			if _, err := typedPlatformSnapshot("INTEGRATION_CONNECTION", value); err == nil {
				t.Fatal("undeclared grant field escaped strict snapshot decoder")
			}
		})
	}
}
