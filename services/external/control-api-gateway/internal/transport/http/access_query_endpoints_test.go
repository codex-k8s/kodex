package httptransport

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/proto"
)

// accessRoleSearchRecorder adds a small synthetic Russian role-message catalog to the HTTP
// response recorder for search-alias tests.
// accessRoleSearchRecorder добавляет небольшой синтетический русский каталог сообщений ролей к
// HTTP recorder для тестов поисковых псевдонимов.
type accessRoleSearchRecorder struct{ *httptest.ResponseRecorder }

// Localize returns fixture translations for the system member role name and description, leaving
// other message IDs empty.
// Localize возвращает тестовые переводы имени и описания системной роли участника, оставляя
// остальные message ID пустыми.
func (recorder *accessRoleSearchRecorder) Localize(messageID string) string {
	return map[string]string{
		"SYSTEM_ROLE_MEMBER":             "Участник",
		"SYSTEM_ROLE_PROJECT_MEMBER":     "Участник проекта",
		"SYSTEM_ROLE_MEMBER_DESCRIPTION": "Использует назначенные проекты и ресурсы",
	}[messageID]
}

// TestAccessRoleQueryAliasesUseLocalizedPresentation checks Russian name and description searches
// resolve to their canonical localization keys without aliases for unrelated text.
// TestAccessRoleQueryAliasesUseLocalizedPresentation проверяет разрешение поиска русского имени и
// описания в канонические ключи локализации без псевдонимов для постороннего текста.
func TestAccessRoleQueryAliasesUseLocalizedPresentation(t *testing.T) {
	writer := &accessRoleSearchRecorder{ResponseRecorder: httptest.NewRecorder()}
	if actual := accessRoleQueryAliases(writer, "участ"); !reflect.DeepEqual(actual, []string{"i18n:SYSTEM_ROLE_MEMBER", "i18n:SYSTEM_ROLE_PROJECT_MEMBER"}) {
		t.Fatalf("localized role name aliases=%v", actual)
	}
	if actual := accessRoleQueryAliases(writer, "назначенные проекты"); !reflect.DeepEqual(actual, []string{"i18n:SYSTEM_ROLE_MEMBER_DESCRIPTION"}) {
		t.Fatalf("localized role description aliases=%v", actual)
	}
	if actual := accessRoleQueryAliases(writer, "другая роль"); len(actual) != 0 {
		t.Fatalf("unrelated search aliases=%v", actual)
	}
}

// TestPublicAccessQueryScopesAcrossEndpoints checks four access scopes across query, explain and
// simulate, preserving target and subject semantics while rejecting payload actor authority.
// TestPublicAccessQueryScopesAcrossEndpoints проверяет четыре области доступа в query, explain и
// simulate с сохранением смысла target и subject и отказом полномочиям actor из payload.
func TestPublicAccessQueryScopesAcrossEndpoints(t *testing.T) {
	for _, target := range []string{`{"kind":"ORGANIZATION"}`, `{"kind":"PROJECT","projectRef":"prj_fixture"}`, `{"kind":"RESOURCE_KIND","projectRef":"prj_fixture","resourceKind":"ROLE_IMAGE"}`, `{"kind":"RESOURCE_INSTANCE","projectRef":"prj_fixture","resourceKind":"PROJECT","resourceRef":"prj_fixture"}`} {
		var decoded generated.AccessScope
		if err := json.Unmarshal([]byte(target), &decoded); err != nil {
			t.Fatal(err)
		}
		for _, operation := range []string{"query", "explain", "simulate"} {
			t.Run(operation+"/"+string(decoded.Kind), func(t *testing.T) {
				permission := "image.source.view"
				decision := &cp.EffectiveAccessDecision{PermissionKey: permission, Decision: cp.AccessDecision_ACCESS_DECISION_ALLOWED, Target: protoAccessScope(decoded)}
				var response proto.Message
				var body string
				switch operation {
				case "query":
					response = &cp.QueryEffectiveAccessResponse{Decisions: []*cp.EffectiveAccessDecision{decision}}
					body = `{"target":` + target + `,"permissionKeys":["image.source.view","image.source.manage"]}`
				case "explain":
					response = &cp.ExplainAccessResponse{Result: decision}
					body = `{"target":` + target + `,"permissionKey":"image.source.view"}`
				case "simulate":
					response = &cp.SimulateAccessResponse{Current: decision, Simulated: decision}
					body = `{"target":` + target + `,"subjectRef":"sub_fixture","permissionKey":"image.source.view","role":{"permissionKeys":["image.source.view"],"allowedScopes":["ORGANIZATION"]},"binding":{"subjectKind":"USER","subjectRef":"sub_fixture","scope":{"kind":"ORGANIZATION"},"conditions":{"requireOwner":false}}}`
				}
				client := &catalogRPCRecorder{response: response}
				handler := generated.Handler(&Server{control: &controlplaneclient.Client{Access: cp.NewAccessServiceClient(client)}})
				path := "/api/v1/administration/access/effective-access/" + operation

				result := httptest.NewRecorder()
				request := httptest.NewRequest("POST", path, strings.NewReader(body))
				request.Header.Set("Content-Type", "application/json")
				handler.ServeHTTP(result, request)
				if result.Code != 200 {
					t.Fatalf("public %s status=%d", operation, result.Code)
				}
				var actual *cp.AccessScope
				switch request := client.request.(type) {
				case *cp.QueryEffectiveAccessRequest:
					actual = request.Target
					if request.SubjectRef != "" || !reflect.DeepEqual(request.PermissionKeys, []string{"image.source.view", "image.source.manage"}) {
						t.Fatal("query authority or permissions changed")
					}
				case *cp.ExplainAccessRequest:
					actual = request.Target
					if request.SubjectRef != "" || request.PermissionKey != permission {
						t.Fatal("explain input changed")
					}
				case *cp.SimulateAccessRequest:
					actual = request.Target
					if request.SubjectRef != "sub_fixture" || request.Binding.SubjectRef != "sub_fixture" {
						t.Fatal("simulation subject or draft changed")
					}
				default:
					t.Fatal("unexpected access RPC")
				}
				expected := &cp.AccessScope{Kind: cp.AccessScopeKind(cp.AccessScopeKind_value["ACCESS_SCOPE_KIND_"+string(decoded.Kind)])}
				if decoded.ProjectRef != nil {
					expected.ProjectRef = *decoded.ProjectRef
				}
				if decoded.ResourceRef != nil {
					expected.ResourceRef = *decoded.ResourceRef
				}
				if decoded.ResourceKind != nil {
					expected.ResourceKind = cp.AccessResourceKind(cp.AccessResourceKind_value["ACCESS_RESOURCE_KIND_"+string(*decoded.ResourceKind)])
				}
				if !proto.Equal(actual, expected) {
					t.Fatal("public scope changed at BFF mapping")
				}
				var payload map[string]any
				if err := json.Unmarshal(result.Body.Bytes(), &payload); err != nil {
					t.Fatal(err)
				}
				var projected map[string]any
				if operation == "query" {
					projected = payload["items"].([]any)[0].(map[string]any)
				} else if operation == "explain" {
					projected = payload["result"].(map[string]any)
				} else {
					projected = payload["current"].(map[string]any)
				}
				var expectedJSON map[string]any
				if err := json.Unmarshal([]byte(target), &expectedJSON); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(projected["target"], expectedJSON) {
					t.Fatal("public decision target changed")
				}
				client.request = nil
				invalid := strings.TrimSuffix(body, "}") + `,"actorRef":"forged"}`
				result = httptest.NewRecorder()
				handler.ServeHTTP(result, httptest.NewRequest("POST", path, strings.NewReader(invalid)))
				if result.Code != 400 || client.request != nil {
					t.Fatal("strict decoder accepted caller actor")
				}
			})
		}
	}
}
