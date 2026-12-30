package httptransport

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/authorityclient"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// TestWriteRPCProblemMapsOnlyTrustedFreshAuthenticationReason independently checks exact trusted ErrorInfo mapping and rejects cross-domain or wrong-status reuse of the fresh-login reason.
// TestWriteRPCProblemMapsOnlyTrustedFreshAuthenticationReason независимо проверяет точное доверенное отображение ErrorInfo и отвергает использование причины свежего входа из другого домена либо с другим статусом.
func TestWriteRPCProblemMapsOnlyTrustedFreshAuthenticationReason(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "fresh authentication",
			err:        rpcStatusWithErrorInfo(t, codes.PermissionDenied, controlPlaneErrorDomain, freshAuthenticationRequiredReason),
			wantStatus: http.StatusForbidden,
			wantCode:   freshAuthenticationRequiredReason,
		},
		{
			name:       "ordinary permission denial",
			err:        status.Error(codes.PermissionDenied, "operation is not permitted"),
			wantStatus: http.StatusForbidden,
			wantCode:   "PERMISSION_DENIED",
		},
		{
			name:       "untrusted reason domain",
			err:        rpcStatusWithErrorInfo(t, codes.PermissionDenied, "untrusted.example", freshAuthenticationRequiredReason),
			wantStatus: http.StatusForbidden,
			wantCode:   "PERMISSION_DENIED",
		},
		{
			name:       "ordinary authentication with fresh reason",
			err:        rpcStatusWithErrorInfo(t, codes.Unauthenticated, controlPlaneErrorDomain, freshAuthenticationRequiredReason),
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHENTICATED",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			recorder := httptest.NewRecorder()
			writeRPCProblem(recorder, test.err)
			if recorder.Code != test.wantStatus {
				t.Fatalf("HTTP status = %d, want %d", recorder.Code, test.wantStatus)
			}
			var body struct {
				Status int    `json:"status"`
				Code   string `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode problem: %v", err)
			}
			if body.Status != test.wantStatus || body.Code != test.wantCode {
				t.Fatalf("problem = status %d code %q, want status %d code %q", body.Status, body.Code, test.wantStatus, test.wantCode)
			}
		})
	}
}

// TestWriteRPCProblemMapsTrustedResourceInUseReason keeps RESOURCE_IN_USE only for the trusted domain and leaves an untrusted identical reason as ordinary STATE_CONFLICT.
// TestWriteRPCProblemMapsTrustedResourceInUseReason сохраняет RESOURCE_IN_USE только доверенному домену, оставляя совпадающую недоверенную причину обычным STATE_CONFLICT.
func TestWriteRPCProblemMapsTrustedResourceInUseReason(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name     string
		domain   string
		wantCode string
	}{
		{name: "trusted", domain: controlPlaneErrorDomain, wantCode: resourceInUseReason},
		{name: "untrusted", domain: "untrusted.example", wantCode: "STATE_CONFLICT"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			recorder := httptest.NewRecorder()
			writeRPCProblem(recorder, rpcStatusWithErrorInfo(t, codes.FailedPrecondition, test.domain, resourceInUseReason))
			var body struct {
				Status int    `json:"status"`
				Code   string `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode problem: %v", err)
			}
			if recorder.Code != http.StatusConflict || body.Status != http.StatusConflict || body.Code != test.wantCode {
				t.Fatalf("problem = HTTP %d body=%+v, want 409 code=%q", recorder.Code, body, test.wantCode)
			}
		})
	}
}

// TestWriteRPCProblemMapsWorkspaceSnapshotOnlyFromClosedPrecondition verifies the browser sees
// a specific non-retryable error only for a trusted reason with an empty metadata map.
// TestWriteRPCProblemMapsWorkspaceSnapshotOnlyFromClosedPrecondition проверяет, что браузер
// получает точную неповторяемую ошибку только для доверенной причины без метаданных.
func TestWriteRPCProblemMapsWorkspaceSnapshotOnlyFromClosedPrecondition(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{workspaceSnapshotFailedReason, launchImageReviewReason} {
		for _, test := range []struct {
			name, domain, wantCode string
			metadata               map[string]string
		}{
			{name: "trusted", domain: controlPlaneErrorDomain, wantCode: reason},
			{name: "foreign", domain: "untrusted.example", wantCode: "STATE_CONFLICT"},
			{name: "metadata", domain: controlPlaneErrorDomain, wantCode: "STATE_CONFLICT", metadata: map[string]string{"secret": "fixture-private"}},
		} {
			t.Run(reason+"/"+test.name, func(t *testing.T) {
				t.Parallel()
				rpc, err := status.New(codes.FailedPrecondition, "fixture-private").WithDetails(&errdetails.ErrorInfo{
					Domain: test.domain, Reason: reason, Metadata: test.metadata,
				})
				if err != nil {
					t.Fatal(err)
				}
				recorder := httptest.NewRecorder()
				writeRPCProblem(recorder, rpc.Err())
				var body struct {
					Code      string `json:"code"`
					Retryable bool   `json:"retryable"`
				}
				if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if recorder.Code != http.StatusConflict || body.Code != test.wantCode || body.Retryable || strings.Contains(recorder.Body.String(), "fixture-private") {
					t.Fatalf("unexpected precondition error shape: HTTP %d code %q, retryable %t", recorder.Code, body.Code, body.Retryable)
				}
			})
		}
	}
}

// TestWriteRPCProblemDistinguishesLocalAuthorityTransientFromAuthRejection creates real interceptor error wrapping with synthetic proof failure and checks 503 versus 401 versus bare cancellation 408 without opening a downstream RPC.
// TestWriteRPCProblemDistinguishesLocalAuthorityTransientFromAuthRejection создаёт настоящее оборачивание ошибки interceptor с тестовым отказом proof и различает 503, 401 и обычную отмену 408 без открытия downstream RPC.
func TestWriteRPCProblemDistinguishesLocalAuthorityTransientFromAuthRejection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		err           error
		wantStatus    int
		wantCode      string
		wantRetryable bool
	}{
		{
			name: "local authority canceled", err: localAuthorityFailure(t, codes.Canceled),
			wantStatus: http.StatusServiceUnavailable, wantCode: "UNAVAILABLE", wantRetryable: true,
		},
		{
			name: "local authority rejected", err: localAuthorityFailure(t, codes.PermissionDenied),
			wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHENTICATED", wantRetryable: false,
		},
		{
			name: "untrusted bare canceled", err: status.Error(codes.Canceled, "request canceled"),
			wantStatus: http.StatusRequestTimeout, wantCode: "REQUEST_CANCELED", wantRetryable: false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			recorder := httptest.NewRecorder()
			writeRPCProblem(recorder, test.err)
			var body struct {
				Status    int    `json:"status"`
				Code      string `json:"code"`
				Retryable bool   `json:"retryable"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode problem: %v", err)
			}
			if recorder.Code != test.wantStatus || body.Status != test.wantStatus || body.Code != test.wantCode || body.Retryable != test.wantRetryable {
				t.Fatalf("problem = HTTP %d body=%+v, want status=%d code=%q retryable=%t", recorder.Code, body, test.wantStatus, test.wantCode, test.wantRetryable)
			}
		})
	}
}

// TestWriteRPCProblemAlwaysReturnsLocalizedStrictProblem checks mapped status/code, localized title and present correlation fields while excluding raw upstream details for representative gRPC failures.
// TestWriteRPCProblemAlwaysReturnsLocalizedStrictProblem проверяет status/code, локализованный заголовок и наличие полей корреляции без сырых внешних подробностей для характерных gRPC-ошибок.
func TestWriteRPCProblemAlwaysReturnsLocalizedStrictProblem(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		code       codes.Code
		wantStatus int
		wantCode   string
	}{
		{code: codes.NotFound, wantStatus: http.StatusNotFound, wantCode: "NOT_FOUND"},
		{code: codes.Internal, wantStatus: http.StatusInternalServerError, wantCode: "INTERNAL"},
		{code: codes.Unavailable, wantStatus: http.StatusServiceUnavailable, wantCode: "UNAVAILABLE"},
	} {
		recorder := &localizingRecorder{ResponseRecorder: httptest.NewRecorder()}
		writeRPCProblem(recorder, status.Error(test.code, "raw upstream details must not leak"))
		var body struct {
			Type          string `json:"type"`
			Title         string `json:"title"`
			Code          string `json:"code"`
			CorrelationID string `json:"correlationId"`
			Status        int    `json:"status"`
			Retryable     bool   `json:"retryable"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode strict problem: %v", err)
		}
		if recorder.Code != test.wantStatus || body.Status != test.wantStatus || body.Code != test.wantCode || body.Title != "localized:"+test.wantCode || body.Type == "" || body.CorrelationID == "" || strings.Contains(recorder.Body.String(), "raw upstream") {
			t.Fatalf("strict problem = status %d body %s", recorder.Code, recorder.Body.String())
		}
	}
}

// testOperationResolver is an exact method-to-operation fixture used to enter the authority interceptor path without a real permission registry.
// testOperationResolver — точная тестовая таблица method-to-operation для входа в authority interceptor без настоящего реестра разрешений.
type testOperationResolver map[string]string

// OperationID returns the fixture map lookup unchanged, including its presence flag, without inferring operation names.
// OperationID без изменений возвращает результат поиска и признак наличия в тестовой таблице, не выводя имена операций.
func (resolver testOperationResolver) OperationID(method string) (string, bool) {
	operation, ok := resolver[method]
	return operation, ok
}

// testProofProvider injects a synthetic authority-proof failure with a fixed correlation identifier and no real grant or network access.
// testProofProvider подставляет тестовый отказ authority proof с фиксированным correlation ID без настоящего grant и сети.
type testProofProvider struct{ err error }

// AuthorityProof returns an empty proof, fixed correlation and configured error, ignoring input to isolate local-authority error mapping.
// AuthorityProof возвращает пустое доказательство, фиксированную корреляцию и настроенную ошибку, игнорируя вход для изоляции отображения локальной ошибки полномочий.
func (provider testProofProvider) AuthorityProof(context.Context, string, string) (string, string, error) {
	return "", "correlation", provider.err
}

// localAuthorityFailure runs the real unary interceptor with a known method and injected issuer failure; reaching the downstream invoker fails the test.
// localAuthorityFailure запускает настоящий unary interceptor с известным методом и подставленным отказом issuer; достижение downstream invoker завершает тест ошибкой.
func localAuthorityFailure(t *testing.T, code codes.Code) error {
	t.Helper()
	// method is a synthetic exact registry entry used only to exercise proof-error wrapping, not a real downstream operation.
	// method — точная тестовая запись реестра только для оборачивания ошибки proof, а не настоящая downstream-операция.
	const method = "/example.v1.Service/Method"
	interceptor := authorityclient.IssuerUnaryClientInterceptor(nil, testOperationResolver{method: "example.read"}, testProofProvider{
		err: status.Error(code, "authority failure"),
	})
	return interceptor(context.Background(), method, &emptypb.Empty{}, nil, nil,
		func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error {
			t.Fatal("downstream RPC was opened after failed authority proof")
			return nil
		},
	)
}

// rpcStatusWithErrorInfo constructs a typed synthetic gRPC ErrorInfo with explicit domain/reason and fails test setup if details cannot be attached.
// rpcStatusWithErrorInfo создаёт типизированный тестовый gRPC ErrorInfo с явными domain/reason и завершает подготовку ошибкой, если details не добавляются.
func rpcStatusWithErrorInfo(t *testing.T, code codes.Code, domain, reason string) error {
	t.Helper()
	value, err := status.New(code, "rpc failure").WithDetails(&errdetails.ErrorInfo{Domain: domain, Reason: reason})
	if err != nil {
		t.Fatalf("attach ErrorInfo: %v", err)
	}
	return value.Err()
}

// TestWriteRPCProblemFileSizeLimit verifies that only trusted size errors suppress automatic rate-limit retries.
// TestWriteRPCProblemFileSizeLimit проверяет, что только доверенный отказ по размеру исключает повтор по ограничению частоты.
func TestWriteRPCProblemFileSizeLimit(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, domain string
		code         codes.Code
		metadata     map[string]string
		wantStatus   int
		wantReason   string
	}{
		{"configured", controlPlaneErrorDomain, codes.ResourceExhausted, nil, http.StatusRequestEntityTooLarge, "FILE_SIZE_LIMIT_EXCEEDED"},
		{"wrong-domain", "untrusted.example", codes.ResourceExhausted, nil, http.StatusTooManyRequests, "RATE_LIMITED"},
		{"wrong-status", controlPlaneErrorDomain, codes.FailedPrecondition, nil, http.StatusConflict, "STATE_CONFLICT"},
		{"unexpected-metadata", controlPlaneErrorDomain, codes.ResourceExhausted, map[string]string{"extra": "private-input"}, http.StatusTooManyRequests, "RATE_LIMITED"},
	} {
		t.Run(test.name, func(t *testing.T) {
			rpc, err := status.New(test.code, "private-input").WithDetails(&errdetails.ErrorInfo{
				Domain: test.domain, Reason: fileSizeLimitReason, Metadata: test.metadata,
			})
			if err != nil {
				t.Fatal(err)
			}
			recorder := httptest.NewRecorder()
			writeRPCProblem(recorder, rpc.Err())
			var body struct {
				Code      string `json:"code"`
				Retryable bool   `json:"retryable"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			wantRetry := test.wantStatus == http.StatusTooManyRequests
			if recorder.Code != test.wantStatus || body.Code != test.wantReason || body.Retryable != wantRetry || (recorder.Header().Get("Retry-After") != "") != wantRetry || strings.Contains(recorder.Body.String(), "private-input") {
				t.Fatalf("unexpected file size error: HTTP %d code %q, retryable %t", recorder.Code, body.Code, body.Retryable)
			}
		})
	}
}

// TestScannerProblem checks the public refusal and rejects data from an unrelated error domain.
// TestScannerProblem проверяет публичный отказ и отклоняет сведения из постороннего домена ошибок.
func TestScannerProblem(t *testing.T) {
	const reason = "ARTIFACT_SCANNER_UNAVAILABLE"
	for _, domain := range []string{controlPlaneErrorDomain, "external.example"} {
		rpc, err := status.New(codes.Unavailable, "internal-only").WithDetails(&errdetails.ErrorInfo{Domain: domain, Reason: reason})
		if err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		writeRPCProblem(recorder, rpc.Err())
		var body struct {
			Code      string
			Retryable bool
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if recorder.Code != http.StatusServiceUnavailable || strings.Contains(recorder.Body.String(), "internal-only") || (body.Code == reason) != (domain == controlPlaneErrorDomain) || body.Retryable == (domain == controlPlaneErrorDomain) {
			t.Fatalf("unexpected scanner response: %+v", body)
		}
	}
}

// TestUploadSendError reads the final status only when the server closed the send side early.
// TestUploadSendError читает итоговый статус лишь при досрочном закрытии потока сервером.
func TestUploadSendError(t *testing.T) {
	refusal := status.Error(codes.Unavailable, "scanner")
	calls := 0
	receive := func() (string, error) { calls++; return "", refusal }
	if uploadSendError(nil, receive) != nil || uploadSendError(io.ErrUnexpectedEOF, receive) != io.ErrUnexpectedEOF || calls != 0 {
		t.Fatal("unexpected receive")
	}
	if uploadSendError(io.EOF, receive) != refusal || calls != 1 {
		t.Fatal("lost early refusal")
	}
}
