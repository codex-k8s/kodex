package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListArtifactBindingTargets projects the authorized target page with artifact/version/evaluation
// pins and distinct bind/unbind availability reasons.
// ListArtifactBindingTargets преобразует авторизованную страницу целей с привязками артефакта,
// версии и оценки и отдельными причинами доступности привязки и отвязки.
func (server *Server) ListArtifactBindingTargets(ctx context.Context, request *controlplanev1.ListArtifactBindingTargetsRequest) (*controlplanev1.ListArtifactBindingTargetsResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_ListArtifactBindingTargets_FullMethodName, func(p value.Principal) (*controlplanev1.ListArtifactBindingTargetsResponse, error) {
		result, err := server.service.ListArtifactBindingTargets(ctx, p, request.GetArtifactRef(), query.Filter{Query: request.GetQuery(), Page: page(request.GetPage())})
		if err != nil {
			return nil, err
		}
		response := &controlplanev1.ListArtifactBindingTargetsResponse{
			ArtifactRef: result.ArtifactRef, ArtifactVersion: result.ArtifactVersion, ProjectRef: result.ProjectRef,
			Total: result.Total, Page: &controlplanev1.PageInfo{NextPageToken: result.NextPageToken}, Digest: result.Digest,
			EvaluatedAt: timestamp(result.EvaluatedAt), Items: []*controlplanev1.ArtifactBindingTarget{},
		}
		for _, item := range result.Items {
			response.Items = append(response.Items, &controlplanev1.ArtifactBindingTarget{
				AgentRef: item.AgentRef, AgentVersion: item.AgentVersion, Name: item.Name, State: agentState(item.State),
				Bound: item.Bound, CanBind: item.CanBind, CanUnbind: item.CanUnbind,
				BindReason:   controlplanev1.ArtifactBindingTargetReason(controlplanev1.ArtifactBindingTargetReason_value["ARTIFACT_BINDING_TARGET_REASON_"+item.BindReason]),
				UnbindReason: controlplanev1.ArtifactBindingTargetReason(controlplanev1.ArtifactBindingTargetReason_value["ARTIFACT_BINDING_TARGET_REASON_"+item.UnbindReason]),
			})
		}
		return response, nil

	})
}

// GetRunAttachmentEligibility passes project, typed target and run locators to the owner and
// projects eligibility with exact versions, digest and evaluation time.
// GetRunAttachmentEligibility передаёт проект, типизированную цель и запуск владельцу и
// преобразует доступность с точными версиями, digest и временем оценки.
func (server *Server) GetRunAttachmentEligibility(ctx context.Context, request *controlplanev1.GetRunAttachmentEligibilityRequest) (*controlplanev1.GetRunAttachmentEligibilityResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_GetRunAttachmentEligibility_FullMethodName, func(p value.Principal) (*controlplanev1.GetRunAttachmentEligibilityResponse, error) {
		result, err := server.service.GetRunAttachmentEligibility(ctx, p, request.GetProjectRef(), runTarget(request.GetTarget()), request.GetRunRef())
		if err != nil {
			return nil, err
		}
		var choices []*controlplanev1.RunModelChoice
		for _, item := range result.ModelChoices {
			choices = append(choices, &controlplanev1.RunModelChoice{Ref: item.Ref, Provider: item.Provider, Model: item.Model, Current: item.Current})
		}
		return &controlplanev1.GetRunAttachmentEligibilityResponse{ModelChoices: choices,
			ProjectRef: result.ProjectRef, Target: castRunTarget(result.Target), RunRef: result.RunRef, RunVersion: result.RunVersion,
			WorkflowVersionRef: result.WorkflowVersionRef, Eligible: result.Eligible, Digest: result.Digest, EvaluatedAt: timestamp(result.EvaluatedAt),
			Reason: controlplanev1.RunAttachmentEligibilityReason(controlplanev1.RunAttachmentEligibilityReason_value["RUN_ATTACHMENT_ELIGIBILITY_REASON_"+result.Reason]),
		}, nil

	})
}
