package platform

import (
	"context"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ReceiveAutomationEvent admits only the interaction workload and delegates source verification to the owner.
// ReceiveAutomationEvent допускает только шлюз взаимодействий и передаёт проверку источника владельцу.
func (s *Service) ReceiveAutomationEvent(ctx context.Context, p value.Principal, endpoint string, sig value.AutomationSignature, data []byte) (value.AutomationReceipt, error) {
	if p.CallerWorkload != "interaction-gateway" || p.Permission != "platform.interactions.automations.receive" || p.ProjectRef != "" || p.SupportActorID != "" || p.SupportViewRef != "" {
		return value.AutomationReceipt{}, errs.ErrForbidden
	}
	p, err := s.principal(ctx, p)
	if err != nil {
		return value.AutomationReceipt{}, err
	}
	owner, ok := s.repository.(repo.AutomationIngress)
	if !ok {
		return value.AutomationReceipt{}, errs.ErrUnavailable
	}
	return owner.ReceiveAutomationEvent(ctx, p, endpoint, sig, data)
}
