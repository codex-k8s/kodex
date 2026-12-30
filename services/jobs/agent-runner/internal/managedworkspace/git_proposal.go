package managedworkspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"
)

// proposalCommandFlag switches the isolated CLI to one local API target and a disposable HOME.
// proposalCommandFlag переключает изолированный CLI на один локальный адрес и временный HOME.
const proposalCommandFlag = "--git-proposal"

// gitProposalCall transfers a trusted loopback destination and fixed JSON on stdin.
// gitProposalCall передаёт доверенный локальный адрес и подготовленный JSON для stdin.
type gitProposalCall struct {
	Port  int    `json:"port"`
	Route string `json:"route"`
	Input []byte `json:"input"`
}

// arguments never accept an external hostname, user options, credentials or a shell.
// arguments не допускает внешнего адреса, произвольных параметров, учётных данных и shell.
func (proposal gitProposalCall) arguments() []string {
	return []string{"api", "http://127.0.0.1:" + strconv.Itoa(proposal.Port) + "/" + proposal.Route, "--method", "POST", "--header", "Content-Type: application/json", "--input", "-"}
}

// proposalEnvironment disables interactive auth, telemetry, repository discovery and updates.
// gh requires a nonempty local marker even for unauthenticated loopback. The listener rejects auth.
// proposalEnvironment отключает интерактивный вход, телеметрию, поиск репозитория и обновления.
// Для запуска gh нужна непустая локальная метка. Посредник отклоняет запросы с авторизацией.
func proposalEnvironment(home, command string) []string {
	env := []string{"PATH=" + commandSearchPath, "HOME=" + home, "TMPDIR=" + filepath.Join(home, "temp"), "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "CI=true", "NO_COLOR=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CEILING_DIRECTORIES=/tmp", "GIT_TERMINAL_PROMPT=0"}
	if command == "gh" {
		return append(env, "GH_CONFIG_DIR="+home, "GH_TOKEN=local-only", "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_NO_EXTENSION_UPDATE_NOTIFIER=1")
	}
	return append(env, "GLAB_CONFIG_DIR="+home, "GLAB_SEND_TELEMETRY=false", "GLAB_CHECK_UPDATE=false")
}

// proposalHome creates an executor-only, fresh non-repository directory for one CLI invocation.
// proposalHome создаёт в исполнителе новый каталог вне репозитория для одного запуска CLI.
func proposalHome() (string, error) {
	home, err := os.MkdirTemp("/tmp", ".git-proposal-")
	if err != nil {
		return "", errExecutor
	}
	if os.Mkdir(filepath.Join(home, "temp"), 0o700) != nil || os.WriteFile(filepath.Join(home, "config.yml"), []byte("check_update: false\nsend_telemetry: false\n"), 0o600) != nil {
		os.RemoveAll(home)
		return "", errExecutor
	}
	return home, nil
}

// gitProposal requires one byte-exact POST from the admitted image CLI. No listener performs
// an external action. A successful CLI exit and server shutdown precede submission to the owner.
// gitProposal требует один точный POST от разрешённой программы. Посредник не выполняет
// внешних действий. Успешный выход и остановка сервера предшествуют обращению к владельцу.
func (handler *Handler) gitProposal(ctx context.Context, g gitRequest) error {
	cli := "gh"
	fields := map[string]string{"head": g.Branch, "base": g.BaseBranch, "title": g.Title, "body": g.Body}
	if g.Provider == "gitlab" {
		cli = "glab"
		fields = map[string]string{"source_branch": g.Branch, "target_branch": g.BaseBranch, "title": g.Title, "description": g.Body}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return errGit
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errGit
	}
	call := &gitProposalCall{Port: listener.Addr().(*net.TCPAddr).Port, Route: rand.Text(), Input: raw}
	var seen atomic.Int32
	var accepted atomic.Bool
	server := &http.Server{
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: time.Second, MaxHeaderBytes: 8192,
		BaseContext: func(net.Listener) context.Context { return ctx }, ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if seen.Add(1) != 1 || r.Method != http.MethodPost || r.Host != listener.Addr().String() || r.RequestURI != "/"+call.Route ||
				r.Header.Get("Authorization") != "" || r.Header.Get("Private-Token") != "" || r.Header.Get("Cookie") != "" ||
				r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Content-Encoding") != "" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, int64(len(raw)+1)))
			if err != nil || !bytes.Equal(body, raw) || ctx.Err() != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			accepted.Store(true)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"accepted":true}`)
		}),
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	_, commandErr := handler.gitCommand(ctx, ExecutorRequest{Directory: "work", Command: cli, Proposal: call})
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	shutdown := server.Shutdown(stop)
	if shutdown != nil {
		_ = server.Close()
	}
	if !errors.Is(<-done, http.ErrServerClosed) || commandErr != nil || shutdown != nil || seen.Load() != 1 || !accepted.Load() || ctx.Err() != nil {
		return errGit
	}
	return nil
}
