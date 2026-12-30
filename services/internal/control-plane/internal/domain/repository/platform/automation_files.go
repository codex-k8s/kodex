package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// AutomationFileRepository verifies the receiver against a pinned publication on every range read.
// AutomationFileRepository проверяет получателя по закреплённой публикации при каждом чтении диапазона.
type AutomationFileRepository interface {
	// DownloadAutomationFile exposes only an authorized part and never returns a storage locator.
	// DownloadAutomationFile выдаёт только разрешённый фрагмент без адреса в хранилище.
	DownloadAutomationFile(context.Context, value.Principal, value.AutomationFileRequest) (value.AutomationFilePart, error)
}
