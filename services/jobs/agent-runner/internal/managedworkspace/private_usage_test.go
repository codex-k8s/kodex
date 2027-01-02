package managedworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	workspacefs "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
	"golang.org/x/sys/unix"
)

// TestPrivateUsageExecutorPipe proves initialization and post-reap measurement over the existing
// local socket. The public command shape and the private receipt remain disjoint.
// TestPrivateUsageExecutorPipe проверяет измерение при запуске и после сбора потомков через прежний
// локальный сокет. Ответ команды для модели и служебное подтверждение не смешиваются.
func TestPrivateUsageExecutorPipe(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "e.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	binding := strings.Repeat("a", 64)
	var cleanup, measurements atomic.Int32
	executor := &commandExecutor{
		probe:   func(context.Context) error { return nil },
		cleanup: func() error { cleanup.Add(1); return nil },
		measure: func(_ context.Context, received string) *workspacefs.PrivateUsage {
			index := measurements.Add(1)
			if cleanup.Load() != index-1 || received != binding {
				t.Error("wrong cleanup order or input binding")
			}
			return &workspacefs.PrivateUsage{Binding: received, Inode: 3, Device: 7, Roots: strings.Repeat("b", 64), Files: 1, Entries: 2, Bytes: int64(index)}
		},
	}
	server := &http.Server{Handler: executorHTTPHandler(t.Context(), executor, func() {})}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	client := newExecutorClient(socket)
	defer client.Close()
	conn, err := dialExecutor(t.Context(), socket)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	if !verifiedExecutorPeer(conn, uid, gid) || verifiedExecutorPeer(conn, uid+1, gid) || verifiedExecutorPeer(conn, uid, gid+1) {
		t.Error("socket peer was not verified")
	}
	conn.Close()
	for i, request := range []ExecutorRequest{
		{Action: "INITIALIZE", Binding: binding, Policy: &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsYOLO}},
		{Action: "QUIESCE", Binding: binding},
	} {
		result, err := client.Call(t.Context(), request)
		if err != nil || result.usage == nil || result.usage.Binding != binding || result.usage.Bytes != int64(i+1) {
			t.Fatal("missing or stale executor receipt", err)
		}
		public, err := json.Marshal(result)
		if err != nil || strings.Contains(string(public), "usage") || strings.Contains(string(public), binding) {
			t.Fatal("internal usage was exposed")
		}
	}
	if cleanup.Load() != 1 || measurements.Load() != 2 {
		t.Fatal("unexpected repeat")
	}
}

// TestPrivateUsageCommandFence checks revocation before every attempt, no stale data after
// response loss and no confusion between stopped writers and valid accounting.
// TestPrivateUsageCommandFence проверяет отзыв до каждой попытки и отсутствие устаревших данных
// при потере ответа. Остановка записи не заменяет корректный учёт.
func TestPrivateUsageCommandFence(t *testing.T) {
	binding := strings.Repeat("a", 64)
	input := runtimecontract.RunnerInput{InputDigest: binding}
	for _, fault := range []string{"connect", "not started", "lost", "unbound", "missing", "quiesce"} {
		t.Run(fault, func(t *testing.T) {
			meter := new(UsageMeter)
			previous := &workspacefs.PrivateUsage{Binding: binding}
			meter.current.Store(previous)
			count := 0
			invoke := meter.measured(input, func(context.Context, ExecutorRequest) (CommandResult, error) {
				count++
				if meter.Current() != nil {
					t.Fatal("previous counters survived dispatch")
				}
				switch fault {
				case "connect":
					return CommandResult{}, errCommandConnect
				case "not started":
					return CommandResult{}, errCommandStart
				case "lost":
					return CommandResult{}, errExecutor
				case "unbound":
					return CommandResult{Status: "SUCCEEDED", usage: &workspacefs.PrivateUsage{Binding: strings.Repeat("d", 64)}}, nil
				case "quiesce":
					return CommandResult{Status: "QUIESCENT"}, nil
				default:
					return CommandResult{Status: "SUCCEEDED", Output: `{"usage":{"bytes":0}}`}, nil
				}
			})
			request := ExecutorRequest{Binding: binding, Action: "RUN"}
			if fault == "quiesce" {
				request.Action = "QUIESCE"
			}
			result, err := invoke(t.Context(), request)
			if count != 1 {
				t.Fatal("command repeated")
			}
			switch fault {
			case "connect", "not started":
				if err == nil || meter.Current() != previous {
					t.Fatal("lost proof without a command")
				}
			case "quiesce":
				if err != nil || result.Status != "QUIESCENT" || meter.Current() == nil || meter.Current() == previous || meter.Current().Verify(input) == nil {
					t.Fatal("invalid usage became a successful proof")
				}
			default:
				if err == nil || meter.Current() != nil {
					t.Fatal("unobserved command retained stale usage")
				}
			}
		})
	}
}

// TestPrivateUsageCommandQuota exercises the role walk, including visible temporary data,
// without changing ownership or imitating a real V2 mount receipt.
// TestPrivateUsageCommandQuota проверяет обход роли с видимыми временными данными
// без смены владельцев и без имитации подтверждения реального тома V2.
func TestPrivateUsageCommandQuota(t *testing.T) {
	store := fileStoreFixture(t)
	store.meter = new(UsageMeter)
	if store.checkCommandUsage(t.Context()) == nil {
		t.Fatal("missing counters accepted")
	}
	var info unix.Stat_t
	if err := unix.Lstat(filepath.Join(store.root, "work"), &info); err != nil {
		t.Fatal(err)
	}
	empty := sha256.Sum256(nil)
	receipt := &workspacefs.PrivateUsage{Binding: store.input.InputDigest, Device: uint64(info.Dev), Inode: info.Ino, Roots: hex.EncodeToString(empty[:])}
	store.meter.current.Store(receipt)
	policy, err := runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxFiles: 6, MaxBytes: 5})
	if err != nil {
		t.Fatal(err)
	}
	store.input.WorkspacePolicy = policy
	if err := os.WriteFile(filepath.Join(store.root, "work", "new"), []byte("ab"), 0o600); err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join(store.root, ".kodex", "outbox", "test")
	if err := os.WriteFile(temporary, []byte("cde"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.checkCommandUsage(t.Context()); err != nil {
		t.Fatal("exact combined quota denied", err)
	}
	if err := os.WriteFile(temporary, []byte("cdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	if store.checkCommandUsage(t.Context()) == nil {
		t.Fatal("visible temporary bytes not counted")
	}
	if err := os.Remove(temporary); err != nil {
		t.Fatal(err)
	}
	if err := store.checkCommandUsage(t.Context()); err != nil {
		t.Fatal("freed temporary space retained", err)
	}
	rejected := *receipt
	rejected.Roots = strings.Repeat("0", 64)
	store.meter.current.Store(&rejected)
	if store.checkCommandUsage(t.Context()) == nil {
		t.Fatal("wrong private frontier accepted")
	}
}
