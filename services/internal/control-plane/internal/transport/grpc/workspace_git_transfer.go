package grpc

import (
	"context"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"google.golang.org/protobuf/proto"
)

// gitExecution maps the controller's ticket without accepting user or project selectors.
// gitExecution преобразует билет контроллера без полей выбора пользователя или проекта.
func gitExecution(e *cp.WorkspaceGitExecution) repo.WorkspaceGitTransfer {
	return repo.WorkspaceGitTransfer{Lease: e.GetLeaseRef(), Fence: e.GetFence(), Generation: e.GetGeneration(), Request: gittransfer.Request{Grant: e.GetGrantRef()}}
}

// gitInvocation copies the generation-specific worker lease and the invocation selected by the owner.
// gitInvocation переносит аренду исполнителя для одного поколения и назначенный владельцем вызов.
func gitInvocation(i *cp.WorkspaceGitInvocation) repo.WorkspaceGitTransfer {
	return repo.WorkspaceGitTransfer{Lease: i.GetLeaseRef(), Fence: i.GetFence(), Generation: i.GetGeneration(), Instance: i.GetWorkloadInstance(), Request: gittransfer.Request{Invocation: i.GetInvocationRef()}}
}

// stageGitPart applies a dedicated content ceiling without increasing other RPC limits.
// stageGitPart использует отдельный предел размера данных без увеличения лимитов других методов.
func (server *Server) stageGitPart(ctx context.Context, method string, wire proto.Message, in repo.WorkspaceGitTransfer, m *cp.MutationContext, p *cp.WorkspaceGitPart) (gittransfer.Response, error) {
	var empty gittransfer.Response
	principal, err := principal(ctx, method)
	if err != nil {
		return empty, err
	}
	if m == nil || m.ExpectedVersion != nil || p == nil || proto.Size(wire)-len(p.Content) > 4096 || !boundedRPCFieldsWithSize(wire, gittransfer.PartSize+4096) {
		return empty, transportError(errs.ErrInvalid)
	}
	in.Key = m.GetIdempotencyKey()
	in.Request.Part = &gittransfer.Part{Offset: p.Offset, Total: p.TotalBytes, Digest: p.BundleSha256, Checksum: p.PartSha256, Content: p.Content}
	out, err := server.service.TransferWorkspaceGit(ctx, principal, in)
	if err != nil {
		return empty, transportError(err)
	}
	return out, nil
}

// readGitPart releases only a verified part of the version matching the signed request.
// readGitPart выдаёт проверенную часть только для версии из подписанного запроса.
func (server *Server) readGitPart(ctx context.Context, method string, wire proto.Message, in repo.WorkspaceGitTransfer, ref string, offset int64) (*cp.WorkspaceGitPart, error) {
	principal, err := principal(ctx, method)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFieldsWithSize(wire, 4096) {
		return nil, transportError(errs.ErrInvalid)
	}
	in.Request.Ref, in.Request.Offset = ref, offset
	out, err := server.service.TransferWorkspaceGit(ctx, principal, in)
	if err != nil {
		return nil, transportError(err)
	}
	p := out.Part
	if p == nil || !p.Valid() || p.Offset != offset {
		return nil, transportError(errs.ErrUnavailable)
	}
	return &cp.WorkspaceGitPart{Offset: p.Offset, TotalBytes: p.Total, BundleSha256: p.Digest, PartSha256: p.Checksum, Content: p.Content}, nil
}

// StageWorkspaceGitPush accepts an execution's immutable local delta before any publication decision.
// StageWorkspaceGitPush принимает неизменяемые изменения хода до решения о публикации.
func (server *Server) StageWorkspaceGitPush(ctx context.Context, r *cp.StageWorkspaceGitPushRequest) (*cp.StageWorkspaceGitPushResponse, error) {
	in := gitExecution(r.GetExecution())
	in.Request.Target = r.GetTargetSha256()
	out, err := server.stageGitPart(ctx, cp.RuntimeWorkService_StageWorkspaceGitPush_FullMethodName, r, in, r.GetMutation(), r.GetPart())
	if err != nil {
		return nil, err
	}
	return &cp.StageWorkspaceGitPushResponse{BundleRef: out.Ref, NextOffset: out.Next}, nil
}

// StageWorkspaceGitFetch stores one part of the provider's branch history for the authorized invocation.
// StageWorkspaceGitFetch сохраняет часть истории ветки провайдера для разрешённого вызова.
func (server *Server) StageWorkspaceGitFetch(ctx context.Context, r *cp.StageWorkspaceGitFetchRequest) (*cp.StageWorkspaceGitFetchResponse, error) {
	out, err := server.stageGitPart(ctx, cp.RuntimeWorkService_StageWorkspaceGitFetch_FullMethodName, r, gitInvocation(r.GetInvocation()), r.GetMutation(), r.GetPart())
	if err != nil {
		return nil, err
	}
	return &cp.StageWorkspaceGitFetchResponse{BundleRef: out.Ref, NextOffset: out.Next}, nil
}

// ReadWorkspaceGitPush returns one part for the exact admitted write, never for reconciliation.
// ReadWorkspaceGitPush возвращает одну часть для разрешённой записи, исключая режим сверки.
func (server *Server) ReadWorkspaceGitPush(ctx context.Context, r *cp.ReadWorkspaceGitPushRequest) (*cp.ReadWorkspaceGitPushResponse, error) {
	out, err := server.readGitPart(ctx, cp.RuntimeWorkService_ReadWorkspaceGitPush_FullMethodName, r, gitInvocation(r.GetInvocation()), r.GetBundleRef(), r.GetOffset())
	if err != nil {
		return nil, err
	}
	return &cp.ReadWorkspaceGitPushResponse{Part: out}, nil
}

// ReadWorkspaceGitFetch requires an execution and a successful invocation under the same grant.
// ReadWorkspaceGitFetch требует исполнения и успешного вызова по одному разрешению.
func (server *Server) ReadWorkspaceGitFetch(ctx context.Context, r *cp.ReadWorkspaceGitFetchRequest) (*cp.ReadWorkspaceGitFetchResponse, error) {
	in := gitExecution(r.GetExecution())
	in.Request.Invocation = r.GetInvocationRef()
	out, err := server.readGitPart(ctx, cp.RuntimeWorkService_ReadWorkspaceGitFetch_FullMethodName, r, in, r.GetBundleRef(), r.GetOffset())
	if err != nil {
		return nil, err
	}
	return &cp.ReadWorkspaceGitFetchResponse{Part: out}, nil
}
