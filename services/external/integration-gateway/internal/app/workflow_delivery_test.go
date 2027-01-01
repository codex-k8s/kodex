package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/integration-gateway/internal/integration"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// deliveryOwner records RPC order and exact attempts across grant and receipt failures.
// deliveryOwner фиксирует порядок запросов и точные попытки при сбоях допуска и записи квитанции.
type deliveryOwner struct {
	t                           *testing.T
	claim                       *cp.ClaimWorkflowDeliveriesResponse
	permit                      *cp.BeginWorkflowDeliveryResponse
	beginError, completionError error
	receipt                     *cp.CompleteWorkflowDeliveryRequest
	accepted                    bool
	steps                       string
}

// ClaimWorkflowDeliveries checks the one-at-a-time limit and workload before exposing test work.
// ClaimWorkflowDeliveries проверяет ограничение одной попытки и имя исполнителя до выдачи работы.
func (o *deliveryOwner) ClaimWorkflowDeliveries(ctx context.Context, req *cp.ClaimWorkflowDeliveriesRequest, _ ...grpc.CallOption) (*cp.ClaimWorkflowDeliveriesResponse, error) {
	if _, ok := ctx.Deadline(); !ok || req.GetLimit() != 1 || req.GetWorkloadInstance() != "ig-1" {
		o.t.Fatal("wrong delivery claim")
	}
	o.steps += "claim"
	return o.claim, nil
}

// BeginWorkflowDelivery compares the complete owner-issued attempt before reporting the permit decision.
// BeginWorkflowDelivery сравнивает всю назначенную владельцем попытку до возврата решения о допуске.
func (o *deliveryOwner) BeginWorkflowDelivery(ctx context.Context, req *cp.BeginWorkflowDeliveryRequest, _ ...grpc.CallOption) (*cp.BeginWorkflowDeliveryResponse, error) {
	if _, ok := ctx.Deadline(); !ok || !proto.Equal(req.GetAttempt(), o.claim.Work[0].Attempt) {
		o.t.Fatal("wrong delivery attempt")
	}
	o.steps += "/begin"
	return o.permit, o.beginError
}

// CompleteWorkflowDelivery checks fencing and the stable mutation key even if the acknowledgement is lost.
// CompleteWorkflowDelivery проверяет поколение аренды и устойчивый ключ записи даже при потере подтверждения.
func (o *deliveryOwner) CompleteWorkflowDelivery(ctx context.Context, req *cp.CompleteWorkflowDeliveryRequest, _ ...grpc.CallOption) (*cp.CompleteWorkflowDeliveryResponse, error) {
	if _, ok := ctx.Deadline(); !ok || !proto.Equal(req.GetAttempt(), o.claim.Work[0].Attempt) || req.GetMutation().GetIdempotencyKey() != stableKey("wd_2589", "workflow:2:7") {
		o.t.Fatal("wrong delivery receipt")
	}
	o.steps += "/complete"
	o.receipt = req
	return &cp.CompleteWorkflowDeliveryResponse{Accepted: o.accepted}, o.completionError
}

// TestWorkflowDeliveryLifecycle verifies authority, deadlines and one-shot effects including missing acknowledgements.
// TestWorkflowDeliveryLifecycle проверяет полномочия, сроки и однократность отправки при потере подтверждений.
func TestWorkflowDeliveryLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name, steps string
		completed   int
		fail        bool
	}{
		{"empty", "claim", 0, false},
		{"shutdown", "", 0, true},
		{"malformed", "claim", 0, true},
		{"scope", "claim", 0, true},
		{"digest", "claim", 0, true},
		{"short-lease", "claim", 0, true},
		{"ambiguous-begin", "claim/begin", 0, true},
		{"revoked", "claim/begin", 1, false},
		{"stale-permit", "claim/begin", 0, true},
		{"expired", "claim/begin/observe/complete", 1, false},
		{"ok", "claim/begin/send/observe/complete", 1, false},
		{"lost-ack", "claim/begin/send/observe/complete", 0, true},
		{"stale-completion", "claim/begin/send/observe/complete", 0, true},
		{"unknown", "claim/begin/send/observe/complete", 1, false},
		{"rejected", "claim/begin/send/observe/complete", 1, false},
		{"unavailable", "claim/begin/send/observe/complete", 1, false},
		{"limited", "claim/begin/send/observe/complete", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"result":"test"}`)
			now := time.Now()
			a := &cp.WorkflowDeliveryAttempt{
				DeliveryId: "delivery-2589", DeliveryRef: "wd_2589", ConnectionRef: "int_2589", ConnectionVersion: 1,
				Attempt: 2, WorkloadInstance: "ig-1", BodySha256: fmt.Sprintf("%x", sha256.Sum256(body)),
				Lease: &cp.WorkLease{Ref: "lease", Fence: "test-fence", Generation: 7, ExpiresAt: timestamppb.New(now.Add(20 * time.Second))},
			}
			work := &cp.WorkflowDeliveryWork{Attempt: a, BodyJson: body}
			o := &deliveryOwner{t: t, accepted: true, claim: &cp.ClaimWorkflowDeliveriesResponse{Work: []*cp.WorkflowDeliveryWork{work}},
				permit: &cp.BeginWorkflowDeliveryResponse{Admitted: true, Attempt: proto.CloneOf(a), AuthorizedUntil: timestamppb.New(now.Add(10 * time.Second))}}
			cfg := Config{InstanceID: "ig-1", RequestTimeout: time.Second, OperationTimeout: 20 * time.Second}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := integration.WorkflowDeliveryResult{Outcome: integration.WorkflowDelivered, HTTPStatus: 202}
			switch tc.name {
			case "empty":
				o.claim.Work = nil
			case "shutdown":
				cancel()
			case "malformed":
				o.claim.Work = append(o.claim.Work, work)
			case "scope":
				a.WorkloadInstance = "other"
			case "digest":
				work.BodyJson[2] = 'x'
			case "short-lease":
				a.Lease.ExpiresAt = timestamppb.New(now.Add(cfg.RequestTimeout))
			case "ambiguous-begin":
				o.beginError = context.DeadlineExceeded
			case "revoked":
				o.permit = &cp.BeginWorkflowDeliveryResponse{}
			case "stale-permit":
				o.permit.Attempt.Lease.Generation++
			case "expired":
				o.permit.AuthorizedUntil = timestamppb.New(now.Add(-time.Second))
				result = integration.WorkflowDeliveryResult{Outcome: integration.WorkflowNotSent}
			case "lost-ack":
				o.completionError = context.DeadlineExceeded
			case "stale-completion":
				o.accepted = false
			case "unknown":
				result = integration.WorkflowDeliveryResult{Outcome: integration.WorkflowUnknown}
			case "rejected":
				result = integration.WorkflowDeliveryResult{Outcome: "REJECTED", HTTPStatus: 307}
			case "unavailable":
				result = integration.WorkflowDeliveryResult{Outcome: integration.WorkflowUnknown, HTTPStatus: 503, RetryAfterSeconds: 86401}
			case "limited":
				result = integration.WorkflowDeliveryResult{Outcome: "RATE_LIMITED", HTTPStatus: 429, RetryAfterSeconds: 8}
			}
			got, err := processWorkflowDelivery(ctx, o, cfg, func(op context.Context, w *cp.WorkflowDeliveryWork, p *cp.BeginWorkflowDeliveryResponse) integration.WorkflowDeliveryResult {
				deadline, ok := op.Deadline()
				if !ok || !deadline.Equal(p.AuthorizedUntil.AsTime()) || op.Err() != nil || !proto.Equal(w, work) || !proto.Equal(p, o.permit) {
					t.Fatal("unbound external operation")
				}
				o.steps += "/send"
				return result
			}, func(success, unknown bool) {
				if success != (result.Outcome == integration.WorkflowDelivered) || unknown != (result.Outcome == integration.WorkflowUnknown) {
					t.Fatal("wrong operation metric")
				}
				o.steps += "/observe"
			})
			if got != tc.completed || (err != nil) != tc.fail || o.steps != tc.steps {
				t.Fatalf("processed %d, steps %s, error %v", got, o.steps, err)
			}
			reason := ""
			if result.Outcome != integration.WorkflowDelivered {
				reason = "WORKFLOW_DELIVERY_" + result.Outcome
			}
			if r := o.receipt; r != nil && (r.Outcome != result.Outcome || r.HttpStatus != result.HTTPStatus || r.SafeErrorCode != reason || r.RetryAfterSeconds != result.RetryAfterSeconds) {
				t.Fatal("wrong completion fields")
			}
		})
	}
}
