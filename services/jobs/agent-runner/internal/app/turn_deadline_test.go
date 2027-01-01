package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/callback"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/codex"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// slowTurnJoin lets the execution deadline expire only after the provider has already failed.
// slowTurnJoin дожидается истечения срока уже после подтверждённого отказа провайдера.
type slowTurnJoin struct {
	*stoppedExecutorProxy
	execution context.Context
}

// QuiesceWorkspace waits inside the independent cleanup budget without blocking real storage.
// QuiesceWorkspace ждёт в пределах отдельного времени остановки без блокировки реального хранилища.
func (join *slowTurnJoin) QuiesceWorkspace(ctx context.Context) error {
	select {
	case <-join.execution.Done():
	case <-time.After(time.Second):
		join.t.Fatal("deadline did not arrive during cleanup")
	}
	return join.stoppedExecutorProxy.QuiesceWorkspace(ctx)
}

// TestTurnDeadlineReceipt exercises the real TLS progress and completion clients, an interrupted
// provider, a failed writer handshake and a lost acknowledgment without any external system.
// TestTurnDeadlineReceipt проверяет настоящие клиенты TLS, прерывание провайдера, отказ
// подтверждения остановки записи и потерю ответа без обращения к внешней системе.
func TestTurnDeadlineReceipt(t *testing.T) {
	for _, scenario := range []string{"deadline", "already expired", "parent stop", "old controller", "late deadline", "provider failed first"} {
		t.Run(scenario, func(t *testing.T) {
			input := acceptanceTurnFixture(t, "agent")
			input.Provider = "opencode"
			input.EnvironmentPolicy.ManagedWorkspace = true
			seconds := int64(120)
			input.EnvironmentPolicy.Resources.TurnSeconds = &seconds
			input.WorkspaceStorage = &runtimecontract.WorkspaceStorageBinding{Profile: runtimecontract.WorkspaceStorageProfile}
			usage := runtimecontract.TokenUsage{InputTokens: 4, OutputTokens: 1, TotalTokens: 5}
			expected, expectedCalls := "RUNTIME_UNAVAILABLE", 1
			if scenario == "deadline" || scenario == "already expired" {
				expected = "RUNTIME_TIMEOUT"
			}
			if scenario == "already expired" {
				usage = runtimecontract.TokenUsage{}
				expectedCalls = 0
			}
			checkpointFailures := 1
			if scenario == "provider failed first" {
				input.WorkspaceStorage = nil
				expected, checkpointFailures = "PROVIDER_AUTH_REJECTED", 0
			}
			var first []byte
			var deadline time.Time
			attempts, progress := 0, 0
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/executions/lease_fixture/progress":
					progress++
					deadline = time.Now().UTC().Add(300 * time.Millisecond)
					if scenario == "already expired" {
						deadline = deadline.Add(-time.Second)
					}
					if scenario != "old controller" {
						w.Header().Set("X-Kodex-Turn-Deadline", deadline.Format(time.RFC3339Nano))
					}
				case "/v1/executions/lease_fixture/complete":
					attempts++
					raw, _ := io.ReadAll(r.Body)
					var payload runtimecontract.RunnerCompletionRequest
					if readTestCompletion(bytes.NewReader(raw), &payload) != nil || payload.Validate() != nil || payload.Success || payload.Usage != usage || payload.NativeSession != nil || len(payload.Artifacts) != 0 || payload.SafeErrorCode != expected || payload.ResultSummary != "i18n:"+expected {
						t.Errorf("wrong terminal classification %q", payload.SafeErrorCode)
					}
					if first == nil {
						first = raw
						if scenario == "late deadline" {
							time.Sleep(time.Until(deadline) + time.Millisecond)
						}
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					if !bytes.Equal(first, raw) {
						t.Error("a retry changed the frozen terminal body")
					}
				default:
					t.Error("unexpected callback")
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert}
			server.StartTLS()
			defer server.Close()
			client := completionTestClient(t, &input, server)
			proxy := &stoppedExecutorProxy{turnProxyFixture: turnProxyFixture{t: t}, joinErr: errors.New("executor stopped")}
			late := &slowTurnJoin{stoppedExecutorProxy: proxy}
			lifecycle, stop := context.WithCancel(t.Context())
			defer stop()
			executions, failures := 0, 0
			runtime := turnRuntime{
				logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
				prepare: func(ctx context.Context, input model.Input, _ *callback.Client, _ *slog.Logger) (preparedTurn, string, error) {
					turn, cancel := model.BoundTurnContext(ctx, input)
					if scenario == "provider failed first" {
						proxy.joinErr = nil
						return preparedTurn{ctx: turn, cancel: cancel, proxy: late}, "", nil
					}
					return preparedTurn{ctx: turn, cancel: cancel, proxy: proxy}, "", nil
				},
				execute: func(ctx context.Context, _ model.Input, _ []byte, _ turnMCPProxy, _ func(runtimecontract.RuntimeActivity) error) (codex.Result, error) {
					executions++
					limit, ok := ctx.Deadline()
					if !ok || (scenario == "old controller") != (time.Until(limit) > time.Minute) {
						t.Error("wrong execution clock")
					}
					switch scenario {
					case "deadline":
						select {
						case <-ctx.Done():
						case <-time.After(time.Second):
							t.Fatal("provider did not receive shorter budget")
						}
					case "provider failed first":
						late.execution = ctx
						return codex.Result{Outcome: "FAILED", Usage: usage}, codex.ErrProviderAuthentication
					case "parent stop":
						stop()
					}
					return codex.Result{Outcome: "FAILED", Usage: usage}, ctx.Err()
				},
				workspaceFailure: func(error) error { failures++; return nil },
			}
			if err := runTurn(lifecycle, input, client, nil, runtime); err != nil {
				t.Fatal(err)
			}
			if failures != checkpointFailures || !proxy.quiesced || !proxy.closed || executions != expectedCalls || progress != 1 || attempts != 2 {
				t.Fatal("execution, cleanup or receipt count changed")
			}
		})
	}
}
