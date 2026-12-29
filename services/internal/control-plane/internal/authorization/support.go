package authorization

import (
	"context"
	"errors"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	api "github.com/codex-k8s/kodex/libs/go/internalrpcauth/gen/internalrpcauthority/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// SupportBoundary binds the effective user only after the configured transport has authenticated the real actor.
// SupportBoundary назначает эффективного пользователя только после проверки реального субъекта транспортом.
type SupportBoundary interface {
	// SupportPrincipal checks the live view against the closed method list before any handler runs.
	// SupportPrincipal сверяет текущий просмотр с закрытым списком методов до вызова обработчика.
	SupportPrincipal(context.Context, value.Principal, bool, string) (value.Principal, error)
	// CheckSupportResponse denies disclosure if the original admission has since been invalidated.
	// CheckSupportResponse запрещает выдачу, если первоначальный допуск уже отозван.
	CheckSupportResponse(context.Context, value.Principal, bool) error
}

// supportRead explicitly selects safe views. New commands, secrets, credentials and diagnostic
// queries have no implicit admission, even when their service name suggests read-only access.
// supportRead явно выбирает допустимые чтения. Новые команды, секреты, учётные данные и диагностика
// не получают автоматический допуск даже при названии сервиса, указывающем на чтение.
func supportRead(method string) bool {
	switch method {
	case
		cp.PlatformQueryService_GetOverview_FullMethodName,
		cp.PlatformQueryService_GetBranding_FullMethodName,
		cp.PlatformQueryService_GetBootstrapState_FullMethodName,
		cp.PlatformQueryService_GetSystemSTTConfiguration_FullMethodName,
		cp.PlatformQueryService_ListPlatformCapabilities_FullMethodName,
		cp.PlatformQueryService_ListProjectMemberships_FullMethodName,
		cp.PlatformQueryService_ListPlatformMemberships_FullMethodName,
		cp.AccessService_QueryEffectiveAccess_FullMethodName,
		cp.PlatformQueryService_ListChatPins_FullMethodName,
		cp.PlatformQueryService_GetChatShare_FullMethodName,
		cp.PlatformQueryService_ListSharedChats_FullMethodName,
		cp.PlatformQueryService_ReadSharedChat_FullMethodName,
		cp.PlatformQueryService_ListChatRooms_FullMethodName,
		cp.PlatformQueryService_ReadChatRoom_FullMethodName,
		cp.PlatformQueryService_ListProjects_FullMethodName,
		cp.PlatformQueryService_GetProject_FullMethodName,
		cp.PlatformQueryService_ListAgents_FullMethodName,
		cp.PlatformQueryService_GetAgent_FullMethodName,
		cp.PlatformQueryService_ListWorkflows_FullMethodName,
		cp.PlatformQueryService_GetWorkflow_FullMethodName,
		cp.PlatformQueryService_ListRuns_FullMethodName,
		cp.PlatformQueryService_GetRun_FullMethodName,
		cp.PlatformQueryService_GetRunGraph_FullMethodName,
		cp.PlatformQueryService_ListRunEvents_FullMethodName,
		cp.PlatformQueryService_ListWorkMessages_FullMethodName,
		cp.PlatformQueryService_GetOwnerGate_FullMethodName,
		cp.PlatformQueryService_ListOwnerGates_FullMethodName,
		cp.PlatformQueryService_SearchPlatform_FullMethodName,
		cp.PlatformQueryService_GetArtifact_FullMethodName,
		cp.PlatformQueryService_ListArtifacts_FullMethodName,
		cp.PlatformQueryService_GetArtifactRevision_FullMethodName,
		cp.PlatformQueryService_ListArtifactRevisions_FullMethodName,
		cp.PlatformQueryService_GetAttachmentSet_FullMethodName,
		cp.PlatformQueryService_ListVFSNodes_FullMethodName,
		cp.PlatformQueryService_SearchVFS_FullMethodName,
		cp.PlatformQueryService_PreviewRunFileRead_FullMethodName,
		cp.PlatformCommandService_DownloadArtifact_FullMethodName,
		cp.PlatformCommandService_DownloadArtifactRevision_FullMethodName,
		cp.SystemAssistantService_ListAssistantConversations_FullMethodName,
		cp.SystemAssistantService_GetSystemAssistant_FullMethodName,
		cp.SystemAssistantService_GetProjectAssistant_FullMethodName:
		return true
	default:
		return false
	}
}

// supportError distinguishes dependency failures from policy denial without returning authority data.
// supportError отличает сбой зависимости от запрета без выдачи данных о полномочиях.
func supportError(err error) error {
	if errors.Is(err, errs.ErrUnavailable) {
		return status.Error(codes.Unavailable, "support session unavailable")
	}
	denied := status.New(codes.PermissionDenied, "support session access denied")
	if errors.Is(err, errs.ErrSupportViewChanged) {
		if changed, detailErr := denied.WithDetails(&errdetails.ErrorInfo{Domain: "kodex.control-plane", Reason: "SUPPORT_VIEW_CHANGED"}); detailErr == nil {
			return changed.Err()
		}
	}
	return denied.Err()
}

// supportContext permits a client reference only as a constraint on the verified session.
// supportContext использует ссылку клиента только как ограничение подтверждённой сессии.
func supportContext(ctx context.Context, b SupportBoundary, method string) (context.Context, value.Principal, error) {
	p, err := Principal(ctx, method)
	if err != nil {
		return ctx, value.Principal{}, supportError(err)
	}
	if p.CallerWorkload != "control-api-gateway" && p.CredentialSessionDigest == "" {
		return ctx, p, nil
	}
	expected := ""
	refs := metadata.ValueFromIncomingContext(ctx, "x-kodex-support-view")
	if len(refs) > 0 {
		if len(refs) != 1 || len(refs[0]) < 8 || len(refs[0]) > 96 {
			return ctx, value.Principal{}, supportError(errs.ErrSupportViewChanged)
		}
		expected = refs[0]
	}
	p, err = b.SupportPrincipal(ctx, p, supportRead(method), expected)
	if err != nil {
		return ctx, value.Principal{}, supportError(err)
	}
	if p.SupportViewRef == "" {
		return ctx, p, nil
	}
	original, _ := ctx.Value(resolvedPrincipalKey{}).(resolvedPrincipal)
	original.method, original.principal = method, p
	return context.WithValue(ctx, resolvedPrincipalKey{}, original), p, nil
}

// SupportUnary runs after trusted-cluster, service-v1 or legacy verification. Only the identity
// infrastructure and session-management methods operate as the original user in a support view.
// SupportUnary работает после проверки trusted-cluster, service-v1 или legacy. Только инфраструктура
// проверки личности и управления сессией действует от исходного субъекта при просмотре.
func SupportUnary(b SupportBoundary) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		switch info.FullMethod {
		case api.AuthorityProofResolverService_ResolveAuthorityProof_FullMethodName, api.AuthorityProofResolverService_CheckReadiness_FullMethodName,
			cp.OIDCSessionService_ResolveOIDCSession_FullMethodName, cp.OIDCSessionService_GetOIDCSessionClosure_FullMethodName, cp.OIDCSessionService_RevokeOIDCSession_FullMethodName,
			cp.PlatformQueryService_GetSupportView_FullMethodName, cp.PlatformCommandService_StartSupportView_FullMethodName, cp.PlatformCommandService_StopSupportView_FullMethodName:
			return handler(ctx, request)
		}
		ctx, p, err := supportContext(ctx, b, info.FullMethod)
		if err != nil {
			return nil, err
		}
		out, err := handler(ctx, request)
		if p.SupportViewRef != "" || (p.CredentialSessionDigest != "" && supportRead(info.FullMethod)) {
			if check := b.CheckSupportResponse(ctx, p, err == nil); check != nil && (err == nil || errors.Is(check, errs.ErrUnavailable) || errors.Is(check, errs.ErrSupportViewChanged)) {
				return nil, supportError(check)
			}
		}
		return out, err
	}
}

// SupportStream checks the identity after the first verified request and gates each download chunk.
// SupportStream проверяет субъекта после первого подтверждённого запроса и перед каждой частью скачивания.
func SupportStream(b SupportBoundary) grpc.StreamServerInterceptor {
	return func(server any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		switch info.FullMethod {
		case cp.RuntimeWorkService_StreamExecutionArtifact_FullMethodName, cp.RuntimeWorkService_CompleteExecution_FullMethodName:
			return handler(server, stream)
		}
		return handler(server, &supportStream{ServerStream: stream, boundary: b, method: info.FullMethod})
	}
}

// supportStream wraps the authenticated stream and retains the original admission for subsequent checks.
// supportStream оборачивает проверенный поток и хранит первоначальный допуск для повторных сверок.
type supportStream struct {
	grpc.ServerStream
	boundary SupportBoundary
	method   string
	ctx      context.Context
	actor    value.Principal
}

// Context exposes the effective actor only after transport admission of the first frame.
// Context передаёт эффективного субъекта только после допуска первого сообщения транспортом.
func (s *supportStream) Context() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return s.ServerStream.Context()
}

// RecvMsg waits for the inner credential resolver before binding an actor. A later upload
// chunk cannot proceed if the same session has since entered read-only mode.
// RecvMsg дожидается проверки реквизитов перед назначением субъекта. Следующая часть загрузки
// не принимается, если сессия перешла в режим чтения.
func (s *supportStream) RecvMsg(message any) error {
	if err := s.ServerStream.RecvMsg(message); err != nil {
		return err
	}
	ctx, p, err := supportContext(s.ServerStream.Context(), s.boundary, s.method)
	if err != nil {
		return err
	}
	s.ctx, s.actor = ctx, p
	return nil
}

// SendMsg refuses a stale disclosure after expiry, revocation or a switch to another subject.
// SendMsg отклоняет выдачу после истечения срока, отзыва допуска или переключения пользователя.
func (s *supportStream) SendMsg(message any) error {
	if s.ctx == nil {
		return supportError(errs.ErrForbidden)
	}
	if s.actor.CredentialSessionDigest != "" {
		if err := s.boundary.CheckSupportResponse(s.ctx, s.actor, true); err != nil {
			return supportError(err)
		}
	}
	return s.ServerStream.SendMsg(message)
}
