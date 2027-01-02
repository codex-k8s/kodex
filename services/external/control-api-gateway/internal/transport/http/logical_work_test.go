package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestLogicalWorkPageWireBoundary proves the exact alias pins and typed logical response survive
// public projection without masquerading as a physical run page.
// TestLogicalWorkPageWireBoundary проверяет привязку точного локатора и публичную форму работ.
func TestLogicalWorkPageWireBoundary(t *testing.T) {
	at := timestamppb.New(time.Unix(1, 0).UTC())
	root, continued, project := "run_origin001", "run_continue1", "prj_fixture01"
	work := &controlplanev1.LogicalWork{
		RootRunRef: root, LatestRunRef: continued, ProjectRef: project, ExecutionRootRefs: []string{root, continued},
		EarliestActiveRootRef: root,
		Title:                 "Работа", InitiatorName: "Пользователь", LastUsedAt: at,
		Target: &controlplanev1.RunTarget{Target: &controlplanev1.RunTarget_WorkflowRef{WorkflowRef: "wfl_fixture01"},
			DisplayName: "Процесс", TargetVersion: 1},
		State:  controlplanev1.RunState_RUN_STATE_RUNNING,
		Source: controlplanev1.RunSource_RUN_SOURCE_CONTROL_CENTER,
		Sessions: []*controlplanev1.LogicalWorkSession{{
			AgentRef: "agt_fixture01", SessionRef: "ses_fixture01", RunRef: continued, Title: "Сотрудник",
			State: controlplanev1.RunState_RUN_STATE_RUNNING, LastUsedAt: at,
		}},
	}
	response := &controlplanev1.ListRunsResponse{Works: []*controlplanev1.LogicalWork{work}, Total: 1,
		Page: &controlplanev1.PageInfo{}, MatchedRunRef: continued}
	writer := httptest.NewRecorder()
	writeLogicalWorkPage(writer, response, project, continued)
	var page struct {
		Items []json.RawMessage `json:"items"`
		Works []struct {
			RootRunRef            string `json:"rootRunRef"`
			EarliestActiveRootRef string `json:"earliestActiveRootRef"`
			Initiator             string `json:"initiatorName"`
			Target                struct {
				Type        string `json:"type"`
				DisplayName string `json:"displayName"`
			} `json:"target"`
		} `json:"works"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &page); err != nil || writer.Code != http.StatusOK ||
		page.Total != 1 || page.Items == nil || len(page.Items) != 0 || len(page.Works) != 1 ||
		page.Works[0].RootRunRef != root || page.Works[0].Initiator != "Пользователь" ||
		page.Works[0].EarliestActiveRootRef != root ||
		page.Works[0].Target.Type != "WORKFLOW" || page.Works[0].Target.DisplayName != "Процесс" {
		t.Fatalf("logical page did not preserve required public fields: status=%d err=%v", writer.Code, err)
	}
	writer = httptest.NewRecorder()
	writeLogicalWorkPage(writer, response, project, "run_foreign01")
	if writer.Code != http.StatusBadGateway {
		t.Fatalf("wrong owner alias produced status %d", writer.Code)
	}
	for _, invalid := range []string{"", "run_foreign01"} {
		work.EarliestActiveRootRef = invalid
		if validLogicalWork(work) {
			t.Fatal("accepted a missing or foreign active execution")
		}
	}
	work.State = controlplanev1.RunState_RUN_STATE_SUCCEEDED
	work.EarliestActiveRootRef = continued
	if validLogicalWork(work) {
		t.Fatal("accepted an active execution after completion")
	}
	work.EarliestActiveRootRef = ""
	if !validLogicalWork(work) {
		t.Fatal("rejected a completed work without active executions")
	}
}

// TestLogicalWorkSessionOrdinals exercises both supported page versions over HTTP.
// Mixed, incomplete and duplicate groups never reach the browser.
// TestLogicalWorkSessionOrdinals проверяет обе версии страницы через HTTP.
// Смешанные, неполные группы и повторы не попадают в браузер.
func TestLogicalWorkSessionOrdinals(t *testing.T) {
	at := timestamppb.New(time.Unix(1, 0).UTC())
	one, two, zero, negative, gap := int32(1), int32(2), int32(0), int32(-1), int32(3)
	for _, tc := range []struct {
		name          string
		recent, first *int32
		want          int
	}{
		{"legacy", nil, nil, http.StatusOK},
		{"latest first", &two, &one, http.StatusOK},
		{"mixed", &two, nil, http.StatusBadGateway},
		{"zero", &zero, &one, http.StatusBadGateway},
		{"negative", &negative, &one, http.StatusBadGateway},
		{"gap", &gap, &one, http.StatusBadGateway},
		{"duplicate", &one, &one, http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := &controlplanev1.LogicalWork{
				RootRunRef: "run_origin001", LatestRunRef: "run_origin001", ExecutionRootRefs: []string{"run_origin001"},
				Title: "Работа", InitiatorName: "Пользователь", LastUsedAt: at,
				Target: &controlplanev1.RunTarget{Target: &controlplanev1.RunTarget_WorkflowRef{WorkflowRef: "wfl_fixture01"},
					DisplayName: "Процесс", TargetVersion: 1},
				State:  controlplanev1.RunState_RUN_STATE_SUCCEEDED,
				Source: controlplanev1.RunSource_RUN_SOURCE_CONTROL_CENTER,
				Sessions: []*controlplanev1.LogicalWorkSession{
					{SessionRef: "ses_fixture01", RunRef: "run_origin001", Title: "Проверка", State: controlplanev1.RunState_RUN_STATE_SUCCEEDED, LastUsedAt: at, TitleOrdinal: tc.recent},
					{SessionRef: "ses_fixture02", RunRef: "run_origin002", Title: "Проверка", State: controlplanev1.RunState_RUN_STATE_SUCCEEDED, LastUsedAt: at, TitleOrdinal: tc.first},
				},
			}
			response := &controlplanev1.ListRunsResponse{Works: []*controlplanev1.LogicalWork{work}, Total: 1, Page: &controlplanev1.PageInfo{}}
			writer := httptest.NewRecorder()
			writeLogicalWorkPage(writer, response, "", "")
			if writer.Code != tc.want {
				t.Fatalf("logical page status = %d, want %d", writer.Code, tc.want)
			}
			if tc.want != http.StatusOK {
				return
			}
			var page struct {
				Works []struct {
					Sessions []struct {
						TitleOrdinal *int32 `json:"titleOrdinal"`
					} `json:"sessions"`
				} `json:"works"`
			}
			if json.Unmarshal(writer.Body.Bytes(), &page) != nil || len(page.Works) != 1 || len(page.Works[0].Sessions) != 2 {
				t.Fatal("invalid logical page")
			}
			for index, session := range page.Works[0].Sessions {
				expected := work.Sessions[index].TitleOrdinal
				if (session.TitleOrdinal == nil) != (expected == nil) || expected != nil && *session.TitleOrdinal != *expected {
					t.Fatal("session ordinal changed during projection")
				}
			}
		})
	}
}
