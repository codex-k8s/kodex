package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/interaction-gateway/internal/projectedcredential"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// invocationControl isolates the four typed owner RPCs for connection-test and invocation work without a live gRPC server.
// RU: invocationControl изолирует четыре типизированных owner RPC работы проверки подключения и вызова без живого gRPC сервера.
type invocationControl struct {
	controlplanev1.RuntimeWorkServiceClient
	claimTests   func(context.Context, *controlplanev1.ClaimIntegrationConnectionTestsRequest) (*controlplanev1.ClaimIntegrationConnectionTestsResponse, error)
	claimCalls   func(context.Context, *controlplanev1.ClaimIntegrationInvocationsRequest) (*controlplanev1.ClaimIntegrationInvocationsResponse, error)
	completeTest func(context.Context, *controlplanev1.CompleteIntegrationConnectionTestRequest) (*controlplanev1.CompleteIntegrationConnectionTestResponse, error)
	completeCall func(context.Context, *controlplanev1.CompleteIntegrationInvocationRequest) (*controlplanev1.CompleteIntegrationInvocationResponse, error)
}

// ClaimIntegrationConnectionTests delegates the unchanged request and context to the connection-test claim fixture.
// RU: ClaimIntegrationConnectionTests передаёт неизменные запрос и контекст оснастке получения аренды проверки подключения.
func (control invocationControl) ClaimIntegrationConnectionTests(ctx context.Context, request *controlplanev1.ClaimIntegrationConnectionTestsRequest, _ ...grpc.CallOption) (*controlplanev1.ClaimIntegrationConnectionTestsResponse, error) {
	return control.claimTests(ctx, request)
}

// ClaimIntegrationInvocations exposes invocation claim identity and limits to the test callback without creating real leases.
// RU: ClaimIntegrationInvocations передаёт идентичность и лимиты claim вызова тестовому обработчику без создания реальных аренд.
func (control invocationControl) ClaimIntegrationInvocations(ctx context.Context, request *controlplanev1.ClaimIntegrationInvocationsRequest, _ ...grpc.CallOption) (*controlplanev1.ClaimIntegrationInvocationsResponse, error) {
	return control.claimCalls(ctx, request)
}

// CompleteIntegrationConnectionTest forwards exact test completion pins to a synthetic owner callback.
// RU: CompleteIntegrationConnectionTest передаёт точные координаты завершения проверки синтетическому обработчику владельца.
func (control invocationControl) CompleteIntegrationConnectionTest(ctx context.Context, request *controlplanev1.CompleteIntegrationConnectionTestRequest, _ ...grpc.CallOption) (*controlplanev1.CompleteIntegrationConnectionTestResponse, error) {
	return control.completeTest(ctx, request)
}

// CompleteIntegrationInvocation lets a test inspect effect classification and lease identity before returning synthetic run readback.
// RU: CompleteIntegrationInvocation позволяет проверить классификацию эффекта и идентичность аренды до синтетического ответа о запуске.
func (control invocationControl) CompleteIntegrationInvocation(ctx context.Context, request *controlplanev1.CompleteIntegrationInvocationRequest, _ ...grpc.CallOption) (*controlplanev1.CompleteIntegrationInvocationResponse, error) {
	return control.completeCall(ctx, request)
}

// invocationAdapter supplies independent execution and connection-probe callbacks without external provider access.
// RU: invocationAdapter задаёт независимые обработчики исполнения и проверки подключения без доступа к внешнему провайдеру.
type invocationAdapter struct {
	execute func(context.Context, *controlplanev1.IntegrationInvocationClaim) (*controlplanev1.IntegrationEffectReceipt, error)
	test    func(context.Context, *controlplanev1.IntegrationConnectionTestClaim) (string, error)
}

// Execute forwards the exact invocation claim and operation context to the synthetic effect callback.
// RU: Execute передаёт точный claim вызова и контекст операции синтетическому обработчику эффекта.
func (adapter invocationAdapter) Execute(ctx context.Context, claim *controlplanev1.IntegrationInvocationClaim) (*controlplanev1.IntegrationEffectReceipt, error) {
	return adapter.execute(ctx, claim)
}

// TestConnection forwards the exact connection-test claim to the configured fixture probe.
// RU: TestConnection передаёт точный claim проверки подключения настроенному обработчику оснастки.
func (adapter invocationAdapter) TestConnection(ctx context.Context, claim *controlplanev1.IntegrationConnectionTestClaim) (string, error) {
	return adapter.test(ctx, claim)
}

// invocationClaim constructs synthetic Mattermost write work with pinned effect and input identity plus a fresh delivery-style lease.
// RU: invocationClaim создаёт синтетическую Mattermost-запись с закреплёнными идентичностью эффекта и входа и новой арендой по образцу доставки.
func invocationClaim() *controlplanev1.IntegrationInvocationClaim {
	return &controlplanev1.IntegrationInvocationClaim{InvocationRef: "invocation", DefinitionKey: "mattermost", EffectKey: "effect", InputDigest: "input-digest", Risk: controlplanev1.IntegrationRisk_INTEGRATION_RISK_WRITE, Lease: deliveryClaim().GetLease()}
}

// invocationReceipt binds a synthetic post receipt to the claim's effect and input, hashing the exact returned summary.
// RU: invocationReceipt связывает синтетическую квитанцию сообщения с эффектом и входом claim, хешируя точное возвращаемое резюме.
func invocationReceipt(claim *controlplanev1.IntegrationInvocationClaim) *controlplanev1.IntegrationEffectReceipt {
	const summary = `{"post_id":"post"}`
	digest := sha256.Sum256([]byte(summary))
	return &controlplanev1.IntegrationEffectReceipt{EffectKey: claim.GetEffectKey(), InputDigest: claim.GetInputDigest(), ProviderEffectRef: "post", ResponseDigest: hex.EncodeToString(digest[:]), ResultSummary: summary}
}

// TestInvocationCompletesExactLeaseBeforeClaimingNext verifies sequential bounded claims, exact completion pins, distinct generation keys and dispatch time reserve.
// RU: TestInvocationCompletesExactLeaseBeforeClaimingNext проверяет последовательные ограниченные claim, точные координаты завершения, разные ключи поколений и запас времени отправки.
func TestInvocationCompletesExactLeaseBeforeClaimingNext(t *testing.T) {
	claimed, completed := 0, 0
	keys := map[string]bool{}
	control := invocationControl{
		claimTests: func(ctx context.Context, request *controlplanev1.ClaimIntegrationConnectionTestsRequest) (*controlplanev1.ClaimIntegrationConnectionTestsResponse, error) {
			if _, ok := ctx.Deadline(); !ok || request.GetLimit() != 1 {
				t.Fatal("unbounded connection test claim")
			}
			return &controlplanev1.ClaimIntegrationConnectionTestsResponse{}, nil
		},
		claimCalls: func(ctx context.Context, request *controlplanev1.ClaimIntegrationInvocationsRequest) (*controlplanev1.ClaimIntegrationInvocationsResponse, error) {
			if _, ok := ctx.Deadline(); !ok || request.GetLimit() != 1 || claimed != completed || request.GetWorkloadInstance() != "instance" {
				t.Fatal("invocation lease queued or unbounded")
			}
			claimed++
			claim := invocationClaim()
			claim.Lease.Generation = int64(claimed)
			return &controlplanev1.ClaimIntegrationInvocationsResponse{Claims: []*controlplanev1.IntegrationInvocationClaim{claim}}, nil
		},
		completeCall: func(ctx context.Context, request *controlplanev1.CompleteIntegrationInvocationRequest) (*controlplanev1.CompleteIntegrationInvocationResponse, error) {
			if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
				t.Fatal("completion context is cancelled or unbounded")
			}
			if !request.GetSuccess() || request.GetUnknownOutcome() || request.GetLeaseRef() != "lease" || request.GetFence() != "fixture-fence" || request.GetGeneration() != int64(claimed) || request.GetInvocationRef() != "invocation" || request.GetEffectReceipt().GetEffectKey() != "effect" {
				t.Fatal("completion lost invocation identity")
			}
			key := request.GetMutation().GetIdempotencyKey()
			if key == "" || keys[key] {
				t.Fatal("completion key reused across attempts")
			}
			keys[key] = true
			completed++
			return &controlplanev1.CompleteIntegrationInvocationResponse{Run: &controlplanev1.Run{Ref: "run"}}, nil
		},
	}
	adapter := invocationAdapter{execute: func(ctx context.Context, claim *controlplanev1.IntegrationInvocationClaim) (*controlplanev1.IntegrationEffectReceipt, error) {
		deadline, ok := ctx.Deadline()
		if !ok || !deadline.Before(claim.GetLease().GetExpiresAt().AsTime().Add(-time.Second)) {
			t.Fatal("external effect has no completion reserve")
		}
		return invocationReceipt(claim), nil
	}}
	if err := processIntegrationWork(t.Context(), control, adapter, Config{InstanceID: "instance", ClaimLimit: 2, RequestTimeout: time.Second}); err != nil {
		t.Fatal(err)
	}
	if completed != 2 {
		t.Fatalf("completed=%d", completed)
	}
}

// TestInvocationRejectsExpiredLeaseAndForeignOwnerBeforeDispatch rejects another integration definition and malformed lease pins before adapter execution.
// RU: TestInvocationRejectsExpiredLeaseAndForeignOwnerBeforeDispatch отклоняет другое определение интеграции и неверные координаты аренды до исполнения адаптера.
func TestInvocationRejectsExpiredLeaseAndForeignOwnerBeforeDispatch(t *testing.T) {
	for _, mutate := range []func(*controlplanev1.IntegrationInvocationClaim){
		func(claim *controlplanev1.IntegrationInvocationClaim) { claim.DefinitionKey = "github" },
		func(claim *controlplanev1.IntegrationInvocationClaim) { claim.Lease = nil },
		func(claim *controlplanev1.IntegrationInvocationClaim) {
			claim.Lease.ExpiresAt = timestamppb.New(time.Now().Add(-time.Second))
		},
		func(claim *controlplanev1.IntegrationInvocationClaim) { claim.Lease.Generation = 0 },
		func(claim *controlplanev1.IntegrationInvocationClaim) { claim.Lease.Fence = "" },
	} {
		claim := invocationClaim()
		mutate(claim)
		if err := processInvocation(t.Context(), invocationControl{}, invocationAdapter{}, claim, Config{RequestTimeout: time.Second}); err == nil {
			t.Fatal("invalid claim dispatched")
		}
	}
}

// TestInvocationInvalidEffectReceiptCannotBecomeSuccess rejects mismatched effect/input or incomplete receipt metadata for both reads and writes.
// RU: TestInvocationInvalidEffectReceiptCannotBecomeSuccess отклоняет чужие эффект/вход или неполные метаданные квитанции для чтения и записи.
// Invalid writes retain unknown-outcome classification, and rejected receipts are not attached to completion.
// RU: Неверные записи сохраняют классификацию неизвестного исхода, а отклонённые квитанции не прикладываются к завершению.
func TestInvocationInvalidEffectReceiptCannotBecomeSuccess(t *testing.T) {
	for _, risk := range []controlplanev1.IntegrationRisk{controlplanev1.IntegrationRisk_INTEGRATION_RISK_READ, controlplanev1.IntegrationRisk_INTEGRATION_RISK_WRITE} {
		for _, mutate := range []func(*controlplanev1.IntegrationEffectReceipt){
			func(receipt *controlplanev1.IntegrationEffectReceipt) { receipt.EffectKey = "other" },
			func(receipt *controlplanev1.IntegrationEffectReceipt) { receipt.InputDigest = "other" },
			func(receipt *controlplanev1.IntegrationEffectReceipt) { receipt.ResponseDigest = "" },
			func(receipt *controlplanev1.IntegrationEffectReceipt) { receipt.ProviderEffectRef = "" },
		} {
			claim := invocationClaim()
			claim.Risk = risk
			adapter := invocationAdapter{execute: func(_ context.Context, claim *controlplanev1.IntegrationInvocationClaim) (*controlplanev1.IntegrationEffectReceipt, error) {
				receipt := invocationReceipt(claim)
				mutate(receipt)
				return receipt, nil
			}}
			control := invocationControl{completeCall: func(_ context.Context, request *controlplanev1.CompleteIntegrationInvocationRequest) (*controlplanev1.CompleteIntegrationInvocationResponse, error) {
				if request.GetSuccess() || request.GetEffectReceipt() != nil || request.GetUnknownOutcome() != (risk == controlplanev1.IntegrationRisk_INTEGRATION_RISK_WRITE) {
					t.Fatal("invalid receipt accepted or mutation retried")
				}
				return &controlplanev1.CompleteIntegrationInvocationResponse{Run: &controlplanev1.Run{Ref: "run"}}, nil
			}}
			if err := processInvocation(t.Context(), control, adapter, claim, Config{RequestTimeout: time.Second}); !errors.Is(err, errDeliveryResponse) {
				t.Fatalf("receipt rejection=%v", err)
			}
		}
	}
}

// TestConnectionTestUsesExactCompletionAndRejectsWrongReadback checks bounded probing, exact lease pins and rejection of another connection in owner readback.
// RU: TestConnectionTestUsesExactCompletionAndRejectsWrongReadback проверяет ограниченную проверку, точные координаты аренды и отказ при другом подключении в ответе владельца.
func TestConnectionTestUsesExactCompletionAndRejectsWrongReadback(t *testing.T) {
	for _, reference := range []string{"connection", "other"} {
		claim := &controlplanev1.IntegrationConnectionTestClaim{TestRef: "test", ConnectionRef: "connection", DefinitionKey: "mattermost", Lease: deliveryClaim().GetLease()}
		adapter := invocationAdapter{test: func(ctx context.Context, _ *controlplanev1.IntegrationConnectionTestClaim) (string, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("unbounded connection test")
			}
			return "i18n:INTEGRATION_TEST_SUCCEEDED", nil
		}}
		control := invocationControl{completeTest: func(ctx context.Context, request *controlplanev1.CompleteIntegrationConnectionTestRequest) (*controlplanev1.CompleteIntegrationConnectionTestResponse, error) {
			if ctx.Err() != nil || !request.GetSuccess() || request.GetTestRef() != "test" || request.GetLeaseRef() != "lease" || request.GetFence() != "fixture-fence" || request.GetGeneration() != 1 || request.GetMutation().GetIdempotencyKey() == "" {
				t.Fatal("test completion not exact")
			}
			return &controlplanev1.CompleteIntegrationConnectionTestResponse{Connection: &controlplanev1.IntegrationConnection{Ref: reference}}, nil
		}}
		err := processConnectionTest(t.Context(), control, adapter, claim, Config{RequestTimeout: time.Second})
		if (err == nil) != (reference == "connection") {
			t.Fatalf("connection readback=%v", err)
		}
	}
}

// TestMattermostHealthWaitsForProjection records a transient projection delay only on the
// fenced health path, without converting an unread credential to success or invalidating it.
// TestMattermostHealthWaitsForProjection передаёт задержку проекции только для проверки
// подключения с действующей арендой, без фиктивного успеха и отзыва непрочитанного ключа.
func TestMattermostHealthWaitsForProjection(t *testing.T) {
	claim := &controlplanev1.IntegrationConnectionTestClaim{TestRef: "test", ConnectionRef: "connection", DefinitionKey: "mattermost", Lease: deliveryClaim().GetLease()}
	adapter := invocationAdapter{test: func(context.Context, *controlplanev1.IntegrationConnectionTestClaim) (string, error) {
		return "", errors.Join(errors.New("credential unavailable"), projectedcredential.ErrPending)
	}}
	count := 0
	control := invocationControl{completeTest: func(_ context.Context, request *controlplanev1.CompleteIntegrationConnectionTestRequest) (*controlplanev1.CompleteIntegrationConnectionTestResponse, error) {
		count++
		if request.GetSuccess() || request.GetSafeErrorCode() != "INTEGRATION_CREDENTIAL_PROJECTION_PENDING" || request.GetResultSummary() != "" || request.GetGeneration() != claim.Lease.Generation || request.GetFence() != claim.Lease.Fence {
			t.Fatal("pending projection changed the operation outcome or lease")
		}
		return &controlplanev1.CompleteIntegrationConnectionTestResponse{Connection: &controlplanev1.IntegrationConnection{Ref: claim.ConnectionRef}}, nil
	}}
	if err := processConnectionTest(t.Context(), control, adapter, claim, Config{RequestTimeout: time.Second}); !errors.Is(err, projectedcredential.ErrPending) || count != 1 {
		t.Fatal("projection delay was lost or retried by the worker")
	}
}
