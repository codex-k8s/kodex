package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// DownloadAutomationFile accepts only the exact interaction operation without caller-selected project authority.
// DownloadAutomationFile принимает только точную операцию шлюза без выбора полномочий проекта вызывающей стороной.
func (s *Service) DownloadAutomationFile(ctx context.Context, p value.Principal, in value.AutomationFileRequest) (value.AutomationFilePart, error) {
	if p.CallerWorkload != "interaction-gateway" || p.Permission != "platform.interactions.automations.download" || p.ProjectRef != "" || p.SupportActorID != "" || p.SupportViewRef != "" {
		return value.AutomationFilePart{}, errs.ErrForbidden
	}
	p, err := s.principal(ctx, p)
	if err != nil {
		return value.AutomationFilePart{}, err
	}
	if !in.Valid() {
		return value.AutomationFilePart{}, errs.ErrInvalid
	}
	owner, ok := s.repository.(repo.AutomationFileRepository)
	if !ok {
		return value.AutomationFilePart{}, errs.ErrUnavailable
	}
	return owner.DownloadAutomationFile(ctx, p, in)
}
