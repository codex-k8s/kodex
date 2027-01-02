package managedworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// errGit avoids disclosing repository bytes, provider diagnostics or local process output.
// errGit не раскрывает файлы репозитория, диагностику провайдера и вывод локального процесса.
var errGit = errors.New("Git operation was not confirmed. Check current owner decisions and repository state before any retry.")

// errGitDecision signals a pending human decision and forbids replay of that owner call.
// errGitDecision обозначает ожидание решения человека и запрещает повторный вызов.
var errGitDecision = errors.New("Git operation is awaiting an owner decision. Do not retry or report success.")

// gitReference limits owner-issued receipt locators to the existing ASCII reference format.
// gitReference ограничивает ссылки на квитанции владельца действующим форматом ASCII.
var gitReference = regexp.MustCompile("^[A-Za-z0-9_-]{8,128}$")

// gitBranchPattern narrows branch names to a portable subset before constructing refs.
// gitBranchPattern ограничивает имена веток переносимым набором символов до сборки ссылок.
var gitBranchPattern = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_./-]{0,254}$")

// gitZero identifies absence of a remote working branch during initial publication.
// gitZero обозначает отсутствие удалённой рабочей ветки при первой публикации.
const gitZero = "0000000000000000000000000000000000000000"

// gitRequest carries only model-visible selectors. The runner constructs transport fields.
// gitRequest содержит только доступные модели параметры. Поля транспорта собирает исполнитель.
type gitRequest struct {
	Provider       string `json:"provider"`
	Operation      string `json:"operation"`
	Connection     string `json:"connection_ref"`
	Directory      string `json:"directory"`
	RepositoryID   int64  `json:"repository_id"`
	RepositoryName string `json:"repository_full_name"`
	ProjectID      int64  `json:"project_id"`
	ProjectPath    string `json:"project_path"`
	Branch         string `json:"branch"`
	BaseBranch     string `json:"base_branch"`
	Head           string `json:"head_sha"`
	Base           string `json:"base_sha"`
	Old            string `json:"expected_old_sha"`
	Title          string `json:"title"`
	Body           string `json:"body"`
}

// gitSchemas describes a closed local interface that cannot transport caller-provided bundles.
// gitSchemas описывает закрытый локальный интерфейс без передачи пакетов со стороны вызывающего.
func gitSchemas(input runtimecontract.RunnerInput) (string, map[string]any, map[string]any) {
	var connections, providers, operations, routes []string
	for _, grant := range input.IntegrationGrants {
		if runtimecontract.RuntimeWorkspaceGitGrant(input, grant.ConnectionRef, grant.Operation) == "" {
			continue
		}
		provider, action, _ := strings.Cut(grant.Operation, ".git.")
		routes = append(routes, grant.Operation+" = "+grant.ConnectionRef)
		if !slices.Contains(connections, grant.ConnectionRef) {
			connections = append(connections, grant.ConnectionRef)
		}
		if !slices.Contains(providers, provider) {
			providers = append(providers, provider)
		}
		if !slices.Contains(operations, action) {
			operations = append(operations, action)
		}
	}
	number := integerSchema(1, 9007199254740991)
	args := objectSchema([]string{"provider", "operation", "connection_ref", "directory", "branch", "head_sha"}, map[string]any{
		"provider":  map[string]any{"type": "string", "enum": providers},
		"operation": map[string]any{"type": "string", "enum": operations},
		"connection_ref": map[string]any{
			"type": "string", "enum": connections,
			"description": "Choose the reference for provider.git.operation. Allowed pairs: " + strings.Join(routes, "; "),
		},
		"directory":     textSchema(128),
		"repository_id": number, "repository_full_name": textSchema(201), "project_id": number, "project_path": textSchema(255),
		"branch": textSchema(128), "base_branch": textSchema(128), "head_sha": textSchema(40), "base_sha": textSchema(40),
		"expected_old_sha": textSchema(40), "title": textSchema(200), "body": textSchema(4096),
	})
	output := objectSchema([]string{"head_sha", "branch"}, map[string]any{"head_sha": textSchema(40), "branch": textSchema(128), "local_ref": textSchema(160), "number": number, "url": textSchema(2048), "invocationRef": textSchema(128), "receiptRef": textSchema(96)})
	return "Use GitHub repository_id and repository_full_name or GitLab project_id and project_path. Fetch an exact branch SHA into work/name. Use the returned local_ref verbatim for verification, not FETCH_HEAD. An existing clone keeps its current branch. Use run_workspace_tool for local git switch, add and commit. Push a kodex/... branch with base_branch, base_sha and expected_old_sha (40 zeros for a new branch). Propose its PR or MR with base_branch, base_sha, title and body. Never automatically repeat an unconfirmed operation.", args, output
}

// gitBranch excludes ambiguous references, revision expressions and hidden path components.
// gitBranch отсекает неоднозначные ссылки, выражения ревизий и скрытые компоненты пути.
func gitBranch(value string) bool {
	if !gitBranchPattern.MatchString(value) || strings.Contains(value, "..") || strings.HasSuffix(value, ".") || value == "HEAD" {
		return false
	}
	for component := range strings.SplitSeq(value, "/") {
		if component == "" || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

// fields checks the exact argument set for one action and constructs the owner payload.
// fields сверяет точный набор полей одной операции и собирает запрос владельцу интеграции.
func (g gitRequest) fields(count int) (map[string]any, error) {
	name, ok := strings.CutPrefix(g.Directory, "work/")
	if !ok || !gitBranch(name) || strings.Contains(name, "/") || !gitBranch(g.Branch) || strings.HasPrefix(g.Branch, "refs/") || len(g.Head) != 40 || !gitObjectID(g.Head) || g.Head == gitZero {
		return nil, errSchema
	}
	fields := map[string]any{"branch": g.Branch, "head_sha": g.Head}
	switch g.Provider {
	case "github":
		if g.RepositoryID < 1 || !gitBranch(g.RepositoryName) || strings.Count(g.RepositoryName, "/") != 1 {
			return nil, errSchema
		}
		fields["repository_id"], fields["repository_full_name"] = g.RepositoryID, g.RepositoryName
	case "gitlab":
		if g.ProjectID < 1 || !gitBranch(g.ProjectPath) || !strings.Contains(g.ProjectPath, "/") {
			return nil, errSchema
		}
		fields["project_id"], fields["project_path"] = g.ProjectID, g.ProjectPath
	default:
		return nil, errSchema
	}
	if g.Operation != "fetch" {
		if !strings.HasPrefix(g.Branch, "kodex/") || strings.HasPrefix(g.Branch, "kodex/bundle/") || strings.HasPrefix(g.Branch, "kodex/writeback/") ||
			!gitBranch(g.BaseBranch) || strings.HasPrefix(g.BaseBranch, "refs/") || g.Branch == g.BaseBranch || len(g.Base) != 40 || !gitObjectID(g.Base) || g.Base == gitZero || g.Base == g.Head {
			return nil, errSchema
		}
		fields["base_branch"], fields["base_sha"] = g.BaseBranch, g.Base
		switch g.Operation {
		case "push":
			if len(g.Old) != 40 || !gitObjectID(g.Old) || g.Old == g.Head {
				return nil, errSchema
			}
			fields["expected_old_sha"] = g.Old
		case "propose":
			if strings.TrimSpace(g.Title) == "" || strings.ContainsFunc(g.Title, unicode.IsControl) || strings.ContainsRune(g.Body, 0) || strings.TrimSpace(g.Body) == "" || strings.Contains(g.Body, "[kodex-effect:") || len(g.Body) > 4096 {
				return nil, errSchema
			}
			fields["title"], fields["body"] = g.Title, g.Body
		default:
			return nil, errSchema
		}
	}
	if len(fields)+4 != count {
		return nil, errSchema
	}
	return fields, nil
}

// git runs one bounded operation under the handler's writer gate and a pinned owner grant.
// git выполняет ограниченную операцию под блокировкой записи по закреплённому разрешению.
func (handler *Handler) git(parent context.Context, id string, raw json.RawMessage, count int) (any, error) {
	var g gitRequest
	if internalrpcauth.DecodeStrictJSON(raw, &g) != nil {
		return nil, errSchema
	}
	input := handler.store.input
	grant := runtimecontract.RuntimeWorkspaceGitGrant(input, g.Connection, g.Provider+".git."+g.Operation)
	if _, ok := runtimecontract.ManagedWorkspacePath(input, g.Directory); !ok || grant == "" {
		return nil, errAdmission
	}
	fields, err := g.fields(count)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(maximumCommandSeconds)*time.Second)
	defer cancel()
	switch g.Operation {
	case "push":
		bundle, err := handler.gitBundle(ctx, g)
		if err != nil {
			return nil, err
		}
		defer clear(bundle)
		key, value, err := gittransfer.Export(ctx, bundle, gittransfer.Request{Grant: grant, Target: gittransfer.TargetDigest(fields)}, handler.transfer)
		if err != nil {
			return nil, errGit
		}
		fields[key] = value
	case "propose":
		if handler.gitCheckHead(ctx, g) != nil || handler.gitProposal(ctx, g) != nil {
			return nil, errGit
		}
	}
	if ctx.Err() != nil || handler.closed.Load() || handler.authorize(ctx, id+"-grant") != nil {
		return nil, errAccess
	}
	observed, err := handler.owner(ctx, id+"-git", "invoke_integration", map[string]any{"grant_ref": grant, "input": fields})
	if err != nil {
		return nil, errGit
	}
	if observed["owner_decision_required"] == true && observed["ok"] == false {
		if handler.authorize(ctx, id+"-decision") != nil {
			return nil, errAccess
		}
		return nil, errGitDecision
	}
	data, err := repositoryResult(observed)
	if err != nil || data["head_sha"] != g.Head {
		return nil, errGit
	}
	result := map[string]any{"head_sha": g.Head, "branch": g.Branch}
	for _, key := range []string{"invocationRef", "receiptRef"} {
		if value, ok := observed[key]; ok {
			ref, _ := value.(string)
			if !gitReference.MatchString(ref) || key == "receiptRef" && (!strings.HasPrefix(ref, "erc_") || len(ref) < 12 || len(ref) > 96) {
				return nil, errGit
			}
			result[key] = ref
		}
	}
	switch g.Operation {
	case "fetch":
		bundle, _ := data["bundle_base64"].(string)
		ref, _ := data["bundle_ref"].(string)
		invocation, _ := result["invocationRef"].(string)
		if ref != "" && invocation == "" {
			return nil, errGit
		}
		raw, err := gittransfer.Import(ctx, bundle, gittransfer.Request{Grant: grant, Invocation: invocation, Ref: ref}, handler.transfer)
		defer clear(raw)
		if err != nil {
			return nil, errGit
		}
		fetched, err := handler.gitFetch(ctx, g, raw)
		if err != nil {
			return nil, errGit
		}
		result["local_ref"] = fetched
	case "push":
		if data["branch"] != g.Branch {
			return nil, errGit
		}
	case "propose":
		number, _ := data["number"].(json.Number)
		n, err := number.Int64()
		link, _ := data["url"].(string)
		u, parseErr := url.Parse(link)
		if err != nil || n < 1 || n > 9007199254740991 || parseErr != nil || len(link) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errGit
		}
		result["url"], result["number"] = link, n
	}
	return result, nil
}
