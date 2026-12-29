package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/callback"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/codex"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// stoppedExecutorProxy exposes one real orchestration boundary, with an executor already
// stopped by its independent container lifecycle. It cannot manufacture a provider join proof.
// stoppedExecutorProxy предоставляет границу настоящей orchestration при уже остановленном
// lifecycle executor; provider join proof эта оснастка не создаёт.
type stoppedExecutorProxy struct {
	turnProxyFixture
	quiesced bool
	joinErr  error
}

// QuiesceWorkspace verifies the role supplies an independent cleanup context after its turn
// was cancelled, then reports the late-UDS failure reproduced separately with the real PID1.
// QuiesceWorkspace проверяет независимый cleanup context после отмены turn и сообщает поздний
// UDS failure, отдельно воспроизведённый настоящим PID1 executor.
func (proxy *stoppedExecutorProxy) QuiesceWorkspace(ctx context.Context) error {
	if ctx.Err() != nil {
		proxy.t.Fatal("role cleanup inherited cancelled execution context")
	}
	proxy.quiesced = true
	return proxy.joinErr
}

// TestCancelledTurnMissingExecutorJoinDoesNotPublishQuiescence reproduces the observable
// app outcome: acknowledged measured failure returns nil while quiescence publication remains
// closed. Native capture preservation is qualified independently at the real native boundary.
// TestCancelledTurnMissingExecutorJoinDoesNotPublishQuiescence воспроизводит исход app:
// подтверждённый measured failure возвращает nil без публикации quiescence. Сохранность native
// capture проверяется отдельно на настоящей native-границе, не подменяется полями Result.
func TestCancelledTurnMissingExecutorJoinDoesNotPublishQuiescence(t *testing.T) {
	for _, store := range []bool{true, false} {
		t.Run(fmt.Sprint(store), func(t *testing.T) { checkWorkspaceDiagnostic(t, store, false) })
	}
}

// TestSuccessfulProviderMissingExecutorJoin rejects publication even after a successful provider response.
// TestSuccessfulProviderMissingExecutorJoin отклоняет публикацию без остановки исполнителя даже после успешного ответа модели.
func TestSuccessfulProviderMissingExecutorJoin(t *testing.T) {
	for _, store := range []bool{true, false} {
		t.Run(fmt.Sprint(store), func(t *testing.T) { checkWorkspaceDiagnostic(t, store, true) })
	}
}

// checkWorkspaceDiagnostic checks one measured callback after an executor refusal, regardless of the model outcome or diagnostic persistence.
// checkWorkspaceDiagnostic проверяет единственный итог с измерениями после отказа исполнителя независимо от результата модели и записи диагностики.
func checkWorkspaceDiagnostic(t *testing.T, store, succeeded bool) {
	t.Helper()
	termination := filepath.Join(t.TempDir(), "termination")
	if err := os.WriteFile(termination, nil, 0600); err != nil {
		t.Fatal(err)
	}
	runWorkspaceDiagnosticTurn(t, store, succeeded, termination, io.Discard)
}

// TestWorkspaceFailureAfterLogRemoval runs the failed join in another process, then reads
// the original termination file only after process exit and removal of the stderr log.
// TestWorkspaceFailureAfterLogRemoval воспроизводит отказ в другом процессе и читает
// исходный файл завершения только после выхода процесса и удаления журнала stderr.
func TestWorkspaceFailureAfterLogRemoval(t *testing.T) {
	const marker = "KODEX_TEST_WORKSPACE_DIAGNOSTIC"
	mode := os.Getenv(marker)
	if mode == "child" || mode == "container-child" {
		dir, err := os.Getwd()
		if err != nil || !strings.HasPrefix(filepath.Base(filepath.Dir(dir)), t.Name()) {
			t.Fatal("unexpected workspace diagnostic fixture directory")
		}
		termination := "termination"
		if mode == "container-child" {
			// В одноразовом контейнере один тестовый файл смонтирован дважды.
			// Не допускаем запись в чужой файл завершения даже при ошибочном запуске.
			actual, err := os.Stat(initializationTerminationPath)
			fixture, fixtureErr := os.Stat("/synthetic-termination")
			if os.Geteuid() != 10001 || err != nil || fixtureErr != nil || !os.SameFile(actual, fixture) || actual.Size() != 0 {
				t.Fatal("unexpected workspace termination fixture")
			}
			termination = initializationTerminationPath
		}
		runWorkspaceDiagnosticTurn(t, true, true, termination, os.Stderr)
		return
	}
	dir := t.TempDir()
	child := "child"
	record := filepath.Join(dir, "termination")
	if mode == "container" {
		child, record = "container-child", initializationTerminationPath
	} else if err := os.WriteFile(record, nil, 0600); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "stderr")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-test.run=^"+t.Name()+"$", "-test.timeout=15s")
	cmd.Dir = dir
	cmd.Env = []string{marker + "=" + child, "TMPDIR=" + dir, "GOMAXPROCS=2"}
	cmd.Stderr = logFile
	runErr := cmd.Run()
	if err := logFile.Close(); err != nil || runErr != nil {
		t.Fatal("workspace diagnostic subprocess failed", runErr, err)
	}
	if data, err := os.ReadFile(logPath); err != nil || !bytes.Contains(data, []byte(`"quiescence_stage":"EXECUTOR_JOIN"`)) {
		t.Fatal("child did not log the executor join failure")
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(logPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("fixture stderr still exists")
	}
	raw, err := os.ReadFile(record)
	if err != nil || string(raw) != `{"schema":"kodex.workspace-quiescence-failure.v1","stage":"EXECUTOR_JOIN"}` {
		t.Fatal("unsafe or missing executor join diagnostic after log removal")
	}
	if _, err := runtimecontract.DecodeWorkspaceQuiescence(raw); err == nil {
		t.Fatal("executor diagnostic accepted as positive workspace join")
	}
}

// runWorkspaceDiagnosticTurn checks the real callback sequence with an isolated termination
// file and a second log destination for the subprocess fixture.
// runWorkspaceDiagnosticTurn проверяет порядок обратных вызовов с изолированным файлом
// завершения и дополнительным приёмником журнала для тестового процесса.
func runWorkspaceDiagnosticTurn(t *testing.T, store, succeeded bool, termination string, trace io.Writer) {
	t.Helper()
	diagnostics, executions := 0, 0
	input := acceptanceTurnFixture(t, "agent")
	input.Provider = "opencode"
	input.TurnRef = "turn_cancelled"
	input.EnvironmentPolicy.ManagedWorkspace = true
	input.WorkspaceStorage = &runtimecontract.WorkspaceStorageBinding{Profile: runtimecontract.WorkspaceStorageProfile}
	usage := runtimecontract.TokenUsage{InputTokens: 4, OutputTokens: 1, TotalTokens: 5}
	progress, completed := 0, 0
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v1/executions/lease_fixture/progress":
			progress++
		case "/v1/executions/lease_fixture/complete":
			raw, err := os.ReadFile(termination)
			if err != nil || diagnostics != 1 || store && string(raw) != `{"schema":"kodex.workspace-quiescence-failure.v1","stage":"EXECUTOR_JOIN"}` || !store && len(raw) != 0 {
				t.Error("diagnostic did not precede completion or changed on failed write")
			}
			if _, err := runtimecontract.DecodeWorkspaceQuiescence(raw); err == nil {
				t.Error("failure diagnostic accepted as positive writer proof")
			}
			var payload runtimecontract.RunnerCompletionRequest
			if readTestCompletion(request.Body, &payload) != nil || payload.Validate() != nil || payload.Success || payload.SafeErrorCode != "RUNTIME_UNAVAILABLE" || payload.Usage != usage || len(payload.Artifacts) != 0 || strings.Contains(payload.ResultSummary, "PRIVATE_BODY_SENTINEL") {
				t.Error("executor failure changed measured completion or published an artifact")
			}
			completed++
		default:
			t.Error("unexpected callback during executor shutdown")
		}
		writer.WriteHeader(http.StatusNoContent)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert}
	server.StartTLS()
	defer server.Close()
	client := completionTestClient(t, &input, server)
	proxy := &stoppedExecutorProxy{turnProxyFixture: turnProxyFixture{t: t}, joinErr: errors.New("synthetic stopped executor")}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(io.MultiWriter(&logs, trace), nil)))
	defer slog.SetDefault(previous)
	runtime := turnRuntime{
		logger: slog.Default(),
		prepare: func(ctx context.Context, _ model.Input, _ *callback.Client, _ *slog.Logger) (preparedTurn, string, error) {
			return preparedTurn{ctx: ctx, proxy: proxy, cancel: func() {}}, "", nil
		},
		execute: func(context.Context, model.Input, []byte, turnMCPProxy, func(runtimecontract.RuntimeActivity) error) (codex.Result, error) {
			executions++
			if succeeded {
				return codex.Result{Outcome: "SUCCEEDED", FinalMessage: "PRIVATE_BODY_SENTINEL", Usage: usage}, nil
			}
			cancel()
			return codex.Result{Outcome: "FAILED", FailureCode: "usage_limit_exceeded", Usage: usage}, context.Canceled
		},
		workspaceFailure: func(cause error) error {
			diagnostics++
			if !store {
				return os.ErrPermission
			}
			if termination == initializationTerminationPath {
				return recordWorkspaceQuiescenceFailure(cause)
			}
			return writeWorkspaceQuiescenceFailure(termination, cause)
		},
	}
	if err := runTurn(ctx, input, client, nil, runtime); err != nil {
		t.Fatal("acknowledged failure was not delivered after executor refusal", err)
	}
	requireCompletionLog(t, logs.Bytes(), false, 1)
	expected := `"provider_failure_code":"PROVIDER_RATE_LIMITED"`
	if succeeded {
		expected = `"provider_succeeded":true`
	}
	first := strings.Index(logs.String(), expected)
	if first < 0 || first >= strings.Index(logs.String(), "runtime workspace shutdown unconfirmed") || !strings.Contains(logs.String(), `"failure_code":"RUNTIME_UNAVAILABLE"`) {
		t.Fatal("workspace shutdown obscured the initial provider outcome")
	}
	if strings.Contains(logs.String(), "PRIVATE_BODY_SENTINEL") || strings.Contains(logs.String(), "synthetic stopped executor") || !strings.Contains(logs.String(), "runtime provider execution finished") || !strings.Contains(logs.String(), "runtime workspace shutdown unconfirmed") {
		t.Fatal("lost causal stages or published executor text")
	}
	if !proxy.quiesced || !proxy.closed || progress != 1 || completed != 1 || executions != 1 || !strings.Contains(logs.String(), `"quiescence_stage":"EXECUTOR_JOIN"`) || strings.Contains(logs.String(), `"quiescence_stage":"WRITER_ACK"`) {
		t.Fatal("executor denial did not stop before positive-record publication or lost its closed stage")
	}
}

// TestWorkspacePublicationRequiresAcknowledgedExecutor checks the actual app sequencing
// primitive without manufacturing a broker witness or an operational quiescence receipt.
// TestWorkspacePublicationRequiresAcknowledgedExecutor проверяет порядок настоящего app
// primitive без создания broker witness либо operational quiescence receipt.
func TestWorkspacePublicationRequiresAcknowledgedExecutor(t *testing.T) {
	for _, mode := range []string{"acknowledged", "unknown", "publisher-denied"} {
		t.Run(mode, func(t *testing.T) {
			input := acceptanceTurnFixture(t, "agent")
			input.EnvironmentPolicy.ManagedWorkspace = true
			proxy := &stoppedExecutorProxy{turnProxyFixture: turnProxyFixture{t: t}}
			if mode == "unknown" {
				proxy.joinErr = errors.New("synthetic unknown executor acknowledgement")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			published := 0
			err := quiesceAndPublishWorkspace(ctx, input, codex.Result{}, proxy, func(actual model.Input, _ codex.Result) error {
				if !proxy.quiesced || proxy.joinErr != nil || actual.RuntimeRevisionDigest != input.RuntimeRevisionDigest {
					t.Fatal("publisher ran before acknowledged same-execution executor join")
				}
				published++
				if mode == "publisher-denied" {
					return errors.New("synthetic publisher still requires sealed provider proof")
				}
				return nil
			})
			wantCalls := 1
			if mode == "unknown" {
				wantCalls = 0
			}
			if published != wantCalls || (err == nil) != (mode == "acknowledged") {
				t.Fatal("app sequence lost acknowledged/unknown/publisher-denied distinction")
			}
		})
	}
}
