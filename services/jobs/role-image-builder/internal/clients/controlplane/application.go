package controlplane

import (
	"context"
	"errors"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
)

// ClaimApplication returns no work when the application profile is disabled or no release is pending.
// ClaimApplication возвращает отсутствие работы при отключённом профиле или пустой очереди.
func (c *Client) ClaimApplication(ctx context.Context, instance, key string) (*cp.ClaimApplicationBuildResponse, error) {
	call, cancel := context.WithTimeout(ctx, c.rpcDeadline)
	defer cancel()
	response, err := c.shared.ApplicationReleases.ClaimApplicationBuild(call, &cp.ClaimApplicationBuildRequest{WorkloadInstance: instance, RequestId: key})
	if err != nil || response.GetWork() == nil {
		return response, err
	}
	a := response.GetWork().GetAttempt()
	if a.GetWorkloadInstance() != instance || a.GetLease().GetExpiresAt().CheckValid() != nil || !a.GetLease().GetExpiresAt().AsTime().After(time.Now()) ||
		a.GetVersion() != response.GetWork().GetReceipt().GetVersion() || a.GetAttempt() != 1 || a.GetLease().GetGeneration() < 1 || a.GetLease().GetFence() == "" {
		return nil, errors.New("application claim inconsistent")
	}
	return response, nil
}

// RenewApplication replaces only the expiry and the incremented owner version for the held attempt.
// RenewApplication заменяет только срок и увеличенную владельцем версию удерживаемой попытки.
func (c *Client) RenewApplication(ctx context.Context, a *cp.ApplicationReleaseAttempt) error {
	call, cancel := context.WithTimeout(ctx, c.rpcDeadline)
	defer cancel()
	response, err := c.shared.ApplicationReleases.RenewApplicationBuild(call, &cp.RenewApplicationBuildRequest{Attempt: a})
	if err != nil {
		return err
	}
	lease := response.GetLease()
	if lease.GetRef() != a.GetLease().GetRef() || lease.GetGeneration() != a.GetLease().GetGeneration() || lease.GetFence() != a.GetLease().GetFence() || lease.GetExpiresAt().CheckValid() != nil || !lease.GetExpiresAt().AsTime().After(time.Now()) {
		return errors.New("application renewal inconsistent")
	}
	a.Lease = lease
	a.Version++
	return nil
}

// CompleteApplication sends one terminal command and never replays an uncertain staging write.
// CompleteApplication передаёт одну итоговую команду без повтора неопределённой записи в staging.
func (c *Client) CompleteApplication(ctx context.Context, result *cp.CompleteApplicationBuildRequest) error {
	return c.call(ctx, func(call context.Context) error {
		_, err := c.shared.ApplicationReleases.CompleteApplicationBuild(call, result)
		return err
	})
}
