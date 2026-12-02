package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/usertext"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// TestWorkflowMetadataPatchWire verifies the editor's empty-step payload and optimistic version,
// public readback on success, and safe field/version failures at the HTTP boundary.
// TestWorkflowMetadataPatchWire проверяет тело формы без этапов и ожидаемую версию, публичный
// успешный ответ и безопасные причины отказа по полю и версии на HTTP-границе.
func TestWorkflowMetadataPatchWire(t *testing.T) {
	const path = "/api/v1/workflows/wfl_fixture01"
	const save = `{"name":"Новое название","purpose":"Новое назначение","coordinatorAgentRef":"agt_fixture01","executionMode":"MANAGER_DRIVEN","maxConcurrency":1,"timeoutSeconds":3600,"inputFields":[],"steps":[],"completionCriteria":""}`
	workflow := &cp.Workflow{Ref: "wfl_fixture01", Name: "Новое название", Purpose: "Новое назначение", Version: 4, State: cp.WorkflowState_WORKFLOW_STATE_DRAFT,
		DraftVersion: &cp.WorkflowVersion{Ref: "wfv_draft01", Version: 1, Revision: 1, State: cp.WorkflowState_WORKFLOW_STATE_DRAFT, MaxConcurrency: 1, TimeoutSeconds: 3600},
	}
	workflowReadinessFixture(workflow)
	client := &catalogRPCRecorder{response: &cp.UpdateWorkflowDraftResponse{Workflow: workflow}}
	texts, err := usertext.New()
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{control: &controlplaneclient.Client{Command: cp.NewPlatformCommandServiceClient(client)}, texts: texts}
	handler := server.localizationMiddleware(generated.Handler(server))
	writer := httptest.NewRecorder()
	handler.ServeHTTP(writer, managedTestRequest(http.MethodPatch, path, save))
	input, ok := client.request.(*cp.UpdateWorkflowDraftRequest)
	if writer.Code != http.StatusOK || !ok || input.GetWorkflowRef() != workflow.Ref || input.GetMutation().GetExpectedVersion() != 3 || input.GetMutation().GetIdempotencyKey() != "managed-fixture-01" ||
		input.GetDraft().GetName() != workflow.Name || input.GetDraft().GetPurpose() != workflow.Purpose || input.GetDraft().GetMaxConcurrency() != 1 || input.GetDraft().GetTimeoutSeconds() != 3600 || len(input.GetDraft().GetSteps()) != 0 {
		t.Fatalf("metadata PATCH lost its state or pins: status=%d", writer.Code)
	}
	var saved generated.Workflow
	if json.Unmarshal(writer.Body.Bytes(), &saved) != nil || saved.Name != workflow.Name || saved.Purpose != workflow.Purpose || saved.State != "DRAFT" || saved.Draft == nil || len(saved.Draft.Steps) != 0 {
		t.Fatal("metadata PATCH response did not preserve the empty draft")
	}
	for _, testcase := range []struct {
		body, code, title string
		failure           error
		status            int
	}{
		{`{"name":" ","purpose":"Valid"}`, "WORKFLOW_NAME_INVALID", "Введите название процесса длиной от 1 до 160 символов.", nil, http.StatusBadRequest},
		{`{"name":"Valid","purpose":" "}`, "WORKFLOW_PURPOSE_INVALID", "Введите назначение процесса длиной от 1 до 1 000 символов.", nil, http.StatusBadRequest},
		{save, "VERSION_OR_STATE_CONFLICT", "Объект изменился; проверьте актуальную версию и повторите действие", status.Error(codes.Aborted, "stale fixture version"), http.StatusPreconditionFailed},
	} {
		client.request, client.failure = nil, testcase.failure
		writer := httptest.NewRecorder()
		request := managedTestRequest(http.MethodPatch, path, testcase.body)
		request.Header.Set("Accept-Language", "ru")
		handler.ServeHTTP(writer, request)
		var problem generated.Problem
		if json.Unmarshal(writer.Body.Bytes(), &problem) != nil || writer.Code != testcase.status || problem.Code != testcase.code || problem.Title != testcase.title || (client.request != nil) != (testcase.failure != nil) {
			t.Fatalf("metadata PATCH did not preserve the safe failure %s: status=%d code=%s", testcase.code, writer.Code, problem.Code)
		}
	}
}

// TestWorkflowSaveAndReadPreserveDraftAlongsidePublication checks save and read retain separate
// draft and published bodies/revision pins without granting the draft published launch readiness.
// TestWorkflowSaveAndReadPreserveDraftAlongsidePublication проверяет сохранение отдельных тел и
// pins ревизий черновика и публикации при сохранении и чтении без переноса готовности
// опубликованного запуска на черновик.
func TestWorkflowSaveAndReadPreserveDraftAlongsidePublication(t *testing.T) {
	workflow := &cp.Workflow{Ref: "wfl_fixture01", Version: 4, State: cp.WorkflowState_WORKFLOW_STATE_DRAFT,
		DraftVersion: &cp.WorkflowVersion{Ref: "wfv_draft01", Version: 3, Revision: 3, State: cp.WorkflowState_WORKFLOW_STATE_DRAFT,
			Steps: []*cp.WorkflowStep{{Ref: "stage_saved", Purpose: "saved purpose"}}, InputFields: []*cp.WorkflowInputField{{Key: "draft_input"}}},
		PublishedVersion: &cp.WorkflowVersion{Ref: "wfv_published01", Version: 2, Revision: 2, State: cp.WorkflowState_WORKFLOW_STATE_PUBLISHED,
			Steps: []*cp.WorkflowStep{{Ref: "stage_published", Purpose: "published purpose"}}},
	}
	workflowReadinessFixture(workflow)
	workflow.LaunchReadiness.Reason = "UNPUBLISHED"
	for _, test := range []struct {
		method, path, body string
		response           proto.Message
	}{
		{"PATCH", "/api/v1/workflows/wfl_fixture01", `{"name":"Workflow","purpose":"Purpose","coordinatorAgentRef":"agt_fixture01"}`, &cp.UpdateWorkflowDraftResponse{Workflow: workflow}},
		{"GET", "/api/v1/workflows/wfl_fixture01", "", &cp.GetWorkflowResponse{Workflow: workflow}},
	} {
		t.Run(test.method, func(t *testing.T) {
			client := &catalogRPCRecorder{response: test.response}
			handler := generated.Handler(&Server{control: &controlplaneclient.Client{Query: cp.NewPlatformQueryServiceClient(client), Command: cp.NewPlatformCommandServiceClient(client)}})
			writer := httptest.NewRecorder()
			handler.ServeHTTP(writer, managedTestRequest(test.method, test.path, test.body))
			if writer.Code != 200 {
				t.Fatalf("workflow status: %d", writer.Code)
			}
			var result generated.Workflow
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Draft == nil || result.Draft.Ref != "wfv_draft01" || result.DraftRevisionRef == nil || *result.DraftRevisionRef != result.Draft.Ref || result.Draft.Version != 3 || result.Draft.Revision != 3 || result.Draft.Steps[0].Ref != "stage_saved" || result.Draft.InputFields[0].Key != "draft_input" {
				t.Fatal("saved draft body or pins lost")
			}
			if result.PublishedRevisionRef == nil || result.RevisionRef == nil || *result.RevisionRef != *result.PublishedRevisionRef || *result.RevisionRef != "wfv_published01" || result.Steps[0].Ref != "stage_published" {
				t.Fatal("published body or pin changed")
			}
			if result.LaunchReadiness.AllowedToSubmit || result.LaunchReadiness.Reason != "UNPUBLISHED" {
				t.Fatal("saved draft inherited published launch admission")
			}
		})
	}
}

// TestWorkflowReadRejectsMalformedDraftBesideValidPublication checks a valid published workflow
// cannot hide an invalid draft reference, version, revision or state from response validation.
// TestWorkflowReadRejectsMalformedDraftBesideValidPublication проверяет невозможность скрыть
// неверные ссылку, версию, ревизию либо состояние черновика за корректно опубликованным workflow
// при проверке ответа.
func TestWorkflowReadRejectsMalformedDraftBesideValidPublication(t *testing.T) {
	for _, draft := range []*cp.WorkflowVersion{
		{Ref: "bad/ref", Version: 3, Revision: 3, State: cp.WorkflowState_WORKFLOW_STATE_DRAFT},
		{Ref: "wfv_draft01", Version: 0, Revision: 3, State: cp.WorkflowState_WORKFLOW_STATE_DRAFT},
		{Ref: "wfv_draft01", Version: 3, Revision: 0, State: cp.WorkflowState_WORKFLOW_STATE_DRAFT},
		{Ref: "wfv_draft01", Version: 3, Revision: 3, State: cp.WorkflowState(999)},
	} {
		workflow := &cp.Workflow{Ref: "wfl_fixture01", Version: 4, DraftVersion: draft,
			PublishedVersion: &cp.WorkflowVersion{Ref: "wfv_published01", Version: 2, Revision: 2, State: cp.WorkflowState_WORKFLOW_STATE_PUBLISHED},
		}
		workflowReadinessFixture(workflow)
		client := &catalogRPCRecorder{response: &cp.GetWorkflowResponse{Workflow: workflow}}
		writer := httptest.NewRecorder()
		catalogTestHandler(client).ServeHTTP(writer, managedTestRequest("GET", "/api/v1/workflows/wfl_fixture01", ""))
		if writer.Code < 500 {
			t.Fatal("malformed draft was hidden by valid publication")
		}
	}
}
