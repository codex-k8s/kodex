package platform

import (
	"strings"
	"testing"

	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestWorkflowGitProposalProof rejects mixed providers, stale heads and malformed proof bytes,
// including a real-looking URL that does not match the repository pinned in the invocation.
// TestWorkflowGitProposalProof отклоняет смешение провайдеров, устаревшие вершины и неверные
// байты квитанции, включая правдоподобный адрес другого репозитория.
func TestWorkflowGitProposalProof(t *testing.T) {
	for _, provider := range []string{"github", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			op, repo := provider+".git.propose", "team/project"
			head := strings.Repeat("b", 40)
			input := map[string]any{"branch": "kodex/edit", "base_branch": "main", "base_sha": strings.Repeat("a", 40), "head_sha": head, "title": "Edit", "body": "Details"}
			boundary := map[string]string{"scope_kind": "ALL_ACCESSIBLE"}
			link := "https://github.com/team/project/pull/14"
			if provider == "github" {
				input["repository_full_name"], input["repository_id"] = repo, 14
			} else {
				input["project_path"], input["project_id"] = repo, 14
				boundary = map[string]string{"base_url": "https://git.example.test", "scope_kind": "GROUP", "group_path": "team", "include_subgroups": "false"}
				link = "https://git.example.test/team/project/-/merge_requests/14"
			}
			declaration := entity.WorkflowDeclaredResult{Key: "pr", ReceiptRef: "receipt"}
			req := entity.WorkflowResultRequirement{Key: "pr", Kind: "PULL_REQUEST", Repository: repo}
			step := entity.WorkflowStep{RequiredCapabilityKeys: []string{op}, ResultRequirements: []entity.WorkflowResultRequirement{req}}
			summary := asJSON(map[string]any{"number": 14, "head_sha": head, "url": link})
			proof := workflowIntegrationResult{Operation: op, Input: asJSON(input), Scope: asJSON(boundary), Summary: string(summary), Digest: workflowResultSHA(summary), ProviderRef: provider + "-proposal:14"}
			if key, err := workflowEffectSlot(step, nil, op, proof.Scope, proof.Input); err != nil || key != req.Key {
				t.Fatal("git operation not published", err)
			}
			accepted, why := acceptWorkflowGitProposal(step, req, declaration, proof)
			if why != "" || accepted.HeadSHA != head || accepted.Number != 14 || accepted.ReceiptRef != declaration.ReceiptRef {
				t.Fatal("valid receipt rejected", why)
			}
			deps := []workflowResultDependency{{StepKey: "author", SourceNodeID: "author-id", Receipt: entity.WorkflowAttemptResult{Accepted: true, Attempt: 1, Results: []entity.WorkflowAcceptedResult{accepted}}}}
			if _, found := workflowEvidenceSubject(deps, "author"); found != (provider == "github") {
				t.Fatal("provider mix in GitHub evidence")
			}
			merge := entity.WorkflowStep{DependsOn: []string{"author"}, ResultRequirements: []entity.WorkflowResultRequirement{{Key: "merge", Kind: "INTEGRATION_RECEIPT", Operation: "github.pull_request.merge", Repository: repo, SubjectStepKey: "author"}}}
			_, err := workflowEffectSlot(merge, deps, "github.pull_request.merge", []byte(`{"owner":"team","repository":"project"}`), asJSON(map[string]any{"pull_request_number": 14, "sha": head}))
			if (err == nil) != (provider == "github") {
				t.Fatal("provider mix in GitHub merge")
			}
			for _, keys := range [][]string{nil, {"github.git.propose", "gitlab.git.propose"}, {provider + ".git.push"}} {
				invalid := step
				invalid.RequiredCapabilityKeys = keys
				if _, err := workflowEffectSlot(invalid, nil, op, proof.Scope, proof.Input); err == nil {
					t.Fatal("operation accepted without exact keys")
				}
			}
			if _, err := workflowEffectSlotForProfile(workflowservice.GitHubPDLCV1, step, nil, op, proof.Scope, proof.Input); err == nil {
				t.Fatal("proposal replaced ready evidence")
			}
			for _, corrupt := range []func(*workflowIntegrationResult){
				func(p *workflowIntegrationResult) { p.Digest = strings.Repeat("0", 64) },
				func(p *workflowIntegrationResult) { p.ProviderRef = provider + "-proposal:15" },
				func(p *workflowIntegrationResult) { p.Scope = []byte(`{"scope_kind":"UNKNOWN"}`) },
				func(p *workflowIntegrationResult) {
					p.Input = []byte(strings.Replace(string(p.Input), "kodex/edit", "main", 1))
				},
				func(p *workflowIntegrationResult) {
					p.Input = []byte(strings.Replace(string(p.Input), "team/project", "team/other", 1))
				},
				func(p *workflowIntegrationResult) {
					p.Input = []byte(strings.Replace(string(p.Input), head, strings.Repeat("c", 40), 1))
				},
				func(p *workflowIntegrationResult) {
					p.Summary = strings.Replace(p.Summary, "team/project", "team/other", 1)
					p.Digest = workflowResultSHA([]byte(p.Summary))
				},
				func(p *workflowIntegrationResult) {
					p.Summary = `{"number":14,` + p.Summary[1:]
					p.Digest = workflowResultSHA([]byte(p.Summary))
				},
			} {
				invalid := proof
				corrupt(&invalid)
				if _, why := acceptWorkflowGitProposal(step, req, declaration, invalid); why == "" {
					t.Fatal("invalid receipt accepted")
				}
			}
		})
	}
}
