package managedworkspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/security"
	workspacefs "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
	"golang.org/x/sys/unix"
)

const (
	// ExecutorMode is a private secret-free container entrypoint, never a provider shell mode.
	// ExecutorMode — частная точка входа контейнера без секретов, не shell процесса провайдера.
	ExecutorMode = runtimecontract.WorkspaceExecutorMode
	// ExecutorSocket is mounted only into the trusted role and the secret-free executor.
	// ExecutorSocket монтируется только в доверенную роль и исполнитель без секретов.
	ExecutorSocket = runtimecontract.WorkspaceExecutorSocket
	// maximumCommandSeconds is a hard ceiling independent of model-selected timeouts.
	// maximumCommandSeconds — жёсткий предел независимо от выбранного моделью timeout.
	maximumCommandSeconds = runtimecontract.MaximumSynchronousMCPToolTimeoutSeconds - 15
	// maximumCommandOutput limits combined stdout/stderr retained for the admitted initiator.
	// maximumCommandOutput ограничивает общий stdout/stderr для допущенного инициатора.
	maximumCommandOutput = 64 << 10
)

// errExecutor is the fixed boundary failure without raw commands, paths or process output.
// errExecutor — фиксированный boundary failure без сырых команд, путей и process output.
var errExecutor = errors.New("managed workspace command is unavailable")

// ExecutorRequest is a closed role-to-executor protocol. Initialization and quiescence are
// trusted lifecycle operations; model data is restricted to the RUN argument fields.
// ExecutorRequest — закрытый role-to-executor protocol. Initialization и quiescence принадлежат
// доверенному lifecycle; model data ограничены аргументами RUN.
type ExecutorRequest struct {
	// Proposal is restricted to the private loopback CLI adapter and cannot accompany model arguments.
	// Proposal доступен только локальному посреднику CLI и несовместим с аргументами модели.
	Proposal *gitProposalCall `json:"proposal,omitempty"`
	// PackagePort enables tighter confinement exclusively for a controller-mediated install.
	// PackagePort включает усиленную изоляцию только для установки через контроллер.
	PackagePort int `json:"package_port,omitempty"`
	// CommandLimitSeconds pins a narrower ceiling only on trusted initialization. Zero preserves the existing cap.
	// CommandLimitSeconds закрепляет сниженный предел только при доверенной инициализации. Ноль сохраняет исходный предел.
	CommandLimitSeconds int                                       `json:"command_limit_seconds,omitempty"`
	Policy              *runtimecontract.RuntimeWorkspaceCommands `json:"policy,omitempty"`
	Action              string                                    `json:"action"`
	Binding             string                                    `json:"binding"`
	Commands            []string                                  `json:"commands,omitempty"`
	Command             string                                    `json:"command,omitempty"`
	Arguments           []string                                  `json:"arguments,omitempty"`
	Directory           string                                    `json:"directory,omitempty"`
	TimeoutSeconds      int                                       `json:"timeout_seconds,omitempty"`
}

// CommandResult distinguishes observed exit, timeout and unknown outcomes. It never implies
// external CI success and is not automatically retried after transport or process uncertainty.
// CommandResult различает observed exit, timeout и unknown outcome. Успех внешнего CI не
// подразумевается; transport/process uncertainty никогда не вызывает автоматический повтор.
type CommandResult struct {
	usage     *workspacefs.PrivateUsage
	streams   *commandStreams
	Status    string `json:"status"`
	ExitCode  int    `json:"exit_code"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
}

// commandStreams separates actual file descriptors while sharing the combined output limit.
// commandStreams разделяет фактические потоки с общим ограничением размера вывода.
type commandStreams struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
}

// executorResponse carries stream boundaries only over the local socket, preserving the MCP result.
// executorResponse передаёт границы потоков только по локальному сокету, сохраняя прежний ответ MCP.
type executorResponse struct {
	CommandResult
	Streams *commandStreams           `json:"streams,omitempty"`
	Usage   *workspacefs.PrivateUsage `json:"usage,omitempty"`
}

// stderrWriter labels child diagnostics before the shared capture lock is taken.
// stderrWriter помечает диагностику процесса до захвата общей блокировки.
type stderrWriter struct{ capture *cappedOutput }

// Write retains stderr in the same order as the combined capture.
// Write сохраняет stderr в том же порядке, что и объединённую запись.
func (w stderrWriter) Write(value []byte) (int, error) { return w.capture.writeStream(value, true) }

// cappedOutput serializes concurrent stdout/stderr writes and discards overflow without blocking
// a child on logging. It retains no environment, authentication data or separate durable log.
// cappedOutput сериализует stdout/stderr и отбрасывает overflow без блокировки child на логах.
// Environment, auth data и отдельного durable log не хранит.
type cappedOutput struct {
	stdout, stderr []byte
	mu             sync.Mutex
	data           []byte
	truncated      bool
}

// Write retains only the bounded prefix and acknowledges all input to avoid pipe-induced retries.
// Write сохраняет лишь ограниченный префикс и подтверждает весь input без pipe-induced retry.
func (output *cappedOutput) Write(value []byte) (int, error) {
	return output.writeStream(value, false)
}

// writeStream preserves the admitted bytes once per descriptor and once in arrival order.
// writeStream сохраняет принятые байты по дескриптору и в порядке поступления.
func (output *cappedOutput) writeStream(value []byte, diagnostic bool) (int, error) {
	output.mu.Lock()
	defer output.mu.Unlock()
	n := min(len(value), maximumCommandOutput-len(output.data))
	output.data = append(output.data, value[:n]...)
	if diagnostic {
		output.stderr = append(output.stderr, value[:n]...)
	} else {
		output.stdout = append(output.stdout, value[:n]...)
	}
	output.truncated = output.truncated || n < len(value)
	return len(value), nil
}

// commandExecutor serializes all commands and owns one immutable initialization. The production
// instance runs as PID 1 in its own container PID namespace and carries no credential mounts.
// commandExecutor сериализует команды и владеет одной immutable initialization. Production
// instance — PID 1 собственного container PID namespace без credential mounts.
type commandExecutor struct {
	measure             func(context.Context, string) *workspacefs.PrivateUsage
	commandLimitSeconds int
	mu                  sync.Mutex
	lifecycle           context.Context
	binding             string
	commands            []string
	policy              *runtimecontract.RuntimeWorkspaceCommands
	closed              bool
	cleanup             func() error
	probe               func(context.Context) error
}

// executorIdentity verifies the private PID-1/UID/GID boundary before any namespace-wide kill.
// Pod render/observation independently prohibit host/shared PID and credential mounts.
// executorIdentity проверяет private PID-1/UID/GID boundary до namespace-wide kill. Pod render
// и observation независимо запрещают host/shared PID и credential mounts.
func executorIdentity() bool {
	return os.Getpid() == 1 && os.Geteuid() == 10002 && os.Getegid() == 29000
}

// reapExecutorChildren kills and reaps descendants in the private namespace after every command,
// including detached process groups. It refuses to run in a host/unit-test process; failure closes
// the executor, so further file access cannot assume quiescence.
// reapExecutorChildren убивает и собирает потомков в private namespace после каждой команды,
// включая detached process groups. В host/unit-test process не запускается; отказ закрывает
// executor, поэтому дальнейший file access не может предположить quiescence.
func reapExecutorChildren() error {
	if !executorIdentity() {
		return errExecutor
	}
	if err := unix.Kill(-1, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
		return errExecutor
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var status unix.WaitStatus
		pid, err := unix.Wait4(-1, &status, unix.WNOHANG, nil)
		if errors.Is(err, unix.ECHILD) {
			return nil
		}
		if err != nil && !errors.Is(err, unix.EINTR) {
			return errExecutor
		}
		if pid == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	return errExecutor
}

// ServeExecutor starts the fixed UDS only in the isolated PID-1 container, drops dumpability,
// bounds inherited process counts and joins owned HTTP requests on shutdown. A caller outside
// the role UID is rejected before reading a body; credentials and arbitrary environment are absent.
// ServeExecutor запускает fixed UDS лишь в isolated PID-1 container, запрещает dumpability,
// ограничивает inherited process count и завершает свои HTTP requests при shutdown. Peer вне
// role UID отклоняется до чтения body; credentials и произвольного environment нет.
func ServeExecutor(ctx context.Context) error {
	if !executorIdentity() || unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) != nil {
		return errExecutor
	}
	unix.Umask(0o007)
	if unix.Setrlimit(unix.RLIMIT_NPROC, &unix.Rlimit{Cur: 256, Max: 256}) != nil {
		return errExecutor
	}
	if !security.CommandFilesystemAvailable() {
		return errExecutor
	}
	parent, err := unix.Open("/run/kodex/workspace", unix.O_DIRECTORY|unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return errExecutor
	}
	err = unix.Mkdirat(parent, "authority", 0o2770)
	unix.Close(parent)
	if err != nil {
		return errExecutor
	}
	directory, err := unix.Open(filepath.Dir(ExecutorSocket), unix.O_DIRECTORY|unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return errExecutor
	}
	defer unix.Close(directory)
	var info unix.Stat_t
	if unix.Fstat(directory, &info) != nil || info.Gid != 29000 || info.Mode&0o007 != 0 {
		return errExecutor
	}
	listener, err := net.Listen("unix", ExecutorSocket)
	if err != nil {
		return errExecutor
	}
	defer listener.Close()
	defer os.Remove(ExecutorSocket)
	if os.Chmod(ExecutorSocket, 0o660) != nil {
		return errExecutor
	}
	executor := &commandExecutor{lifecycle: ctx, cleanup: reapExecutorChildren, probe: probeExecutorSandbox, measure: workspacefs.MeasurePrivateUsage}
	return serveExecutor(ctx, listener, executor, time.Duration(runtimecontract.WorkspaceExecutorDrainSeconds)*time.Second)
}

// executorHTTPHandler keeps the closed protocol and acknowledges only a fully flushed
// QUIESCE response. Lifecycle cancellation closes command admission under executor.mu.
// executorHTTPHandler сохраняет закрытый protocol и подтверждает только полностью flushed
// QUIESCE response. Отмена lifecycle закрывает command admission под executor.mu.
func executorHTTPHandler(lifecycle context.Context, executor *commandExecutor, acknowledged func()) http.Handler {
	executor.lifecycle = lifecycle
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/execute" || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, (64<<10)+1))
		var request ExecutorRequest
		if err != nil || len(raw) > 64<<10 || internalrpcauth.DecodeStrictJSON(raw, &request) != nil {
			http.Error(w, "invalid command request", http.StatusBadRequest)
			return
		}
		requestContext := r.Context()
		if request.Action != "QUIESCE" {
			active, cancel := context.WithCancel(requestContext)
			stop := context.AfterFunc(lifecycle, cancel)
			defer func() {
				stop()
				cancel()
			}()
			if lifecycle.Err() != nil {
				cancel()
			}
			requestContext = active
		}
		result, err := executor.handle(requestContext, request)
		if err == errCommandStart {
			http.Error(w, "command not started", http.StatusUnprocessableEntity)
			return
		}
		if err != nil {
			http.Error(w, "command unavailable", http.StatusConflict)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		body, err := json.Marshal(executorResponse{CommandResult: result, Streams: result.streams, Usage: result.usage})
		if err != nil {
			return
		}
		body = append(body, '\n')
		w.Header().Set("Content-Type", "application/json")
		// Defer the final HTTP/1.1 chunk until the handler returns. A fixed length lets
		// a fast reader close the socket between a successful flush and acknowledgement.
		// Для QUIESCE последний блок HTTP/1.1 отправляется при выходе из обработчика.
		// При фиксированной длине клиент может закрыть сокет между Flush и подтверждением.
		if request.Action != "QUIESCE" {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		if count, err := w.Write(body); err != nil || count != len(body) {
			return
		}
		if http.NewResponseController(w).Flush() != nil || r.Context().Err() != nil {
			return
		}
		if request.Action == "QUIESCE" {
			acknowledged()
		}
	})
}

// serveExecutor retains only the trusted shutdown handshake after cancellation, within a
// fixed budget. Public startup already checked PID1/UID, filesystem and listener ownership.
// serveExecutor сохраняет после отмены только trusted shutdown handshake в фиксированном
// бюджете. Public startup уже проверил PID1/UID, filesystem и владельца listener.
func serveExecutor(ctx context.Context, listener net.Listener, executor *commandExecutor, drainBudget time.Duration) error {
	if drainBudget <= 0 || drainBudget > time.Duration(runtimecontract.WorkspaceExecutorDrainSeconds)*time.Second {
		return errExecutor
	}
	commands, cancelCommands := context.WithCancel(ctx)
	defer cancelCommands()
	handshake, cancelHandshake := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelHandshake()
	closed := make(chan struct{})
	var acknowledge sync.Once
	server := &http.Server{
		ReadHeaderTimeout: 3 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    8192,
		BaseContext:       func(net.Listener) context.Context { return handshake },
		Handler: executorHTTPHandler(commands, executor, func() {
			acknowledge.Do(func() { close(closed) })
		}),
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(&executorPeerListener{Listener: listener}) }()
	acknowledged, serverFinished := false, false
	var serveErr error
	select {
	case <-ctx.Done():
		// Commands have already lost their parent context. Only the same trusted role
		// may now send QUIESCE; missing/failed ACK retains the blocked owner outcome.
		// Команды уже потеряли parent context. Только та же trusted роль может передать
		// QUIESCE; отсутствие либо failed ACK сохраняет blocked outcome владельца.
		timer := time.NewTimer(drainBudget)
		select {
		case <-closed:
			acknowledged = true
		case <-timer.C:
		case serveErr = <-done:
			serverFinished = true
		}
		timer.Stop()
	case <-closed:
		acknowledged = true
	case serveErr = <-done:
		serverFinished = true
	}
	cancelCommands()
	cancelHandshake()
	shutdown, cancelShutdown := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelShutdown()
	shutdownErr := server.Shutdown(shutdown)
	if shutdownErr != nil {
		_ = server.Close()
	}
	executor.mu.Lock()
	executor.closed = true
	cleanupErr := executor.cleanup()
	executor.mu.Unlock()
	if !serverFinished {
		select {
		case serveErr = <-done:
		case <-shutdown.Done():
			return errExecutor
		}
	}
	if !acknowledged || shutdownErr != nil || cleanupErr != nil || !errors.Is(serveErr, http.ErrServerClosed) {
		return errExecutor
	}
	return nil
}

// executorPeerListener rejects every UDS peer except the trusted role UID. The provider and
// repository commands share no socket mount, even though their separate PID namespaces reuse UID.
// executorPeerListener отвергает все UDS peers кроме role UID. Provider и repository commands
// не имеют socket mount друг друга, хотя отдельные PID namespaces используют одинаковый UID.
type executorPeerListener struct{ net.Listener }

// Accept checks SO_PEERCRED before handing a connection to HTTP; unavailable identity fails shut.
// Accept проверяет SO_PEERCRED до передачи connection в HTTP; неизвестная identity закрывает допуск.
func (listener *executorPeerListener) Accept() (net.Conn, error) {
	for {
		connection, err := listener.Listener.Accept()
		if err != nil {
			return nil, err
		}
		allowed := false
		if unixConnection, ok := connection.(*net.UnixConn); ok {
			raw, e := unixConnection.SyscallConn()
			if e == nil {
				e = raw.Control(func(fd uintptr) {
					credential, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
					allowed = e == nil && credential.Uid == 10001
				})
				allowed = allowed && e == nil
			}
		}
		if allowed {
			return connection, nil
		}
		_ = connection.Close()
	}
}

// handle pins one role-selected command list and refuses unknown actions, rebinding and all work
// after quiescence. RUN is serialized; a cleanup failure permanently closes this instance.
// handle закрепляет один role-selected список команд и запрещает unknown actions, rebinding и
// работу после quiescence. RUN сериализован; cleanup failure навсегда закрывает instance.
func (executor *commandExecutor) handle(ctx context.Context, request ExecutorRequest) (result CommandResult, resultErr error) {
	executor.mu.Lock()
	defer executor.mu.Unlock()
	defer func() {
		if resultErr == nil && executor.measure != nil {
			result.usage = executor.measure(ctx, request.Binding)
		}
	}()
	if executor.closed || len(request.Binding) != 64 ||
		(request.Action != "QUIESCE" && executor.lifecycle != nil && executor.lifecycle.Err() != nil) {
		return CommandResult{}, errExecutor
	}
	if request.Action == "INITIALIZE" {
		if request.Proposal != nil || request.PackagePort != 0 || request.CommandLimitSeconds < 0 || request.CommandLimitSeconds > maximumCommandSeconds || !request.Policy.Valid() || request.Command != "" || len(request.Arguments) != 0 || request.Directory != "" || request.TimeoutSeconds != 0 || len(request.Commands) > 128 || (request.Policy.Expanded() && len(request.Commands) != 0) {
			return CommandResult{}, errExecutor
		}
		if _, err := hexDigest(request.Binding); err != nil {
			return CommandResult{}, errExecutor
		}
		for _, command := range request.Commands {
			if _, err := commandPath(command); err != nil {
				return CommandResult{}, errExecutor
			}
		}
		if executor.binding != "" && (executor.binding != request.Binding || executor.commandLimitSeconds != request.CommandLimitSeconds || !slices.Equal(executor.commands, request.Commands) || !sameCommandPolicy(executor.policy, request.Policy)) {
			return CommandResult{}, errExecutor
		}
		if executor.binding == "" && (executor.probe == nil || executor.probe(ctx) != nil) {
			executor.closed = true
			return CommandResult{}, errExecutor
		}
		executor.binding = request.Binding
		executor.commandLimitSeconds = request.CommandLimitSeconds
		executor.commands = slices.Clone(request.Commands)
		if request.Policy != nil {
			executor.policy = &runtimecontract.RuntimeWorkspaceCommands{Mode: request.Policy.Mode, DeniedCommands: slices.Clone(request.Policy.DeniedCommands)}
		}
		return CommandResult{Status: "READY", ExitCode: 0}, nil
	}
	if request.CommandLimitSeconds != 0 || request.Policy != nil || len(request.Commands) != 0 {
		return CommandResult{}, errExecutor
	}
	if request.Action == "QUIESCE" && executor.binding == "" {
		if _, err := hexDigest(request.Binding); err != nil {
			return CommandResult{}, errExecutor
		}
		executor.binding = request.Binding
	}
	if request.Binding != executor.binding {
		return CommandResult{}, errExecutor
	}
	if request.Action == "QUIESCE" {
		if request.Proposal != nil || request.PackagePort != 0 || request.Command != "" || len(request.Arguments) != 0 || request.Directory != "" || request.TimeoutSeconds != 0 {
			return CommandResult{}, errExecutor
		}
		executor.closed = true
		if executor.cleanup() == nil {
			return CommandResult{Status: "QUIESCENT", ExitCode: 0}, nil
		}
		return CommandResult{}, errExecutor
	}
	if request.Action != "RUN" || executor.commandLimitSeconds > 0 && request.TimeoutSeconds > executor.commandLimitSeconds || !executor.policy.Allows(request.Command, executor.commands) || !validCommandArguments(request) {
		return CommandResult{}, errExecutor
	}
	request.Policy = executor.policy
	result, err := runCommand(ctx, request, executor.cleanup)
	if err != nil && err != errCommandStart {
		executor.closed = true
	}
	return result, err
}

// sameCommandPolicy permits only exact repetition of a trusted initialization.
// sameCommandPolicy допускает только точный повтор доверенной инициализации.
func sameCommandPolicy(a, b *runtimecontract.RuntimeWorkspaceCommands) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Mode == b.Mode && slices.Equal(a.DeniedCommands, b.DeniedCommands)
}

// installedCommand resolves only exact basenames in the immutable image directories.
// A working-tree script can be invoked as an argument to an admitted interpreter.
// installedCommand ищет только точное имя в неизменяемых каталогах образа.
// Скрипт из рабочей области запускается аргументом допустимого интерпретатора.
func installedCommand(name string) (string, error) {
	if !runtimecontract.ValidWorkspaceCommandName(name) {
		return "", errExecutor
	}
	for _, dir := range strings.Split(commandSearchPath, ":") {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	return "", errExecutor
}

// commandPath resolves only a registered immutable image tool from its fixed absolute candidates.
// PATH, repository files and model-provided executable paths never participate in selection.
// commandPath разрешает лишь registered image tool из фиксированных absolute candidates.
// PATH, файлы репозитория и model-provided executable paths в выборе не участвуют.
func commandPath(name string) (string, error) {
	for _, probe := range runtimecontract.ImageToolProbes() {
		if probe.Name != name && !slices.ContainsFunc(probe.Paths, func(candidate string) bool { return filepath.Base(candidate) == name }) {
			continue
		}
		for _, candidate := range probe.Paths {
			info, err := os.Stat(candidate)
			if err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
				return candidate, nil
			}
		}
	}
	return "", errExecutor
}

// validCommandArguments bounds arguments and permits only canonical relative work directories.
// It does not classify source code: the container isolation remains mandatory for every command.
// validCommandArguments ограничивает аргументы и допускает canonical relative work directory.
// Исходный код не классифицирует: container isolation обязательна для каждой команды.
func validCommandArguments(request ExecutorRequest) bool {
	if request.TimeoutSeconds < 1 || request.TimeoutSeconds > maximumCommandSeconds || len(request.Arguments) > 64 || len(request.Directory) > 1024 ||
		(request.Directory != "work" && !strings.HasPrefix(request.Directory, "work/")) || filepath.Clean(request.Directory) != request.Directory || strings.ContainsAny(request.Directory, "\\\x00\n\r") {
		return false
	}
	total := 0
	for _, value := range request.Arguments {
		if strings.ContainsRune(value, 0) || len(value) > 8192 {
			return false
		}
		total += len(value)
	}
	return total <= 32768 && !serviceCommand(request.Command, request.Arguments)
}

// runCommand executes one selected binary with an explicit secret-free environment and a
// descriptor-pinned CWD. All descendants are quiesced before return, including on timeout;
// unknown cleanup never becomes success and no transport retry is performed here.
// runCommand запускает выбранный binary с явным environment без секретов и descriptor-pinned
// CWD. Все потомки останавливаются до возврата, включая timeout; неизвестный cleanup не
// становится успехом, transport retry здесь не выполняется.
func runCommand(parent context.Context, request ExecutorRequest, cleanup func() error) (CommandResult, error) {
	return runCommandInWork(parent, request, runtimecontract.RuntimeWorkspaceWorkingRoot, cleanup)
}

// runCommandInWork takes a trusted test/production root, never a model-selected absolute path.
// It does not add isolation; the production caller must establish the secret-free container.
// runCommandInWork получает доверенный test/production root, не model-selected absolute path.
// Изоляции не добавляет; production caller обязан подготовить контейнер без секретов.
func runCommandInWork(parent context.Context, request ExecutorRequest, workRoot string, cleanup func() error) (CommandResult, error) {
	lookup := commandPath
	childArguments := []string{CommandChildMode}
	if request.Policy.Expanded() {
		lookup = installedCommand
		childArguments = append(childArguments, installedCommandFlag)
	}
	executable, err := lookup(request.Command)
	if err != nil {
		return CommandResult{}, errCommandStart
	}
	if request.PackagePort != 0 {
		if request.PackagePort < 1024 || request.PackagePort > 65535 || request.Command != "python3" && request.Command != "npm" || !strings.HasPrefix(request.Directory, "work/.install-") {
			return CommandResult{}, errExecutor
		}
		childArguments = append(childArguments, packageCommandFlag, strconv.Itoa(request.PackagePort))
	}
	home := ""
	if proposal := request.Proposal; proposal != nil {
		if request.PackagePort != 0 || request.Directory != "work" || len(request.Arguments) != 0 ||
			request.Command != "gh" && request.Command != "glab" || proposal.Port < 1024 || proposal.Port > 65535 ||
			!gitBranchPattern.MatchString(proposal.Route) || strings.Contains(proposal.Route, "/") ||
			len(proposal.Input) == 0 || len(proposal.Input) > 32<<10 {
			return CommandResult{}, errExecutor
		}
		home, err = proposalHome()
		if err != nil {
			return CommandResult{}, errCommandStart
		}
		defer os.RemoveAll(home)
		childArguments = append(childArguments, proposalCommandFlag, strconv.Itoa(proposal.Port))
		request.Arguments = proposal.arguments()
	}
	childArguments = append(childArguments, request.Command)
	root, err := unix.Open(workRoot, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return CommandResult{}, errCommandStart
	}
	defer unix.Close(root)
	relative := strings.TrimPrefix(strings.TrimPrefix(request.Directory, "work"), "/")
	if relative == "" {
		relative = "."
	}
	fd, err := unix.Openat2(root, relative, &unix.OpenHow{Flags: unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return CommandResult{}, errCommandStart
	}
	cwd := os.NewFile(uintptr(fd), "managed-command-cwd")
	defer cwd.Close()
	ctx, cancel := context.WithTimeout(parent, time.Duration(request.TimeoutSeconds)*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, request.Arguments...)
	if workRoot == runtimecontract.RuntimeWorkspaceWorkingRoot {
		command = exec.CommandContext(ctx, "/usr/local/bin/kodex-agent-runner", append(childArguments, request.Arguments...)...)
	}
	command.Env = commandEnvironment(request.Policy.Expanded())
	if request.PackagePort != 0 {
		command.Env = packageEnvironment()
	}
	command.Dir = "/proc/self/fd/" + strconv.Itoa(int(cwd.Fd()))
	command.Stdin = bytes.NewReader(nil)
	if request.Proposal != nil {
		command.Dir = home
		command.Env = proposalEnvironment(home, request.Command)
		command.Stdin = bytes.NewReader(request.Proposal.Input)
	}
	output := &cappedOutput{}
	command.Stdout = output
	command.Stderr = stderrWriter{capture: output}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	command.WaitDelay = 2 * time.Second
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	if command.Start() != nil {
		return CommandResult{}, errCommandStart
	}
	err = command.Wait()
	if cleanup() != nil {
		return CommandResult{Status: "UNKNOWN", ExitCode: -1}, errExecutor
	}
	if request.PackagePort != 0 {
		// Remove scratch files as their creator before returning the writer fence.
		// Удаляем временные файлы от имени их создателя до возвращения блокировки записи.
		staging, openErr := os.OpenRoot(command.Dir)
		if openErr != nil {
			return CommandResult{Status: "UNKNOWN", ExitCode: -1}, errExecutor
		}
		defer staging.Close()
		if staging.RemoveAll("temp") != nil {
			return CommandResult{Status: "UNKNOWN", ExitCode: -1}, errExecutor
		}
		if err != nil || ctx.Err() != nil {
			if staging.RemoveAll("modules") != nil {
				return CommandResult{Status: "UNKNOWN", ExitCode: -1}, errExecutor
			}
		} else if request.Command == "npm" {
			if removeErr := staging.Remove("modules/node_modules/.package-lock.json"); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				return CommandResult{Status: "UNKNOWN", ExitCode: -1}, errExecutor
			}
		}
	}
	result := CommandResult{streams: &commandStreams{Stdout: strings.ToValidUTF8(string(output.stdout), "�"), Stderr: strings.ToValidUTF8(string(output.stderr), "�")}, Status: "SUCCEEDED", ExitCode: 0, Output: strings.ToValidUTF8(string(output.data), "�"), Truncated: output.truncated}
	if ctx.Err() != nil {
		result.Status = "TIMED_OUT"
		if errors.Is(parent.Err(), context.Canceled) {
			result.Status = "CANCELLED"
		}
		result.ExitCode = -1
	} else if err != nil {
		result.Status = "FAILED"
		result.ExitCode = command.ProcessState.ExitCode()
	}
	return result, nil
}

// hexDigest validates the exact lower-case SHA-256 initialization binding without trusting it as
// execution authority; UDS peer identity and controller admission provide that boundary.
// hexDigest проверяет exact lower-case SHA-256 initialization binding, не считая его authority;
// эту границу обеспечивают UDS peer identity и controller admission.
func hexDigest(value string) ([]byte, error) {
	if len(value) != 64 || strings.ToLower(value) != value {
		return nil, errExecutor
	}
	data, err := hex.DecodeString(value)
	if err != nil {
		return nil, errExecutor
	}
	return data, nil
}

// probeExecutorSandbox verifies the actual child entrypoint's rules before any source command
// or model access. Probe failure closes initialization; it never retries a repository effect.
// probeExecutorSandbox проверяет actual child entrypoint до source command либо доступа модели.
// Probe failure закрывает initialization и никогда не повторяет repository effect.
func probeExecutorSandbox(parent context.Context) error {
	if !executorIdentity() {
		return errExecutor
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "/usr/local/bin/kodex-agent-runner", CommandChildMode, "--sandbox-probe")
	command.Env = commandEnvironment(false)
	command.Dir = runtimecontract.RuntimeWorkspaceWorkingRoot
	command.Stdin = bytes.NewReader(nil)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	err := command.Run()
	cleanupErr := reapExecutorChildren()
	if err != nil || cleanupErr != nil {
		return errExecutor
	}
	return nil
}
