package imageowner

import (
	"context"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
)

// ApplicationRPC retains the client's admission-only or promotion-only method profile and RPC deadline.
// ApplicationRPC сохраняет разрешённый клиенту профиль допуска либо продвижения и ограничивает срок RPC.
func (c *Client) ApplicationRPC(ctx context.Context, call func(context.Context, cp.ApplicationReleaseServiceClient) error) error {
	if c.rpcDeadline <= 0 {
		return context.DeadlineExceeded
	}
	bounded, cancel := context.WithTimeout(ctx, min(15*time.Second, c.rpcDeadline))
	defer cancel()
	return call(bounded, c.shared.ApplicationReleases)
}
