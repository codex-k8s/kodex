package app

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	workspacepolicy "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
)

// TestWorkspaceCanaryProcessFixture is inert without its explicit mode; controlled child invocations exercise actual temporary filesystem probing, SIGTERM-ignoring sleep or oversized stdout, then exit without running agents or providers.
// TestWorkspaceCanaryProcessFixture неактивен без явного mode; управляемые child-вызовы проверяют реальную временную ФС, игнорирующий SIGTERM сон или чрезмерный stdout и выходят без агентов и провайдеров.
func TestWorkspaceCanaryProcessFixture(t *testing.T) {
	mode := os.Getenv("KODEX_CANARY_TEST_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "filesystem":
		err := workspacepolicy.RunCanary(t.Context(), os.Getenv("KODEX_CANARY_TEST_ROOT"), runtimecontract.RuntimeWorkspacePolicyV1())
		if writeCanaryResult(os.Stdout, os.Stderr, err) != nil {
			os.Exit(3)
		}
	case "unknown":
		_, _ = io.WriteString(os.Stdout, "private-output")
	case "quota":
		_, _ = io.WriteString(os.Stdout, runtimecontract.RuntimeWorkspaceQuotaExceeded)
	case "hang":
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(time.Minute)
	case "overflow":
		_, _ = io.WriteString(os.Stdout, strings.Repeat("private-output", 100))
	default:
		os.Exit(2)
	}
	os.Exit(0)
}

// TestWorkspaceCanaryProcessIsBoundedAndReaped launches the test binary in three controlled modes and requires correct success/failure, safe diagnostics, bounded reaping and no temporary outbox residue.
// TestWorkspaceCanaryProcessIsBoundedAndReaped запускает тестовый бинарь в трёх управляемых режимах и требует правильный успех/отказ, безопасную диагностику, ограниченное ожидание выхода и отсутствие временных остатков outbox.
func TestWorkspaceCanaryProcessIsBoundedAndReaped(t *testing.T) {
	for _, mode := range []string{"filesystem", "hang", "overflow"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, ".kodex/outbox"), 0o700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkspaceCanaryProcessFixture$")
			command.Env = append(os.Environ(), "KODEX_CANARY_TEST_MODE="+mode, "KODEX_CANARY_TEST_ROOT="+root, "GORACE=atexit_sleep_ms=0")
			started := time.Now()
			err := runCanaryCommand(ctx, command)
			if (mode == "filesystem") != (err == nil) {
				t.Fatalf("process outcome: %v", err)
			}
			if err != nil && err.Error() != "workspace readiness denied: RUNTIME_IO_ERROR" {
				t.Fatalf("unsafe diagnostic: %v", err)
			}
			if time.Since(started) > 3*time.Second || command.ProcessState == nil {
				t.Fatal("canary exceeded its budget or was not reaped")
			}
			entries, readErr := os.ReadDir(filepath.Join(root, ".kodex/outbox"))
			if readErr != nil || len(entries) != 0 {
				t.Fatal("canary left temporary files")
			}
		})
	}
}

// TestWorkspaceReadinessUsesOnlyFreshSnapshot checks the ready HTTP handler against missing, fresh, stale, future and denied atomic snapshots without invoking a filesystem probe.
// TestWorkspaceReadinessUsesOnlyFreshSnapshot проверяет ready HTTP handler для отсутствующего, свежего, устаревшего, будущего и неуспешного atomic snapshots без файловой пробы.
func TestWorkspaceReadinessUsesOnlyFreshSnapshot(t *testing.T) {
	state := &health{}
	state.ready.Store(true)
	handler := healthHandler(state)
	for _, test := range []struct {
		name   string
		result *workspaceHealth
		want   int
	}{
		{"missing", nil, http.StatusServiceUnavailable},
		{"fresh without filesystem", &workspaceHealth{checked: time.Now()}, http.StatusNoContent},
		{"stale", &workspaceHealth{checked: time.Now().Add(-2 * workspaceCanaryFreshness)}, http.StatusServiceUnavailable},
		{"future", &workspaceHealth{checked: time.Now().Add(time.Hour)}, http.StatusServiceUnavailable},
		{"denied", &workspaceHealth{checked: time.Now(), err: &workspacepolicy.Denial{Reason: runtimecontract.RuntimeWorkspaceReadOnly}}, http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			state.workspace.Store(test.result)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/readyz", nil))
			if response.Code != test.want {
				t.Fatalf("status=%d want=%d", response.Code, test.want)
			}
		})
	}
}

// TestWorkspaceMonitorCancellationJoinsCheckAndClearsReadiness blocks a synthetic check until cancellation and requires stop to join it and erase the last ready snapshot.
// TestWorkspaceMonitorCancellationJoinsCheckAndClearsReadiness блокирует синтетический check до отмены и требует от stop дождаться его и стереть последний ready snapshot.
func TestWorkspaceMonitorCancellationJoinsCheckAndClearsReadiness(t *testing.T) {
	state := &health{}
	entered, joined := make(chan struct{}), make(chan struct{})
	ready, stop := startWorkspaceMonitor(t.Context(), state, func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		close(joined)
		return ctx.Err()
	})
	ready()
	<-entered
	stop()
	select {
	case <-joined:
	default:
		t.Fatal("monitor did not join its check")
	}
	if state.workspace.Load() != nil || state.workspaceStatus(time.Now()) == nil {
		t.Fatal("stopped monitor retained ready state")
	}
}

// TestWorkspaceMonitorWaitsForPreparation models a slow monitor holding the same lock
// as the startup probe. Neither successful nor failed preparation may race this writer.
// TestWorkspaceMonitorWaitsForPreparation моделирует медленный монитор с той же блокировкой,
// что и стартовая проверка. Успешная и неуспешная подготовка должны пройти без конкуренции с ним.
func TestWorkspaceMonitorWaitsForPreparation(t *testing.T) {
	for _, success := range []bool{false, true} {
		root := t.TempDir()
		if success {
			if err := os.MkdirAll(filepath.Join(root, ".kodex/outbox"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		state := &health{}
		entered := make(chan struct{})
		ready, stop := startWorkspaceMonitor(t.Context(), state, func(ctx context.Context) error {
			lock, err := workspacepolicy.Lock(ctx, root)
			if err != nil {
				return err
			}
			defer lock.Close()
			close(entered)
			select {
			case <-ctx.Done():
			case <-time.After(1400 * time.Millisecond):
			}
			return ctx.Err()
		})
		t.Cleanup(stop)
		select {
		case <-entered:
			t.Error("workspace probe raced preparation")
		case <-time.After(50 * time.Millisecond):
		}
		if state.ready.Load() || state.workspaceStatus(time.Now()) == nil {
			t.Fatal("unprepared workspace became ready")
		}
		ctx, cancel := context.WithTimeout(t.Context(), workspaceCanaryBudget)
		err := workspacepolicy.RunCanary(ctx, root, runtimecontract.RuntimeWorkspacePolicyV1())
		cancel()
		if (err == nil) != success {
			t.Fatalf("unexpected preparation result: %v", err)
		}
		if success {
			ready()
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("monitor never started")
			}
			if !state.ready.Load() || state.workspaceStatus(time.Now()) == nil {
				t.Fatal("first pending probe must not pass readiness")
			}
		}
		stop()
		if state.ready.Load() || state.workspace.Load() != nil {
			t.Fatal("monitor shutdown retained readiness")
		}
	}
}

// TestWorkspaceCanaryFailureStages verifies lock contention across processes and bounded
// diagnostics through the same wrappers used at the turn preparation boundary.
// TestWorkspaceCanaryFailureStages проверяет межпроцессную блокировку и безопасную
// диагностику через те же обёртки, что и при подготовке хода.
func TestWorkspaceCanaryFailureStages(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".kodex/outbox"), 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := workspacepolicy.Lock(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	for _, tc := range []struct{ mode, stage, reason string }{
		{"filesystem", "LOCK", runtimecontract.RuntimeWorkspaceIOError},
		{"unknown", "RESPONSE", runtimecontract.RuntimeWorkspaceIOError},
		{"quota", "PROBE", runtimecontract.RuntimeWorkspaceQuotaExceeded},
		{"overflow", "OVERFLOW", runtimecontract.RuntimeWorkspaceIOError},
		{"missing", "START", runtimecontract.RuntimeWorkspaceIOError},
		{"cancel", "CANCELLED", runtimecontract.RuntimeWorkspaceIOError},
		{"expired", "DEADLINE", runtimecontract.RuntimeWorkspaceIOError},
		{"exit", "EXIT", runtimecontract.RuntimeWorkspaceIOError},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			budget := 3 * time.Second
			if tc.mode == "expired" {
				budget = 0
			}
			ctx, cancel := context.WithTimeout(t.Context(), budget)
			defer cancel()
			if tc.mode == "cancel" {
				cancel()
			}
			exe := os.Args[0]
			if tc.mode == "missing" {
				exe = filepath.Join(root, "private-output")
			}
			command := exec.CommandContext(ctx, exe, "-test.run=^TestWorkspaceCanaryProcessFixture$")
			command.Env = []string{"KODEX_CANARY_TEST_MODE=" + tc.mode, "KODEX_CANARY_TEST_ROOT=" + root, "GORACE=atexit_sleep_ms=0"}
			cause := runCanaryCommand(ctx, command)
			if cause == nil || workspacepolicy.DenialReason(cause) != tc.reason {
				t.Fatalf("incorrect public denial: %v", cause)
			}
			wrapped := atPreparationStage("workspace_materialize", errorclass.Wrap("workspace canary failed", cause))
			var out bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&out, nil))
			logger.Warn("preparation failed", errorclass.Cause(wrapped), canaryDiagnostic(wrapped))
			if !strings.Contains(out.String(), `"stage":"`+tc.stage+`"`) || !strings.Contains(out.String(), `"reason":"`+tc.reason+`"`) || strings.Contains(out.String(), "private-output") || strings.Contains(out.String(), root) {
				t.Fatalf("unsafe or incomplete diagnostic: %s", out.String())
			}
		})
	}
}
