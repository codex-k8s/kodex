package app

import (
	"context"
	"encoding/json"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/external/integration-gateway/internal/integration"
)

// applicationRelease accesses only an exact owner-selected source or release, without requesting an SSH key.
// applicationRelease обращается только к выбранным владельцем исходникам либо выпуску без запроса ключа SSH.
func (worker *sshComposeWorker) applicationRelease(ctx context.Context, claim *cp.IntegrationInvocationClaim, b *cp.SSHComposeLeaseBinding, snapshot sshcompose.Snapshot) (integration.Result, error) {
	if snapshot.Version != sshcompose.ApplicationProtocol || snapshot.Target.Protocol() != snapshot.Version || snapshot.Source == nil {
		return integration.Result{}, sshcompose.ErrorInvalid
	}
	var receipt *cp.ApplicationReleaseReceipt
	expected := snapshot.ApplicationReleaseRef
	switch claim.GetOperation() {
	case "application.build":
		expected = b.GetInvocationRef()
		if claim.GetWorkMode() == cp.IntegrationInvocationWorkMode_INTEGRATION_INVOCATION_WORK_MODE_RECOVER_READ_ONLY {
			receipt = worker.readRegistration(ctx, b)
			if receipt == nil {
				return integration.Result{}, &integration.UnknownOutcomeError{}
			}
			break
		}
		bundle, err := worker.adapter.ReadSSHComposeRelease(ctx, snapshot, worker.admission)
		if err != nil {
			return integration.Result{}, err
		}
		source, _, err := bundle.ApplicationSource()
		if err != nil {
			return integration.Result{}, err
		}
		defer clear(source)
		response, err := worker.control.ApplicationReleases.RegisterApplicationSource(ctx, &cp.RegisterApplicationSourceRequest{Binding: b, Mutation: &cp.MutationContext{IdempotencyKey: expected}, SourceBundle: source})
		receipt = response.GetReceipt()
		if err != nil {
			receipt = worker.readRegistration(ctx, b)
		}
		if receipt.GetTreeSha() != bundle.TreeSHA || receipt.GetSourceSha256() != sshcompose.Digest(source) || receipt.GetState() != "BUILD_PENDING" {
			return integration.Result{}, &integration.UnknownOutcomeError{}
		}
	case "application.status":
		response, err := worker.control.ApplicationReleases.ReadApplicationRelease(ctx, &cp.ReadApplicationReleaseRequest{Binding: b})
		if err != nil {
			return integration.Result{}, err
		}
		receipt = response.GetReceipt()
		if response.GetTransferExpiresAt() != nil || receipt.GetTreeSha() != snapshot.TreeSHA || receipt.GetSourceSha256() != snapshot.BundleSHA256 {
			return integration.Result{}, sshcompose.ErrorInvalid
		}
	default:
		return integration.Result{}, sshcompose.ErrorInvalid
	}
	if expected == "" || receipt.GetReleaseRef() != expected || receipt.GetTargetRef() != snapshot.Target.Ref || receipt.GetRepository() != snapshot.Target.Repository || receipt.GetMergedSha() != snapshot.MergedSHA || receipt.GetPlatform() != sshcompose.ApplicationPlatform {
		return integration.Result{}, sshcompose.ErrorInvalid
	}
	out := sshcompose.ApplicationSummary{ReleaseRef: expected, State: receipt.GetState(), TargetRef: snapshot.Target.Ref, MergedSHA: snapshot.MergedSHA, TreeSHA: receipt.GetTreeSha(), BundleSHA256: receipt.GetSourceSha256(), RecipeSHA256: receipt.GetRecipeSha256()}
	if out.State == "READY" {
		out.ImageDigest, out.AdmissionSHA256 = receipt.GetManifestDigest(), receipt.GetAdmissionSha256()
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return integration.Result{}, err
	}
	return integration.Result{Summary: string(raw), Receipt: integration.Receipt{EffectKey: claim.GetEffectKey(), InputDigest: claim.GetInputDigest(), ProviderEffectRef: "application:" + expected, ResponseDigest: sshcompose.Digest(raw)}}, nil
}

// readRegistration recovers only the durable receipt and never fetches or registers source a second time.
// readRegistration восстанавливает только сохранённую квитанцию без повторного получения или записи исходников.
func (worker *sshComposeWorker) readRegistration(ctx context.Context, b *cp.SSHComposeLeaseBinding) *cp.ApplicationReleaseReceipt {
	response, err := worker.control.ApplicationReleases.ReadApplicationRelease(ctx, &cp.ReadApplicationReleaseRequest{Binding: b})
	r := response.GetReceipt()
	if err != nil || response.GetTransferExpiresAt() != nil || r.GetReleaseRef() != b.GetInvocationRef() || r.GetState() != "BUILD_PENDING" || r.GetVersion() != 1 {
		return nil
	}
	return r
}
