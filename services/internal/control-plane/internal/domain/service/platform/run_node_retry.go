package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repository "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// retryCaller excludes support views and requires the gateway method's exact signed authority.
// retryCaller исключает режим поддержки и требует точного подписанного полномочия метода шлюза.
func retryCaller(p value.Principal, op string) bool {
	return p.CallerWorkload == "control-api-gateway" && p.Permission == op && p.SupportActorID == "" && p.SupportViewRef == ""
}

// GetRunNodeRetry resolves the current actor before requesting a versioned failure decision.
// GetRunNodeRetry определяет действующего субъекта перед запросом решения по версии неудачного узла.
func (service *Service) GetRunNodeRetry(ctx context.Context, p value.Principal, root, node string) (value.RunNodeRetry, error) {
	if !retryCaller(p, "platform.query.runs.node-retry.get") {
		return value.RunNodeRetry{}, errs.ErrForbidden
	}
	p, err := service.principal(ctx, p)
	if err != nil {
		return value.RunNodeRetry{}, err
	}
	reader, ok := service.repository.(repository.RunNodeRetryReader)
	if !ok {
		return value.RunNodeRetry{}, errs.ErrUnavailable
	}
	return reader.GetRunNodeRetry(ctx, p, root, node)
}
