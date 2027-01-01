package credentialrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// drainCommitter exposes entry and release channels for a single synthetic callback, making drain timing observable without real credential persistence.
// drainCommitter предоставляет каналы входа и освобождения одного синтетического callback для наблюдения drain без сохранения реальных реквизитов.
type drainCommitter struct {
	called  chan struct{}
	release chan struct{}
}

// CommitProviderCredentialRefresh signals entry, waits for test release or cancellation and returns the resulting context error; it does not persist authentication.
// CommitProviderCredentialRefresh сигнализирует вход, ждёт освобождения тестом или отмены и возвращает ошибку контекста; авторизацию не сохраняет.
func (committer *drainCommitter) CommitProviderCredentialRefresh(ctx context.Context, _ model.Input, _ runtimecontract.RunnerProviderCredentialRefreshRequest) error {
	close(committer.called)
	select {
	case <-committer.release:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// TestRelayDrainsBoundRefreshArrivingAfterCancellation cancels the listener lifecycle before sending a valid framed refresh and requires callback completion, a positive acknowledgement and bounded joining. UID enforcement is tested separately.
// TestRelayDrainsBoundRefreshArrivingAfterCancellation отменяет lifecycle listener до передачи корректного refresh и требует завершение callback, положительное подтверждение и ограниченное ожидание выхода. Проверка UID тестируется отдельно.
func TestRelayDrainsBoundRefreshArrivingAfterCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	input, payload := validRelayFixture()
	committer := &drainCommitter{called: make(chan struct{}), release: make(chan struct{})}
	lifecycle, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- serveListener(lifecycle, listener, 200*time.Millisecond, false, func(ctx context.Context, connection net.Conn) error {
			// UID-предикат проверен отдельно; здесь исполняется настоящий bounded payload/commit/ack.
			return serveBoundConnection(ctx, input, connection, committer)
		})
	}()
	cancel()
	connection, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(time.Second))
	if err := json.NewEncoder(connection).Encode(payload); err != nil {
		t.Fatal(err)
	}
	if err := connection.(*net.UnixConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-committer.called:
	case <-time.After(time.Second):
		t.Fatal("refresh was not admitted during drain")
	}
	close(committer.release)
	raw, err := io.ReadAll(connection)
	if err != nil || string(raw) != "{\"ok\":true}\n" {
		t.Fatalf("drain acknowledgement missing: err=%v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("relay did not join after drain")
	}
}

// TestRelayDrainClosesSlowPeerAndJoins sends an unfinished JSON body, cancels lifecycle and requires bounded shutdown without invoking the credential committer.
// TestRelayDrainClosesSlowPeerAndJoins передаёт незаконченный JSON, отменяет lifecycle и требует ограниченное завершение без вызова committer реквизитов.
func TestRelayDrainClosesSlowPeerAndJoins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	input, _ := validRelayFixture()
	committer := &drainCommitter{called: make(chan struct{}), release: make(chan struct{})}
	lifecycle, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- serveListener(lifecycle, listener, 30*time.Millisecond, false, func(ctx context.Context, connection net.Conn) error {
			return serveBoundConnection(ctx, input, connection, committer)
		})
	}()
	connection, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_, _ = connection.Write([]byte("{"))
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("slow peer prevented bounded shutdown")
	}
	select {
	case <-committer.called:
		t.Fatal("incomplete input reached credential callback")
	default:
	}
}

// TestConfirmedGatewayTurn requires byte-for-byte controller output and refuses warm runtimes,
// stale bindings, duplicate fields and unexpected suffixes, even if they contain a true marker.
// TestConfirmedGatewayTurn требует побайтовое совпадение с документом контроллера и отвергает
// тёплый режим, чужой ход, дубли полей и лишний хвост даже при наличии признака подтверждения.
func TestConfirmedGatewayTurn(t *testing.T) {
	input, _ := validRelayFixture()
	path := filepath.Join(t.TempDir(), "callback.json")
	if confirmedGatewayTurn(input, path) {
		t.Fatal("absent projection accepted")
	}
	current, err := input.CallbackProjection(true)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := input.CallbackProjection(false)
	if err != nil {
		t.Fatal(err)
	}
	for i, doc := range [][]byte{legacy, []byte(`{"gateway_api_key_confirmed":true}`),
		append(bytes.Clone(current), ' '), current[:len(current)-1],
		append(bytes.Clone(current[:len(current)-1]), []byte(`,"gateway_api_key_confirmed":true}`)...)} {
		if err := os.WriteFile(path, doc, 0o600); err != nil {
			t.Fatal(err)
		}
		if confirmedGatewayTurn(input, path) {
			t.Fatalf("invalid projection %d accepted", i)
		}
	}
	if err := os.WriteFile(path, current, 0o600); err != nil {
		t.Fatal(err)
	}
	if !confirmedGatewayTurn(input, path) {
		t.Fatal("exact turn did not receive confirmation")
	}
	for _, change := range []func(*model.Input){
		func(turn *model.Input) { turn.Mode = runtimecontract.RunnerModeWarm },
		func(turn *model.Input) { turn.Attempt++ },
		func(turn *model.Input) { turn.RuntimeRevisionDigest = strings.Repeat("6", 64) },
		func(turn *model.Input) {
			turn.LeaseGeneration++
			turn.ExecutionBindingDigest, turn.MCPBindingDigest, _ = runtimecontract.RuntimeExecutionBindingDigests(*turn)
		},
	} {
		turn := input
		change(&turn)
		if confirmedGatewayTurn(turn, path) {
			t.Fatal("confirmation crossed turn boundary")
		}
	}
}

// TestConfirmedKeyClosesOnlyAdmission uses a real Unix listener with the production 60-second
// deadline. Cancellation releases an idle listener promptly but cannot interrupt an accepted request.
// TestConfirmedKeyClosesOnlyAdmission проверяет реальный Unix-сокет с рабочим сроком в 60 секунд.
// Отмена быстро закрывает свободный сокет, но не прерывает уже принятый запрос.
func TestConfirmedKeyClosesOnlyAdmission(t *testing.T) {
	for _, busy := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "relay.sock")
		listener, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		lifecycle, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		entered := make(chan context.Context, 1)
		release := make(chan struct{})
		go func() {
			done <- serveListener(lifecycle, listener, shutdownDrain, true, func(ctx context.Context, c net.Conn) error {
				entered <- ctx
				select {
				case <-release:
					_, err := c.Write([]byte("ok"))
					return err
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		}()
		var peer net.Conn
		if busy {
			peer, err = net.Dial("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			select {
			case request := <-entered:
				deadline, ok := request.Deadline()
				if !ok || time.Until(deadline) < 55*time.Second {
					t.Fatal("accepted request lost its deadline")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("relay never accepted peer")
			}
		}
		cancel()
		if busy {
			limit := time.Now().Add(2 * time.Second)
			for time.Now().Before(limit) {
				if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("listener stayed open while handler was active")
			}
			close(release)
			_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
			if data, err := io.ReadAll(peer); err != nil || string(data) != "ok" {
				t.Fatal("accepted request interrupted")
			}
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("confirmed key waited for refresh")
		}
	}
}
