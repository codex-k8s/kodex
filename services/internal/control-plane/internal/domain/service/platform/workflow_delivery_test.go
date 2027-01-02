package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// deliveryOwnerFixture counts the calls that passed service authorization before repository dispatch.
// deliveryOwnerFixture считает обращения, прошедшие проверку прав до вызова репозитория.
type deliveryOwnerFixture struct {
	*managedKubernetesRepositoryFixture
	calls int
}

// ClaimWorkflowDelivery records a validated claim without issuing a lease.
// ClaimWorkflowDelivery учитывает проверенный запрос без выдачи аренды.
func (f *deliveryOwnerFixture) ClaimWorkflowDelivery(context.Context, value.Principal, string) (*entity.WorkflowDeliveryWork, error) {
	f.calls++
	return nil, nil
}

// BeginWorkflowDelivery simulates a refusal after rechecking the attempt.
// BeginWorkflowDelivery моделирует отказ после повторной сверки попытки.
func (f *deliveryOwnerFixture) BeginWorkflowDelivery(context.Context, value.Principal, value.WorkflowDeliveryAttempt) (*entity.WorkflowDeliveryPermit, error) {
	f.calls++
	return nil, nil
}

// CompleteWorkflowDelivery counts accepted outcome shapes without persisting an effect.
// CompleteWorkflowDelivery считает принятые форматы исходов без сохранения результатов.
func (f *deliveryOwnerFixture) CompleteWorkflowDelivery(context.Context, value.Principal, value.WorkflowDeliveryAttempt, value.WorkflowDeliveryResult) error {
	f.calls++
	return nil
}

// TestWorkflowDeliveryAccess separates the three worker rights and rejects inconsistent acknowledgements.
// TestWorkflowDeliveryAccess разделяет три права исполнителя и отклоняет противоречивые подтверждения.
func TestWorkflowDeliveryAccess(t *testing.T) {
	_, base, p, _ := managedKubernetesServiceFixture(t, "unused")
	f := &deliveryOwnerFixture{managedKubernetesRepositoryFixture: base}
	s, err := New(f)
	if err != nil {
		t.Fatal(err)
	}
	p.CallerWorkload = "integration-gateway"
	p.Permission = "platform.workflow-deliveries.work.claim"
	a := value.WorkflowDeliveryAttempt{Ref: "hook_ref", ID: "test_delivery", ConnectionRef: "connection", BodySHA256: strings.Repeat("a", 64), Instance: "gateway", Attempt: 1, ConnectionVersion: 1, LeaseRef: "lease", Fence: "fence", Generation: 1, ExpiresAt: time.Now()}
	r := value.WorkflowDeliveryResult{Key: "delivery_key", Outcome: "DELIVERED", HTTPStatus: 202}
	ctx := t.Context()
	if _, err = s.ClaimWorkflowDelivery(ctx, p, a.Instance, 2); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = s.BeginWorkflowDelivery(ctx, p, a); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal(err)
	}
	if err = s.CompleteWorkflowDelivery(ctx, p, a, r); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = s.ClaimWorkflowDelivery(ctx, p, a.Instance, 1); err != nil || f.calls != 1 {
		t.Fatal("claim", err)
	}
	p.Permission = "platform.workflow-deliveries.work.begin"
	bad := a
	bad.Fence = ""
	if _, err = s.BeginWorkflowDelivery(ctx, p, bad); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = s.BeginWorkflowDelivery(ctx, p, a); err != nil || f.calls != 2 {
		t.Fatal("begin", err)
	}
	p.Permission = "platform.workflow-deliveries.work.complete"
	if err = s.CompleteWorkflowDelivery(ctx, p, a, r); err != nil || f.calls != 3 {
		t.Fatal("complete", err)
	}
	for _, test := range []struct {
		outcome       string
		status, delay int32
		ok            bool
	}{
		{"UNKNOWN", 503, 5, true}, {"UNKNOWN", 0, 0, true}, {"UNKNOWN", 408, 0, true}, {"UNKNOWN", 200, 0, false},
		{"NOT_SENT", 0, 0, true}, {"NOT_SENT", 503, 0, false}, {"NOT_SENT", 0, -1, false},
		{"REJECTED", 307, 0, true}, {"REJECTED", 429, 0, false}, {"REJECTED", 408, 0, false}, {"REJECTED", 403, 7, false},
		{"RATE_LIMITED", 429, 17, true}, {"RATE_LIMITED", 503, 0, false}, {"DELIVERED", 503, 0, false}, {"OTHER", 200, 0, false},
	} {
		r.Outcome, r.HTTPStatus, r.RetryAfterSeconds = test.outcome, test.status, test.delay
		r.Code = "WORKFLOW_DELIVERY_" + r.Outcome
		if r.Outcome == "DELIVERED" {
			r.Code = ""
		}
		before := f.calls
		err = s.CompleteWorkflowDelivery(ctx, p, a, r)
		if (err == nil) != test.ok || (before != f.calls) != test.ok {
			t.Fatal("unexpected admission", test, err)
		}
	}
}
