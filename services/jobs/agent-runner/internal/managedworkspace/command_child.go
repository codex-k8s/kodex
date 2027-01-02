package managedworkspace

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/security"
	"golang.org/x/sys/unix"
)

// CommandChildMode is a private pre-exec kernel-confinement entrypoint. It accepts no credentials
// or endpoint and cannot replace the trusted container executor or its owner admission.
// CommandChildMode — private pre-exec kernel-confinement entrypoint. Credentials и endpoint не
// принимает и не заменяет trusted container executor либо owner admission.
const CommandChildMode = runtimecontract.WorkspaceCommandChildMode

// installedCommandFlag selects exact image basenames after the executor admits the command.
// installedCommandFlag выбирает точные имена образа после допуска команды исполнителем.
const installedCommandFlag = "--installed-command"

// packageCommandFlag selects the dedicated installer before resolving the image executable.
// packageCommandFlag выбирает изоляцию установщика до разрешения пути к программе образа.
const packageCommandFlag = "--package-install"

// commandSearchPath is used for both direct calls and child process lookup.
// commandSearchPath используется для прямых вызовов и поиска программ дочерним процессом.
const commandSearchPath = "/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin"

// RunCommandChild installs irreversible filesystem mutation restrictions before replacing this
// secret-free child with one authorized image tool. A selected shell keeps the same restrictions
// across every fork/exec; it cannot unlink/rebind the daemon's authority socket.
// RunCommandChild ставит необратимые filesystem mutation restrictions перед заменой этого child
// без секретов разрешённой программой образа. Shell сохраняет ограничения через каждый fork/exec и не
// может удалить либо перепривязать authority socket daemon.
func RunCommandChild(args []string) error {
	lookup := commandPath
	expanded := len(args) > 1 && args[0] == installedCommandFlag
	if expanded {
		lookup = installedCommand
		args = args[1:]
	}
	port := 0
	proposal := len(args) >= 3 && args[0] == proposalCommandFlag
	if proposal || len(args) >= 3 && args[0] == packageCommandFlag {
		port, _ = strconv.Atoi(args[1])
		if port < 1024 || port > 65535 {
			return errExecutor
		}
		args = args[2:]
	}
	if os.Getpid() == 1 || os.Geteuid() != 10002 || os.Getegid() != 29000 || len(args) < 1 || len(args) > 65 || unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) != nil {
		return errExecutor
	}
	probe := len(args) == 1 && args[0] == "--sandbox-probe"
	executable := ""
	var err error
	if !probe {
		executable, err = lookup(args[0])
		if err != nil {
			return err
		}
	}
	work, tmp := runtimecontract.RuntimeWorkspaceWorkingRoot, "/tmp"
	environment := commandEnvironment(expanded)
	if args[0] == "git" {
		unix.Umask(0o002)
	}
	if proposal {
		cwd, err := os.Getwd()
		if err != nil || filepath.Dir(cwd) != "/tmp" || !strings.HasPrefix(cwd, "/tmp/.git-proposal-") || args[0] != "gh" && args[0] != "glab" {
			return errExecutor
		}
		work, tmp = cwd, filepath.Join(cwd, "temp")
		environment = proposalEnvironment(cwd, args[0])
	} else if port != 0 {
		cwd, err := os.Getwd()
		if err != nil || !strings.HasPrefix(cwd, work+"/.install-") || filepath.Dir(cwd) != work || args[0] != "python3" && args[0] != "npm" {
			return errExecutor
		}
		work, tmp = filepath.Join(cwd, "modules"), filepath.Join(cwd, "temp")
		environment = packageEnvironment()
		unix.Umask(0o002)
	}
	if security.RestrictCommandFilesystem(work, tmp) != nil || port != 0 && security.RestrictPackageNetwork(port) != nil {
		return errExecutor
	}
	if probe {
		fd, err := unix.Open("/run/kodex/workspace/authority/.sandbox-probe", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
		if err == nil {
			unix.Close(fd)
			return errExecutor
		}
		if err != unix.EACCES && err != unix.EPERM {
			return errExecutor
		}
		return nil
	}
	if unix.Exec(executable, append([]string{executable}, args[1:]...), environment) != nil {
		return errExecutor
	}
	return nil
}

// commandEnvironment enumerates only fixed public process settings. Provider, callback,
// integration and user environment variables are never inherited by repository commands.
// commandEnvironment перечисляет лишь fixed public process settings. Provider, callback,
// integration и user environment variables не наследуются командами репозитория.
func commandEnvironment(expanded bool) []string {
	environment := []string{"PATH=" + commandSearchPath, "HOME=/tmp", "TMPDIR=/tmp", "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "CI=true", "NO_COLOR=1", "GOMAXPROCS=2", "GOROOT=/usr/local/go", "GOTOOLCHAIN=local", "GOENV=off", "GOWORK=off", "GOCACHE=/tmp/go-cache", "GOMODCACHE=/tmp/go-mod", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	if expanded {
		// Offline defaults reduce accidental network attempts and installation side effects.
		// Network and filesystem enforcement remain independent of process variables.
		// Автономные настройки снижают риск случайных сетевых запросов и побочных эффектов.
		// Ограничения сети и файловой системы не зависят от переменных процесса.
		environment = append(environment, "PIP_NO_INDEX=1", "PIP_DISABLE_PIP_VERSION_CHECK=1", "PIP_ONLY_BINARY=:all:",
			"NPM_CONFIG_OFFLINE=true", "NPM_CONFIG_IGNORE_SCRIPTS=true", "NPM_CONFIG_BIN_LINKS=false",
			"NPM_CONFIG_AUDIT=false", "NPM_CONFIG_FUND=false", "NPM_CONFIG_UPDATE_NOTIFIER=false")
	}
	return environment
}

// packageEnvironment excludes user configuration, inherited caches and all external proxy settings.
// packageEnvironment исключает пользовательские настройки, общие кеши и внешние прокси.
func packageEnvironment() []string {
	return []string{"PATH=" + commandSearchPath, "HOME=./temp", "TMPDIR=./temp", "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "CI=true", "NO_COLOR=1", "PIP_CONFIG_FILE=/dev/null", "NPM_CONFIG_OFFLINE=false", "NPM_CONFIG_IGNORE_SCRIPTS=true", "NPM_CONFIG_UPDATE_NOTIFIER=false", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
}
