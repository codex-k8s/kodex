package grpc

import (
	"context"
	pb "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListAutomationRules pages editable rules in one verified project.
// ListAutomationRules выдаёт страницу правил проверенного проекта.
func (server *Server) ListAutomationRules(ctx context.Context, request *pb.ListAutomationRulesRequest) (*pb.ListAutomationRulesResponse, error) {
	return queryResponse(ctx, pb.PlatformQueryService_ListAutomationRules_FullMethodName, func(p value.Principal) (*pb.ListAutomationRulesResponse, error) {
		items, next, err := server.service.ListAutomationRules(ctx, p, query.Filter{ProjectRef: request.GetProjectRef(), Page: page(request.GetPage()), Query: request.GetQuery(), State: request.GetState()})
		if err != nil {
			return nil, err
		}
		return &pb.ListAutomationRulesResponse{Rules: castResponseItems(items, castAutomationRule), Page: &pb.PageInfo{NextPageToken: next}}, nil
	})
}

// GetAutomationRule reads the draft together with the live revision.
// GetAutomationRule читает черновик вместе с действующей ревизией.
func (server *Server) GetAutomationRule(ctx context.Context, request *pb.GetAutomationRuleRequest) (*pb.GetAutomationRuleResponse, error) {
	return queryResponse(ctx, pb.PlatformQueryService_GetAutomationRule_FullMethodName, func(p value.Principal) (*pb.GetAutomationRuleResponse, error) {
		item, err := server.service.GetAutomationRule(ctx, p, query.Filter{ProjectRef: request.GetProjectRef(), ResourceRef: request.GetRuleRef()})
		if err != nil {
			return nil, err
		}
		return &pb.GetAutomationRuleResponse{Rule: castAutomationRule(*item)}, nil
	})
}

// ListAutomationRevisions returns immutable revisions without activating them.
// ListAutomationRevisions возвращает неизменяемые ревизии без их активации.
func (server *Server) ListAutomationRevisions(ctx context.Context, request *pb.ListAutomationRevisionsRequest) (*pb.ListAutomationRevisionsResponse, error) {
	return queryResponse(ctx, pb.PlatformQueryService_ListAutomationRevisions_FullMethodName, func(p value.Principal) (*pb.ListAutomationRevisionsResponse, error) {
		items, next, err := server.service.ListAutomationRevisions(ctx, p, query.Filter{ProjectRef: request.GetProjectRef(), Page: page(request.GetPage()), ResourceRef: request.GetRuleRef()})
		if err != nil {
			return nil, err
		}
		return &pb.ListAutomationRevisionsResponse{Revisions: castResponseItems(items, castAutomationRevision), Page: &pb.PageInfo{NextPageToken: next}}, nil
	})
}

// ListAutomationEvents reads visible decisions and attempts without exposing the original request.
// ListAutomationEvents читает доступные решения и попытки без выдачи исходного запроса.
func (server *Server) ListAutomationEvents(ctx context.Context, request *pb.ListAutomationEventsRequest) (*pb.ListAutomationEventsResponse, error) {
	return queryResponse(ctx, pb.PlatformQueryService_ListAutomationEvents_FullMethodName, func(p value.Principal) (*pb.ListAutomationEventsResponse, error) {
		items, next, err := server.service.ListAutomationEvents(ctx, p, query.Filter{ProjectRef: request.GetProjectRef(), Page: page(request.GetPage()), ResourceRef: request.GetRuleRef(), TargetRef: request.GetRunRef()})
		if err != nil {
			return nil, err
		}
		return &pb.ListAutomationEventsResponse{Events: castResponseItems(items, castAutomationEvent), Page: &pb.PageInfo{NextPageToken: next}}, nil
	})
}

// ListAutomationReceivers lists project receivers with no credential material.
// ListAutomationReceivers перечисляет получателей проекта без ключей.
func (server *Server) ListAutomationReceivers(ctx context.Context, request *pb.ListAutomationReceiversRequest) (*pb.ListAutomationReceiversResponse, error) {
	return queryResponse(ctx, pb.PlatformQueryService_ListAutomationReceivers_FullMethodName, func(p value.Principal) (*pb.ListAutomationReceiversResponse, error) {
		items, next, err := server.service.ListAutomationReceivers(ctx, p, query.Filter{ProjectRef: request.GetProjectRef(), Page: page(request.GetPage())})
		if err != nil {
			return nil, err
		}
		return &pb.ListAutomationReceiversResponse{Receivers: castResponseItems(items, castAutomationReceiver), Page: &pb.PageInfo{NextPageToken: next}}, nil
	})
}

// PreviewAutomationRule evaluates a supplied sample without creating work.
// PreviewAutomationRule вычисляет результат на примере без выдачи работы.
func (server *Server) PreviewAutomationRule(ctx context.Context, request *pb.PreviewAutomationRuleRequest) (*pb.PreviewAutomationRuleResponse, error) {
	return queryResponse(ctx, pb.PlatformQueryService_PreviewAutomationRule_FullMethodName, func(p value.Principal) (*pb.PreviewAutomationRuleResponse, error) {
		items, err := server.service.PreviewAutomationRule(ctx, p, request.GetProjectRef(), readAutomationDefinition(request.GetRule()), []byte(request.GetSampleJson()))
		if err != nil {
			return nil, err
		}
		out := &pb.PreviewAutomationRuleResponse{}
		for _, d := range items {
			out.Decisions = append(out.Decisions, &pb.AutomationDecision{Key: d.Key, Reason: d.Reason, Field: d.Field, InputJson: string(d.Input)})
		}
		return out, nil
	})
}
