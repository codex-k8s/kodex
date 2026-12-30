package grpc

import (
	"context"
	pb "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// CreateAutomationRule creates a draft without assigning a public address.
// CreateAutomationRule создаёт черновик без назначения публичного адреса.
func (server *Server) CreateAutomationRule(ctx context.Context, request *pb.CreateAutomationRuleRequest) (*pb.CreateAutomationRuleResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef()}
	d := readAutomationDefinition(request.GetRule())
	in.Definition = &d
	result, err := execute(ctx, server.service, pb.PlatformCommandService_CreateAutomationRule_FullMethodName, command.CreateAutomationRule, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.CreateAutomationRuleResponse{Rule: castAutomationRule(*result.AutomationRule)}, nil
}

// SaveAutomationDraft saves edits separately from the active rule.
// SaveAutomationDraft сохраняет правки отдельно от активного правила.
func (server *Server) SaveAutomationDraft(ctx context.Context, request *pb.SaveAutomationDraftRequest) (*pb.SaveAutomationDraftResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), RuleRef: request.GetRuleRef()}
	d := readAutomationDefinition(request.GetRule())
	in.Definition = &d
	result, err := execute(ctx, server.service, pb.PlatformCommandService_SaveAutomationDraft_FullMethodName, command.SaveAutomationDraft, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.SaveAutomationDraftResponse{Rule: castAutomationRule(*result.AutomationRule)}, nil
}

// PublishAutomationRule pins the reviewed definition after validating its dependencies.
// PublishAutomationRule закрепляет проверенное определение после проверки зависимостей.
func (server *Server) PublishAutomationRule(ctx context.Context, request *pb.PublishAutomationRuleRequest) (*pb.PublishAutomationRuleResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), RuleRef: request.GetRuleRef()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_PublishAutomationRule_FullMethodName, command.PublishAutomationRule, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.PublishAutomationRuleResponse{Rule: castAutomationRule(*result.AutomationRule)}, nil
}

// RotateAutomationKey replaces the ingress signing credential without returning it.
// RotateAutomationKey меняет ключ подписи источника без возврата ключа.
func (server *Server) RotateAutomationKey(ctx context.Context, request *pb.RotateAutomationKeyRequest) (*pb.RotateAutomationKeyResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), RuleRef: request.GetRuleRef()}
	p, err := principal(ctx, pb.PlatformCommandService_RotateAutomationKey_FullMethodName)
	if err != nil {
		return nil, err
	}
	result, err := server.service.ConfigureAutomationCredential(ctx, p, command.RotateAutomationKey, mutation(request.GetMutation()), in, request.GetSigningKey(), nil)
	if err != nil {
		return nil, transportError(err)
	}
	return &pb.RotateAutomationKeyResponse{Rule: castAutomationRule(*result.AutomationRule)}, nil
}

// PauseAutomationRule stops new admissions and dispatches for a published rule.
// PauseAutomationRule останавливает приём и выдачу работы по опубликованному правилу.
func (server *Server) PauseAutomationRule(ctx context.Context, request *pb.PauseAutomationRuleRequest) (*pb.PauseAutomationRuleResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), RuleRef: request.GetRuleRef()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_PauseAutomationRule_FullMethodName, command.PauseAutomationRule, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.PauseAutomationRuleResponse{Rule: castAutomationRule(*result.AutomationRule)}, nil
}

// ResumeAutomationRule revalidates the live revision before enabling it.
// ResumeAutomationRule проверяет действующую ревизию перед включением.
func (server *Server) ResumeAutomationRule(ctx context.Context, request *pb.ResumeAutomationRuleRequest) (*pb.ResumeAutomationRuleResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), RuleRef: request.GetRuleRef()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_ResumeAutomationRule_FullMethodName, command.ResumeAutomationRule, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.ResumeAutomationRuleResponse{Rule: castAutomationRule(*result.AutomationRule)}, nil
}

// ArchiveAutomationRule retires a rule without losing its receipts.
// ArchiveAutomationRule выводит правило из обращения с сохранением квитанций.
func (server *Server) ArchiveAutomationRule(ctx context.Context, request *pb.ArchiveAutomationRuleRequest) (*pb.ArchiveAutomationRuleResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), RuleRef: request.GetRuleRef()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_ArchiveAutomationRule_FullMethodName, command.ArchiveAutomationRule, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.ArchiveAutomationRuleResponse{Rule: castAutomationRule(*result.AutomationRule)}, nil
}

// RestoreAutomationRule copies archived settings into an inactive draft.
// RestoreAutomationRule копирует архивные параметры в неактивный черновик.
func (server *Server) RestoreAutomationRule(ctx context.Context, request *pb.RestoreAutomationRuleRequest) (*pb.RestoreAutomationRuleResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), RuleRef: request.GetRuleRef(), Name: request.GetName()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_RestoreAutomationRule_FullMethodName, command.RestoreAutomationRule, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.RestoreAutomationRuleResponse{Rule: castAutomationRule(*result.AutomationRule)}, nil
}

// CreateAutomationReceiver registers a fixed HTTPS recipient.
// CreateAutomationReceiver регистрирует фиксированного получателя по HTTPS.
func (server *Server) CreateAutomationReceiver(ctx context.Context, request *pb.CreateAutomationReceiverRequest) (*pb.CreateAutomationReceiverResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef()}
	d := request.GetReceiver()
	in.Receiver = &entity.AutomationReceiver{Name: d.GetName(), Origin: d.GetOrigin(), Path: d.GetPath(), Idempotent: d.GetIdempotent(), AuthScheme: d.GetAuthScheme()}
	p, err := principal(ctx, pb.PlatformCommandService_CreateAutomationReceiver_FullMethodName)
	if err != nil {
		return nil, err
	}
	result, err := server.service.ConfigureAutomationCredential(ctx, p, command.CreateAutomationReceiver, mutation(request.GetMutation()), in, d.GetSigningKey(), d.GetBearerToken())
	if err != nil {
		return nil, transportError(err)
	}
	return &pb.CreateAutomationReceiverResponse{Receiver: castAutomationReceiver(*result.AutomationReceiver)}, nil
}

// UpdateAutomationReceiver changes one receiver and invalidates older pins.
// UpdateAutomationReceiver обновляет получателя и отменяет прежние привязки.
func (server *Server) UpdateAutomationReceiver(ctx context.Context, request *pb.UpdateAutomationReceiverRequest) (*pb.UpdateAutomationReceiverResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), ReceiverRef: request.GetReceiverRef()}
	d := request.GetReceiver()
	in.Receiver = &entity.AutomationReceiver{Name: d.GetName(), Origin: d.GetOrigin(), Path: d.GetPath(), Idempotent: d.GetIdempotent(), AuthScheme: d.GetAuthScheme()}
	p, err := principal(ctx, pb.PlatformCommandService_UpdateAutomationReceiver_FullMethodName)
	if err != nil {
		return nil, err
	}
	result, err := server.service.ConfigureAutomationCredential(ctx, p, command.UpdateAutomationReceiver, mutation(request.GetMutation()), in, d.GetSigningKey(), d.GetBearerToken())
	if err != nil {
		return nil, transportError(err)
	}
	return &pb.UpdateAutomationReceiverResponse{Receiver: castAutomationReceiver(*result.AutomationReceiver)}, nil
}

// SetAutomationReceiverEnabled changes admission to a receiver under its current version.
// SetAutomationReceiverEnabled меняет допуск к получателю с проверкой его версии.
func (server *Server) SetAutomationReceiverEnabled(ctx context.Context, request *pb.SetAutomationReceiverEnabledRequest) (*pb.SetAutomationReceiverEnabledResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), ReceiverRef: request.GetReceiverRef(), Enabled: request.GetEnabled()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_SetAutomationReceiverEnabled_FullMethodName, command.SetAutomationReceiverEnabled, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.SetAutomationReceiverEnabledResponse{Receiver: castAutomationReceiver(*result.AutomationReceiver)}, nil
}

// TestAutomationReceiver queues a separate test with operator input only.
// TestAutomationReceiver ставит в очередь отдельную проверку только с данными оператора.
func (server *Server) TestAutomationReceiver(ctx context.Context, request *pb.TestAutomationReceiverRequest) (*pb.TestAutomationReceiverResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), RuleRef: request.GetRuleRef(), ReceiverRef: request.GetReceiverRef(), BranchKey: request.GetBranchKey(), SampleJSON: request.GetSampleJson()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_TestAutomationReceiver_FullMethodName, command.TestAutomationReceiver, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.TestAutomationReceiverResponse{Event: castAutomationEvent(*result.AutomationEvent)}, nil
}

// RetryAutomationAction retries one eligible branch without replaying successful siblings.
// RetryAutomationAction повторяет одну допустимую ветку без повтора успешных соседей.
func (server *Server) RetryAutomationAction(ctx context.Context, request *pb.RetryAutomationActionRequest) (*pb.RetryAutomationActionResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), ActionRef: request.GetActionRef()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_RetryAutomationAction_FullMethodName, command.RetryAutomationAction, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.RetryAutomationActionResponse{Event: castAutomationEvent(*result.AutomationEvent)}, nil
}

// CancelAutomationEvent cancels pending work while retaining completed effects.
// CancelAutomationEvent останавливает ожидающую работу с сохранением завершённых действий.
func (server *Server) CancelAutomationEvent(ctx context.Context, request *pb.CancelAutomationEventRequest) (*pb.CancelAutomationEventResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), EventRef: request.GetEventRef()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_CancelAutomationEvent_FullMethodName, command.CancelAutomationEvent, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.CancelAutomationEventResponse{Event: castAutomationEvent(*result.AutomationEvent)}, nil
}

// ReprocessAutomationEvent creates a distinct intentional replay with its own correlation.
// ReprocessAutomationEvent создаёт отдельную намеренную обработку с собственной связью.
func (server *Server) ReprocessAutomationEvent(ctx context.Context, request *pb.ReprocessAutomationEventRequest) (*pb.ReprocessAutomationEventResponse, error) {
	in := command.AutomationInput{ProjectRef: request.GetProjectRef(), EventRef: request.GetEventRef()}
	result, err := execute(ctx, server.service, pb.PlatformCommandService_ReprocessAutomationEvent_FullMethodName, command.ReprocessAutomationEvent, request.GetMutation(), in)
	if err != nil {
		return nil, err
	}
	return &pb.ReprocessAutomationEventResponse{Event: castAutomationEvent(*result.AutomationEvent)}, nil
}
