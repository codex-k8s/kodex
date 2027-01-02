package platform

import (
	"encoding/json"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// workflowGitTarget carries only pins selected within the owner-resolved grant for one proposal.
// workflowGitTarget хранит только параметры предложения из проверенной владельцем области доступа.
type workflowGitTarget struct {
	provider, repository, linkPrefix, head string
}

// workflowGitProposalSelected detects an explicit proposal contract before the historical PR path.
// workflowGitProposalSelected определяет явный выбор предложения до прежней проверки PR.
func workflowGitProposalSelected(step entity.WorkflowStep) bool {
	return slices.Contains(step.RequiredCapabilityKeys, "github.git.propose") || slices.Contains(step.RequiredCapabilityKeys, "gitlab.git.propose")
}

// workflowGitWrite admits only the four reserved write operations to the Git intent selector.
// workflowGitWrite направляет в проверку намерений Git только четыре операции записи.
func workflowGitWrite(operation string) bool {
	switch operation {
	case "github.git.push", "github.git.propose", "gitlab.git.push", "gitlab.git.propose":
		return true
	}
	return false
}

// workflowGitPins verifies both branch pins and exactly one provider inside the published slot.
// Gateway access, branch protection, remote identity and draft checks remain mandatory.
// workflowGitPins проверяет обе ветки и единственного провайдера опубликованного результата.
// Шлюз отдельно проверяет доступ, защиту ветки, удалённый объект и отсутствие черновика.
func workflowGitPins(step entity.WorkflowStep, operation string, scope, input []byte) (workflowGitTarget, bool) {
	var target workflowGitTarget
	keys := step.RequiredCapabilityKeys
	if !workflowGitWrite(operation) || !slices.Contains(keys, operation) ||
		slices.Contains(keys, "github.git.propose") == slices.Contains(keys, "gitlab.git.propose") {
		return target, false
	}
	target.provider, _, _ = strings.Cut(operation, ".")
	if !slices.Contains(keys, target.provider+".git.propose") {
		return target, false
	}
	fields := []string{"branch", "base_branch", "head_sha", "base_sha"}
	if target.provider == "github" {
		fields = append(fields, "repository_id", "repository_full_name")
	} else {
		fields = append(fields, "project_id", "project_path")
	}
	proposal := strings.HasSuffix(operation, ".propose")
	if proposal {
		fields = append(fields, "title", "body")
	} else {
		bundleField := "bundle_base64"
		var locator struct {
			Ref string `json:"bundle_ref"`
		}
		if json.Unmarshal(input, &locator) == nil && locator.Ref != "" {
			if !gittransfer.ValidRef(locator.Ref) {
				return target, false
			}
			bundleField = "bundle_ref"
		}
		fields = append(fields, "expected_old_sha", bundleField)
	}
	var raw struct {
		Repository string `json:"repository_full_name"`
		Project    string `json:"project_path"`
		ProjectID  int64  `json:"project_id"`
		Branch     string `json:"branch"`
		BaseBranch string `json:"base_branch"`
		Head       string `json:"head_sha"`
		Base       string `json:"base_sha"`
		Title      string `json:"title"`
		Body       string `json:"body"`
	}
	var boundary map[string]string
	_, ok := workflowResultObject(input, fields, fields)
	if !ok || json.Unmarshal(input, &raw) != nil || json.Unmarshal(scope, &boundary) != nil || boundary["scope_kind"] == "" {
		return target, false
	}
	for _, branch := range []string{raw.Branch, raw.BaseBranch} {
		if len(branch) > 128 || branch == "HEAD" || !workflowservice.ValidRepositoryBranch(branch) {
			return target, false
		}
	}
	for _, sha := range []string{raw.Head, raw.Base} {
		if len(sha) != 40 || !workflowservice.CommitPattern.MatchString(sha) || sha == strings.Repeat("0", 40) {
			return target, false
		}
	}
	if raw.Base == raw.Head || raw.Branch == raw.BaseBranch || !strings.HasPrefix(raw.Branch, "kodex/") || strings.HasPrefix(raw.Branch, "kodex/bundle/") || strings.HasPrefix(raw.Branch, "kodex/writeback/") {
		return target, false
	}
	if proposal && (strings.TrimSpace(raw.Title) == "" || utf8.RuneCountInString(raw.Title) > 200 || strings.ContainsFunc(raw.Title, unicode.IsControl) ||
		strings.TrimSpace(raw.Body) == "" || utf8.RuneCountInString(raw.Body) > 4096 || strings.Contains(raw.Body, "[kodex-effect:") || strings.ContainsRune(raw.Body, 0)) {
		return target, false
	}
	target.head = raw.Head
	if target.provider == "github" {
		_, _, valid := workflowGitHubScopeInput(scope, input)
		target.repository = raw.Repository
		target.linkPrefix = "https://github.com/" + raw.Repository + "/pull/"
		return target, valid
	}
	selected, err := integrationpackage.ParseGitLabResourceScope(boundary)
	if err != nil || raw.Project == "" || raw.ProjectID < 1 || raw.ProjectID > 9007199254740991 {
		return target, false
	}
	server, err := url.Parse(boundary["base_url"])
	if err != nil || server.Scheme != "https" || server.Hostname() == "" || server.User != nil || server.RawQuery != "" || server.ForceQuery || server.Fragment != "" {
		return target, false
	}
	target.repository, err = selected.SelectProject(raw.Project)
	target.linkPrefix = strings.TrimSuffix(server.String(), "/") + "/" + raw.Project + "/-/merge_requests/"
	return target, err == nil
}

// workflowGitEffectSlot separates push from propose by operation under one published result key.
// workflowGitEffectSlot разделяет публикацию ветки и предложение по операции внутри одного ключа результата.
func workflowGitEffectSlot(profile string, step entity.WorkflowStep, operation string, scope, input []byte) (string, error) {
	if profile == workflowservice.GitHubPDLCV1 || !workflowservice.ValidRequirementsForProfile(profile, step.ResultRequirements, step.DependsOn) {
		return "", errs.ErrForbidden
	}
	target, ok := workflowGitPins(step, operation, scope, input)
	if !ok {
		return "", errs.ErrForbidden
	}
	key := ""
	for _, requirement := range step.ResultRequirements {
		if requirement.Kind == "PULL_REQUEST" && requirement.Repository == target.repository {
			if key != "" {
				return "", errs.ErrConflict
			}
			key = requirement.Key
		}
	}
	if key == "" {
		return "", errs.ErrForbidden
	}
	return key, nil
}

// acceptWorkflowGitProposal binds the exact receipt bytes to the declared repository, provider,
// head and canonical number. A GitLab target marker prevents its use in a GitHub operation.
// acceptWorkflowGitProposal связывает точные байты квитанции с репозиторием, провайдером,
// вершиной и номером. Метка GitLab исключает использование результата в операциях GitHub.
func acceptWorkflowGitProposal(step entity.WorkflowStep, requirement entity.WorkflowResultRequirement, declaration entity.WorkflowDeclaredResult, proof workflowIntegrationResult) (entity.WorkflowAcceptedResult, string) {
	var result entity.WorkflowAcceptedResult
	target, ok := workflowGitPins(step, proof.Operation, proof.Scope, proof.Input)
	if !ok || requirement.Kind != "PULL_REQUEST" || target.repository != requirement.Repository || !strings.HasSuffix(proof.Operation, ".propose") {
		return result, workflowReceiptScopeMismatch
	}
	if workflowResultSHA([]byte(proof.Summary)) != proof.Digest {
		return result, workflowReceiptInvalid
	}
	fields := []string{"number", "head_sha", "url"}
	_, valid := workflowResultObject([]byte(proof.Summary), fields, fields)
	var output struct {
		Number int64  `json:"number"`
		Head   string `json:"head_sha"`
		URL    string `json:"url"`
	}
	if !valid || json.Unmarshal([]byte(proof.Summary), &output) != nil || output.Number < 1 || output.Number > 9007199254740991 || output.Head != target.head {
		return result, workflowPullRequestRequired
	}
	number := strconv.FormatInt(output.Number, 10)
	if proof.ProviderRef != target.provider+"-proposal:"+number || output.URL != target.linkPrefix+number {
		return result, workflowPullRequestRequired
	}
	result = entity.WorkflowAcceptedResult{Key: requirement.Key, Kind: requirement.Kind, Repository: target.repository, ReceiptRef: declaration.ReceiptRef, Digest: proof.Digest, HeadSHA: output.Head, Number: output.Number}
	if target.provider == "gitlab" {
		result.TargetRef = proof.ProviderRef
	}
	return result, ""
}
