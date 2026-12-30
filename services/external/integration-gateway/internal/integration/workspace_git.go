package integration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// workspaceGitInput is decoded only after resolving and stripping the typed repository selectors.
// workspaceGitInput разбирается только после сверки и удаления полей выбора репозитория.
type workspaceGitInput struct {
	Branch     string `json:"branch"`
	Head       string `json:"head_sha"`
	BaseBranch string `json:"base_branch"`
	Base       string `json:"base_sha"`
	Previous   string `json:"expected_old_sha"`
	Bundle     string `json:"bundle_base64"`
	Title      string `json:"title"`
	Body       string `json:"body"`
}

// workspaceGitZero denotes a create-only compare-and-set. It is never a commit or a deletion request.
// workspaceGitZero обозначает сравнение при создании ветки. Значение не может задавать коммит или удаление.
const workspaceGitZero = "0000000000000000000000000000000000000000"

// workspaceGitLimit applies to raw pack bytes inside the bounded synchronous callback.
// workspaceGitLimit ограничивает число двоичных байтов в синхронном вызове.
const workspaceGitLimit = 32 << 10

// workspaceGitRef admits plain branch names only. Revision syntax and options never reach Git.
// workspaceGitRef разрешает обычные имена веток без параметров и выражений выбора ревизий.
var workspaceGitRef = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_./-]{0,127}$")

// workspaceGitDenied contains no untrusted provider, path, credential or pack bytes.
// workspaceGitDenied не раскрывает данные провайдера, пути, ключи или содержимое пакета.
func workspaceGitDenied() error { return &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"} }

// workspaceGitBranch checks individual components in addition to the complete ref.
// workspaceGitBranch проверяет каждую часть ссылки и её полное имя.
func workspaceGitBranch(name string) bool {
	if !workspaceGitRef.MatchString(name) || !validWriteBackRef(name) || name == "HEAD" || strings.HasPrefix(name, "refs/") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

// parseWorkspaceGit binds an operation to one exact branch pair. Other Kodex workers own the reserved branch prefixes.
// parseWorkspaceGit связывает операцию с точной парой веток. Служебные префиксы закреплены за другими исполнителями Kodex.
func parseWorkspaceGit(operation string, raw []byte) (workspaceGitInput, error) {
	var g workspaceGitInput
	if json.Unmarshal(raw, &g) != nil || !workspaceGitBranch(g.Branch) || !sourceCommitPattern.MatchString(g.Head) || g.Head == workspaceGitZero {
		return g, workspaceGitDenied()
	}
	if operation == "github.git.fetch" || operation == "gitlab.git.fetch" {
		return g, nil
	}
	if !strings.HasPrefix(g.Branch, "kodex/") || strings.HasPrefix(g.Branch, "kodex/bundle/") || strings.HasPrefix(g.Branch, "kodex/writeback/") ||
		!workspaceGitBranch(g.BaseBranch) || g.BaseBranch == g.Branch || !sourceCommitPattern.MatchString(g.Base) || g.Base == workspaceGitZero || g.Base == g.Head {
		return g, workspaceGitDenied()
	}
	switch operation {
	case "github.git.push", "gitlab.git.push":
		if sourceCommitPattern.MatchString(g.Previous) && g.Previous != g.Head && g.Bundle != "" {
			return g, nil
		}
	case "github.git.propose", "gitlab.git.propose":
		if strings.TrimSpace(g.Title) != "" && !strings.ContainsFunc(g.Title, unicode.IsControl) && strings.TrimSpace(g.Body) != "" && !strings.Contains(g.Body, "[kodex-effect:") && !strings.ContainsRune(g.Body, 0) {
			return g, nil
		}
	}
	return g, workspaceGitDenied()
}

// gitWorkspace opens the same isolated bare Git implementation as writeback. Neither project files nor provider credentials are mounted in the runner.
// gitWorkspace открывает изолированный служебный Git как при записи конфигурации. Ключ остаётся в шлюзе, файлы проекта не исполняются.
func (a *Adapter) gitWorkspace(ctx context.Context, r Request, cfg map[string]string) (*writeBackGitWorkspace, error) {
	remote, proxy := "", a.proxyURL
	switch r.DefinitionKey {
	case "github":
		name := cfg["owner"] + "/" + cfg["repository"]
		if !integrationpackage.ValidGitHubRepositoryName(name) {
			return nil, workspaceGitDenied()
		}
		remote = "https://github.com/" + name + ".git"
	case "gitlab":
		base, err := parseProviderBaseURL(cfg["base_url"])
		if err != nil || cfg[gitLabResolvedProjectKey] == "" || !validRepositoryPath(cfg["project_path"], false) {
			return nil, workspaceGitDenied()
		}
		base.Path = strings.TrimSuffix(base.Path, "/") + "/" + cfg["project_path"] + ".git"
		remote = base.String()
		if a.nativeHTTPClient != nil {
			proxy = nativeProxyURL
		}
	default:
		return nil, workspaceGitDenied()
	}
	if proxy == "" {
		return nil, workspaceGitDenied()
	}
	key, err := a.readCredential(ctx, r.Credential)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	w, err := newWriteBackGitWorkspace(ctx, remote, proxy, key, "Kodex", "git@kodex.invalid", time.Now())
	if err != nil {
		return nil, &SafeError{Code: "INTEGRATION_UNAVAILABLE"}
	}
	if file := os.Getenv("SSL_CERT_FILE"); file != "" && filepath.IsAbs(file) && r.DefinitionKey == "gitlab" {
		w.environment = append(w.environment, "GIT_SSL_CAINFO="+file)
	}
	return w, nil
}

// fetchGitBranch resolves exactly one head and rejects a ref that moved between admission and transfer.
// fetchGitBranch получает одну ветку и отклоняет сдвиг вершины между разрешением и передачей.
func (w *writeBackGitWorkspace) fetchGitBranch(ctx context.Context, branch, sha string) error {
	ref := "refs/heads/" + branch
	if _, err := w.run(ctx, nil, "fetch", "--no-tags", "--no-recurse-submodules", "origin", ref+":"+ref); err != nil {
		return &SafeError{Code: "INTEGRATION_UNAVAILABLE"}
	}
	actual, err := w.run(ctx, nil, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil || strings.TrimSpace(string(actual)) != sha {
		return workspaceGitDenied()
	}
	return nil
}

// exportWorkspaceGit emits exactly one advertised head and its history, without refs from unrelated branches.
// exportWorkspaceGit отдаёт одну ссылку и её историю, исключая ссылки посторонних веток.
func (w *writeBackGitWorkspace) exportWorkspaceGit(ctx context.Context, r Request, g workspaceGitInput) (Result, error) {
	if err := w.fetchGitBranch(ctx, g.Branch, g.Head); err != nil {
		return Result{}, err
	}
	raw, err := w.run(ctx, nil, "bundle", "create", "-", "refs/heads/"+g.Branch)
	defer clear(raw)
	if err != nil || len(raw) == 0 || len(raw) > workspaceGitLimit {
		return Result{}, workspaceGitDenied()
	}
	return providerResult(r, r.DefinitionKey+"-git:"+g.Head, map[string]string{"head_sha": g.Head, "bundle_base64": base64.StdEncoding.EncodeToString(raw)})
}

// importWorkspaceGit verifies the single advertised head, all prerequisites and the linear ancestry of every incoming commit before touching a remote ref.
// importWorkspaceGit проверяет единственную вершину, зависимости и линейную историю каждого нового коммита до изменения удалённой ветки.
func (w *writeBackGitWorkspace) importWorkspaceGit(ctx context.Context, g workspaceGitInput) error {
	raw, err := base64.StdEncoding.Strict().DecodeString(g.Bundle)
	defer clear(raw)
	if err != nil || len(raw) == 0 || len(raw) > workspaceGitLimit || base64.StdEncoding.EncodeToString(raw) != g.Bundle {
		return workspaceGitDenied()
	}
	file := filepath.Join(w.directory, "incoming.bundle")
	if os.WriteFile(file, raw, 0600) != nil {
		return workspaceGitDenied()
	}
	defer os.Remove(file)
	heads, err := w.run(ctx, nil, "bundle", "list-heads", file)
	if err != nil || string(heads) != g.Head+" refs/heads/"+g.Branch+"\n" {
		return workspaceGitDenied()
	}
	if _, err = w.run(ctx, nil, "bundle", "verify", file); err != nil {
		return workspaceGitDenied()
	}
	if _, err = w.run(ctx, nil, "bundle", "unbundle", file); err != nil {
		return workspaceGitDenied()
	}
	rangeSpec := g.Base + ".." + g.Head
	for _, ancestor := range []string{g.Base, g.Previous} {
		if ancestor != workspaceGitZero {
			if _, err = w.run(ctx, nil, "merge-base", "--is-ancestor", ancestor, g.Head); err != nil {
				return workspaceGitDenied()
			}
		}
	}
	commits, err := w.run(ctx, nil, "rev-list", "--max-count=129", "--parents", rangeSpec)
	if err != nil {
		return workspaceGitDenied()
	}
	next := g.Head
	previousOnBranch := g.Previous == workspaceGitZero
	count := 0
	for line := range strings.SplitSeq(strings.TrimSpace(string(commits)), "\n") {
		parts := strings.Fields(line)
		if len(parts) != 2 || parts[0] != next {
			return workspaceGitDenied()
		}
		next = parts[1]
		previousOnBranch = previousOnBranch || next == g.Previous
		count++
	}
	if count > 128 || !previousOnBranch || next != g.Base {
		return workspaceGitDenied()
	}
	paths, err := w.run(ctx, nil, "log", "--no-renames", "--no-ext-diff", "--no-textconv", "--format=", "--name-only", "-z", rangeSpec, "--")
	if err != nil {
		return workspaceGitDenied()
	}
	for _, rawPath := range bytes.Split(paths, []byte{0}) {
		name := strings.ToLower(string(rawPath))
		if name == ".gitlab-ci.yml" || name == ".gitmodules" || strings.HasPrefix(name, ".github/") || strings.HasPrefix(name, ".gitlab/") {
			return workspaceGitDenied()
		}
	}
	return nil
}

// publishWorkspaceGit never rewrites ancestry. The lease is a compare-and-set on the verified old SHA, including absence. Recovery is read-only.
// publishWorkspaceGit не переписывает историю. Проверка при записи требует прежний SHA либо отсутствие ветки. Восстановление только читает.
func (w *writeBackGitWorkspace) publishWorkspaceGit(ctx context.Context, r Request, g workspaceGitInput, recoverOnly bool) (Result, error) {
	if !recoverOnly {
		if err := w.fetchGitBranch(ctx, g.BaseBranch, g.Base); err != nil {
			return Result{}, err
		}
		if err := w.importWorkspaceGit(ctx, g); err != nil {
			return Result{}, err
		}
		base, current, err := w.refs(ctx, g.BaseBranch, g.Branch)
		expected := g.Previous
		if expected == workspaceGitZero {
			expected = ""
		}
		if err != nil || base != g.Base || current != expected || ctx.Err() != nil {
			return Result{}, workspaceGitDenied()
		}
		if r.permissionEffect != nil {
			r.permissionEffect.mutationAttempted = true
		}
		ref := "refs/heads/" + g.Branch
		if _, err = w.run(ctx, nil, "push", "--porcelain", "--no-verify", "--force-with-lease="+ref+":"+expected, "origin", g.Head+":"+ref); err != nil {
			return Result{}, &UnknownOutcomeError{stage: "transport"}
		}
	}
	base, head, err := w.refs(ctx, g.BaseBranch, g.Branch)
	if err != nil || base != g.Base || head != g.Head {
		return Result{}, &UnknownOutcomeError{stage: "response_validation"}
	}
	return providerResult(r, r.DefinitionKey+"-git:"+head, map[string]string{"branch": g.Branch, "head_sha": head})
}
