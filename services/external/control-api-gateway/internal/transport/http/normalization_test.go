package httptransport

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/types/known/structpb"
)

// localizingRecorder wraps an in-memory response recorder with deterministic translation for JSON assertions; it is not a browser or real localization catalog.
// localizingRecorder дополняет рекордер ответа в памяти детерминированным переводом для JSON-проверок; это не браузер и не настоящий каталог переводов.
type localizingRecorder struct{ *httptest.ResponseRecorder }

// Localize prefixes the supplied message identifier for assertions without resolving locale, interpolating data or contacting a service.
// Localize добавляет проверочный префикс к идентификатору без выбора языка, подстановки данных и обращения к сервису.
func (recorder *localizingRecorder) Localize(messageID string) string {
	return "localized:" + messageID
}

// TestNormalizePreservesRequiredWorkflowDefaults checks flattened draft steps retain explicit false/zero/empty scalar defaults and empty gate/capability collections rather than losing required public fields.
// TestNormalizePreservesRequiredWorkflowDefaults проверяет сохранение явных false, нулей, пустых строк и коллекций gate/capability в развёрнутых шагах черновика вместо потери обязательных полей.
func TestNormalizePreservesRequiredWorkflowDefaults(t *testing.T) {
	t.Parallel()

	value := map[string]any{
		"ref": "wfl-example",
		"draftVersion": map[string]any{
			"steps": []any{map[string]any{
				"ref": "step-001", "position": float64(1), "name": "Шаг", "purpose": "Выполнить", "timeoutSeconds": float64(60),
			}},
		},
	}

	normalize(value)
	steps, ok := value["steps"].([]any)
	if !ok || len(steps) != 1 {
		t.Fatalf("шаги workflow потеряны: %#v", value)
	}
	step := steps[0].(map[string]any)
	for key, expected := range map[string]any{"parallel": false, "parallelGroup": float64(0), "expectedResult": "", "humanGate": false} {
		if !reflect.DeepEqual(step[key], expected) {
			t.Fatalf("обязательное поле %s: получено %#v, ожидалось %#v", key, step[key], expected)
		}
	}
	for _, key := range []string{"gateDecisions", "requiredCapabilityKeys"} {
		if items, ok := step[key].([]any); !ok || len(items) != 0 {
			t.Fatalf("обязательная коллекция %s отсутствует: %#v", key, step[key])
		}
	}
}

// TestNormalizeDoesNotAddAgentFieldsToAssistantPlanSnapshot distinguishes a partial before-snapshot from a complete agent shape, requiring collection defaults only for the complete resource.
// TestNormalizeDoesNotAddAgentFieldsToAssistantPlanSnapshot отличает частичный before-снимок от полного сотрудника, требуя defaults коллекций только у полного ресурса.
func TestNormalizeDoesNotAddAgentFieldsToAssistantPlanSnapshot(t *testing.T) {
	t.Parallel()
	before := map[string]any{
		"agentRef": "agt_fixture", "name": "Координатор", "roleDescription": "Проверяет факты",
	}
	value := map[string]any{
		"auditSummary": "Изменить описание",
		"operations":   []any{map[string]any{"before": before}},
	}
	normalize(value)
	for _, key := range []string{"capabilities", "integrations", "knowledgeArtifactRefs", "nextActions"} {
		if _, exists := before[key]; exists {
			t.Fatalf("план получил поле сотрудника %s", key)
		}
	}

	agent := map[string]any{
		"ref": "agt_fixture", "projectRef": "prj_fixture", "version": float64(1),
		"roleDescription": "Проверяет факты",
	}
	normalize(agent)
	for _, key := range []string{"capabilities", "integrations", "knowledgeArtifactRefs", "nextActions"} {
		if _, exists := agent[key].([]any); !exists {
			t.Fatalf("сотрудник лишился обязательной коллекции %s", key)
		}
	}
}

// TestWorkflowDraftPreservesBoundedInputFields verifies the fixture's select input retains its key, type, required flag and options through draft conversion; it does not exhaustively test input bounds.
// TestWorkflowDraftPreservesBoundedInputFields проверяет сохранение ключа, типа, required и options тестового select-поля при преобразовании черновика; все пределы входа здесь не перебираются.
func TestWorkflowDraftPreservesBoundedInputFields(t *testing.T) {
	t.Parallel()

	key := "priority"
	fields := []generated.WorkflowInputFieldInput{{
		Key: &key, Label: "Приоритет", Description: "Выберите срочность",
		ValueType: generated.WorkflowInputFieldInputValueTypeSELECT, Required: true, Options: []string{"Обычный", "Высокий"},
	}}
	draft := workflowDraft(generated.WorkflowInput{
		Name: "Обработка обращения", Purpose: "Подготовить ответ", CoordinatorAgentRef: "agt-coordinator",
		InputFields: &fields,
	})
	if len(draft.GetInputFields()) != 1 {
		t.Fatalf("поля входа потеряны: %#v", draft)
	}
	field := draft.GetInputFields()[0]
	if field.GetKey() != key || field.GetValueType() != "SELECT" || !field.GetRequired() || !reflect.DeepEqual(field.GetOptions(), []string{"Обычный", "Высокий"}) {
		t.Fatalf("поле входа искажено: %#v", field)
	}
}

// TestWorkflowRevisionPinsFollowSelectedBody covers draft, published, both and absent revisions, requiring the selected body and revision pin to agree while retaining separate pins and removing internal nested snapshots.
// TestWorkflowRevisionPinsFollowSelectedBody проверяет черновую, опубликованную, обе и отсутствующие ревизии: тело и выбранный pin должны совпадать, отдельные pins сохраняться, внутренние вложенные снимки удаляться.
func TestWorkflowRevisionPinsFollowSelectedBody(t *testing.T) {
	for _, test := range []struct {
		name             string
		draft, published bool
	}{
		{"draft", true, false}, {"published", false, true}, {"both", true, true}, {"neither", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			workflow := &controlplanev1.Workflow{Ref: "wfl_fixture", Version: 4}
			if test.draft {
				workflow.DraftVersion = &controlplanev1.WorkflowVersion{Ref: "wfv_draft", Version: 3, Revision: 3, State: controlplanev1.WorkflowState_WORKFLOW_STATE_DRAFT, Steps: []*controlplanev1.WorkflowStep{{Ref: "draft_step"}}}
			}
			if test.published {
				workflow.PublishedVersion = &controlplanev1.WorkflowVersion{Ref: "wfv_published", Version: 2, Revision: 2, State: controlplanev1.WorkflowState_WORKFLOW_STATE_PUBLISHED, Steps: []*controlplanev1.WorkflowStep{{Ref: "published_step"}}}
			}
			workflowReadinessFixture(workflow)
			view, err := messageMap(&controlplanev1.GetWorkflowResponse{Workflow: workflow})
			if err != nil {
				t.Fatal(err)
			}
			body := view["workflow"].(map[string]any)
			if _, exists := body["draftRevisionRef"]; exists != test.draft {
				t.Fatal("draft presence changed")
			}
			if _, exists := body["publishedRevisionRef"]; exists != test.published {
				t.Fatal("published presence changed")
			}
			if test.draft && body["draftRevisionRef"] != "wfv_draft" {
				t.Fatal("draft pin changed")
			}
			if test.published && body["publishedRevisionRef"] != "wfv_published" {
				t.Fatal("published pin changed")
			}
			selected, step := "wfv_draft", "draft_step"
			if test.published {
				selected, step = "wfv_published", "published_step"
			}
			if test.draft || test.published {
				if body["revisionRef"] != selected || body["steps"].([]any)[0].(map[string]any)["ref"] != step {
					t.Fatal("body and revision pin disagree")
				}
			} else if _, exists := body["revisionRef"]; exists {
				t.Fatal("invented revision pin")
			}
			if _, exists := body["draftVersion"]; exists {
				t.Fatal("private source shape leaked")
			}
		})
	}
}

// TestWorkflowRevisionRejectsInvalidOwnerPin rejects empty, short and path-like revision references in either owner-supplied draft or published snapshots without claiming exhaustive pin validation.
// TestWorkflowRevisionRejectsInvalidOwnerPin отклоняет пустые, короткие и похожие на путь ссылки ревизии в черновом и опубликованном снимках без заявления о полной проверке всех pins.
func TestWorkflowRevisionRejectsInvalidOwnerPin(t *testing.T) {
	for _, ref := range []string{"", "short", "wfv/invalid"} {
		for _, published := range []bool{false, true} {
			workflow := &controlplanev1.Workflow{Ref: "wfl_fixture"}
			version := &controlplanev1.WorkflowVersion{Ref: ref, Revision: 7}
			if published {
				workflow.PublishedVersion = version
			} else {
				workflow.DraftVersion = version
			}
			if _, err := messageMap(&controlplanev1.GetWorkflowResponse{Workflow: workflow}); err == nil {
				t.Fatal("invalid owner pin accepted")
			}
		}
	}
}

// TestNormalizeWorkflowInputFieldAddsEmptyOptions requires empty options for workflow inputs but not integration fields, whose required help string must instead be restored.
// TestNormalizeWorkflowInputFieldAddsEmptyOptions требует пустые options для входа процесса, но не integration fields, у которых должна восстанавливаться обязательная пустая help-строка.
func TestNormalizeWorkflowInputFieldAddsEmptyOptions(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.WorkflowInputField{Key: "company", Label: "Компания", ValueType: "TEXT"})
	if err != nil {
		t.Fatalf("normalize workflow input field: %v", err)
	}
	if options, ok := value["options"].([]any); !ok || len(options) != 0 {
		t.Fatalf("обязательная коллекция options отсутствует: %#v", value)
	}
	integration, err := messageMap(&controlplanev1.IntegrationConfigurationField{Key: "endpoint", Label: "Endpoint", ValueType: "TEXT"})
	if err != nil {
		t.Fatalf("normalize integration configuration field: %v", err)
	}
	if _, exists := integration["options"]; exists {
		t.Fatalf("поле options не должно добавляться IntegrationConfigurationField: %#v", integration)
	}
	if help, exists := integration["help"]; !exists || help != "" {
		t.Fatalf("обязательное поле help отсутствует: %#v", integration)
	}
}

// TestNormalizeSystemAssistantDoesNotExposeInternalLabel checks the synthetic system assistant's internal systemLabel is absent from its public JSON projection.
// TestNormalizeSystemAssistantDoesNotExposeInternalLabel проверяет отсутствие внутреннего systemLabel тестового системного помощника в публичной JSON-проекции.
func TestNormalizeSystemAssistantDoesNotExposeInternalLabel(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.SystemAssistant{
		Ref:                "ast_system0001",
		Version:            1,
		Name:               "Kodex",
		SystemLabel:        "internal-system-label",
		CorePromptRevision: "system-assistant-core-v1",
	})
	if err != nil {
		t.Fatalf("normalize system assistant: %v", err)
	}
	if _, exists := value["systemLabel"]; exists {
		t.Fatalf("внутренняя метка не должна попадать в публичный ответ: %#v", value)
	}
}

// TestNormalizeBootstrapDoesNotInventMembershipPermissions prevents a bootstrap platformRole/currentUser shape from receiving membership-only permissions through heuristic normalization.
// TestNormalizeBootstrapDoesNotInventMembershipPermissions запрещает добавлять membership-only permissions в bootstrap с platformRole/currentUser через эвристическую нормализацию.
func TestNormalizeBootstrapDoesNotInventMembershipPermissions(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.BootstrapState{
		Initialized:  true,
		PlatformRole: controlplanev1.PlatformRole_PLATFORM_ROLE_OWNER,
		CurrentUser: &controlplanev1.UserSummary{
			Ref:         "usr_owner0001",
			DisplayName: "Owner",
		},
	})
	if err != nil {
		t.Fatalf("normalize bootstrap: %v", err)
	}
	if _, exists := value["permissions"]; exists {
		t.Fatalf("bootstrap не должен получать поле membership permissions: %#v", value)
	}
}

// TestNormalizeRuntimeSecretHidesOwnerMaterializationIdentity supplies synthetic namespace/revision identity and requires both private fields to disappear from public secret metadata without reading actual secrets.
// TestNormalizeRuntimeSecretHidesOwnerMaterializationIdentity подставляет тестовые namespace и identity ревизии и требует удаления обоих закрытых полей публичного описания без чтения настоящих секретов.
func TestNormalizeRuntimeSecretHidesOwnerMaterializationIdentity(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.RuntimeSecret{
		Ref:             "sec_runtime0001",
		Version:         1,
		ProjectRef:      "prj_runtime0001",
		Name:            "API token",
		ValueType:       controlplanev1.RuntimeSecretValueType_RUNTIME_SECRET_VALUE_TYPE_STRING,
		State:           "ACTIVE",
		CurrentRevision: 1,
		Namespace:       "runtime-private",
		CurrentRevisionDescriptor: &controlplanev1.RuntimeSecretRevisionDescriptor{
			Revision:   1,
			Namespace:  "runtime-private",
			SecretName: "owner-secret-name",
			SecretKey:  "value",
		},
	})
	if err != nil {
		t.Fatalf("normalize runtime secret: %v", err)
	}
	for _, field := range []string{"namespace", "currentRevisionDescriptor"} {
		if _, exists := value[field]; exists {
			t.Fatalf("owner materialization field %s leaked: %#v", field, value)
		}
	}
}

// TestNormalizeRoleImageRecipeUsesPublicProjection removes the fixture's internal supply-chain pins, derives promotion readiness from its public reference and restores false sourceAvailable; it does not build or admit an image.
// TestNormalizeRoleImageRecipeUsesPublicProjection проверяет удаление внутренних supply-chain pins, вывод готовности из публичной ссылки и false sourceAvailable; образ не собирается и не допускается.
func TestNormalizeRoleImageRecipeUsesPublicProjection(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.RoleImageRecipe{
		Ref:                         "imgrec_fixture01",
		Version:                     2,
		ProjectRef:                  "prj_fixture01",
		RoleDefinitionRef:           "role_fixture01",
		Name:                        "Среда проверки",
		State:                       "ACTIVE",
		Generation:                  3,
		SpecSha256:                  "private-spec-pin",
		PolicyRevision:              4,
		PolicySha256:                "private-policy-pin",
		RoleRuntimeContractRevision: 5,
		RoleRuntimeContractSha256:   "private-contract-pin",
		PromotedImageReference:      "registry.example/image@sha256:public",
		Environment: &controlplanev1.RoleEnvironmentSelection{
			EnvironmentKey: "system-base",
		},
	})
	if err != nil {
		t.Fatalf("normalize role image recipe: %v", err)
	}
	for _, field := range []string{
		"specSha256",
		"policyRevision",
		"policySha256",
		"roleRuntimeContractRevision",
		"roleRuntimeContractSha256",
	} {
		if _, exists := value[field]; exists {
			t.Fatalf("внутреннее поле %s попало в публичный ответ: %#v", field, value)
		}
	}
	if value["promotedImageReady"] != true {
		t.Fatalf("готовность promotion не выведена из публичной ссылки: %#v", value)
	}
	if value["sourceAvailable"] != false {
		t.Fatalf("обязательный публичный допуск исходников отсутствует: %#v", value)
	}
}

// TestNormalizeArtifactSource checks the exact AGENT_RESULT artifact-source prefix projection without asserting artifact storage or scan behavior.
// TestNormalizeArtifactSource проверяет точную проекцию префикса источника AGENT_RESULT без проверки хранилища и сканирования файла.
func TestNormalizeArtifactSource(t *testing.T) {
	t.Parallel()
	value := map[string]any{"source": "ARTIFACT_SOURCE_AGENT_RESULT"}
	normalize(value)
	if value["source"] != "AGENT_RESULT" {
		t.Fatalf("источник artifact не нормализован: %#v", value)
	}
}

// TestNormalizeArtifactLifecycleState checks the DELETED artifact-lifecycle display value without deleting an artifact or exercising lifecycle transitions.
// TestNormalizeArtifactLifecycleState проверяет отображаемое значение DELETED жизненного цикла файла без удаления и выполнения переходов.
func TestNormalizeArtifactLifecycleState(t *testing.T) {
	t.Parallel()
	value := map[string]any{"lifecycleState": "ARTIFACT_LIFECYCLE_STATE_DELETED"}
	normalize(value)
	if value["lifecycleState"] != "DELETED" {
		t.Fatalf("lifecycle artifact не нормализован: %#v", value)
	}
}

// TestMessageMapNormalizesAccessBindingManagementKind checks the typed project-membership binding management enum becomes its public value, not a permission grant.
// TestMessageMapNormalizesAccessBindingManagementKind проверяет публичное значение типизированного enum управления привязкой проектного членства, а не выдачу прав.
func TestMessageMapNormalizesAccessBindingManagementKind(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.AccessBinding{
		ManagementKind: controlplanev1.AccessBindingManagementKind_ACCESS_BINDING_MANAGEMENT_KIND_PROJECT_MEMBERSHIP,
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["managementKind"] != "PROJECT_MEMBERSHIP" {
		t.Fatalf("access binding management kind is not public: %#v", value)
	}
}

// TestMessageMapNormalizesAttachmentSetEnumsToOpenAPIValues verifies the fixture's finalized set, session-turn purpose and nested interaction source retain their public enum values and item shape.
// TestMessageMapNormalizesAttachmentSetEnumsToOpenAPIValues проверяет публичные enum завершённого набора, цели хода сессии и вложенного источника взаимодействия с сохранением формы элемента.
func TestMessageMapNormalizesAttachmentSetEnumsToOpenAPIValues(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.AttachmentSet{
		Ref:     "aset-example",
		State:   controlplanev1.AttachmentSetState_ATTACHMENT_SET_STATE_FINALIZED,
		Purpose: controlplanev1.AttachmentSetPurpose_ATTACHMENT_SET_PURPOSE_SESSION_TURN,
		Source:  "CONTROL_CENTER",
		Items: []*controlplanev1.AttachmentSetItem{{
			ArtifactRef: "art-example",
			Source:      controlplanev1.ArtifactSource_ARTIFACT_SOURCE_INTERACTION_ATTACHMENT,
		}},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["state"] != "FINALIZED" || value["purpose"] != "SESSION_TURN" {
		t.Fatalf("attachment set enums are not public: %#v", value)
	}
	items, ok := value["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("attachment set items are invalid: %#v", value)
	}
	item, ok := items[0].(map[string]any)
	if !ok || item["source"] != "INTERACTION_ATTACHMENT" {
		t.Fatalf("attachment item source is not public: %#v", value)
	}
}

// TestMessageMapNormalizesProviderEnumsToOpenAPIValues checks account state and nested device-code authorization method/state projection using synthetic metadata, without authorizing a provider.
// TestMessageMapNormalizesProviderEnumsToOpenAPIValues проверяет отображение состояния аккаунта и вложенных метода и состояния device-code по тестовой metadata без авторизации провайдера.
func TestMessageMapNormalizesProviderEnumsToOpenAPIValues(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.ProviderAccount{
		Ref:     "pacc-example",
		State:   controlplanev1.ProviderAccountState_PROVIDER_ACCOUNT_STATE_AUTHORIZED,
		Enabled: true,
		Ready:   true,
		Authorization: &controlplanev1.ProviderAuthorization{
			Method: controlplanev1.ProviderAuthorizationMethod_PROVIDER_AUTHORIZATION_METHOD_DEVICE_CODE,
			State:  controlplanev1.ProviderAuthorizationState_PROVIDER_AUTHORIZATION_STATE_PENDING,
		},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["state"] != "AUTHORIZED" {
		t.Fatalf("provider account state is not public: %#v", value)
	}
	authorization, ok := value["authorization"].(map[string]any)
	if !ok || authorization["method"] != "DEVICE_CODE" || authorization["state"] != "PENDING" {
		t.Fatalf("provider authorization enums are not public: %#v", value)
	}
}

// TestMessageMapNormalizesSearchKindsToLocalizedKeys checks the RUN search-kind key loses its protobuf prefix; it does not perform search or verify translations.
// TestMessageMapNormalizesSearchKindsToLocalizedKeys проверяет удаление protobuf-префикса ключа RUN без выполнения поиска и проверки переводов.
func TestMessageMapNormalizesSearchKindsToLocalizedKeys(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.SearchResult{
		Kind: controlplanev1.SearchResultKind_SEARCH_RESULT_KIND_RUN,
		Ref:  "run-example", ProjectRef: "prj-example", Title: "Запуск", State: "ACTIVE",
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["kind"] != "RUN" {
		t.Fatalf("search kind leaked protobuf enum key: %#v", value)
	}
}

// TestMessageMapMaterializesRequiredProviderAccountZeroValues restores empty masked-account text and explicit disabled/not-ready booleans for a revoked synthetic account.
// TestMessageMapMaterializesRequiredProviderAccountZeroValues восстанавливает пустой masked-account и явные disabled/not-ready значения отозванного тестового аккаунта.
func TestMessageMapMaterializesRequiredProviderAccountZeroValues(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.ProviderAccount{
		Ref:   "pacc-revoked",
		State: controlplanev1.ProviderAccountState_PROVIDER_ACCOUNT_STATE_REVOKED,
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["externalAccountMasked"] != "" || value["enabled"] != false || value["ready"] != false {
		t.Fatalf("обязательные нулевые поля provider account потеряны: %#v", value)
	}
}

// TestMessageMapMaterializesRequiredRunEventsPageScalars preserves complete and currentSequence, including false/zero, plus an empty event array for synthetic page variants.
// TestMessageMapMaterializesRequiredRunEventsPageScalars сохраняет complete и currentSequence, включая false и ноль, и пустой массив событий в тестовых вариантах страницы.
func TestMessageMapMaterializesRequiredRunEventsPageScalars(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name     string
		sequence int64
		complete bool
	}{
		{name: "zero"},
		{name: "partial", sequence: 566},
		{name: "complete", sequence: 566, complete: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			value, err := messageMap(&controlplanev1.ListRunEventsResponse{CurrentSequence: test.sequence, Complete: test.complete})
			if err != nil {
				t.Fatal(err)
			}
			if complete, ok := value["complete"].(bool); !ok || complete != test.complete {
				t.Fatalf("required page completeness missing or changed: %#v", value)
			}
			if sequence, ok := value["currentSequence"].(float64); !ok || sequence != float64(test.sequence) {
				t.Fatalf("required page sequence missing or changed: %#v", value)
			}
			if events, ok := value["events"].([]any); !ok || len(events) != 0 {
				t.Fatal("empty events must remain an array")
			}
		})
	}
}

// TestRunEventsEndpointPreservesRequiredPageScalars exercises the generated route with a fake RPC for empty, partial-five-hundred and final-sixty-six pages, checking request pins, exact public keys, event order/identity and no-store JSON headers; no real event store is used.
// TestRunEventsEndpointPreservesRequiredPageScalars проверяет generated route с fake RPC на пустой, частичной странице из пятисот и последней из шестидесяти шести: pins запроса, точные ключи, порядок и identity событий и no-store JSON; настоящее хранилище не используется.
func TestRunEventsEndpointPreservesRequiredPageScalars(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name     string
		after    int64
		sequence int64
		count    int
		complete bool
	}{
		{name: "empty", complete: true},
		{name: "partial-500", sequence: 566, count: 500},
		{name: "final-66", after: 500, sequence: 566, count: 66, complete: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := &controlplanev1.ListRunEventsResponse{CurrentSequence: test.sequence, Complete: test.complete}
			for index := range test.count {
				event := cancellationProjectionEvent("RUN_CANCELLED")
				event.Ref, event.RunRef = fmt.Sprintf("revt_fixture%04d", index), "run_fixture01"
				event.Sequence = test.after + int64(index) + 1
				response.Events = append(response.Events, event)
			}
			client := &catalogRPCRecorder{response: response}
			writer := httptest.NewRecorder()
			// Exercise the generated route, fake RPC and final JSON together rather than only a DTO.
			// Проверяем вместе generated route, fake RPC и конечный JSON, а не только DTO.
			catalogTestHandler(client).ServeHTTP(writer, httptest.NewRequest("GET",
				fmt.Sprintf("/api/v1/runs/run_fixture01/events?afterSequence=%d&limit=500", test.after), nil))
			var body map[string]any
			if err := json.Unmarshal(writer.Body.Bytes(), &body); err != nil || writer.Code != http.StatusOK {
				t.Fatalf("invalid run events response: status=%d error=%v", writer.Code, err)
			}
			if complete, ok := body["complete"].(bool); !ok || complete != test.complete {
				t.Fatal("required wire completeness missing or changed")
			}
			if sequence, ok := body["currentSequence"].(float64); !ok || sequence != float64(test.sequence) {
				t.Fatal("required wire sequence missing or changed")
			}
			items, ok := body["items"].([]any)
			if !ok || len(items) != test.count || len(body) != 3 {
				t.Fatal("run events page keys or item count changed")
			}
			for index, item := range items {
				event, ok := item.(map[string]any)
				if !ok || event["sequence"] != float64(test.after+int64(index)+1) || event["runRef"] != "run_fixture01" {
					t.Fatal("run event order or identity changed")
				}
			}
			request, ok := client.request.(*controlplanev1.ListRunEventsRequest)
			if !ok || client.method != controlplanev1.PlatformQueryService_ListRunEvents_FullMethodName || request.RunRef != "run_fixture01" || request.AfterSequence != test.after || request.Limit != 500 {
				t.Fatal("run events request pins changed")
			}
			if writer.Header().Get("Content-Type") != "application/json" || writer.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("run events response headers changed")
			}
		})
	}
}

// TestRunEventsHTTPPreservesRedactedCursor checks owner-approved cursor-only positions retain
// their page position without diagnostic payload in the normal HTTP serializer.
// TestRunEventsHTTPPreservesRedactedCursor проверяет сохранение закрытой позиции истории без
// диагностического payload в штатном HTTP-ответе.
func TestRunEventsHTTPPreservesRedactedCursor(t *testing.T) {
	t.Parallel()
	ref := "evt_redacted_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	root := "run_fixture01"
	client := &catalogRPCRecorder{response: &controlplanev1.ListRunEventsResponse{
		CurrentSequence: 4, Complete: true, Events: []*controlplanev1.RunEvent{{
			Ref: ref, RunRef: root, Sequence: 4, GraphRevision: 7, Summary: " ",
			Type: controlplanev1.RunEventType_RUN_EVENT_TYPE_RUN_METADATA_UPDATED,
			Run: &controlplanev1.RunDelta{Ref: root, Version: 1, LastEventSequence: 4, GraphRevision: 7,
				State: controlplanev1.RunState_RUN_STATE_QUEUED, Usage: &controlplanev1.TokenUsage{}},
		}},
	}}
	writer := httptest.NewRecorder()
	catalogTestHandler(client).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/api/v1/runs/run_fixture01/events?afterSequence=3", nil))
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &body); err != nil || writer.Code != http.StatusOK || len(body.Items) != 1 {
		t.Fatalf("redacted event response: status=%d count=%d err=%v", writer.Code, len(body.Items), err)
	}
	item := body.Items[0]
	if item["ref"] != ref || item["runRef"] != root || item["sequence"] != float64(4) ||
		item["message"] != nil || item["modelMeasurement"] != nil || item["toolCall"] != nil || item["node"] != nil {
		t.Fatal("redacted position lost its exact cursor or gained content")
	}
}

// TestMessageMapMaterializesRequiredRuntimeEnvironmentEmptyStrings keeps required environment descriptions, empty variable values and tool description/usage strings in the nested public projection.
// TestMessageMapMaterializesRequiredRuntimeEnvironmentEmptyStrings сохраняет обязательные описания окружения, пустые значения переменных и строки описания и применения инструментов во вложенной проекции.
func TestMessageMapMaterializesRequiredRuntimeEnvironmentEmptyStrings(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.RuntimeEnvironmentSet{
		Ref:  "renv-example",
		Name: "Среда",
		CurrentVersion: &controlplanev1.RuntimeEnvironmentVersion{
			Values: []*controlplanev1.RuntimeEnvironmentValue{{Name: "EMPTY"}},
			Tools:  []*controlplanev1.RuntimeEnvironmentTool{{Name: "tool", Command: "tool"}},
		},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["description"] != "" {
		t.Fatalf("обязательное описание окружения потеряно: %#v", value)
	}
	version := value["currentVersion"].(map[string]any)
	item := version["values"].([]any)[0].(map[string]any)
	tool := version["tools"].([]any)[0].(map[string]any)
	if item["value"] != "" || tool["description"] != "" || tool["usageHint"] != "" {
		t.Fatalf("обязательные пустые строки окружения потеряны: %#v", version)
	}
}

// TestMessageMapNormalizesRunEventEnumsToOpenAPIValues checks event type/message kind and nested agent actor/tool state public enums without executing an agent or tool.
// TestMessageMapNormalizesRunEventEnumsToOpenAPIValues проверяет публичные enum типа события, вида сообщения и вложенных actor сотрудника и состояния инструмента без их запуска.
func TestMessageMapNormalizesRunEventEnumsToOpenAPIValues(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.RunEvent{
		Ref:         "evt-example",
		RunRef:      "run-example",
		Sequence:    1,
		Type:        controlplanev1.RunEventType_RUN_EVENT_TYPE_TURN_COMPLETED,
		MessageKind: controlplanev1.RunEventMessageKind_RUN_EVENT_MESSAGE_KIND_FINAL_MESSAGE,
		Actor: &controlplanev1.RunEventActor{
			Kind: controlplanev1.RunEventActorKind_RUN_EVENT_ACTOR_KIND_AGENT,
			Ref:  "agt-example",
			Name: "Исполнитель",
		},
		ToolCall: &controlplanev1.RunToolCall{
			Ref:   "tool-example",
			Tool:  "exec_command",
			State: controlplanev1.RunToolCallState_RUN_TOOL_CALL_STATE_SUCCEEDED,
		},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["type"] != "TURN_COMPLETED" || value["messageKind"] != "FINAL_MESSAGE" {
		t.Fatalf("enum события не соответствует OpenAPI: %#v", value)
	}
	actor, ok := value["actor"].(map[string]any)
	if !ok || actor["kind"] != "AGENT" {
		t.Fatalf("actor события не соответствует OpenAPI: %#v", value)
	}
	toolCall, ok := value["toolCall"].(map[string]any)
	if !ok || toolCall["state"] != "SUCCEEDED" {
		t.Fatalf("tool call события не соответствует OpenAPI: %#v", value)
	}
}

// TestMessageMapPreservesRunToolCallDefaults checks that an in-progress tool projects the public empty result, parameters and duration without inventing audit or grant references. A later receipt retains its real result and duration.
// TestMessageMapPreservesRunToolCallDefaults проверяет пустой результат, параметры и длительность выполняющегося инструмента без вымышленных ссылок на аудит или полномочия. Поздняя квитанция сохраняет фактический результат и длительность.
func TestMessageMapPreservesRunToolCallDefaults(t *testing.T) {
	t.Parallel()
	call := &controlplanev1.RunToolCall{
		Ref:   "tool-example",
		Tool:  "get_configuration_catalog",
		State: controlplanev1.RunToolCallState_RUN_TOOL_CALL_STATE_RUNNING,
	}
	event := &controlplanev1.RunEvent{
		Ref:      "evt-example",
		RunRef:   "run-example",
		Sequence: 1,
		Type:     controlplanev1.RunEventType_RUN_EVENT_TYPE_TOOL_CALL_RECORDED,
		ToolCall: call,
	}
	value, err := messageMap(&controlplanev1.ListRunEventsResponse{Events: []*controlplanev1.RunEvent{event}})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	projected := value["events"].([]any)[0].(map[string]any)["toolCall"].(map[string]any)
	if !reflect.DeepEqual(projected["safeParameters"], map[string]any{}) || projected["safeResult"] != "" || projected["durationMs"] != float64(0) {
		t.Fatalf("required tool call defaults missing: %#v", projected)
	}
	if projected["auditRef"] != nil || projected["grantRef"] != nil {
		t.Fatalf("optional tool call references were materialized: %#v", projected)
	}
	call.State = controlplanev1.RunToolCallState_RUN_TOOL_CALL_STATE_SUCCEEDED
	call.SafeResult = "get_configuration_catalog:completed"
	call.DurationMs = 23
	value, err = messageMap(event)
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	projected = value["toolCall"].(map[string]any)
	if projected["safeResult"] != call.SafeResult || projected["durationMs"] != float64(call.DurationMs) {
		t.Fatalf("tool call receipt lost its result or duration: %#v", projected)
	}
}

// TestNormalizeEnumCollections checks each synthetic nextActions entry loses its known prefix while retaining collection order.
// TestNormalizeEnumCollections проверяет удаление известного префикса каждого тестового nextActions с сохранением порядка коллекции.
func TestNormalizeEnumCollections(t *testing.T) {
	t.Parallel()
	value := map[string]any{"nextActions": []any{"NEXT_ACTION_OPEN", "NEXT_ACTION_CREATE_PROJECT"}}
	normalize(value)
	if !reflect.DeepEqual(value["nextActions"], []any{"OPEN", "CREATE_PROJECT"}) {
		t.Fatalf("enum collection не нормализована: %#v", value)
	}
}

// TestMessageMapNormalizesAccessEnumsToOpenAPIValues checks permission risk, scope and resource-kind enum collections retain public values without assigning access.
// TestMessageMapNormalizesAccessEnumsToOpenAPIValues проверяет публичные значения риска разрешения, областей и видов ресурсов без назначения доступа.
func TestMessageMapNormalizesAccessEnumsToOpenAPIValues(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.PermissionDefinition{
		Key:           "agent.launch",
		Risk:          controlplanev1.PermissionRisk_PERMISSION_RISK_WRITE,
		AllowedScopes: []controlplanev1.AccessScopeKind{controlplanev1.AccessScopeKind_ACCESS_SCOPE_KIND_RESOURCE_INSTANCE},
		ResourceKinds: []controlplanev1.AccessResourceKind{controlplanev1.AccessResourceKind_ACCESS_RESOURCE_KIND_AGENT},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["risk"] != "WRITE" {
		t.Fatalf("permission risk is not public: %#v", value)
	}
	if !reflect.DeepEqual(value["allowedScopes"], []any{"RESOURCE_INSTANCE"}) {
		t.Fatalf("permission scopes are not public: %#v", value)
	}
	if !reflect.DeepEqual(value["resourceKinds"], []any{"AGENT"}) {
		t.Fatalf("permission resources are not public: %#v", value)
	}
}

// TestMessageMapConvertsProtoInt64ToOpenAPIJSONNumber checks safe version conversion, required empty plan collections and preservation of an absent optional project reference.
// TestMessageMapConvertsProtoInt64ToOpenAPIJSONNumber проверяет безопасное преобразование версии, обязательные пустые коллекции плана и сохранение отсутствия необязательной ссылки проекта.
func TestMessageMapConvertsProtoInt64ToOpenAPIJSONNumber(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.AssistantPlan{Ref: "pln-example", Version: 7})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["version"] != float64(7) {
		t.Fatalf("version не преобразован в JSON number: %#v", value)
	}
	for _, key := range []string{"operations", "validationProblems", "nextActions"} {
		if items, ok := value[key].([]any); !ok || len(items) != 0 {
			t.Fatalf("пустая обязательная коллекция %s не материализована: %#v", key, value)
		}
	}
	if _, exists := value["projectRef"]; exists {
		t.Fatalf("отсутствующая optional ссылка ошибочно материализована: %#v", value)
	}
}

// TestMessageMapMaterializesZeroTokenUsage requires all seven synthetic usage counters to appear as numeric zero, not omitted fields; it does not obtain provider usage.
// TestMessageMapMaterializesZeroTokenUsage требует числовой ноль всех семи тестовых usage counters вместо отсутствующих полей без получения статистики провайдера.
func TestMessageMapMaterializesZeroTokenUsage(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.Run{
		Ref:        "run-example",
		ProjectRef: "prj_fixture01", Target: targetProto("AGENT", "agt_fixture01"),
		Usage: &controlplanev1.TokenUsage{},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	usage, ok := value["usage"].(map[string]any)
	if !ok {
		t.Fatalf("нулевой TokenUsage не материализован: %#v", value)
	}
	if usage["completeness"] != "UNKNOWN" {
		t.Fatal("legacy numeric zero was fabricated as measured zero")
	}
	for _, key := range []string{
		"totalTokens",
		"inputTokens",
		"cachedInputTokens",
		"cacheWriteInputTokens",
		"outputTokens",
		"reasoningOutputTokens",
		"modelContextWindow",
	} {
		if usage[key] != float64(0) {
			t.Fatalf("нулевое поле %s не материализовано как JSON number: %#v", key, usage)
		}
	}
}

// TestMessageMapUsageCompleteness distinguishes explicit measured zero from legacy UNKNOWN and
// partial subtotals in the actual public normalizer, rejecting unregistered protobuf enum values.
// TestMessageMapUsageCompleteness отличает измеренный ноль от legacy UNKNOWN и частичных подытогов
// в настоящем публичном normalizer, отвергая незарегистрированные значения protobuf enum.
func TestMessageMapUsageCompleteness(t *testing.T) {
	for quality, want := range map[controlplanev1.UsageCompleteness]string{
		controlplanev1.UsageCompleteness_USAGE_COMPLETENESS_UNSPECIFIED: "UNKNOWN",
		controlplanev1.UsageCompleteness_USAGE_COMPLETENESS_PARTIAL:     "PARTIAL",
		controlplanev1.UsageCompleteness_USAGE_COMPLETENESS_COMPLETE:    "COMPLETE",
	} {
		value, err := messageMap(&controlplanev1.TokenUsage{Completeness: quality})
		if err != nil || value["completeness"] != want || value["totalTokens"] != float64(0) {
			t.Fatal("public token measurement lost quality or measured zero")
		}
	}
	if _, err := messageMap(&controlplanev1.TokenUsage{Completeness: controlplanev1.UsageCompleteness(257)}); err == nil {
		t.Fatal("unknown protobuf usage quality accepted")
	}
}

// TestMessageMapMaterializesRequiredEmptyRuntimeConfigurationStrings checks empty safeEffectiveConfig and published overlay content remain present in the public configuration view.
// TestMessageMapMaterializesRequiredEmptyRuntimeConfigurationStrings проверяет присутствие пустых safeEffectiveConfig и content опубликованного overlay в публичной конфигурации.
func TestMessageMapMaterializesRequiredEmptyRuntimeConfigurationStrings(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.AgentRuntimeConfigurationView{
		OverlaySchema: runtimeOverlayFixture(),
		PublishedOverlay: &controlplanev1.ConfigOverlayVersion{
			Ref: "cov-example", Version: 1, Revision: 1, State: "PUBLISHED",
		},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if value["safeEffectiveConfig"] != "" {
		t.Fatalf("safeEffectiveConfig не материализован: %#v", value)
	}
	overlay, ok := value["publishedOverlay"].(map[string]any)
	if !ok || overlay["content"] != "" {
		t.Fatalf("пустой published overlay не материализован: %#v", value)
	}
}

// TestMessageMapDoesNotMaterializeAbsentOptionalScalar keeps expectedVersion absent when omitted from a synthetic mutation context rather than inventing optimistic-concurrency state.
// TestMessageMapDoesNotMaterializeAbsentOptionalScalar сохраняет отсутствие expectedVersion в тестовом mutation context без выдумывания состояния оптимистической конкуренции.
func TestMessageMapDoesNotMaterializeAbsentOptionalScalar(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.MutationContext{IdempotencyKey: "idem-example"})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	if _, exists := value["expectedVersion"]; exists {
		t.Fatalf("отсутствующее optional поле ошибочно материализовано: %#v", value)
	}
}

// TestMessageMapMaterializesNestedEmptyCollections requires an explicitly empty turns array inside the projected conversation list without dropping the containing conversation.
// TestMessageMapMaterializesNestedEmptyCollections требует явно пустой turns внутри списка диалогов без потери самого диалога.
func TestMessageMapMaterializesNestedEmptyCollections(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.ListAssistantConversationsResponse{
		Conversations: []*controlplanev1.AssistantConversation{{Ref: "cnv-example", Version: 1}},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	conversations, ok := value["conversations"].([]any)
	if !ok || len(conversations) != 1 {
		t.Fatalf("conversation list искажён: %#v", value)
	}
	conversation := conversations[0].(map[string]any)
	if turns, ok := conversation["turns"].([]any); !ok || len(turns) != 0 {
		t.Fatalf("пустой обязательный turns не материализован: %#v", conversation)
	}
}

// TestMessageMapNormalizesAssistantConversationToOpenAPIShape checks nested context defaults, plan enums, unapplied state, operation target/version and validation collections while preserving protobuf Struct parameters.
// TestMessageMapNormalizesAssistantConversationToOpenAPIShape проверяет вложенные defaults контекста, enum и неприменённое состояние плана, target/version и коллекции проверки с сохранением параметров protobuf Struct.
func TestMessageMapNormalizesAssistantConversationToOpenAPIShape(t *testing.T) {
	t.Parallel()
	targetVersion := int64(7)

	parameters, err := structpb.NewStruct(map[string]any{"name": "Продажи"})
	if err != nil {
		t.Fatalf("create parameters: %v", err)
	}
	value, err := messageMap(&controlplanev1.AssistantConversation{
		Ref: "cnv-example", Version: 3, Title: "Диалог", TitleSource: "SERVER_DEFAULT", TitleRevision: 1,
		Context: &controlplanev1.AssistantContextDescriptor{Route: "/onboarding"},
		Turns: []*controlplanev1.AssistantTurn{{
			Source: &controlplanev1.MessageSource{Origin: controlplanev1.MessageOrigin_MESSAGE_ORIGIN_ORDINARY},
			Ref:    "pln-example", Sequence: 2, Role: "ASSISTANT", State: "COMPLETED",
			Plan: &controlplanev1.AssistantPlan{
				Ref: "pln-example", Version: 1, Revision: 1, ConversationRef: "cnv-example",
				State: controlplanev1.AssistantPlanState_ASSISTANT_PLAN_STATE_DRAFT, AuditSummary: "Создать проект",
				ContentDigest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Operations: []*controlplanev1.AssistantPlanOperation{{
					Ref: "operation-001", Type: controlplanev1.AssistantPlanOperation_TYPE_CREATE_PROJECT,
					Action: controlplanev1.AssistantPlanOperation_ACTION_CREATE, TargetKind: "PROJECT", TargetName: "Продажи",
					TargetVersion: &targetVersion, Parameters: parameters,
				}},
			},
		}},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	context := value["context"].(map[string]any)
	for _, key := range []string{"entityKind", "entityRef", "entityName"} {
		if context[key] != "" {
			t.Fatalf("required assistant context field %s = %#v", key, context[key])
		}
	}
	turn := value["turns"].([]any)[0].(map[string]any)
	plan := turn["plan"].(map[string]any)
	if plan["state"] != "DRAFT" || plan["applied"] != false {
		t.Fatalf("assistant plan state is not public: %#v", plan)
	}
	operation := plan["operations"].([]any)[0].(map[string]any)
	if operation["type"] != "CREATE_PROJECT" || operation["action"] != "CREATE" {
		t.Fatalf("assistant operation enums are not public: %#v", operation)
	}
	target := operation["target"].(map[string]any)
	if target["kind"] != "PROJECT" || target["name"] != "Продажи" || target["version"] != float64(7) {
		t.Fatalf("assistant operation target is invalid: %#v", target)
	}
	if !reflect.DeepEqual(operation["parameters"], map[string]any{"name": "Продажи"}) {
		t.Fatalf("protobuf Struct was corrupted: %#v", operation["parameters"])
	}
	if problems, ok := operation["validationProblems"].([]any); !ok || len(problems) != 0 {
		t.Fatalf("assistant operation validation problems are invalid: %#v", operation)
	}
}

// TestAssistantResourceContextPreservesOwnerReadback preserves seven resource kinds, literal name/reference, exact version and owner-supplied operation list through projection without deriving new eligibility from resource kind.
// TestAssistantResourceContextPreservesOwnerReadback сохраняет семь видов ресурсов, literal имя и ссылку, точную версию и список операций владельца без вывода нового допуска из вида ресурса.
func TestAssistantResourceContextPreservesOwnerReadback(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"PROJECT", "AGENT", "WORKFLOW", "RUN", "FILE", "ENVIRONMENT", "INTEGRATION_CONNECTION"} {
		t.Run(kind, func(t *testing.T) {
			version := int64(7)
			value, err := messageMap(&controlplanev1.AssistantConversation{
				Ref: "cnv_fixture01", Version: 4,
				Context: &controlplanev1.AssistantContextDescriptor{Route: "/projects/prj_fixture01", EntityKind: kind,
					EntityRef: "resource_fixture01", EntityName: "TYPE_literal i18n:literal", EntityVersion: &version,
					AllowedOperations: []controlplanev1.AssistantPlanOperation_Type{controlplanev1.AssistantPlanOperation_TYPE_CHANGE_INTEGRATION_GRANT}},
			})
			if err != nil {
				t.Fatal(err)
			}
			context := value["context"].(map[string]any)
			if context["entityKind"] != kind || context["entityRef"] != "resource_fixture01" || context["entityName"] != "TYPE_literal i18n:literal" || context["entityVersion"] != float64(7) {
				t.Fatal("owner resource context changed during normalization")
			}
			operations := context["allowedOperations"].([]any)
			if len(operations) != 1 || operations[0] != "CHANGE_INTEGRATION_GRANT" {
				t.Fatal("resource kind changed owner operation eligibility")
			}
		})
	}
}

// TestMessageMapMaterializesEmptyAssistantPlanReceiptCollections renames operations to operationReceipts and restores empty conflicts/audit/created-resource collections without applying or forging a real plan receipt.
// TestMessageMapMaterializesEmptyAssistantPlanReceiptCollections проверяет переименование operations в operationReceipts и пустые conflicts/audit/created-resource коллекции без применения и подделки настоящего receipt.
func TestMessageMapMaterializesEmptyAssistantPlanReceiptCollections(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.AssistantPlanReceipt{
		Ref: "rcp-example", PlanRef: "pln-example", PlanRevision: 1,
		Outcome: "APPLIED", Operations: []*controlplanev1.AssistantPlanOperationReceipt{{
			OperationRef: "operation-001", ResourceRef: "prj-example", Outcome: "APPLIED", AuditRef: "aud-example",
		}},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	operationReceipts, ok := value["operationReceipts"].([]any)
	if !ok || len(operationReceipts) != 1 {
		t.Fatalf("assistant receipt operations are not normalized: %#v", value)
	}
	if _, exists := value["operations"]; exists {
		t.Fatalf("internal receipt operations leaked into the public response: %#v", value)
	}
	for _, key := range []string{"conflicts", "auditRefs", "createdResourceRefs"} {
		if items, ok := value[key].([]any); !ok || len(items) != 0 {
			t.Fatalf("empty assistant receipt collection %s is not materialized: %#v", key, value)
		}
	}
}

// TestMessageMapPreservesRunNodeIdentityWhileNormalizingRunTarget requires target type/ref/version projection without mistaking a graph node's agentRef for a RunTarget or losing node identity.
// TestMessageMapPreservesRunNodeIdentityWhileNormalizingRunTarget требует проекцию type/ref/version цели без ошибочного принятия agentRef узла графа за RunTarget и без потери identity узла.
func TestMessageMapPreservesRunNodeIdentityWhileNormalizingRunTarget(t *testing.T) {
	t.Parallel()
	value, err := messageMap(&controlplanev1.GetRunGraphResponse{
		Run: &controlplanev1.Run{
			Ref:        "run_example001",
			ProjectRef: "prj_fixture01",
			Target: func() *controlplanev1.RunTarget {
				target := targetProto("AGENT", "agt_example001")
				target.TargetVersion = 2
				return target
			}(),
		},
		Graph: &controlplanev1.RunGraph{
			RunRef: "run_example001",
			Nodes: []*controlplanev1.RunNode{{
				Ref: "nod_example001", RunRef: "run_example001", AgentRef: "agt_example001",
			}},
		},
	})
	if err != nil {
		t.Fatalf("messageMap() error = %v", err)
	}
	run := value["run"].(map[string]any)
	target := run["target"].(map[string]any)
	if target["type"] != "AGENT" || target["ref"] != "agt_example001" || target["version"] != float64(2) {
		t.Fatalf("run target не нормализован: %#v", target)
	}
	if _, leaked := target["targetVersion"]; leaked {
		t.Fatalf("private target version shape leaked: %#v", target)
	}
	nodes := value["graph"].(map[string]any)["nodes"].([]any)
	node := nodes[0].(map[string]any)
	if node["ref"] != "nod_example001" || node["agentRef"] != "agt_example001" {
		t.Fatalf("identity agent node искажена: %#v", node)
	}
}

// TestNormalizeFlattensAgentRuntimeWithExplicitReadiness flattens synthetic runtime metadata and supplies false readiness when omitted, without claiming the runtime is actually usable.
// TestNormalizeFlattensAgentRuntimeWithExplicitReadiness разворачивает тестовую runtime metadata и задаёт false готовности при отсутствии без заявления о настоящей работоспособности.
func TestNormalizeFlattensAgentRuntimeWithExplicitReadiness(t *testing.T) {
	t.Parallel()
	value := map[string]any{"runtime": map[string]any{
		"ref": "builtin-safe-runtime", "name": "Runtime", "revision": "runtime-v1",
		"provider": "provider", "model": "model",
	}}
	normalize(value)
	if _, exists := value["runtime"]; exists {
		t.Fatalf("вложенный runtime не удалён: %#v", value)
	}
	if value["runtimeRef"] != "builtin-safe-runtime" || value["runtimeReady"] != false {
		t.Fatalf("runtime агента нормализован неверно: %#v", value)
	}
}

// TestSafeAttachmentFileNameRemovesHeaderAndPathControls checks removal of control characters and slash separators plus the empty-name fallback; preserved dots show this display helper is not filesystem path confinement.
// TestSafeAttachmentFileNameRemovesHeaderAndPathControls проверяет удаление управляющих символов и slash-разделителей и запасное пустое имя; сохранённые точки показывают, что helper отображения не ограничивает файловые пути.
func TestSafeAttachmentFileNameRemovesHeaderAndPathControls(t *testing.T) {
	t.Parallel()

	if actual := safeAttachmentFileName(" ../отчёт\r\nX-Test: value\\.pdf "); actual != "..отчётX-Test: value.pdf" {
		t.Fatalf("небезопасное имя файла нормализовано неверно: %q", actual)
	}
	if actual := safeAttachmentFileName("\r\n/\\"); actual != "artifact" {
		t.Fatalf("пустое имя файла не заменено: %q", actual)
	}
}

// TestAgentAvatarSourceMatchesOpenAPI accepts the known ARTIFACT source projection and rejects an unspecified source without fetching avatar bytes.
// TestAgentAvatarSourceMatchesOpenAPI принимает проекцию известного ARTIFACT source и отклоняет неопределённый source без загрузки байтов аватара.
func TestAgentAvatarSourceMatchesOpenAPI(t *testing.T) {
	t.Parallel()

	value, err := messageMap(&controlplanev1.AgentAvatar{
		Source:           controlplanev1.AgentAvatar_SOURCE_ARTIFACT,
		ArtifactRef:      "art_avatar01",
		ArtifactRevision: 1,
		ContentPath:      "/api/v1/agents/agt_employee01/avatar/content",
	})
	if err != nil {
		t.Fatal(err)
	}
	if value["source"] != "ARTIFACT" {
		t.Fatalf("avatar source = %#v, want ARTIFACT", value["source"])
	}
	if _, err := messageMap(&controlplanev1.AgentAvatar{}); err == nil {
		t.Fatal("unspecified avatar source accepted")
	}
}

// TestLocalizeSafeErrorsResolvesOnlyExplicitMessageReferences checks explicit i18n markers, nested markers and safeErrorCode localization while retaining the fixture's unmarked ownerContent text.
// TestLocalizeSafeErrorsResolvesOnlyExplicitMessageReferences проверяет локализацию явных и вложенных i18n-маркеров и safeErrorCode с сохранением тестового ownerContent без маркера.
func TestLocalizeSafeErrorsResolvesOnlyExplicitMessageReferences(t *testing.T) {
	t.Parallel()

	value := map[string]any{
		"name":             "i18n:SYSTEM_ASSISTANT_NAME",
		"ownerContent":     "SYSTEM_ASSISTANT_NAME",
		"safeErrorCode":    "RUNTIME_UNAVAILABLE",
		"safeErrorMessage": "stale",
		"nested":           map[string]any{"title": "i18n:OWNER_GATE_REVIEW_TITLE"},
	}
	LocalizeSafeErrors(value, func(messageID string) string { return "localized:" + messageID })

	if value["name"] != "localized:SYSTEM_ASSISTANT_NAME" {
		t.Fatalf("явная ссылка на сообщение не локализована: %#v", value)
	}
	if value["ownerContent"] != "SYSTEM_ASSISTANT_NAME" {
		t.Fatalf("пользовательский текст ошибочно локализован: %#v", value)
	}
	if value["safeErrorMessage"] != "localized:RUNTIME_UNAVAILABLE" {
		t.Fatalf("безопасная ошибка не локализована: %#v", value)
	}
	nested := value["nested"].(map[string]any)
	if nested["title"] != "localized:OWNER_GATE_REVIEW_TITLE" {
		t.Fatalf("вложенная ссылка на сообщение не локализована: %#v", value)
	}
}

// TestWriteMessagePreservesCollectionAuthorityAndLocalizesCatalog checks page reshaping retains synthetic owner counts, readiness and actions while translating an explicit catalog marker; it does not verify real owner authorization or service readiness.
// TestWriteMessagePreservesCollectionAuthorityAndLocalizesCatalog проверяет сохранение тестовых счётчиков, готовности и действий владельца при перестройке страницы и переводе явного маркера; настоящие authorization и readiness сервиса не доказываются.
func TestWriteMessagePreservesCollectionAuthorityAndLocalizesCatalog(t *testing.T) {
	t.Parallel()

	writer := &localizingRecorder{ResponseRecorder: httptest.NewRecorder()}
	writeMessage(writer, http.StatusOK, &controlplanev1.ListIntegrationDefinitionsResponse{
		Definitions: []*controlplanev1.IntegrationDefinition{{
			Version:         3,
			Key:             "example",
			Name:            "i18n:INTEGRATION_EXAMPLE_NAME",
			Available:       true,
			ConnectionCount: 7,
		}},
		NextActions: []controlplanev1.NextAction{controlplanev1.NextAction_NEXT_ACTION_CREATE_CONNECTION},
		CoreReady:   true,
	}, "", "definitions")

	var value map[string]any
	if err := json.Unmarshal(writer.Body.Bytes(), &value); err != nil {
		t.Fatalf("декодировать response: %v", err)
	}
	items, _ := value["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "localized:INTEGRATION_EXAMPLE_NAME" {
		t.Fatalf("каталог не локализован: %#v", value)
	}
	definition := items[0].(map[string]any)
	if definition["connectionCount"] != float64(7) || definition["healthyConnectionCount"] != float64(0) {
		t.Fatalf("авторитетные агрегаты подключений потеряны: %#v", definition)
	}
	if ready, _ := value["coreReady"].(bool); !ready {
		t.Fatalf("core readiness потерян: %#v", value)
	}
	actions, _ := value["nextActions"].([]any)
	if len(actions) != 1 || actions[0] != "CREATE_CONNECTION" {
		t.Fatalf("авторитетные действия потеряны: %#v", value)
	}
}
