package app

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"time"

	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/codex"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// diagnosticReference mirrors the opaque runner reference format for correlation only.
// diagnosticReference проверяет формат непрозрачных ссылок только для связи событий.
var diagnosticReference = regexp.MustCompile("^[a-z][a-z0-9]{1,11}_[A-Za-z0-9_-]{8,84}$")

// turnLogger binds the validated input's execution identifiers once, without the lease or ticket.
// turnLogger один раз привязывает идентификаторы проверенного входа без аренды и билета доступа.
func turnLogger(logger *slog.Logger, input model.Input) *slog.Logger {
	if logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	logger = logger.With("attempt", input.Attempt)
	for _, field := range []struct{ key, ref string }{
		{"run_ref", input.RunRef}, {"node_ref", input.NodeRef}, {"session_ref", input.SessionRef}, {"turn_ref", input.TurnRef},
	} {
		if diagnosticReference.MatchString(field.ref) {
			logger = logger.With(field.key, field.ref)
		}
	}
	return logger
}

// logActivity describes validated observations and keeps delivery independent of the observed outcome.
// logActivity описывает проверенное событие и отделяет его исход от доставки.
func logActivity(ctx context.Context, logger *slog.Logger, activity runtimecontract.RuntimeActivity, start time.Time, err error) {
	fields := []slog.Attr{slog.Bool("delivered", err == nil), slog.Int64("callback_ms", time.Since(start).Milliseconds())}
	kind := "progress"
	switch {
	case activity.ModelMeasurement != nil:
		kind = "model_request"
		m := activity.ModelMeasurement
		fields = append(fields, slog.String("source", m.Source), slog.String("phase", m.Phase), slog.String("outcome", m.Outcome), slog.String("completeness", m.Completeness))
		if m.DurationMS != nil {
			fields = append(fields, slog.Int64("duration_ms", *m.DurationMS))
		}
		if m.TTFTMS != nil {
			fields = append(fields, slog.Int64("ttft_ms", *m.TTFTMS))
		}
	case activity.ToolCall != nil:
		kind = "tool_call"
		tool := activity.ToolCall
		fields = append(fields, slog.String("tool_kind", tool.Kind), slog.String("state", tool.State), slog.Int64("duration_ms", tool.DurationMS))
		if exit, ok := tool.SafeParameters["exit_code"].(string); ok && (exit == "ZERO" || exit == "NONZERO") {
			fields = append(fields, slog.String("exit_code", exit))
		}
		if operation, ok := tool.SafeParameters["tool"].(string); ok && tool.SafeParameters["namespace"] == "workspace" {
			switch operation {
			case runtimecontract.WorkspaceToolList, runtimecontract.WorkspaceToolRead, runtimecontract.WorkspaceToolWrite,
				runtimecontract.WorkspaceToolMkdir, runtimecontract.WorkspaceToolRemove, runtimecontract.WorkspaceToolDownload,
				runtimecontract.WorkspaceToolInstall, runtimecontract.WorkspaceToolExecute, runtimecontract.WorkspaceToolCheckout:
				fields = append(fields, slog.String("operation", operation))
			}
		}
	case activity.Message != nil:
		kind = "published_message"
		fields = append(fields, slog.String("phase", activity.Message.Phase))
	case activity.ModelInput != nil:
		if err == nil {
			return
		}
		kind = "model_input_chunk"
	case activity.ProviderProcess != nil:
		kind = "provider_process"
	case activity.Financial != nil:
		kind = "financial_observation"
	default:
		fields = append(fields, slog.String("phase", activity.Progress))
	}
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelWarn
		fields = append(fields, errorclass.Cause(err))
	}
	logger.LogAttrs(ctx, level, "runtime activity callback finished", append(fields, slog.String("activity", kind))...)
}

// logWorkspaceStop separates an absent binding from a successful publication or a failed handshake.
// logWorkspaceStop различает отсутствие привязки, успешную публикацию и сбой подтверждения.
func logWorkspaceStop(ctx context.Context, logger *slog.Logger, input model.Input, result codex.Result, start time.Time, err error) {
	logger = logger.With("duration_ms", time.Since(start).Milliseconds(), "managed_workspace", input.EnvironmentPolicy.ManagedWorkspace, "storage_bound", input.WorkspaceStorage != nil)
	if err == nil {
		logger.InfoContext(ctx, "runtime workspace shutdown checks finished", "record_published", input.WorkspaceStorage != nil)
		return
	}
	stage := "UNKNOWN"
	var failure *workspaceQuiescenceError
	if errors.As(err, &failure) && failure != nil {
		stage = closedWorkspaceQuiescenceStage(failure.stage)
	}
	if stage == "PROVIDER_JOIN" {
		reason := result.WorkspaceProofFailure(input)
		if reason == "" {
			reason = "WRITER_OR_RECORD_INVALID"
		}
		logger = logger.With("join_reason", reason)
	}
	logger.With(errorclass.Cause(err)).WarnContext(ctx, "runtime workspace shutdown unconfirmed", "quiescence_stage", stage, "deadline_exceeded", errors.Is(err, context.DeadlineExceeded))
}

// preparationFailure retains the check before conversion to the terminal runner code.
// preparationFailure сохраняет место отказа до преобразования в итоговый код хода.
type preparationFailure struct {
	stage string
	cause error
}

// Error preserves the existing error presented by the check.
// Error сохраняет исходный текст проверки.
func (e *preparationFailure) Error() string { return e.cause.Error() }

// Unwrap keeps the original chain available to classifiers.
// Unwrap оставляет исходную цепочку доступной классификаторам.
func (e *preparationFailure) Unwrap() error { return e.cause }

// atPreparationStage attaches a runner-owned step to an existing error.
// atPreparationStage связывает ошибку с этапом подготовки, заданным исполнителем.
func atPreparationStage(stage string, err error) error { return &preparationFailure{stage, err} }

// preparationStage returns only an internal stage without caller data.
// preparationStage возвращает только внутренний этап без данных вызова.
func preparationStage(err error) string {
	var failure *preparationFailure
	if errors.As(err, &failure) {
		return failure.stage
	}
	return "unknown"
}
