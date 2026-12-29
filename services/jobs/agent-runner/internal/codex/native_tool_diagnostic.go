package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// nativeToolDiagnostic carries only bounded classifications through one synchronous proxy call.
// nativeToolDiagnostic хранит только закрытые категории для одного синхронного запроса прокси.
type nativeToolDiagnostic struct {
	server, operation, state string
}

// newNativeToolDiagnostic selects a catalog name after identity verification. No arguments,
// caller identifiers, unregistered names or transport payloads become log fields.
// newNativeToolDiagnostic после проверки подписи выбирает имя из каталога. Аргументы,
// идентификаторы клиента, неизвестные имена и содержимое обмена в журнал не попадают.
func newNativeToolDiagnostic(input model.Input, server string, clean json.RawMessage) *nativeToolDiagnostic {
	d := &nativeToolDiagnostic{server: "UNKNOWN", operation: "UNKNOWN", state: "UNKNOWN"}
	var names []string
	switch server {
	case "kodex":
		names = runtimecontract.RuntimeMCPToolNames(input)
	case "workspace":
		names = runtimecontract.RuntimeWorkspaceToolNames(input)
	default:
		return d
	}
	d.server = server
	var params struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(clean, &params) == nil {
		if i := slices.Index(names, params.Name); i >= 0 {
			d.operation = names[i]
		}
	}
	return d
}

// observe classifies a bounded, correlated reply without changing it. A workspace command
// can fail inside a successful MCP exchange. Missing proof keeps the outcome unknown.
// observe классифицирует ограниченный проверенный ответ без его изменения. Команда рабочей
// области может завершиться ошибкой при успешном обмене MCP. Без подтверждения исход неизвестен.
func (d *nativeToolDiagnostic) observe(status int, result, failure json.RawMessage) {
	if len(failure) != 0 && !bytes.Equal(failure, []byte("null")) {
		d.state = "FAILED"
		return
	}
	var envelope struct {
		IsError    json.RawMessage `json:"isError"`
		Content    []struct{}      `json:"content"`
		Structured *struct{}       `json:"structuredContent"`
	}
	if status != http.StatusOK || len(result) == 0 || result[0] != '{' || json.Unmarshal(result, &envelope) != nil {
		return
	}
	switch string(envelope.IsError) {
	case "true":
		d.state = "FAILED"
		return
	case "", "false":
	default:
		return
	}
	if d.operation == runtimecontract.WorkspaceToolExecute {
		var command struct {
			Content struct {
				Status string `json:"status"`
			} `json:"structuredContent"`
		}
		if json.Unmarshal(result, &command) != nil {
			return
		}
		switch command.Content.Status {
		case "SUCCEEDED", "FAILED", "CANCELLED", "TIMED_OUT":
			d.state = command.Content.Status
		}
		return
	}
	if envelope.Content != nil || envelope.Structured != nil {
		d.state = "SUCCEEDED"
	}
}

// log reports the observed tool outcome once, including transport failure with an unknown outcome.
// log однократно пишет исход вызова, включая неизвестный результат при сбое транспорта.
func (d *nativeToolDiagnostic) log(ctx context.Context, logger *slog.Logger, start time.Time) {
	logger.InfoContext(ctx, "runtime MCP tool finished", "activity", "tool_call", "tool_kind", d.server, "operation", d.operation, "state", d.state, "duration_ms", time.Since(start).Milliseconds())
}
