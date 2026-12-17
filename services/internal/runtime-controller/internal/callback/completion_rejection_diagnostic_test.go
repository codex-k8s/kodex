package callback

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// TestCompletionRejectionDiagnosticBoundary drives the local completion route
// through payload, provenance and owner-RPC failures, unauthorized calls,
// success and intent conflict, checking exact safe log fields and no rejected cleanup.
// TestCompletionRejectionDiagnosticBoundary проверяет локальный маршрут завершения
// при отказах payload, происхождения и owner RPC, отсутствии авторизации, успехе
// и конфликте намерений. Сверяет поля журнала и отсутствие очистки при отказе.
func TestCompletionRejectionDiagnosticBoundary(t *testing.T) {
	for _, scenario := range []string{"malformed", "unknown field", "invalid payload", "revision", "attempt", "provider binding", "owner unavailable", "owner permission", "unauthorized", "header mismatch", "success", "owner conflict", "folder", "invalid folder"} {
		t.Run(scenario, func(t *testing.T) {
			manager, kube, input, _, ticket := providerCredentialRefreshRouteFixture(t)
			var logs bytes.Buffer
			client := &diagnosticCompletionClient{before: func() {
				if logs.Len() != 0 {
					t.Fatal("observation preceded rejecting owner RPC")
				}
			}}
			payload := runtimecontract.RunnerCompletionRequest{RuntimeRevisionDigest: input.RuntimeRevisionDigest, Attempt: input.Attempt, Success: false, SafeErrorCode: "PROVIDER_UNAVAILABLE", ResultSummary: "PRIVATE_PAYLOAD_SENTINEL"}
			wantStatus, wantStage, wantCode, calls := http.StatusBadRequest, "PAYLOAD", "InvalidArgument", 0
			switch scenario {
			case "invalid payload":
				payload.Usage = runtimecontract.TokenUsage{TotalTokens: 1, InputTokens: 2}
			case "revision":
				payload.RuntimeRevisionDigest = strings.Repeat("f", 64)
			case "attempt":
				payload.Attempt++
			case "provider binding":
				payload.Success, payload.SafeErrorCode = false, "PROVIDER_UNAVAILABLE"
				payload.ProviderDiagnostic = completionDiagnostic(input)
				payload.ProviderDiagnostic.InputDigest = strings.Repeat("f", 64)
			case "owner unavailable", "owner permission":
				code := codes.Unavailable
				wantStatus = http.StatusServiceUnavailable
				if scenario == "owner permission" {
					code, wantStatus = codes.PermissionDenied, http.StatusNotFound
				}
				client.err = status.Error(code, "PRIVATE_OWNER_SENTINEL")
				wantStage, wantCode, calls = "OWNER_RPC", code.String(), 1
			case "unauthorized", "header mismatch":
				wantStatus, wantStage = http.StatusNotFound, ""
			case "success", "owner conflict", "folder", "invalid folder":
				payload.Success, payload.SafeErrorCode = true, ""
				path, _ := runtimecontract.NativeSessionExportPath("ses_synthetic", 1)
				payload.NativeSession = &runtimecontract.NativeSessionCheckpoint{SessionID: "ses_synthetic", Version: runtimecontract.OpenCodeVersion, Generation: 1, RelativePath: path, SHA256: strings.Repeat("a", 64), SizeBytes: 800}
				if input.WorkspaceStorage != nil {
					payload.NativeSession.WorkspaceRef = input.WorkspaceStorage.WorkspaceRef
					payload.NativeSession.WorkspaceGeneration = input.WorkspaceStorage.Generation
				}
				wantStatus, wantStage, calls = http.StatusNoContent, "", 1
				if scenario == "folder" || scenario == "invalid folder" || scenario == "owner conflict" {
					content := []byte{0, 255}
					digest := sha256.Sum256(content)
					payload.Artifacts = []runtimecontract.RunnerArtifact{{FolderPath: "PRIVATE_PAYLOAD_SENTINEL/Итог", FileName: "file.bin", MediaType: "application/octet-stream", Content: content, SHA256: hex.EncodeToString(digest[:])}}
					if scenario == "invalid folder" {
						payload.Artifacts[0].FolderPath += "/.."
						wantStatus, wantStage, calls = http.StatusBadRequest, "PAYLOAD", 0
					}
				}
				if scenario == "owner conflict" {
					client.err = status.Error(codes.AlreadyExists, "PRIVATE_OWNER_SENTINEL")
					wantStatus, wantStage, wantCode = http.StatusConflict, "OWNER_RPC", codes.AlreadyExists.String()
				}
			}
			raw, _ := json.Marshal(payload)
			if scenario == "malformed" {
				raw = []byte(`{"private":"PRIVATE_BODY_SENTINEL"`)
			}
			if scenario == "unknown field" {
				raw = append(raw[:len(raw)-1], []byte(`,"private":"PRIVATE_BODY_SENTINEL"}`)...)
			}
			server := &Server{manager: manager, coordinator: NewCoordinator(), config: Config{RequestTimeout: time.Second}, control: &controlplaneclient.Client{Runtime: client}, logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			done := server.coordinator.Register(input)
			request := httptest.NewRequest(http.MethodPost, "/v1/executions/"+input.LeaseRef+"/complete", bytes.NewReader(raw))
			request.Header.Set("Authorization", "Bearer "+ticket)
			bindTestExecutionHeaders(request, input, "complete")
			if scenario == "unauthorized" {
				request.Header.Set("Authorization", "Bearer "+strings.Repeat("0", 64))
			}
			if scenario == "header mismatch" {
				request.Header.Set("X-Kodex-Run-Ref", "run_PRIVATE_REQUEST_SENTINEL")
			}
			response := httptest.NewRecorder()
			server.route(response, request)
			if response.Code != wantStatus || len(client.requests) != calls {
				t.Fatalf("status=%d calls=%d", response.Code, len(client.requests))
			}
			select {
			case <-done:
				if wantStatus != http.StatusNoContent {
					t.Fatal("rejected completion closed the coordinator")
				}
			default:
				if wantStatus == http.StatusNoContent {
					t.Fatal("accepted completion left the coordinator active")
				}
			}
			if scenario == "owner conflict" && (response.Flushed || response.Body.String() != "runtime state conflict\n") {
				t.Fatal("completion conflict did not return the fixed rejection")
			}
			if scenario == "folder" || scenario == "owner conflict" {
				files := client.requests[0].GetArtifacts()
				if len(files) != 1 || files[0].GetFolderPath() != payload.Artifacts[0].FolderPath || files[0].GetFileName() != payload.Artifacts[0].FileName || !bytes.Equal(files[0].GetContent(), payload.Artifacts[0].Content) {
					t.Fatal("completion lost original folder or bytes")
				}
			}
			if wantStage == "" {
				if logs.Len() != 0 {
					t.Fatal("non-rejection acquired diagnostic")
				}
			} else {
				var record map[string]any
				if json.Unmarshal(logs.Bytes(), &record) != nil {
					t.Fatal("expected exactly one JSON observation")
				}
				if record["msg"] != "runtime completion rejected" || record["completion_stage"] != wantStage || record["grpc_code"] != wantCode {
					t.Fatal("incorrect closed classification")
				}
				for key, value := range map[string]any{"run_ref": input.RunRef, "node_ref": input.NodeRef, "session_ref": input.SessionRef, "turn_ref": input.TurnRef, "attempt": float64(input.Attempt), "runtime_revision_digest": input.RuntimeRevisionDigest, "input_digest": input.InputDigest, "execution_binding_digest": input.ExecutionBindingDigest} {
					if record[key] != value {
						t.Fatalf("trusted binding missing: %s", key)
					}
				}
				wantReason := "PROVENANCE"
				switch scenario {
				case "malformed", "unknown field":
					wantReason = "DECODE"
				case "invalid payload", "invalid folder":
					wantReason = "VALIDATE"
				case "provider binding":
					wantReason = "PROVIDER_DIAGNOSTIC"
				case "owner unavailable", "owner permission", "owner conflict":
					wantReason = "RPC_REJECTED"
				}
				if record["completion_reason"] != wantReason || len(record) != 14 {
					t.Fatal("unexpected diagnostic attributes")
				}
			}
			for _, secret := range []string{"PRIVATE_PAYLOAD_SENTINEL", "PRIVATE_OWNER_SENTINEL", "PRIVATE_BODY_SENTINEL", "PRIVATE_REQUEST_SENTINEL", ticket, input.LeaseFence} {
				if secret != "" && (strings.Contains(logs.String(), secret) || strings.Contains(response.Body.String(), secret)) {
					t.Fatal("private data disclosed")
				}
			}
			for _, action := range kube.Actions() {
				if wantStatus != http.StatusNoContent && action.GetVerb() == "delete" {
					t.Fatal("rejected completion cleaned up workload")
				}
			}
		})
	}
}

// TestCompletionRejectionDiagnosticClosedEnums checks normalization of OK and
// unknown numeric codes to Unknown, all canonical failure codes, closed stage/
// reason pairs and a missing logger without reflecting arbitrary input.
// TestCompletionRejectionDiagnosticClosedEnums проверяет замену OK и неизвестных
// числовых кодов на Unknown, все канонические коды отказа, закрытые пары стадии
// и причины, а также отсутствие logger без отражения произвольного ввода.
func TestCompletionRejectionDiagnosticClosedEnums(t *testing.T) {
	input := runtimecontract.RunnerInput{RunRef: "run_fixture", NodeRef: "nod_fixture", SessionRef: "ses_fixture", TurnRef: "trn_fixture", Attempt: 1}
	for _, code := range []codes.Code{codes.OK, codes.Canceled, codes.Unknown, codes.InvalidArgument, codes.DeadlineExceeded, codes.NotFound, codes.AlreadyExists, codes.PermissionDenied, codes.ResourceExhausted, codes.FailedPrecondition, codes.Aborted, codes.OutOfRange, codes.Unimplemented, codes.Internal, codes.Unavailable, codes.DataLoss, codes.Unauthenticated, codes.Code(999999)} {
		var logs bytes.Buffer
		server := &Server{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
		server.logCompletionRejection(t.Context(), input, completionOwnerRPCStage, completionRPCRejectedReason, code)
		var record map[string]any
		if json.Unmarshal(logs.Bytes(), &record) != nil {
			t.Fatal("missing normalized observation")
		}
		want := code
		if code == codes.OK || code == codes.Code(999999) {
			want = codes.Unknown
		}
		if record[completionCodeKey] != want.String() || strings.Contains(logs.String(), "999999") {
			t.Fatal("unknown code escaped closed set")
		}
	}
	for _, pair := range [][2]string{{"PRIVATE_STAGE_SENTINEL", completionRPCRejectedReason}, {completionOwnerRPCStage, "PRIVATE_REASON_SENTINEL"}, {completionPayloadStage, completionRPCRejectedReason}} {
		var logs bytes.Buffer
		server := &Server{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
		server.logCompletionRejection(t.Context(), input, pair[0], pair[1], codes.Unknown)
		if logs.Len() != 0 {
			t.Fatal("unknown stage/reason escaped closed set")
		}
	}
	(&Server{}).logCompletionRejection(t.Context(), input, completionPayloadStage, completionDecodeReason, codes.InvalidArgument)
}

// TestCompletionReceiptAfterLostResponse drives two independently decoded deliveries through
// the same authorized route. The synthetic owner times out first and then accepts the exact
// request as a matching receipt. Only the second response permits local cleanup.
// TestCompletionReceiptAfterLostResponse проводит две независимо декодированные доставки
// через один авторизованный маршрут. Владелец сначала имитирует таймаут, затем подтверждает
// совпавшую квитанцию для того же запроса. Только второй ответ разрешает локальную очистку.
func TestCompletionReceiptAfterLostResponse(t *testing.T) {
	manager, kube, input, _, ticket := providerCredentialRefreshRouteFixture(t)
	client := &diagnosticCompletionClient{before: func() {}}
	var logs bytes.Buffer
	server := &Server{manager: manager, coordinator: NewCoordinator(), config: Config{RequestTimeout: time.Second},
		control: &controlplaneclient.Client{Runtime: client}, logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	done := server.coordinator.Register(input)
	path, err := runtimecontract.NativeSessionExportPath("ses_synthetic", 1)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := &runtimecontract.NativeSessionCheckpoint{SessionID: "ses_synthetic", Version: runtimecontract.OpenCodeVersion, Generation: 1, RelativePath: path, SHA256: strings.Repeat("a", 64), SizeBytes: 800}
	if input.WorkspaceStorage != nil {
		checkpoint.WorkspaceRef, checkpoint.WorkspaceGeneration = input.WorkspaceStorage.WorkspaceRef, input.WorkspaceStorage.Generation
	}
	content := []byte("PRIVATE_FILE_SENTINEL")
	digest := sha256.Sum256(content)
	body, err := json.Marshal(runtimecontract.RunnerCompletionRequest{
		RuntimeRevisionDigest: input.RuntimeRevisionDigest, Attempt: input.Attempt,
		Success: true, NativeSession: checkpoint, ResultSummary: "PRIVATE_SUMMARY_SENTINEL",
		Artifacts: []runtimecontract.RunnerArtifact{{FolderPath: "Итог", FileName: "result.txt", MediaType: "text/plain", Content: content, SHA256: hex.EncodeToString(digest[:])}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{http.StatusGatewayTimeout, http.StatusNoContent} {
		client.err = nil
		if i == 0 {
			client.err = status.Error(codes.DeadlineExceeded, "PRIVATE_OWNER_SENTINEL")
		}
		kube.ClearActions()
		logs.Reset()
		request := httptest.NewRequest(http.MethodPost, "/v1/executions/"+input.LeaseRef+"/complete", bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+ticket)
		bindTestExecutionHeaders(request, input, "complete")
		response := httptest.NewRecorder()
		server.route(response, request)
		if response.Code != want || len(client.requests) != i+1 {
			t.Fatalf("delivery %d status=%d calls=%d", i+1, response.Code, len(client.requests))
		}
		if strings.Contains(logs.String()+response.Body.String(), "PRIVATE_") {
			t.Fatal("completion delivery disclosed private data")
		}
		deleted := 0
		for _, action := range kube.Actions() {
			if action.GetVerb() == "delete" {
				if i == 0 {
					t.Fatal("uncertain completion deleted resources")
				}
				if action.GetResource().Resource == "pods" {
					deleted++
				}
			}
		}
		select {
		case <-done:
			if i == 0 {
				t.Fatal("uncertain completion closed the coordinator")
			}
		default:
			if i != 0 {
				t.Fatal("receipt did not close the coordinator")
			}
		}
		if i == 1 && (deleted != 1 || !response.Flushed || logs.Len() != 0 || !proto.Equal(client.requests[0], client.requests[1])) {
			t.Fatal("receipt replay changed intent, acknowledgment or cleanup")
		}
	}
}
