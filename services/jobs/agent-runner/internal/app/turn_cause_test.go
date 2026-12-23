package app

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// TestTurnDiagnosticCause preserves the failing operation through preparation and prompt checks.
// TestTurnDiagnosticCause сохраняет операцию при подготовке и проверке промпта.
func TestTurnDiagnosticCause(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&out, nil))
	_, _, err := openWorkspaceFile(t.TempDir(), "private.xlsx")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing file cause lost")
	}
	err = atPreparationStage("input_verify", err)
	logger.Warn("preparation failed", "preparation_stage", preparationStage(err), errorclass.Cause(err))
	_, err = buildPrompt(model.Input{Mode: runtimecontract.RunnerModeTurn, Task: strings.Repeat("private", 1<<18)})
	logger.Warn("prompt failed", errorclass.Cause(err))
	for _, field := range []string{`"preparation_stage":"input_verify"`, `"operation":"open workspace input file"`, `"errno":`, `"operation":"turn prompt exceeds one MiB"`} {
		if !strings.Contains(out.String(), field) {
			t.Fatalf("missing %s in %s", field, out.String())
		}
	}
	if strings.Contains(out.String(), "private") {
		t.Fatal("input leaked")
	}
}
