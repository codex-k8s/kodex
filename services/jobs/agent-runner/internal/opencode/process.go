package opencode

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// Executable is the immutable image-owned runtime, never selected by a prompt or restored archive.
	// Executable — immutable runtime из образа; prompt или восстановленный архив не выбирают программу.
	Executable = "/usr/local/bin/opencode"
	// processJoinTimeout bounds termination and join, independently of the business execution deadline.
	// processJoinTimeout ограничивает termination/join независимо от бизнес-срока исполнения.
	processJoinTimeout = 3 * time.Second
)

// ErrWriterActive prevents checkpoint publication when process-group termination is unproved.
// ErrWriterActive запрещает публикацию checkpoint без доказанной остановки process group.
var ErrWriterActive = errors.New("OpenCode native writer termination is unconfirmed")

// Server owns one private native process. Stop must join it before official export can read its DB.
// The enclosing broker remains responsible for trusted HOME ownership, sandbox and single-writer fencing.
// Server владеет одним приватным native-процессом. Stop ожидает его до чтения DB официальным export.
// Broker отвечает за доверенный HOME, sandbox и single-writer fencing.
type Server struct {
	Client      *Client
	command     *exec.Cmd
	dataRoot    string
	joined      bool
	joinFailure error
}

// StartV2 launches a single private, authenticated v2.4.6 process and requires exact PID readback.
// StartV2 запускает один приватный процесс v2.4.6 и требует совпадения PID.
func StartV2(ctx context.Context, home, location, dataRoot string, environment []string) (*Server, error) {
	return startV2WithData(ctx, Executable, home, location, dataRoot, environment)
}

// startV2WithData chooses the exact isolated SQLite root independently of ephemeral credentials and configuration.
// startV2WithData задаёт отдельный корень SQLite, независимо от временных credentials и настроек.
func startV2WithData(ctx context.Context, binary, home, location, dataRoot string, environment []string) (*Server, error) {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || ctx.Err() != nil {
		return nil, ErrProtocol
	}
	if validateHome(home) != nil || validatePrivateDirectory(dataRoot) != nil || !filepath.IsAbs(dataRoot) || filepath.Clean(dataRoot) != dataRoot || !filepath.IsAbs(location) || filepath.Clean(location) != location {
		return nil, ErrProtocol
	}
	info, err := os.Lstat(location)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return nil, ErrProtocol
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return nil, ErrProtocol
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, ErrUnavailable
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, ErrUnavailable
	}
	password := base64.RawURLEncoding.EncodeToString(random[:])
	command := exec.Command(binary, "serve", "--hostname", "127.0.0.1", "--port", strconv.Itoa(port))
	command.Dir = location
	command.Env = make([]string, 0, len(environment)+3)
	for _, variable := range environment {
		if !strings.HasPrefix(variable, "XDG_DATA_HOME=") && !strings.HasPrefix(variable, "OPENCODE_DB=") {
			command.Env = append(command.Env, variable)
		}
	}
	command.Env = append(command.Env, "XDG_DATA_HOME="+filepath.Join(home, "data"),
		"OPENCODE_DB="+filepath.Join(dataRoot, v2DatabasePath), "OPENCODE_PASSWORD="+password)
	command.Stdout, command.Stderr = io.Discard, io.Discard
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	command.WaitDelay = processJoinTimeout
	client, err := NewClient("http://127.0.0.1:"+strconv.Itoa(port), "opencode", password)
	if err != nil {
		return nil, err
	}
	if command.Start() != nil {
		client.Close()
		return nil, ErrUnavailable
	}
	server := &Server{Client: client, command: command, dataRoot: dataRoot}
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	for {
		probe, cancel := context.WithTimeout(ctx, time.Second)
		err := client.CheckV2Readiness(probe, command.Process.Pid)
		cancel()
		if err == nil {
			return server, nil
		}
		select {
		case <-ctx.Done():
			if server.Stop() != nil {
				return server, ErrWriterActive
			}
			return nil, ctx.Err()
		case <-deadline.C:
			if server.Stop() != nil {
				return server, ErrWriterActive
			}
			return nil, ErrUnavailable
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// Stop joins the leader and verifies the entire owned process group has gone. An exit status alone
// never proves workspace quiescence; surviving children keep checkpoint publication closed.
// Stop ожидает leader и проверяет отсутствие всей принадлежащей process group. Один exit status
// не доказывает quiescence workspace; оставшиеся children блокируют публикацию checkpoint.
func (server *Server) Stop() error {
	if server.joined {
		return nil
	}
	if server.joinFailure != nil {
		return server.joinFailure
	}
	server.Client.Close()
	if err := joinCommand(server.command); err != nil {
		server.joinFailure = err
		return err
	}
	server.joined = true
	server.command.Env = nil
	return nil
}

// joinCommand terminates and reaps only its owned group, including adopted descendants where possible.
// joinCommand завершает и ожидает лишь принадлежащую command группу, включая доступных adopted descendants.
func joinCommand(command *exec.Cmd) error {
	if command == nil || command.Process == nil || command.Process.Pid <= 1 || command.SysProcAttr == nil || !command.SysProcAttr.Setpgid || command.SysProcAttr.Pgid != 0 {
		return ErrWriterActive
	}
	if command.ProcessState == nil {
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
		done := make(chan error, 1)
		go func() { done <- command.Wait() }()
		select {
		case err := <-done:
			if errors.Is(err, exec.ErrWaitDelay) {
				return ErrWriterActive
			}
		case <-time.After(processJoinTimeout):
			_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
			select {
			case err := <-done:
				if errors.Is(err, exec.ErrWaitDelay) {
					return ErrWriterActive
				}
			case <-time.After(processJoinTimeout):
				return ErrWriterActive
			}
		}
	}
	deadline := time.Now().Add(processJoinTimeout)
	for {
		if errors.Is(syscall.Kill(-command.Process.Pid, 0), syscall.ESRCH) {
			return nil
		}
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		for {
			var status syscall.WaitStatus
			pid, err := syscall.Wait4(-command.Process.Pid, &status, syscall.WNOHANG, nil)
			if err != nil || pid <= 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			return ErrWriterActive
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// validateHome rejects shared or linked HOME/XDG directories; the broker pins their trusted ancestors.
// validateHome отклоняет shared или linked HOME/XDG directories; broker закрепляет доверенных родителей.
func validateHome(home string) error {
	for _, path := range []string{home, filepath.Join(home, "config"), filepath.Join(home, "cache"), filepath.Join(home, "data"), filepath.Join(home, "state")} {
		if err := validatePrivateDirectory(path); err != nil {
			return err
		}
	}
	return nil
}

// validatePrivateDirectory requires a canonical regular directory of the executing UID.
// validatePrivateDirectory требует обычный закрытый каталог текущего UID.
func validatePrivateDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return ErrProtocol
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return ErrProtocol
	}
	return nil
}
