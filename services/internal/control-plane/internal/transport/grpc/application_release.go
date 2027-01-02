package grpc

import (
	"context"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// applicationAttempt maps only a complete lease, leaving invalid timestamps unbound.
// applicationAttempt преобразует только полную аренду и исключает некорректную метку времени.
func applicationAttempt(a *cp.ApplicationReleaseAttempt) value.ApplicationAttempt {
	lease := a.GetLease()
	if lease.GetExpiresAt().CheckValid() != nil {
		return value.ApplicationAttempt{}
	}
	return value.ApplicationAttempt{ReleaseRef: a.GetReleaseRef(), InputSHA256: a.GetInputSha256(), Instance: a.GetWorkloadInstance(),
		LeaseRef: lease.GetRef(), Fence: lease.GetFence(), Version: a.GetVersion(), Attempt: a.GetAttempt(), Generation: lease.GetGeneration(), ExpiresAt: lease.GetExpiresAt().AsTime()}
}

// applicationAttemptProto publishes the exact committed fence and its validity window.
// applicationAttemptProto выдаёт точную сохранённую аренду с её сроком действия.
func applicationAttemptProto(a value.ApplicationAttempt) *cp.ApplicationReleaseAttempt {
	return &cp.ApplicationReleaseAttempt{ReleaseRef: a.ReleaseRef, InputSha256: a.InputSHA256, WorkloadInstance: a.Instance, Version: a.Version, Attempt: a.Attempt,
		Lease: &cp.WorkLease{Ref: a.LeaseRef, Fence: a.Fence, Generation: a.Generation, ExpiresAt: timestamppb.New(a.ExpiresAt)}}
}

// applicationReceipt copies the safe owner projection, excluding source bytes and lease material.
// applicationReceipt переносит безопасную проекцию владельца без исходных байтов и данных аренды.
func applicationReceipt(r entity.ApplicationReleaseReceipt) *cp.ApplicationReleaseReceipt {
	return &cp.ApplicationReleaseReceipt{ReleaseRef: r.Ref, Version: r.Version, State: r.State, TargetRef: r.TargetRef, Repository: r.Repository, MergedSha: r.MergedSHA, TreeSha: r.TreeSHA,
		SourceSha256: r.SourceSHA256, RecipeSha256: r.RecipeSHA256, InputSha256: r.InputSHA256, Platform: r.Platform, ManifestDigest: r.ManifestDigest, ProvenanceSha256: r.ProvenanceSHA256,
		SbomSha256: r.SBOMSHA256, VulnerabilitySha256: r.VulnerabilitySHA256, SignatureSha256: r.SignatureSHA256, AdmissionSha256: r.AdmissionSHA256,
		AdmissionManifestDigest: r.AdmissionManifestDigest, PromotedReference: r.PromotedReference, PromotionReadbackSha256: r.PromotionReadbackSHA256, SafeErrorCode: r.Code}
}

// applicationWork never includes a source bundle in a shared stage envelope.
// applicationWork исключает исходники из общей части сообщений разных этапов.
func applicationWork(w *entity.ApplicationWork) *cp.ApplicationReleaseWork {
	return &cp.ApplicationReleaseWork{Attempt: applicationAttemptProto(w.Attempt), Receipt: applicationReceipt(w.Receipt),
		StagingReference: w.StagingReference, DestinationRepository: w.DestinationRepository, BuilderImage: w.BuilderImage, PolicyRevision: w.PolicyRevision, PolicySha256: w.PolicySHA256}
}

// RegisterApplicationSource accepts a bounded source snapshot only with a live invocation lease.
// RegisterApplicationSource принимает ограниченный снимок исходников только с действующей арендой вызова.
func (server *Server) RegisterApplicationSource(ctx context.Context, in *cp.RegisterApplicationSourceRequest) (*cp.RegisterApplicationSourceResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_RegisterApplicationSource_FullMethodName)
	if err != nil {
		return nil, err
	}
	if in == nil || len(in.ProtoReflect().GetUnknown()) != 0 || !boundedRPCFields(in.GetBinding()) || !boundedRPCFields(in.GetMutation()) || in.GetMutation() == nil || in.GetMutation().ExpectedVersion != nil {
		return nil, transportError(errs.ErrInvalid)
	}

	result, err := server.service.RegisterApplicationSource(ctx, p, castSSHComposeBinding(in.GetBinding()), in.GetMutation().GetIdempotencyKey(), in.GetSourceBundle())
	if err != nil {
		return nil, transportError(err)
	}
	return &cp.RegisterApplicationSourceResponse{Receipt: applicationReceipt(result)}, nil
}

// ReadApplicationRelease discloses a transfer deadline only after a deployment decision.
// ReadApplicationRelease выдаёт срок передачи только после решения о выкладке.
func (server *Server) ReadApplicationRelease(ctx context.Context, in *cp.ReadApplicationReleaseRequest) (*cp.ReadApplicationReleaseResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_ReadApplicationRelease_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) {
		return nil, transportError(errs.ErrInvalid)
	}

	result, err := server.service.ReadApplicationRelease(ctx, p, castSSHComposeBinding(in.GetBinding()))
	if err != nil {
		return nil, transportError(err)
	}
	out := &cp.ReadApplicationReleaseResponse{Receipt: applicationReceipt(result)}
	if !result.TransferExpiresAt.IsZero() {
		out.TransferExpiresAt = timestamppb.New(result.TransferExpiresAt)
	}
	return out, nil
}

// ClaimApplicationBuild returns at most one leased task for the caller's fixed stage.
// ClaimApplicationBuild выдаёт не более одной арендованной задачи закреплённого этапа.
func (server *Server) ClaimApplicationBuild(ctx context.Context, in *cp.ClaimApplicationBuildRequest) (*cp.ClaimApplicationBuildResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_ClaimApplicationBuild_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) {
		return nil, transportError(errs.ErrInvalid)
	}

	result, err := server.service.ClaimApplicationStage(ctx, p, value.ApplicationBuild, in.GetWorkloadInstance(), in.GetRequestId())
	if err != nil {
		return nil, transportError(err)
	}
	out := &cp.ClaimApplicationBuildResponse{}
	if result != nil {
		out.Work = applicationWork(result)
		out.SourceBundle = result.Source
	}
	return out, nil
}

// RenewApplicationBuild extends only the currently held stage lease.
// RenewApplicationBuild продлевает только действующую аренду текущего этапа.
func (server *Server) RenewApplicationBuild(ctx context.Context, in *cp.RenewApplicationBuildRequest) (*cp.RenewApplicationBuildResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_RenewApplicationBuild_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) {
		return nil, transportError(errs.ErrInvalid)
	}

	result, err := server.service.RenewApplicationStage(ctx, p, value.ApplicationBuild, applicationAttempt(in.GetAttempt()))
	if err != nil {
		return nil, transportError(err)
	}
	return &cp.RenewApplicationBuildResponse{Lease: applicationAttemptProto(result).GetLease()}, nil
}

// CompleteApplicationBuild returns owner-confirmed evidence for the authenticated stage only.
// CompleteApplicationBuild возвращает подтверждённые владельцем доказательства только проверенного этапа.
func (server *Server) CompleteApplicationBuild(ctx context.Context, in *cp.CompleteApplicationBuildRequest) (*cp.CompleteApplicationBuildResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_CompleteApplicationBuild_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) || in.GetMutation() == nil || in.GetMutation().ExpectedVersion != nil {
		return nil, transportError(errs.ErrInvalid)
	}
	evidence := value.ApplicationResult{Key: in.GetMutation().GetIdempotencyKey(), Outcome: in.GetOutcome(), Code: in.GetSafeErrorCode(), ManifestDigest: in.GetManifestDigest(),
		ProvenanceSHA256: in.GetProvenanceSha256()}
	result, err := server.service.CompleteApplicationStage(ctx, p, value.ApplicationBuild, applicationAttempt(in.GetAttempt()), evidence)
	if err != nil {
		return nil, transportError(err)
	}
	return &cp.CompleteApplicationBuildResponse{Receipt: applicationReceipt(result)}, nil
}

// ClaimApplicationAdmission returns at most one leased task for the caller's fixed stage.
// ClaimApplicationAdmission выдаёт не более одной арендованной задачи закреплённого этапа.
func (server *Server) ClaimApplicationAdmission(ctx context.Context, in *cp.ClaimApplicationAdmissionRequest) (*cp.ClaimApplicationAdmissionResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_ClaimApplicationAdmission_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) {
		return nil, transportError(errs.ErrInvalid)
	}

	result, err := server.service.ClaimApplicationStage(ctx, p, value.ApplicationAdmission, in.GetWorkloadInstance(), in.GetRequestId())
	if err != nil {
		return nil, transportError(err)
	}
	out := &cp.ClaimApplicationAdmissionResponse{}
	if result != nil {
		out.Work = applicationWork(result)
	}
	return out, nil
}

// RenewApplicationAdmission extends only the currently held stage lease.
// RenewApplicationAdmission продлевает только действующую аренду текущего этапа.
func (server *Server) RenewApplicationAdmission(ctx context.Context, in *cp.RenewApplicationAdmissionRequest) (*cp.RenewApplicationAdmissionResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_RenewApplicationAdmission_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) {
		return nil, transportError(errs.ErrInvalid)
	}

	result, err := server.service.RenewApplicationStage(ctx, p, value.ApplicationAdmission, applicationAttempt(in.GetAttempt()))
	if err != nil {
		return nil, transportError(err)
	}
	return &cp.RenewApplicationAdmissionResponse{Lease: applicationAttemptProto(result).GetLease()}, nil
}

// CompleteApplicationAdmission returns owner-confirmed evidence for the authenticated stage only.
// CompleteApplicationAdmission возвращает подтверждённые владельцем доказательства только проверенного этапа.
func (server *Server) CompleteApplicationAdmission(ctx context.Context, in *cp.CompleteApplicationAdmissionRequest) (*cp.CompleteApplicationAdmissionResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_CompleteApplicationAdmission_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) || in.GetMutation() == nil || in.GetMutation().ExpectedVersion != nil {
		return nil, transportError(errs.ErrInvalid)
	}
	evidence := value.ApplicationResult{Key: in.GetMutation().GetIdempotencyKey(), Outcome: in.GetOutcome(), Code: in.GetSafeErrorCode(), ManifestDigest: in.GetManifestDigest(),
		ProvenanceSHA256: in.GetProvenanceSha256(), SBOMSHA256: in.GetSbomSha256(), VulnerabilitySHA256: in.GetVulnerabilitySha256(),
		PolicyRevision: in.GetPolicyRevision(), PolicySHA256: in.GetPolicySha256(), SignatureIdentity: in.GetSignatureIdentity(), SignatureSHA256: in.GetSignatureSha256(),
		AdmissionSHA256: in.GetAdmissionSha256(), AdmissionManifestDigest: in.GetAdmissionManifestDigest(), SignedReceipt: in.GetSignedReceipt()}
	result, err := server.service.CompleteApplicationStage(ctx, p, value.ApplicationAdmission, applicationAttempt(in.GetAttempt()), evidence)
	if err != nil {
		return nil, transportError(err)
	}
	return &cp.CompleteApplicationAdmissionResponse{Receipt: applicationReceipt(result)}, nil
}

// ClaimApplicationPromotion returns at most one leased task for the caller's fixed stage.
// ClaimApplicationPromotion выдаёт не более одной арендованной задачи закреплённого этапа.
func (server *Server) ClaimApplicationPromotion(ctx context.Context, in *cp.ClaimApplicationPromotionRequest) (*cp.ClaimApplicationPromotionResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_ClaimApplicationPromotion_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) {
		return nil, transportError(errs.ErrInvalid)
	}

	result, err := server.service.ClaimApplicationStage(ctx, p, value.ApplicationPromotion, in.GetWorkloadInstance(), in.GetRequestId())
	if err != nil {
		return nil, transportError(err)
	}
	out := &cp.ClaimApplicationPromotionResponse{}
	if result != nil {
		out.Work = applicationWork(result)
	}
	return out, nil
}

// AuthorizeApplicationPromotion rotates the read fence before allowing the admitted manifest write.
// AuthorizeApplicationPromotion заменяет аренду чтения перед разрешением записи допущенного манифеста.
func (server *Server) AuthorizeApplicationPromotion(ctx context.Context, in *cp.AuthorizeApplicationPromotionRequest) (*cp.AuthorizeApplicationPromotionResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_AuthorizeApplicationPromotion_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) || in.GetMutation() == nil || in.GetMutation().ExpectedVersion != nil {
		return nil, transportError(errs.ErrInvalid)
	}

	result, err := server.service.AuthorizeApplicationPromotion(ctx, p, applicationAttempt(in.GetAttempt()), in.GetMutation().GetIdempotencyKey(), in.GetManifestDigest())
	if err != nil {
		return nil, transportError(err)
	}
	return &cp.AuthorizeApplicationPromotionResponse{AuthorizedAttempt: applicationAttemptProto(result)}, nil
}

// CompleteApplicationPromotion returns owner-confirmed evidence for the authenticated stage only.
// CompleteApplicationPromotion возвращает подтверждённые владельцем доказательства только проверенного этапа.
func (server *Server) CompleteApplicationPromotion(ctx context.Context, in *cp.CompleteApplicationPromotionRequest) (*cp.CompleteApplicationPromotionResponse, error) {
	p, err := principal(ctx, cp.ApplicationReleaseService_CompleteApplicationPromotion_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) || in.GetMutation() == nil || in.GetMutation().ExpectedVersion != nil {
		return nil, transportError(errs.ErrInvalid)
	}
	evidence := value.ApplicationResult{Key: in.GetMutation().GetIdempotencyKey(), Outcome: in.GetOutcome(), Code: in.GetSafeErrorCode(), ManifestDigest: in.GetManifestDigest(),
		PromotedReference: in.GetPromotedReference(), PromotionReadbackSHA256: in.GetPromotionReadbackSha256()}
	result, err := server.service.CompleteApplicationStage(ctx, p, value.ApplicationPromotion, applicationAttempt(in.GetAttempt()), evidence)
	if err != nil {
		return nil, transportError(err)
	}
	return &cp.CompleteApplicationPromotionResponse{Receipt: applicationReceipt(result)}, nil
}
