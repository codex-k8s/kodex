package grpc

import (
	"context"
	"strings"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// SetIntegrationOperationApprovals maps one explicit, bounded policy snapshot to the owner command and rejects duplicate capability keys.
// SetIntegrationOperationApprovals передаёт ограниченный явный снимок политик команде владельца и отклоняет повторяющиеся ключи операций.
func (server *Server) SetIntegrationOperationApprovals(ctx context.Context, request *controlplanev1.SetIntegrationOperationApprovalsRequest) (*controlplanev1.SetIntegrationOperationApprovalsResponse, error) {
	if request.GetSettings() == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid integration operation approval settings")
	}
	minimumPolicies, err := integrationOperationApprovalMap(request.GetSettings())
	if err != nil {
		return nil, err
	}
	payload := command.IntegrationOperationApprovalsInput{ConnectionRef: request.GetConnectionRef(), MinimumPolicies: minimumPolicies}
	return executeResponse(ctx, server.service, controlplanev1.PlatformCommandService_SetIntegrationOperationApprovals_FullMethodName,
		command.SetIntegrationOperationApprovals, request.GetMutation(), payload, func(result command.Result) *controlplanev1.SetIntegrationOperationApprovalsResponse {
			return &controlplanev1.SetIntegrationOperationApprovalsResponse{Connection: castConnection(*result.Connection)}
		})
}

// integrationOperationApprovalMap distinguishes absent creation settings from an explicit empty replacement and rejects ambiguous entries.
// integrationOperationApprovalMap различает отсутствующую настройку при создании и явный пустой набор, отклоняя неоднозначные записи.
func integrationOperationApprovalMap(settings *controlplanev1.IntegrationOperationApprovalSettings) (map[string]string, error) {
	if settings == nil {
		return nil, nil
	}
	if len(settings.GetMinimumPolicies()) > 64 {
		return nil, status.Error(codes.InvalidArgument, "invalid integration operation approval settings")
	}
	minimumPolicies := make(map[string]string, len(settings.GetMinimumPolicies()))
	for _, entry := range settings.GetMinimumPolicies() {
		key, minimum := entry.GetCapabilityKey(), entry.GetMinimum()
		if _, duplicate := minimumPolicies[key]; duplicate || key == "" ||
			(minimum != controlplanev1.IntegrationApprovalPolicy_INTEGRATION_APPROVAL_POLICY_NONE &&
				minimum != controlplanev1.IntegrationApprovalPolicy_INTEGRATION_APPROVAL_POLICY_HUMAN_EACH_EFFECT &&
				minimum != controlplanev1.IntegrationApprovalPolicy_INTEGRATION_APPROVAL_POLICY_HUMAN_SCOPED) {
			return nil, status.Error(codes.InvalidArgument, "invalid integration operation approval policy")
		}
		minimumPolicies[key] = strings.TrimPrefix(minimum.String(), "INTEGRATION_APPROVAL_POLICY_")
	}
	return minimumPolicies, nil
}
