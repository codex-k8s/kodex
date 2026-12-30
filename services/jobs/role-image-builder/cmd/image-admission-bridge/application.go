package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/jobs/role-image-builder/internal/clients/imageowner"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// applicationClaim provides a typed discriminator separate from all role-image files.
// applicationClaim отделяет типизированный снимок приложения от всех файлов образов ролей.
type applicationClaim struct {
	Profile string                     `json:"profile"`
	RunID   string                     `json:"runId"`
	Work    *cp.ApplicationReleaseWork `json:"work"`
}

// validate rejects stale, foreign and incomplete attempts before reading evidence or publishing state.
// validate отклоняет просроченные, чужие и неполные попытки до чтения доказательств и выдачи состояния.
func (c applicationClaim) validate(runID string) error {
	w := c.Work
	a, r := w.GetAttempt(), w.GetReceipt()
	if c.Profile != "APPLICATION" || c.RunID != runID || a.GetWorkloadInstance() != runID || a.GetReleaseRef() == "" || a.GetReleaseRef() != r.GetReleaseRef() ||
		a.GetInputSha256() != r.GetInputSha256() || a.GetLease().GetExpiresAt().CheckValid() != nil || !a.GetLease().GetExpiresAt().AsTime().After(time.Now()) ||
		a.GetLease().GetFence() == "" || a.GetLease().GetGeneration() < 1 || r.GetPlatform() != sshcompose.ApplicationPlatform ||
		w.GetStagingReference() != "kodex-image-registry-push.kodex-system.svc.cluster.local:5001/staging/applications@"+r.GetManifestDigest() {
		return sshcompose.ErrorInvalid
	}
	return nil
}

// claimApplication selects only the method of this phase when the role queue has no work.
// claimApplication выбирает метод данного этапа только при пустой очереди образов ролей.
func claimApplication(ctx context.Context, client *imageowner.Client, runID, path string, promotion bool) error {
	var err error
	if promotion {
		path, err = requiredPath("IMAGE_OWNER_PROMOTION_FILE")
		if err != nil {
			return err
		}
	}
	claim := applicationClaim{Profile: "APPLICATION", RunID: runID}
	err = client.ApplicationRPC(ctx, func(call context.Context, rpc cp.ApplicationReleaseServiceClient) error {
		if promotion {
			response, err := rpc.ClaimApplicationPromotion(call, &cp.ClaimApplicationPromotionRequest{WorkloadInstance: runID, RequestId: idempotencyKey("application-promotion", runID)})
			claim.Work = response.GetWork()
			return err
		}
		response, err := rpc.ClaimApplicationAdmission(call, &cp.ClaimApplicationAdmissionRequest{WorkloadInstance: runID, RequestId: idempotencyKey("application-admission", runID)})
		claim.Work = response.GetWork()
		return err
	})
	if err != nil {
		return err
	}
	if claim.Work == nil {
		return status.Error(codes.NotFound, "application queue empty")
	}
	if err = claim.validate(runID); err != nil {
		return err
	}
	if promotion {
		return writeState(path, claim)
	}
	return writeExclusiveState(path, claim)
}

// applicationCommand preserves the claimed identity and obtains a fresh fence before a promotion write.
// applicationCommand сохраняет идентичность захвата и запрашивает новое поколение до записи при продвижении.
func applicationCommand(ctx context.Context, client *imageowner.Client, op, runID, path string, promotion bool) error {
	var err error
	if promotion {
		path, err = requiredPath("IMAGE_OWNER_PROMOTION_FILE")
		if err != nil {
			return err
		}
	}
	var claim applicationClaim
	if readState(path, &claim) != nil || claim.validate(runID) != nil {
		return sshcompose.ErrorInvalid
	}
	return client.ApplicationRPC(ctx, func(call context.Context, rpc cp.ApplicationReleaseServiceClient) error {
		w := claim.Work
		a, r := w.GetAttempt(), w.GetReceipt()
		mutation := &cp.MutationContext{IdempotencyKey: idempotencyKey(op, runID)}
		switch op {
		case "application-renew":
			response, err := rpc.RenewApplicationAdmission(call, &cp.RenewApplicationAdmissionRequest{Attempt: a})
			if err != nil {
				return err
			}
			if response.GetLease().GetFence() != a.GetLease().GetFence() || response.GetLease().GetGeneration() != a.GetLease().GetGeneration() {
				return sshcompose.ErrorInvalid
			}
			a.Lease = response.GetLease()
			a.Version++
			return writeState(path, claim)
		case "application-fail":
			_, err := rpc.CompleteApplicationAdmission(call, &cp.CompleteApplicationAdmissionRequest{Attempt: a, Mutation: mutation, Outcome: "FAILED", SafeErrorCode: "EXECUTION_FAILED"})
			return err
		case "application-record":
			proof, err := readApplicationAdmission(w, "/work")
			if err != nil {
				return err
			}
			proof.Mutation = mutation
			_, err = rpc.CompleteApplicationAdmission(call, proof)
			return err
		case "application-authorize":
			response, err := rpc.AuthorizeApplicationPromotion(call, &cp.AuthorizeApplicationPromotionRequest{Attempt: a, Mutation: mutation, ManifestDigest: r.GetManifestDigest()})
			if err != nil {
				return err
			}
			w.Attempt = response.GetAuthorizedAttempt()
			if claim.validate(runID) != nil || w.GetAttempt().GetLease().GetGeneration() <= a.GetLease().GetGeneration() {
				return sshcompose.ErrorInvalid
			}
			return writeState(path, claim)
		case "application-promoted":
			raw, err := readPrivateEvidence("/work/promotion.image-manifest.json", 128<<10)
			if err != nil || "sha256:"+sshcompose.Digest(raw) != r.GetManifestDigest() {
				return sshcompose.ErrorInvalid
			}
			_, err = rpc.CompleteApplicationPromotion(call, &cp.CompleteApplicationPromotionRequest{Mutation: mutation, Attempt: a, Outcome: "SUCCEEDED", ManifestDigest: r.GetManifestDigest(), PromotedReference: w.GetDestinationRepository() + "@" + r.GetManifestDigest(), PromotionReadbackSha256: sshcompose.Digest(raw)})
			return err
		default:
			return errors.New("unknown application bridge operation")
		}
	})
}

// readApplicationAdmission rebinds signed canonical bytes to the immutable build and actual evidence files.
// readApplicationAdmission сверяет подписанные канонические байты с неизменяемой сборкой и файлами доказательств.
func readApplicationAdmission(w *cp.ApplicationReleaseWork, directory string) (*cp.CompleteApplicationAdmissionRequest, error) {
	raw, err := readPrivateEvidence(filepath.Join(directory, "application.json"), 8192)
	var statement sshcompose.ApplicationAdmission
	if err != nil || sshcompose.Decode(raw, &statement, 8192) != nil {
		return nil, sshcompose.ErrorInvalid
	}
	canonical, err := statement.Canonical()
	r := w.GetReceipt()
	if err != nil || !bytes.Equal(raw, canonical) || statement.ReleaseRef != r.GetReleaseRef() || statement.InputSHA256 != r.GetInputSha256() || statement.ManifestDigest != r.GetManifestDigest() ||
		statement.ProvenanceSHA256 != r.GetProvenanceSha256() || statement.PolicyRevision != w.GetPolicyRevision() || statement.PolicySHA256 != w.GetPolicySha256() {
		return nil, sshcompose.ErrorInvalid
	}
	signature, err := readPrivateEvidence(filepath.Join(directory, "application.sigstore.json"), 1<<20)
	if err != nil {
		return nil, err
	}
	manifest, err := readPrivateEvidence(filepath.Join(directory, "application.evidence.json"), 128<<10)
	if err != nil {
		return nil, err
	}
	code := ""
	if statement.Verdict == "REJECTED" {
		code = "POLICY_REJECTED"
	}
	return &cp.CompleteApplicationAdmissionRequest{Attempt: w.GetAttempt(), Outcome: statement.Verdict, SafeErrorCode: code, ManifestDigest: statement.ManifestDigest,
		ProvenanceSha256: statement.ProvenanceSHA256, SbomSha256: statement.SBOMSHA256, VulnerabilitySha256: statement.VulnerabilitySHA256,
		PolicySha256: w.GetPolicySha256(), PolicyRevision: w.GetPolicyRevision(), SignatureIdentity: statement.SignatureIdentity, SignatureSha256: sshcompose.Digest(signature), AdmissionSha256: sshcompose.Digest(raw),
		AdmissionManifestDigest: "sha256:" + sshcompose.Digest(manifest), SignedReceipt: raw}, nil
}
