package callback

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
)

// completionDiagnostic builds an exact-bound synthetic notification-failure
// observation for callback tests; it is not evidence from a running provider.
// completionDiagnostic собирает точно привязанное синтетическое наблюдение
// ошибки уведомления для callback-тестов, не свидетельство работающего провайдера.
func completionDiagnostic(input runtimecontract.RunnerInput) *runtimecontract.ProviderFailureDiagnostic {
	return &runtimecontract.ProviderFailureDiagnostic{Schema: runtimecontract.ProviderFailureDiagnosticSchema,
		RuntimeRevisionDigest: input.RuntimeRevisionDigest, InputDigest: input.InputDigest, ExecutionBindingDigest: input.ExecutionBindingDigest,
		SessionRef: input.SessionRef, TurnRef: input.TurnRef, Attempt: input.Attempt,
		Kind: "REQUEST_FAILURE", Stage: "TERMINAL_WAIT", Class: "PROVIDER", Detail: "NOTIFICATION_INVALID",
		Notification: "thread/tokenUsage/updated", NotificationError: "TOKEN_USAGE_LAST_EXCEEDS_TOTAL", AccountRead: "NONE"}
}

// diagnosticCompletionClient records each authorized stream and supplies its final RPC status.
// diagnosticCompletionClient сохраняет каждый авторизованный поток и задаёт итоговый статус RPC.
type diagnosticCompletionClient struct {
	cp.RuntimeWorkServiceClient
	err        error
	incomplete bool
	requests   []*cp.CompleteExecutionManifest
	streams    []*diagnosticCompletionStream
	before     func()
	onSend     func(*cp.CompleteExecutionRequest) error
}

// CompleteExecution opens a fresh synthetic stream without observing a successful delivery yet.
// CompleteExecution открывает новый тестовый поток без предварительного подтверждения доставки.
func (client *diagnosticCompletionClient) CompleteExecution(ctx context.Context, _ ...grpc.CallOption) (cp.RuntimeWorkService_CompleteExecutionClient, error) {
	if client.before != nil {
		client.before()
	}
	stream := &diagnosticCompletionStream{client: client, ctx: ctx}
	client.streams = append(client.streams, stream)
	return stream, nil
}

// diagnosticCompletionStream tracks frame ordering, cancellation and terminal receipt reads.
// diagnosticCompletionStream учитывает порядок кадров, отмену и чтение итоговой квитанции.
type diagnosticCompletionStream struct {
	grpc.ClientStream
	client                     *diagnosticCompletionClient
	ctx                        context.Context
	started, committed, closed bool
	chunks                     []*cp.CompletionChunk
}

// Send rejects misplaced frames and permits early simulated owner rejections at each step.
// Send отклоняет кадры вне очереди и позволяет моделировать ранний отказ на каждом шаге.
func (stream *diagnosticCompletionStream) Send(frame *cp.CompleteExecutionRequest) error {
	if stream.client.onSend != nil {
		if err := stream.client.onSend(frame); err != nil {
			return err
		}
	}
	switch {
	case !stream.started && frame.GetManifest() != nil:
		stream.started = true
		stream.client.requests = append(stream.client.requests, frame.GetManifest())
	case stream.started && !stream.committed && frame.GetChunk() != nil:
		stream.chunks = append(stream.chunks, frame.GetChunk())
	case stream.started && !stream.committed && frame.GetCommit():
		stream.committed = true
	default:
		return status.Error(codes.InvalidArgument, "unexpected completion frame")
	}
	return nil
}

// CloseAndRecv returns the configured status, including early rejection before commit.
// CloseAndRecv возвращает заданный статус, включая ранний отказ до фиксации.
func (stream *diagnosticCompletionStream) CloseAndRecv() (*cp.CompleteExecutionResponse, error) {
	if stream.closed {
		return nil, status.Error(codes.FailedPrecondition, "completion receipt already read")
	}
	stream.closed = true
	if stream.client.err != nil {
		return nil, stream.client.err
	}
	if stream.client.incomplete {
		return &cp.CompleteExecutionResponse{Run: &cp.Run{}}, nil
	}
	return &cp.CompleteExecutionResponse{Run: &cp.Run{}, Graph: &cp.RunGraph{}}, nil
}

// TestProviderCompletionDiagnosticOwnerCommitBeforeCleanup checks local route
// ordering: a nil mock owner result permits one safe pre-cleanup observation,
// whereas conflict, failure, success and rejected bindings do not fabricate it.
// TestProviderCompletionDiagnosticOwnerCommitBeforeCleanup проверяет порядок
// локального маршрута: nil от mock владельца допускает одно безопасное наблюдение
// до очистки. Конфликт, ошибка, успех и неверные привязки не подделывают его.
func TestProviderCompletionDiagnosticOwnerCommitBeforeCleanup(t *testing.T) {
	for _, scenario := range []string{"exact", "overload", "overload missing", "overload quota", "overload input", "interrupted", "native stop", "timeout first", "auth first", "workspace", "workspace mismatched code", "missing", "CP error", "owner conflict", "success", "unauthorized", "input", "execution", "session", "turn", "attempt", "private enum"} {
		t.Run(scenario, func(t *testing.T) {
			manager, kube, input, _, ticket := providerCredentialRefreshRouteFixture(t)
			var logs bytes.Buffer
			client := &diagnosticCompletionClient{before: func() {
				if logs.Len() != 0 {
					t.Error("diagnostic claimed commit before owner proof")
				}
			}}
			if scenario == "CP error" {
				client.err = status.Error(codes.Unavailable, "PRIVATE_OWNER_SENTINEL")
			}
			if scenario == "owner conflict" {
				client.err = status.Error(codes.AlreadyExists, "PRIVATE_OWNER_SENTINEL")
			}
			payload := runtimecontract.RunnerCompletionRequest{RuntimeRevisionDigest: input.RuntimeRevisionDigest, Attempt: input.Attempt,
				SafeErrorCode: "PROVIDER_UNAVAILABLE", ResultSummary: "PRIVATE_SUMMARY_SENTINEL",
				Usage: runtimecontract.TokenUsage{Completeness: runtimecontract.UsagePartial, TotalTokens: 3, InputTokens: 2, OutputTokens: 1}, ProviderDiagnostic: completionDiagnostic(input)}
			wantStatus, calls := http.StatusNoContent, 1
			switch scenario {
			case "overload", "overload missing", "overload quota", "overload input":
				payload.SafeErrorCode = runtimecontract.ProviderOverloadedFailureCode
				payload.ProviderDiagnostic.Kind, payload.ProviderDiagnostic.Stage, payload.ProviderDiagnostic.Detail = "TERMINAL_FAILURE", "TERMINAL_RESULT", "NONE"
				payload.ProviderDiagnostic.Notification, payload.ProviderDiagnostic.NotificationError = "NONE", "NONE"
				payload.ProviderDiagnostic.TerminalCode = "server_overloaded"
				if scenario != "overload" {
					wantStatus, calls = http.StatusBadRequest, 0
				}
				switch scenario {
				case "overload missing":
					payload.ProviderDiagnostic = nil
				case "overload quota":
					payload.ProviderDiagnostic.TerminalCode = "usage_limit_exceeded"
				case "overload input":
					payload.ProviderDiagnostic.InputDigest = strings.Repeat("f", 64)
				}
			case "native stop", "timeout first", "auth first":
				payload.ProviderDiagnostic.Detail = "INTERRUPTED"
				payload.ProviderDiagnostic.Notification, payload.ProviderDiagnostic.NotificationError = "NONE", "NONE"
				if scenario == "timeout first" {
					payload.SafeErrorCode = "RUNTIME_LIMIT_EXCEEDED"
				} else if scenario == "auth first" {
					payload.SafeErrorCode = "PROVIDER_AUTH_REJECTED"
				}
			case "interrupted":
				payload.ProviderDiagnostic.Detail = "CONTEXT_CANCELLED"
				payload.ProviderDiagnostic.Notification, payload.ProviderDiagnostic.NotificationError = "NONE", "NONE"
				payload.SafeErrorCode, payload.ResultSummary = "RUNTIME_UNAVAILABLE", "i18n:RUNTIME_INTERRUPTED"
			case "workspace", "workspace mismatched code":
				payload.ProviderDiagnostic.Kind = "TERMINAL_FAILURE"
				payload.ProviderDiagnostic.Stage = "WORKSPACE_NORMALIZATION"
				payload.ProviderDiagnostic.Class = "WORKSPACE"
				payload.ProviderDiagnostic.Detail = "FILE_TYPE_INVALID"
				payload.ProviderDiagnostic.TerminalCode = "RUNTIME_ARTIFACT_INVALID"
				payload.ProviderDiagnostic.Notification, payload.ProviderDiagnostic.NotificationError = "NONE", "NONE"
				if scenario == "workspace" {
					payload.SafeErrorCode = "RUNTIME_ARTIFACT_INVALID"
				} else {
					wantStatus, calls = http.StatusBadRequest, 0
				}
			case "missing":
				payload.ProviderDiagnostic = nil
			case "success":
				payload.Success, payload.SafeErrorCode, payload.ProviderDiagnostic = true, "", nil
				wantStatus, calls = http.StatusBadRequest, 0
			case "unauthorized":
				ticket = strings.Repeat("0", 64)
				wantStatus, calls = http.StatusNotFound, 0
			case "CP error":
				wantStatus = http.StatusServiceUnavailable
			case "owner conflict":
				wantStatus = http.StatusConflict
			case "input":
				payload.ProviderDiagnostic.InputDigest = strings.Repeat("f", 64)
				wantStatus, calls = http.StatusBadRequest, 0
			case "execution":
				payload.ProviderDiagnostic.ExecutionBindingDigest = strings.Repeat("f", 64)
				wantStatus, calls = http.StatusBadRequest, 0
			case "session":
				payload.ProviderDiagnostic.SessionRef = "ses_foreign"
				wantStatus, calls = http.StatusBadRequest, 0
			case "turn":
				payload.ProviderDiagnostic.TurnRef = "trn_foreign"
				wantStatus, calls = http.StatusBadRequest, 0
			case "attempt":
				payload.ProviderDiagnostic.Attempt++
				wantStatus, calls = http.StatusBadRequest, 0
			case "private enum":
				payload.ProviderDiagnostic.Detail = "PRIVATE_DIAGNOSTIC_SENTINEL"
				wantStatus, calls = http.StatusBadRequest, 0
			}
			deleted := false
			kube.PrependReactor("delete", "pods", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
				deleted = true
				if (scenario == "exact" || scenario == "overload" || scenario == "workspace") && !strings.Contains(logs.String(), `"diagnostic_status":"OBSERVED"`) {
					t.Error("cleanup lost failure observation")
				}
				return false, nil, nil
			})
			server := &Server{manager: manager, coordinator: NewCoordinator(), config: Config{RequestTimeout: time.Second},
				control: &controlplaneclient.Client{Runtime: client}, logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			raw := completionWire(t, payload)
			request := httptest.NewRequest(http.MethodPost, "/v1/executions/"+input.LeaseRef+"/complete", bytes.NewReader(raw))
			request.Header.Set("Authorization", "Bearer "+ticket)
			request.Header.Set("Content-Type", runtimecontract.CompletionMediaType)
			bindTestExecutionHeaders(request, input, "complete")
			response := httptest.NewRecorder()
			server.route(response, request)
			if response.Code != wantStatus || len(client.requests) != calls {
				t.Fatalf("status=%d calls=%d", response.Code, len(client.requests))
			}
			if scenario == "exact" || scenario == "overload" || scenario == "interrupted" || scenario == "native stop" || scenario == "timeout first" || scenario == "auth first" || scenario == "workspace" || scenario == "missing" {
				if !deleted || strings.Count(logs.String(), providerCompletionDiagnosticLog) != 1 {
					t.Fatal("commit did not produce one pre-cleanup observation")
				}
				if scenario == "workspace" && (!strings.Contains(logs.String(), `"provider_class":"WORKSPACE"`) || !strings.Contains(logs.String(), `"provider_detail":"FILE_TYPE_INVALID"`)) {
					t.Fatal("workspace cause did not survive owner commit before pod cleanup")
				}
				if scenario == "missing" && !strings.Contains(logs.String(), `"diagnostic_status":"UNAVAILABLE"`) {
					t.Fatal("absence fabricated a captured diagnostic")
				}
			} else if strings.Contains(logs.String(), providerCompletionDiagnosticLog) {
				t.Fatal("non-commit or success acquired failure observation")
			}
			if wantStatus != http.StatusNoContent && deleted {
				t.Fatal("failed completion changed cleanup behavior")
			}
			for _, secret := range []string{"PRIVATE_SUMMARY_SENTINEL", "PRIVATE_OWNER_SENTINEL", "PRIVATE_DIAGNOSTIC_SENTINEL", ticket, input.LeaseFence} {
				if secret != "" && (strings.Contains(logs.String(), secret) || strings.Contains(response.Body.String(), secret)) {
					t.Fatal("failure observation disclosed private data")
				}
			}
			if calls == 1 {
				if len(client.streams) != 1 || !client.streams[0].committed || !client.streams[0].closed || len(client.streams[0].chunks) != 0 {
					t.Fatal("fileless completion framing changed")
				}
				got := client.requests[0]
				if got.GetMutation().GetIdempotencyKey() != stableKey(input.LeaseRef, "complete") || got.GetLeaseRef() != input.LeaseRef || got.GetFence() != input.LeaseFence || got.GetGeneration() != input.LeaseGeneration {
					t.Fatal("completion changed the existing owner intent scope")
				}
				if scenario == "native stop" {
					payload.SafeErrorCode, payload.ResultSummary = "RUNTIME_UNAVAILABLE", "i18n:RUNTIME_INTERRUPTED"
				}
				if got.GetSafeErrorCode() != payload.SafeErrorCode || got.GetResultSummary() != payload.ResultSummary || got.GetUsage().GetTotalTokens() != 3 || got.GetUsage().GetCompleteness() != cp.UsageCompleteness_USAGE_COMPLETENESS_PARTIAL || got.GetNativeSession() != nil {
					t.Fatal("diagnostic changed CP state payload")
				}
			}
		})
	}
}

// TestProviderCompletionDiagnosticDirectUnknownCannotReflectPrivateValues
// verifies invalid provider details become unavailable rather than reflected,
// and a nonnil owner error suppresses the observation entirely.
// TestProviderCompletionDiagnosticDirectUnknownCannotReflectPrivateValues
// проверяет замену неверных подробностей провайдера на недоступность без их
// отражения, а также полное подавление наблюдения при ненулевой ошибке владельца.
func TestProviderCompletionDiagnosticDirectUnknownCannotReflectPrivateValues(t *testing.T) {
	input := runtimecontract.RunnerInput{RunRef: "run_fixture", NodeRef: "nod_fixture", SessionRef: "ses_fixture", TurnRef: "trn_fixture", Attempt: 1,
		RuntimeRevisionDigest: strings.Repeat("a", 64), InputDigest: strings.Repeat("b", 64), ExecutionBindingDigest: strings.Repeat("c", 64)}
	var logs bytes.Buffer
	server := &Server{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	diagnostic := completionDiagnostic(input)
	diagnostic.Detail = "PRIVATE_SENTINEL"
	server.logCommittedProviderDiagnostic(t.Context(), input, runtimecontract.RunnerCompletionRequest{ProviderDiagnostic: diagnostic}, nil)
	if !strings.Contains(logs.String(), `"diagnostic_status":"UNAVAILABLE"`) || strings.Contains(logs.String(), "PRIVATE_SENTINEL") {
		t.Fatal("untrusted diagnostic reflected private data")
	}
	logs.Reset()
	server.logCommittedProviderDiagnostic(t.Context(), input, runtimecontract.RunnerCompletionRequest{}, errors.New("PRIVATE_SENTINEL"))
	if logs.Len() != 0 {
		t.Fatal("owner failure became a commit observation")
	}
}
