package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/google/go-github/v74/github"
)

// isWorkspaceGit recognizes only the six typed operations. Tool prefixes alone never select a transport.
// isWorkspaceGit разрешает ровно шесть типизированных операций. Префикс сам по себе не выбирает транспорт.
func isWorkspaceGit(operation string) bool {
	switch operation {
	case "github.git.fetch", "github.git.push", "github.git.propose", "gitlab.git.fetch", "gitlab.git.push", "gitlab.git.propose":
		return true
	}
	return false
}

// workspaceGitAction verifies provider-side identity, scope and branch policy before using credentials for the selected project.
// workspaceGitAction сверяет личность, область доступа и защиту ветки до использования ключа в выбранном проекте.
func (a *Adapter) workspaceGitAction(ctx context.Context, r Request, c integrationpackage.Capability, cfg map[string]string, raw []byte, recoverOnly bool) (Result, error) {
	var client *github.Client
	var meta gitLabWriteMetadata
	var err error
	switch r.DefinitionKey {
	case "github":
		ctx = context.WithValue(ctx, githubPermissionEffectContextKey{}, r.permissionEffect)
		var closeClient func()
		client, closeClient, err = a.githubClient(ctx, r.Credential)
		if err != nil {
			return Result{}, err
		}
		defer closeClient()
		cfg, raw, err = resolveGitHubScopedRepository(ctx, client, r, c, cfg, raw)
	case "gitlab":
		cfg, raw, err = a.resolveGitLabScopedProject(ctx, r, c, cfg, raw)
	default:
		return Result{}, workspaceGitDenied()
	}
	if err != nil {
		return Result{}, err
	}
	g, err := parseWorkspaceGit(r.Operation, raw)
	if err != nil {
		return Result{}, err
	}
	if c.Risk != "READ" {
		if client != nil {
			err = checkGitHubWorkBranch(ctx, client, cfg, g, c)
		} else {
			meta, err = a.checkGitLabWorkBranch(ctx, r, c, cfg, g)
		}
		if err != nil {
			return Result{}, err
		}
	}
	if strings.HasSuffix(r.Operation, ".propose") {
		if client != nil {
			return githubGitProposal(ctx, client, r, c, cfg, g, recoverOnly)
		}
		return a.gitLabGitProposal(ctx, r, c, cfg, meta, g, recoverOnly)
	}
	w, err := a.gitWorkspace(ctx, r, cfg)
	if err != nil {
		return Result{}, err
	}
	defer w.close()
	if c.Risk == "READ" {
		return w.exportWorkspaceGit(ctx, r, g)
	}
	return w.publishWorkspaceGit(ctx, r, g, recoverOnly)
}

// checkGitHubWorkBranch rejects archived/default branches, active rules for new branches and protected existing heads.
// checkGitHubWorkBranch отклоняет архив, основную ветку, активные правила для новой ветки и защиту существующей.
func checkGitHubWorkBranch(ctx context.Context, client *github.Client, cfg map[string]string, g workspaceGitInput, c integrationpackage.Capability) error {
	owner, repo := cfg["owner"], cfg["repository"]
	if g.Previous != workspaceGitZero {
		return requireGitHubAutonomousContentBranch(ctx, client, owner, repo, g.Branch, c)
	}
	project, err := githubRead(ctx, c, func() (*github.Repository, *github.Response, error) { return client.Repositories.Get(ctx, owner, repo) })
	if err != nil {
		return err
	}
	if project.GetDefaultBranch() == "" || project.GetDefaultBranch() == g.Branch || project.GetArchived() || project.GetFullName() != owner+"/"+repo {
		return workspaceGitDenied()
	}
	request, err := client.NewRequest(http.MethodGet, "repos/"+owner+"/"+repo+"/rules/branches/"+url.PathEscape(g.Branch), nil)
	if err != nil {
		return workspaceGitDenied()
	}
	var rules []json.RawMessage
	response, err := client.Do(ctx, request, &rules)
	if err != nil || response == nil || response.NextPage != 0 || rules == nil || len(rules) != 0 {
		return workspaceGitDenied()
	}
	return nil
}

// gitLabRepositoryPushToken accepts API or repository-only push access paired with read access to policy metadata.
// gitLabRepositoryPushToken допускает API либо запись Git с отдельным доступом на чтение метаданных политики.
func gitLabRepositoryPushToken(m gitLabWriteMetadata) bool {
	if !gitLabPermissionBool(m.token, "granular", false) {
		return false
	}
	if gitLabTokenScopeAllowsWrite(m.token, m.projectID, "") {
		return true
	}
	var scopes []string
	if json.Unmarshal(m.token["scopes"], &scopes) != nil {
		return false
	}
	return len(scopes) == 2 && (scopes[0] == "write_repository" && scopes[1] == "read_api" || scopes[0] == "read_api" && scopes[1] == "write_repository")
}

// checkGitLabWorkBranch rechecks membership and target protection independently of cached credential health and grant approval.
// checkGitLabWorkBranch повторно проверяет роль и защиту ветки независимо от сохранённой проверки ключа или согласия.
func (a *Adapter) checkGitLabWorkBranch(ctx context.Context, r Request, c integrationpackage.Capability, cfg map[string]string, g workspaceGitInput) (gitLabWriteMetadata, error) {
	m, err := a.readGitLabWriteMetadata(ctx, r, c, cfg)
	if err != nil {
		return m, err
	}
	defaultBranch, valid := gitLabPermissionString(m.project, "default_branch")
	if !valid || defaultBranch == "" || defaultBranch == g.Branch || !gitLabPermissionBool(m.project, "archived", false) || !gitLabProjectMembershipAllowsWrite(m.project) {
		return m, workspaceGitDenied()
	}
	for _, field := range []string{"marked_for_deletion_at", "marked_for_deletion_on"} {
		if value, ok := m.project[field]; ok && string(value) != "null" {
			return m, workspaceGitDenied()
		}
	}
	features := []string{"repository_access_level"}
	if r.Operation == "gitlab.git.propose" {
		if !gitLabTokenScopeAllowsWrite(m.token, m.projectID, "create_merge_request") {
			return m, workspaceGitDenied()
		}
		features = append(features, "merge_requests_access_level")
	} else if !gitLabRepositoryPushToken(m) {
		return m, workspaceGitDenied()
	}
	for _, field := range features {
		v, _ := gitLabPermissionString(m.project, field)
		if v != "enabled" && v != "private" {
			return m, workspaceGitDenied()
		}
	}
	return m, a.requireGitLabUnprotectedBranch(ctx, r, c, cfg, g.Branch)
}

// gitProposalResult exposes one canonical link and the checked head, excluding the private provider response.
// gitProposalResult возвращает одну каноническую ссылку и проверенную вершину без внутреннего ответа провайдера.
func gitProposalResult(r Request, g workspaceGitInput, number int64, link string) (Result, error) {
	if number < 1 || number > 9007199254740991 {
		return Result{}, &UnknownOutcomeError{}
	}
	return providerResult(r, r.DefinitionKey+"-proposal:"+strconv.FormatInt(number, 10), map[string]any{"url": link, "number": number, "head_sha": g.Head})
}

// githubGitProposal verifies the exact source, base and author including recovery by effect marker, never posting during recovery.
// githubGitProposal проверяет источник, базу и автора в том числе при сверке по метке. Повторный POST при восстановлении исключён.
func githubGitProposal(ctx context.Context, client *github.Client, r Request, c integrationpackage.Capability, cfg map[string]string, g workspaceGitInput, recoverOnly bool) (Result, error) {
	owner, repo := cfg["owner"], cfg["repository"]
	identity, err := readGitHubScopedIdentity(ctx, client, c)
	if err != nil {
		return Result{}, err
	}
	for _, pin := range [][2]string{{g.Branch, g.Head}, {g.BaseBranch, g.Base}} {
		branch, err := githubRead(ctx, c, func() (*github.Branch, *github.Response, error) {
			return client.Repositories.GetBranch(ctx, owner, repo, pin[0], 0)
		})
		if err != nil || branch.GetName() != pin[0] || branch.GetCommit().GetSHA() != pin[1] {
			return Result{}, workspaceGitDenied()
		}
	}
	marker := "[kodex-effect:" + r.EffectKey + "]"
	body := strings.TrimSpace(g.Body) + "\n\n" + marker
	match := func(pr *github.PullRequest) (bool, bool) {
		head, base := pr.GetHead(), pr.GetBase()
		return strings.Contains(pr.GetBody(), marker), pr.GetNumber() > 0 && pr.GetState() == "open" && pr.Draft != nil && !pr.GetDraft() &&
			pr.GetUser().GetID() == identity.ID && pr.GetTitle() == g.Title && pr.GetBody() == body &&
			head.GetRef() == g.Branch && head.GetSHA() == g.Head && base.GetRef() == g.BaseBranch && base.GetSHA() == g.Base &&
			head.GetRepo().GetFullName() == owner+"/"+repo && base.GetRepo().GetFullName() == owner+"/"+repo &&
			pr.GetHTMLURL() == "https://github.com/"+owner+"/"+repo+"/pull/"+strconv.Itoa(pr.GetNumber())
	}
	pr, err := uniqueGitHubMarker(ctx, c, func(page int) ([]*github.PullRequest, *github.Response, error) {
		return client.PullRequests.List(ctx, owner, repo, &github.PullRequestListOptions{State: "all", Head: owner + ":" + g.Branch, Base: g.BaseBranch, ListOptions: github.ListOptions{PerPage: 100, Page: page}})
	}, match)
	if err != nil {
		return Result{}, err
	}
	if pr == nil && !recoverOnly {
		created, response, err := client.PullRequests.Create(ctx, owner, repo, &github.NewPullRequest{Title: &g.Title, Head: &g.Branch, Base: &g.BaseBranch, Body: &body})
		if err = githubMutationError(response, err); err != nil {
			return Result{}, err
		}
		pr = created
	}
	if _, ok := match(pr); !ok {
		return Result{}, &UnknownOutcomeError{}
	}
	return gitProposalResult(r, g, int64(pr.GetNumber()), pr.GetHTMLURL())
}

// gitLabGitProposal permits one MR in the resolved project. Reconciliation checks both branches, author, marker, content and exact URL.
// gitLabGitProposal допускает один MR в установленном проекте. Сверка проверяет обе ветки, автора, метку, текст и точный URL.
func (a *Adapter) gitLabGitProposal(ctx context.Context, r Request, c integrationpackage.Capability, cfg map[string]string, m gitLabWriteMetadata, g workspaceGitInput, recoverOnly bool) (Result, error) {
	project := a.gitLabProjectPath(cfg)
	for _, pin := range [][2]string{{g.Branch, g.Head}, {g.BaseBranch, g.Base}} {
		raw, err := a.gitLabPermissionGET(ctx, r, c, cfg, project+"/repository/branches/"+url.PathEscape(pin[0]), nil)
		var branch struct {
			Name   string
			Commit struct{ ID string }
		}
		if err != nil || decodeProviderJSON(raw, &branch) != nil || branch.Name != pin[0] || branch.Commit.ID != pin[1] {
			return Result{}, workspaceGitDenied()
		}
	}
	marker := "[kodex-effect:" + r.EffectKey + "]"
	body := strings.TrimSpace(g.Body) + "\n\n" + marker
	input := gitLabRecoveryInput{Title: g.Title, Description: g.Body, SourceBranch: g.Branch, TargetBranch: g.BaseBranch}
	path := project + "/merge_requests"
	raw, err := a.gitLabPermissionGET(ctx, r, c, cfg, path, url.Values{"state": {"all"}, "scope": {"all"}, "source_branch": {g.Branch}, "target_branch": {g.BaseBranch}, "per_page": {"100"}})
	var rows []map[string]json.RawMessage
	if err != nil || decodeProviderJSON(raw, &rows) != nil || rows == nil || len(rows) >= 100 {
		return Result{}, &UnknownOutcomeError{}
	}
	var found map[string]json.RawMessage
	for _, row := range rows {
		description, ok := gitLabRecoveryDescription(row)
		if !ok {
			return Result{}, &UnknownOutcomeError{}
		}
		if strings.Contains(description, marker) {
			if found != nil {
				return Result{}, &UnknownOutcomeError{}
			}
			found = row
		}
	}
	if found == nil && !recoverOnly {
		raw, err = a.gitLabJSON(ctx, r, c, cfg, http.MethodPost, path, nil, map[string]any{"source_branch": g.Branch, "target_branch": g.BaseBranch, "title": g.Title, "description": body}, r.EffectKey)
		if err != nil {
			return Result{}, err
		}
		found, err = gitLabPermissionObject(raw)
		if err != nil {
			return Result{}, &UnknownOutcomeError{}
		}
	}
	iid, _ := gitLabPermissionID(found, "iid")
	link, _ := gitLabPermissionString(found, "web_url")
	head, _ := gitLabPermissionString(found, "sha")
	state, _ := gitLabPermissionString(found, "state")
	if iid < 1 || state != "opened" || !gitLabPermissionBool(found, "draft", false) || head != g.Head || link != strings.TrimSuffix(cfg["base_url"], "/")+"/"+cfg["project_path"]+"/-/merge_requests/"+strconv.FormatInt(iid, 10) ||
		!gitLabRecoveryMatches(found, m, input, body, marker, r.Operation) {
		return Result{}, &UnknownOutcomeError{}
	}
	return gitProposalResult(r, g, iid, link)
}

// reconcileWorkspaceGit allows only readback of an uncertain branch or proposal, preserving UNKNOWN on failed verification.
// reconcileWorkspaceGit только сверяет состояние ветки либо предложения. Неподтверждённое изменение остаётся UNKNOWN.
func (a *Adapter) reconcileWorkspaceGit(ctx context.Context, r Request, c integrationpackage.Capability, cfg map[string]string, raw []byte) (Result, error) {
	if c.Risk == "READ" {
		return Result{}, &UnknownOutcomeError{}
	}
	bounded, cancel := context.WithTimeout(ctx, time.Duration(c.Execution.TimeoutSeconds)*time.Second)
	defer cancel()
	result, err := a.workspaceGitAction(bounded, r, c, cfg, raw, true)
	if err != nil {
		return Result{}, &UnknownOutcomeError{}
	}
	return validateExecutionResult(c, r, result, nil)
}
