//go:build mattermost_upgrade_peer

package app

import (
	"context"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/interaction-gateway/internal/mattermost"
)

// ProcessUpgradePeer runs a single production poll in the isolated upgrade test build.
// ProcessUpgradePeer выполняет один штатный опрос в изолированной тестовой сборке обновления.
func ProcessUpgradePeer(ctx context.Context, control cp.InteractionWorkServiceClient, adapter *mattermost.Adapter) error {
	return processDeliveries(ctx, control, adapter, Config{InstanceID: "interaction-gateway-upgrade", ClaimLimit: 1, RequestTimeout: 3 * time.Second})
}
