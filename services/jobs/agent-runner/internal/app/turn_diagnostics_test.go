package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// requireCompletionLog verifies the acknowledged outcome after retries, once per turn.
// requireCompletionLog проверяет единственный итог хода после повторной доставки.
func requireCompletionLog(t *testing.T, data []byte, success bool, attempts int) {
	t.Helper()
	count := 0
	for line := range bytes.Lines(data) {
		var event map[string]any
		if json.Unmarshal(line, &event) != nil {
			t.Fatal("invalid diagnostic JSON")
		}
		if event["msg"] != "runtime completion delivery finished" {
			continue
		}
		count++
		if event["task_succeeded"] != success || event["delivery_attempts"] != float64(attempts) || event["delivered"] != true {
			t.Fatal("incorrect completion outcome")
		}
	}
	if count != 1 {
		t.Fatal("expected one terminal delivery diagnostic")
	}
}

// TestActivityLogCorrelatesValidatedMetadata excludes user text and callback errors from all records.
// TestActivityLogCorrelatesValidatedMetadata проверяет связь событий без текста пользователя и ошибок транспорта.
func TestActivityLogCorrelatesValidatedMetadata(t *testing.T) {
	var logs bytes.Buffer
	logger := model.TurnLogger(slog.New(slog.NewJSONHandler(&logs, nil)), model.Input{RunRef: "run_fixture000", TurnRef: "turn_fixture000", SessionRef: "ses_fixture000", NodeRef: "node_fixture000", Attempt: 2, LeaseRef: "hidden"})
	elapsed, first := int64(550), int64(130)
	for _, item := range []runtimecontract.RuntimeActivity{
		{ModelMeasurement: &runtimecontract.ModelMeasurement{Ref: "request_fixture000", Source: "HTTP_REQUEST", Phase: "NORMAL", Outcome: "COMPLETED", Completeness: "COMPLETE", DurationMS: &elapsed, TTFTMS: &first}},
		{Message: &runtimecontract.RuntimeAgentMessage{ItemID: "message-hidden", Phase: runtimecontract.RuntimeMessageFinal, Revision: 1, Text: "hidden"}},
		{ToolCall: &runtimecontract.NativeToolCall{CallID: "call-hidden", Revision: 2, Kind: runtimecontract.NativeToolKindShell, State: runtimecontract.NativeToolStateSucceeded, DurationMS: 25, SafeResult: runtimecontract.NativeToolResultCompleted, SafeParameters: map[string]any{"action_count": 1, "action_kinds": []string{"READ"}, "cwd_scope": "WORKSPACE", "exit_code": "ZERO", "source": "AGENT"}}},
	} {
		if err := item.Validate(); err != nil {
			t.Fatal(err)
		}
		logActivity(t.Context(), logger, item, time.Now(), errors.New("hidden"))
	}
	for _, part := range []string{"run_fixture000", "turn_fixture000", "ses_fixture000", "node_fixture000", `"attempt":2`, `"ttft_ms":130`, `"duration_ms":550`, `"delivered":false`, `"exit_code":"ZERO"`, "published_message"} {
		if !strings.Contains(logs.String(), part) {
			t.Fatalf("missing field %s", part)
		}
	}
	if strings.Contains(logs.String(), "hidden") {
		t.Fatal("diagnostics exposed raw input")
	}
}

// TestMeasurementDeliveryAfterTurn bounds the drain even with multiple late receipts and process shutdown.
// TestMeasurementDeliveryAfterTurn ограничивает доставку нескольких поздних квитанций и учитывает остановку процесса.
func TestMeasurementDeliveryAfterTurn(t *testing.T) {
	lifecycle, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	limit := time.Now().Add(-time.Millisecond)
	input := model.Input{ExecutionDeadline: &runtimecontract.RuntimeExecutionDeadline{EffectiveDeadlineAt: limit}}
	turn, stop := model.BoundTurnContext(lifecycle, input)
	defer stop()
	for range 2 {
		receipt, done := measurementDeliveryContext(lifecycle, turn, input)
		end, ok := receipt.Deadline()
		if !ok || !end.Equal(limit.Add(2*time.Second)) || receipt.Err() != nil {
			t.Fatal("late receipt deadline changed")
		}
		done()
	}
	unrelated, release := measurementDeliveryContext(lifecycle, turn, model.Input{})
	defer release()
	if unrelated.Err() != context.DeadlineExceeded {
		t.Fatal("unrelated deadline gained grace")
	}
	shutdown()
	receipt, done := measurementDeliveryContext(lifecycle, turn, input)
	defer done()
	if receipt.Err() != context.Canceled {
		t.Fatal("shutdown did not cancel late receipt")
	}
}
