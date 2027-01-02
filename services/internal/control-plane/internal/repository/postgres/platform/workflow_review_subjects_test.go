package platform

import (
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestWorkflowReviewSubjectPublication keeps a post-merge review readable and rejects a new
// validation or publication before any participant query can run. No database or grants are used.
// TestWorkflowReviewSubjectPublication сохраняет чтение рецензии после слияния и отклоняет новую
// проверку или публикацию до обращения к участникам. База и полномочия для теста не нужны.
func TestWorkflowReviewSubjectPublication(t *testing.T) {
	version := validWorkflowFixture()
	version.ExecutionMode = workflowservice.ServerDAGV1
	version.ReworkPolicy = workflowservice.OwnerApprovedUpstreamV1
	const repository = "codex-k8s/test-repo"
	version.Steps[0].ResultRequirements = []entity.WorkflowResultRequirement{{Key: "pr", Kind: "PULL_REQUEST", Repository: repository}}
	merge := version.Steps[0]
	merge.Key, merge.Position, merge.AgentRef = "merge", 2, "agt_merge"
	merge.DependsOn = []string{"step-001"}
	merge.ResultRequirements = []entity.WorkflowResultRequirement{{Key: "merged", Kind: "INTEGRATION_RECEIPT", Operation: "github.pull_request.merge", Repository: repository, SubjectStepKey: "step-001"}}
	review := version.Steps[1]
	review.Position, review.DependsOn = 3, []string{"merge"}
	review.ResultRequirements = []entity.WorkflowResultRequirement{{Key: "verdict", Kind: "REVIEW", SubjectStepKey: "merge"}}
	version.Steps = []entity.WorkflowStep{version.Steps[0], merge, review}
	if !validWorkflowVersion(version) {
		t.Fatal("historical version became unreadable")
	}
	if workflowLaunchInvalidField(version) != workflowInvalidInvariants {
		t.Fatal("unrepairable published workflow can still launch")
	}
	if err := (&Repository{}).checkWorkflowParticipants(t.Context(), nil, "tenant", "project", version); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("post-merge review reached the publication boundary")
	}
}

// TestWorkflowMultiplePullRequestSubject keeps older definitions readable but rejects the
// publication and launch of reviews with no unique accepted PR. It never writes to the database.
// TestWorkflowMultiplePullRequestSubject сохраняет чтение истории и запрещает публикацию
// и запуск рецензий без однозначного PR. Тест не меняет базу.
func TestWorkflowMultiplePullRequestSubject(t *testing.T) {
	for _, kind := range []string{"REVIEW", "QA"} {
		t.Run(kind, func(t *testing.T) {
			version := validWorkflowFixture()
			version.ExecutionMode = workflowservice.ServerDAGV1
			version.ReworkPolicy = workflowservice.OwnerApprovedUpstreamV1
			version.Steps[0].ResultRequirements = []entity.WorkflowResultRequirement{
				{Key: "first", Kind: "PULL_REQUEST", Repository: "codex-k8s/test-repo"},
				{Key: "second", Kind: "PULL_REQUEST", Repository: "codex-k8s/other"},
			}
			version.Steps[1].DependsOn = []string{"step-001"}
			version.Steps[1].ResultRequirements = []entity.WorkflowResultRequirement{
				{Key: "verdict", Kind: kind, SubjectStepKey: "step-001"},
			}
			if !validWorkflowVersion(version) || workflowLaunchInvalidField(version) != workflowInvalidInvariants {
				t.Fatal("expected historical read only for an ambiguous review subject")
			}
			if err := (&Repository{}).checkWorkflowParticipants(t.Context(), nil, "tenant", "project", version); !errors.Is(err, errs.ErrInvalid) {
				t.Fatal("ambiguous subject reached participant lookup")
			}
		})
	}
}
