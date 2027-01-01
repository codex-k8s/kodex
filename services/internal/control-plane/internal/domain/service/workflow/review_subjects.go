package workflow

import "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"

// ValidUpstreamReviewSubjects checks a structurally valid draft before validation and publication.
// Each Git review must lead to one PR producer without crossing a merge or deployment. Previously
// published snapshots remain readable even when they could not be published under this rule.
// ValidUpstreamReviewSubjects проверяет структурно корректный черновик перед проверкой и публикацией.
// Каждая проверка Git должна вести к одному автору PR без перехода через слияние или выкладку.
// Ранее опубликованные снимки остаются читаемыми, даже если новая публикация уже недопустима.
func ValidUpstreamReviewSubjects(version entity.WorkflowVersion) bool {
	if version.ReworkPolicy != OwnerApprovedUpstreamV1 {
		return true
	}
	authors := make(map[string]string, len(version.Steps))
	for _, step := range version.Steps {
		var author string
		var irreversible, hasPR, ambiguous bool
		for _, result := range step.ResultRequirements {
			switch result.Kind {
			case "INTEGRATION_RECEIPT", "DEPLOYMENT":
				irreversible = true
			case "PULL_REQUEST":
				hasPR = true
			case "REVIEW", "QA":
				source := authors[result.SubjectStepKey]
				if source == "" {
					return false
				}
				ambiguous = ambiguous || author != "" && author != source
				author = source
			}
		}
		// A step can check several independent PRs. Only its reuse as a subject requires one author.
		// Шаг может проверять несколько независимых PR. Единый автор нужен при ссылке на этот шаг.
		if !irreversible {
			if hasPR {
				authors[step.Key] = step.Key
			} else if !ambiguous && author != "" {
				authors[step.Key] = author
			}
		}
	}
	return true
}
