package grpc

import (
	"context"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListProviderRouteRegistrations resolves the protected query and returns its organization receipts.
// ListProviderRouteRegistrations разрешает защищённый запрос и возвращает квитанции организации.
func (server *Server) ListProviderRouteRegistrations(ctx context.Context, _ *cp.ListProviderRouteRegistrationsRequest) (*cp.ListProviderRouteRegistrationsResponse, error) {
	return queryResponse(ctx, cp.PlatformQueryService_ListProviderRouteRegistrations_FullMethodName, func(p value.Principal) (*cp.ListProviderRouteRegistrationsResponse, error) {
		page, err := server.service.ListProviderRouteRegistrations(ctx, p)
		if err != nil {
			return nil, err
		}
		return &cp.ListProviderRouteRegistrationsResponse{CanDecide: page.CanDecide, Items: castResponseItems(page.Items, castProviderRouteRegistration)}, nil
	})
}

// SubmitProviderRouteRegistration passes the exact bounded document to the proposal owner.
// SubmitProviderRouteRegistration передаёт точный ограниченный документ владельцу заявки.
func (server *Server) SubmitProviderRouteRegistration(ctx context.Context, request *cp.SubmitProviderRouteRegistrationRequest) (*cp.SubmitProviderRouteRegistrationResponse, error) {
	return executeResponse(ctx, server.service, cp.PlatformCommandService_SubmitProviderRouteRegistration_FullMethodName, command.SubmitProviderRouteRegistration,
		request.GetMutation(), command.ProviderRouteRegistrationInput{Document: request.GetRegistration()},
		func(result command.Result) *cp.SubmitProviderRouteRegistrationResponse {
			return &cp.SubmitProviderRouteRegistrationResponse{Registration: castProviderRouteRegistration(*result.ProviderRouteRegistration)}
		})
}

// CancelProviderRouteRegistration sends only the locator and conditional mutation to the owner.
// CancelProviderRouteRegistration передаёт владельцу только ссылку и условную команду.
func (server *Server) CancelProviderRouteRegistration(ctx context.Context, request *cp.CancelProviderRouteRegistrationRequest) (*cp.CancelProviderRouteRegistrationResponse, error) {
	return executeResponse(ctx, server.service, cp.PlatformCommandService_CancelProviderRouteRegistration_FullMethodName, command.CancelProviderRouteRegistration,
		request.GetMutation(), command.ProviderRouteRegistrationInput{Ref: request.GetRef()},
		func(result command.Result) *cp.CancelProviderRouteRegistrationResponse {
			return &cp.CancelProviderRouteRegistrationResponse{Registration: castProviderRouteRegistration(*result.ProviderRouteRegistration)}
		})
}

// ApproveProviderRouteRegistration confirms the digest from the protected plan.
// ApproveProviderRouteRegistration подтверждает отпечаток проверенного плана.
func (server *Server) ApproveProviderRouteRegistration(ctx context.Context, request *cp.ApproveProviderRouteRegistrationRequest) (*cp.ApproveProviderRouteRegistrationResponse, error) {
	return executeResponse(ctx, server.service, cp.PlatformCommandService_ApproveProviderRouteRegistration_FullMethodName, command.ApproveProviderRouteRegistration,
		request.GetMutation(), command.ProviderRouteRegistrationInput{Ref: request.GetRef(), PlanSHA256: request.GetPlanSha256()},
		func(result command.Result) *cp.ApproveProviderRouteRegistrationResponse {
			return &cp.ApproveProviderRouteRegistrationResponse{Registration: castProviderRouteRegistration(*result.ProviderRouteRegistration)}
		})
}

// DeclineProviderRouteRegistration records a reason without changing the catalog.
// DeclineProviderRouteRegistration сохраняет причину без изменения каталога.
func (server *Server) DeclineProviderRouteRegistration(ctx context.Context, request *cp.DeclineProviderRouteRegistrationRequest) (*cp.DeclineProviderRouteRegistrationResponse, error) {
	return executeResponse(ctx, server.service, cp.PlatformCommandService_DeclineProviderRouteRegistration_FullMethodName, command.DeclineProviderRouteRegistration,
		request.GetMutation(), command.ProviderRouteRegistrationInput{Ref: request.GetRef(), ReasonCode: request.GetReasonCode()},
		func(result command.Result) *cp.DeclineProviderRouteRegistrationResponse {
			return &cp.DeclineProviderRouteRegistrationResponse{Registration: castProviderRouteRegistration(*result.ProviderRouteRegistration)}
		})
}

// castProviderRouteRegistration exposes only the safe receipt projection at the application boundary.
// castProviderRouteRegistration выдаёт на прикладной границе только безопасную проекцию квитанции.
func castProviderRouteRegistration(item entity.ProviderRouteRegistration) *cp.ProviderRouteRegistration {
	var review *cp.ProviderRouteReview
	if r := item.Review; r != nil {
		review = &cp.ProviderRouteReview{Step: r.Step, BaseUrl: r.BaseURL, Protocol: r.Protocol, ModelIds: r.ModelIDs, Addresses: r.Addresses, PlanSha256: r.PlanSHA256, ReasonCode: r.ReasonCode}
		if r.ExpiresAt != nil {
			review.ExpiresAt = timestamp(*r.ExpiresAt)
		}
	}
	return &cp.ProviderRouteRegistration{Review: review,
		Ref: item.Ref, ProviderId: item.ProviderID, DefinitionKey: item.DefinitionKey,
		RegistrationSha256: item.RegistrationSHA256, State: item.State, Version: item.Version,
		ProblemCode: item.ProblemCode, SubmittedAt: timestamp(item.SubmittedAt), UpdatedAt: timestamp(item.UpdatedAt),
	}
}
