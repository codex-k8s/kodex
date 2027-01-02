package grpc

import (
	"context"
	pb "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// castCalendarDraft returns only the editable fields permitted by the owner.
// castCalendarDraft возвращает только разрешённые владельцем редактируемые поля.
func castCalendarDraft(d *entity.ScheduleDraft) *pb.ScheduleDraft {
	if d == nil {
		return nil
	}
	return &pb.ScheduleDraft{Name: d.Name, TargetType: d.Target.Type, TargetRef: d.Target.Ref, Preset: d.Preset, CronExpression: d.CronExpression, TimeOfDay: d.TimeOfDay, DayOfWeek: d.DayOfWeek, Timezone: d.Timezone, Input: structure(d.Input), SessionPolicy: d.SessionPolicy, NotificationPolicy: d.NotificationPolicy, DstGapPolicy: d.DSTGapPolicy, DstFoldPolicy: d.DSTFoldPolicy, MisfirePolicy: d.MisfirePolicy, OverlapPolicy: d.OverlapPolicy, AutomationText: d.AutomationText, PromptInputs: structure(d.PromptInputs)}
}

// SaveScheduleDraft saves the next schedule without switching the active revision.
// SaveScheduleDraft сохраняет черновик без переключения действующей ревизии.
func (server *Server) SaveScheduleDraft(ctx context.Context, request *pb.SaveScheduleDraftRequest) (*pb.SaveScheduleDraftResponse, error) {
	d := request.GetDraft()
	payload := command.ScheduleInput{Ref: request.GetScheduleRef(), ProjectRef: request.GetProjectRef(), Name: d.GetName(), Target: entity.RunTarget{Type: d.GetTargetType(), Ref: d.GetTargetRef()}, Preset: d.GetPreset(), CronExpression: d.GetCronExpression(), TimeOfDay: d.GetTimeOfDay(), DayOfWeek: d.GetDayOfWeek(), Timezone: d.GetTimezone(), Input: asMap(d.GetInput()), SessionPolicy: d.GetSessionPolicy(), NotificationPolicy: d.GetNotificationPolicy(), DSTGapPolicy: d.GetDstGapPolicy(), DSTFoldPolicy: d.GetDstFoldPolicy(), MisfirePolicy: d.GetMisfirePolicy(), OverlapPolicy: d.GetOverlapPolicy(), AutomationText: d.GetAutomationText(), PromptInputs: asMap(d.GetPromptInputs())}
	return executeResponse(ctx, server.service, pb.PlatformCommandService_SaveScheduleDraft_FullMethodName, command.SaveScheduleDraft, request.GetMutation(), payload, func(r command.Result) *pb.SaveScheduleDraftResponse {
		return &pb.SaveScheduleDraftResponse{Schedule: castSchedule(*r.Schedule)}
	})
}

// PublishScheduleDraft revalidates and publishes the saved draft under the current version.
// PublishScheduleDraft повторно проверяет и публикует сохранённый черновик по версии.
func (server *Server) PublishScheduleDraft(ctx context.Context, request *pb.PublishScheduleDraftRequest) (*pb.PublishScheduleDraftResponse, error) {

	payload := command.ScheduleInput{Ref: request.GetScheduleRef(), ProjectRef: request.GetProjectRef()}
	return executeResponse(ctx, server.service, pb.PlatformCommandService_PublishScheduleDraft_FullMethodName, command.PublishScheduleDraft, request.GetMutation(), payload, func(r command.Result) *pb.PublishScheduleDraftResponse {
		return &pb.PublishScheduleDraftResponse{Schedule: castSchedule(*r.Schedule)}
	})
}

// RestoreSchedule copies an archived revision into a new paused schedule.
// RestoreSchedule копирует архивную ревизию в новое приостановленное расписание.
func (server *Server) RestoreSchedule(ctx context.Context, request *pb.RestoreScheduleRequest) (*pb.RestoreScheduleResponse, error) {

	payload := command.ScheduleInput{Ref: request.GetScheduleRef(), ProjectRef: request.GetProjectRef(), Name: request.GetName()}
	return executeResponse(ctx, server.service, pb.PlatformCommandService_RestoreSchedule_FullMethodName, command.RestoreSchedule, request.GetMutation(), payload, func(r command.Result) *pb.RestoreScheduleResponse {
		return &pb.RestoreScheduleResponse{Schedule: castSchedule(*r.Schedule)}
	})
}
