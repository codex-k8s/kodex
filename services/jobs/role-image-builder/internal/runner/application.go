package runner

import (
	"context"
	"errors"
	"os"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/jobs/role-image-builder/internal/build"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

// applicationCycle runs one application only when the ordinary role queue is empty.
// The lease timer cancels and joins buildctl before terminal reporting or input cleanup.
// applicationCycle запускает одно приложение только при пустой очереди обычных ролей.
// Таймер аренды отменяет и дожидается buildctl до отчёта либо очистки входных данных.
func (r *Runner) applicationCycle(ctx context.Context) error {
	instance, err := os.Hostname()
	if err != nil || instance == "" {
		return errors.New("application builder instance missing")
	}
	claim, err := r.client.ClaimApplication(ctx, instance, uuid.NewString())
	if err != nil {
		r.metrics.Observe("claim", "error")
		return err
	}
	if claim.GetWork() == nil {
		r.metrics.Observe("claim", "empty")
		return nil
	}
	r.metrics.Observe("claim", "success")
	defer clear(claim.GetSourceBundle())
	a := proto.Clone(claim.GetWork().GetAttempt()).(*cp.ApplicationReleaseAttempt)
	buildCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(time.Until(a.GetLease().GetExpiresAt().AsTime()), cancel)
	defer timer.Stop()
	renew := time.NewTicker(r.config.RenewInterval)
	defer renew.Stop()
	// completion joins the build outcome with its local diagnostic.
	// completion объединяет итог сборки и локальную диагностику.
	type completion struct {
		result build.ApplicationBuild
		err    error
	}
	done := make(chan completion, 1)
	go func() {
		result, err := r.executor.BuildApplication(buildCtx, claim.GetWork(), claim.GetSourceBundle())
		done <- completion{result, err}
	}()
	for {
		select {
		case <-buildCtx.Done():
			<-done
			return buildCtx.Err()
		case <-renew.C:
			if err = r.client.RenewApplication(buildCtx, a); err != nil || !timer.Reset(time.Until(a.GetLease().GetExpiresAt().AsTime())) {
				cancel()
				<-done
				r.metrics.Observe("renew", "error")
				return errors.Join(err, buildCtx.Err())
			}
			r.metrics.Observe("renew", "success")
		case c := <-done:
			request := &cp.CompleteApplicationBuildRequest{Mutation: &cp.MutationContext{IdempotencyKey: uuid.NewString()}, Attempt: a, Outcome: "SUCCEEDED", ManifestDigest: c.result.Manifest, ProvenanceSha256: c.result.Provenance}
			if c.err != nil {
				request.Outcome, request.SafeErrorCode = "FAILED", "INPUT_REJECTED"
				if c.result.Unknown {
					request.Outcome, request.SafeErrorCode = "UNKNOWN", "OUTCOME_UNKNOWN"
				}
				r.metrics.Observe("build", "error")
			} else {
				r.metrics.Observe("build", "success")
			}
			err = r.client.CompleteApplication(buildCtx, request)
			if err != nil {
				r.metrics.Observe("complete", "error")
			} else {
				r.metrics.Observe("complete", "success")
			}
			return errors.Join(c.err, err)
		}
	}
}
