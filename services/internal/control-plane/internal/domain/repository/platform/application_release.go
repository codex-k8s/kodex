package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ApplicationReleaseRepository owns only application supply, with immutable stages selected by the service.
// ApplicationReleaseRepository владеет только выпуском приложения с этапами, назначенными сервисом.
type ApplicationReleaseRepository interface {
	// RegisterApplicationSource verifies the current invocation and stores one complete Git tree.
	// RegisterApplicationSource проверяет текущий вызов и сохраняет полное дерево Git.
	RegisterApplicationSource(context.Context, value.Principal, SSHComposeLeaseBinding, string, []byte) (entity.ApplicationReleaseReceipt, error)
	// ReadApplicationRelease resolves the pinned release via a current status or deployment lease.
	// ReadApplicationRelease разрешает выпуск по текущей аренде чтения состояния либо выкладки.
	ReadApplicationRelease(context.Context, value.Principal, SSHComposeLeaseBinding) (entity.ApplicationReleaseReceipt, error)
	// ClaimApplicationStage leases one pending stage only to its designated workload.
	// ClaimApplicationStage выдаёт ожидающий этап только назначенному исполнителю.
	ClaimApplicationStage(context.Context, value.Principal, value.ApplicationStage, string, string) (*entity.ApplicationWork, error)
	// RenewApplicationStage rechecks every pin before extending the exact existing lease.
	// RenewApplicationStage повторно проверяет привязки до продления действующей аренды.
	RenewApplicationStage(context.Context, value.Principal, value.ApplicationStage, value.ApplicationAttempt) (value.ApplicationAttempt, error)
	// AuthorizeApplicationPromotion replaces the read lease with a new one-time write fence.
	// AuthorizeApplicationPromotion заменяет аренду чтения одноразовым разрешением записи нового поколения.
	AuthorizeApplicationPromotion(context.Context, value.Principal, value.ApplicationAttempt, string, string) (value.ApplicationAttempt, error)
	// CompleteApplicationStage commits evidence or an unresolved external effect in the owner transaction.
	// CompleteApplicationStage фиксирует доказательства либо неопределённый эффект в транзакции владельца.
	CompleteApplicationStage(context.Context, value.Principal, value.ApplicationStage, value.ApplicationAttempt, value.ApplicationResult) (entity.ApplicationReleaseReceipt, error)
}
