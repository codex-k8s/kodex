package callback

import (
	"context"
	"log/slog"
	"time"

	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// WithLogger scopes a copy to one turn without mutating shared transports or retry policy.
// WithLogger привязывает копию к одному ходу без изменения транспорта и политики повторов.
func (client *Client) WithLogger(logger *slog.Logger) *Client {
	if client == nil {
		return nil
	}
	scoped := *client
	scoped.logger = logger
	return &scoped
}

// logInvalidCompletion distinguishes local rejection from a failed transport attempt.
// logInvalidCompletion отличает локальный отказ от ошибки доставки.
func (client *Client) logInvalidCompletion(ctx context.Context, stage string, err error) {
	if client.logger != nil {
		client.logger.With(errorclass.Cause(err)).WarnContext(ctx, "runtime completion rejected before delivery", "stage", stage)
	}
}

// logCompletion reports the final payload after interruption handling, independently of its receipt.
// logCompletion сообщает итог после обработки прерывания отдельно от подтверждения доставки.
func (client *Client) logCompletion(ctx context.Context, payload runtimecontract.RunnerCompletionRequest, attempts int, start time.Time, err error) {
	if client.logger == nil {
		return
	}
	level := slog.LevelInfo
	if err != nil || !payload.Success {
		level = slog.LevelWarn
	}
	fields := []slog.Attr{slog.Bool("task_succeeded", payload.Success), slog.Bool("delivered", err == nil), slog.Int("delivery_attempts", attempts), slog.Int64("delivery_ms", time.Since(start).Milliseconds()), slog.Int("artifact_count", len(payload.Artifacts))}
	if !payload.Success {
		code := "OTHER"
		switch payload.SafeErrorCode {
		case "RUNTIME_UNAVAILABLE", "RUNTIME_TIMEOUT", "RUNTIME_INPUT_INVALID", "RUNTIME_MCP_UNAVAILABLE", "RUNTIME_PROFILE_UNSUPPORTED", "RUNTIME_ARTIFACT_INVALID", "PROVIDER_AUTH_REJECTED", "PROVIDER_RATE_LIMITED", "PROVIDER_UNAVAILABLE", "PROVIDER_RESPONSE_INVALID", "PROVIDER_REQUEST_REJECTED", runtimecontract.ProviderOverloadedFailureCode:
			code = payload.SafeErrorCode
		}
		fields = append(fields, slog.String("failure_code", code))
	}
	if err != nil {
		fields = append(fields, errorclass.Cause(err))
		if code, ok := errorclass.ResponseCode(err); ok {
			fields = append(fields, slog.Bool("retryable", retryableCallbackStatus(code)))
		}
	}
	client.logger.LogAttrs(ctx, level, "runtime completion delivery finished", fields...)
}
