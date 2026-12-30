package app

import (
	"context"
	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"strings"
)

// workspaceGitTransfer fixes the invocation and lease after personal admission. Recovery never gets this port.
// workspaceGitTransfer закрепляет вызов и аренду после допуска личного подключения. При сверке порт недоступен.
func workspaceGitTransfer(client cp.RuntimeWorkServiceClient, work *cp.IntegrationInvocationClaim, instance string) gittransfer.Call {
	lease := work.GetLease()
	pin := &cp.WorkspaceGitInvocation{InvocationRef: work.GetInvocationRef(), LeaseRef: lease.GetRef(), Generation: lease.GetGeneration(), Fence: lease.GetFence(), WorkloadInstance: instance}
	return func(ctx context.Context, r gittransfer.Request) (gittransfer.Response, error) {
		var out gittransfer.Response
		if client == nil || work.GetWorkMode() != cp.IntegrationInvocationWorkMode_INTEGRATION_INVOCATION_WORK_MODE_EXECUTE {
			return out, gittransfer.ErrTransfer
		}
		if p := r.Part; p != nil && strings.HasSuffix(work.GetOperation(), ".git.fetch") && p.Valid() {
			ack, err := client.StageWorkspaceGitFetch(ctx, &cp.StageWorkspaceGitFetchRequest{Invocation: pin, Mutation: &cp.MutationContext{IdempotencyKey: p.Key(pin.LeaseRef, pin.InvocationRef, "")}, Part: &cp.WorkspaceGitPart{Offset: p.Offset, TotalBytes: p.Total, BundleSha256: p.Digest, PartSha256: p.Checksum, Content: p.Content}})
			if err != nil {
				return out, gittransfer.ErrTransfer
			}
			return gittransfer.Response{Ref: ack.GetBundleRef(), Next: ack.GetNextOffset()}, nil
		}
		if r.Part == nil && strings.HasSuffix(work.GetOperation(), ".git.push") && gittransfer.ValidRef(r.Ref) {
			response, err := client.ReadWorkspaceGitPush(ctx, &cp.ReadWorkspaceGitPushRequest{Invocation: pin, BundleRef: r.Ref, Offset: r.Offset})
			p := response.GetPart()
			if err != nil || p == nil {
				return out, gittransfer.ErrTransfer
			}
			out.Part = &gittransfer.Part{Offset: p.Offset, Total: p.TotalBytes, Digest: p.BundleSha256, Checksum: p.PartSha256, Content: p.Content}
			return out, nil
		}
		return out, gittransfer.ErrTransfer
	}
}
