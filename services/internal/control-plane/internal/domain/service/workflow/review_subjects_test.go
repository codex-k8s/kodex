package workflow

import (
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestUpstreamReviewSubjects separates the new publication rule from historical shape validation
// and keeps explicit references to the original PR valid alongside an irreversible dependency.
// TestUpstreamReviewSubjects отделяет новое правило публикации от проверки формы истории
// и сохраняет прямую ссылку на исходный PR рядом с зависимостью от необратимого действия.
func TestUpstreamReviewSubjects(t *testing.T) {
	for _, kind := range []string{"REVIEW", "QA"} {
		for _, effect := range []entity.WorkflowResultRequirement{
			{Key: "merge", Kind: "INTEGRATION_RECEIPT", Operation: "github.pull_request.merge", Repository: "codex-k8s/test-repo", SubjectStepKey: "developer"},
			{Key: "deploy", Kind: "DEPLOYMENT", Operation: "ssh.compose.deploy", TargetRef: "ssh_test", Repository: "codex-k8s/test-repo", SubjectStepKey: "developer"},
		} {
			t.Run(kind+"/"+effect.Kind, func(t *testing.T) {
				version := serverVersionFixture()
				review := version.Steps[1]
				review.DependsOn = []string{"developer", "effect"}
				review.ResultRequirements[0] = entity.WorkflowResultRequirement{Key: "decision", Kind: kind, SubjectStepKey: "effect"}
				version.Steps[1] = entity.WorkflowStep{Key: "effect", AgentRef: "agt_effect", DependsOn: []string{"developer"}, ResultRequirements: []entity.WorkflowResultRequirement{effect}}
				version.Steps = append(version.Steps, review)
				if !ValidServerVersion(version) || !ValidUpstreamReviewSubjects(version) {
					t.Fatal("legacy policy changed")
				}
				version.ReworkPolicy = OwnerApprovedUpstreamV1
				if !ValidServerVersion(version) || ValidUpstreamReviewSubjects(version) {
					t.Fatal("historical read or publication boundary changed")
				}
				version.Steps[1].ResultRequirements = append(version.Steps[1].ResultRequirements, version.Steps[0].ResultRequirements[0])
				if !ValidServerVersion(version) || ValidUpstreamReviewSubjects(version) {
					t.Fatal("an additional PR masked the irreversible result")
				}
				version.Steps[2].ResultRequirements[0].SubjectStepKey = "developer"
				if !ValidServerVersion(version) || !ValidUpstreamReviewSubjects(version) {
					t.Fatal("valid independent reference rejected")
				}
			})
		}
	}
}

// TestUpstreamReviewChain checks that only a single recoverable author can be inherited through
// review steps. Multiple separate subjects of the last step are still independently repairable.
// TestUpstreamReviewChain проверяет, что по цепочке рецензий наследуется только один автор.
// Несколько разных предметов последнего этапа по-прежнему можно дорабатывать независимо.
func TestUpstreamReviewChain(t *testing.T) {
	version := serverVersionFixture()
	version.ReworkPolicy = OwnerApprovedUpstreamV1
	other := version.Steps[0]
	other.Key = "other"
	check := entity.WorkflowStep{Key: "check", AgentRef: "agt_checker", DependsOn: []string{"reviewer"}, ResultRequirements: []entity.WorkflowResultRequirement{{Key: "qa", Kind: "QA", SubjectStepKey: "reviewer"}}}
	version.Steps = []entity.WorkflowStep{version.Steps[0], other, version.Steps[1], check}
	if !ValidServerVersion(version) || !ValidUpstreamReviewSubjects(version) {
		t.Fatal("review chain to a single PR rejected")
	}
	version.Steps[2].DependsOn = append(version.Steps[2].DependsOn, "other")
	version.Steps[2].ResultRequirements = append(version.Steps[2].ResultRequirements, entity.WorkflowResultRequirement{Key: "second", Kind: "REVIEW", SubjectStepKey: "other"})
	if !ValidServerVersion(version) || ValidUpstreamReviewSubjects(version) {
		t.Fatal("ambiguous chain accepted")
	}
	version.Steps = version.Steps[:3]
	if !ValidServerVersion(version) || !ValidUpstreamReviewSubjects(version) {
		t.Fatal("independent subjects rejected")
	}
}

// TestUpstreamReviewIdentities checks that a subject must identify a single PR. Native evidence
// filters out reviews before matching the direct PR; the default contract compares all identities.
// TestUpstreamReviewIdentities проверяет однозначность предмета. Профиль доказательств выбирает
// прямой PR отдельно от отзывов, а базовый договор сравнивает все идентификаторы.
func TestUpstreamReviewIdentities(t *testing.T) {
	for _, kind := range []string{"REVIEW", "QA"} {
		t.Run(kind, func(t *testing.T) {
			version := serverVersionFixture()
			version.ReworkPolicy = OwnerApprovedUpstreamV1
			version.Steps[1].ResultRequirements[0].Kind = kind
			other := entity.WorkflowResultRequirement{Key: "another", Kind: "PULL_REQUEST", Repository: "codex-k8s/other"}
			version.Steps[0].ResultRequirements = append(version.Steps[0].ResultRequirements, other)
			if !ValidServerVersion(version) || ValidUpstreamReviewSubjects(version) {
				t.Fatal("two pull requests became one review subject")
			}
			version.Steps = version.Steps[:1]
			if !ValidUpstreamReviewSubjects(version) {
				t.Fatal("independent pull requests rejected")
			}
		})
	}
	version := serverVersionFixture()
	version.ReworkPolicy = OwnerApprovedUpstreamV1
	version.Steps[1].ResultRequirements = append(version.Steps[1].ResultRequirements, version.Steps[0].ResultRequirements[0])
	version.Steps = append(version.Steps, entity.WorkflowStep{Key: "next", AgentRef: "agt_next", DependsOn: []string{"reviewer"}, ResultRequirements: []entity.WorkflowResultRequirement{{Key: "decision", Kind: "REVIEW", SubjectStepKey: "reviewer"}}})
	if !ValidServerVersion(version) || ValidUpstreamReviewSubjects(version) {
		t.Fatal("an unrelated review masked a second PR identity")
	}
	version.ResultEvidenceProfile = GitHubReviewQAV1
	if !ValidUpstreamReviewSubjects(version) {
		t.Fatal("the single direct PR lost its native evidence subject")
	}
}
