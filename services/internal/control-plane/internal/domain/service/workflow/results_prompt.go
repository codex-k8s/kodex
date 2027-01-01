package workflow

import (
	"encoding/json"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// ResultDeclarationPrompt renders the closed final-result shape for published result keys.
// It supplies no evidence or permissions: external selectors are deliberately invalid placeholders,
// while CURRENT_COMPLETION still requires owner-verified files from the current completion.
// ResultDeclarationPrompt показывает закрытую форму финального ответа для опубликованных ключей.
// Подсказка не выдаёт доказательств или полномочий: внешние ссылки намеренно заменены невалидными
// обозначениями, а CURRENT_COMPLETION требует проверки владельцем файлов текущего завершения.
func ResultDeclarationPrompt(requirements []entity.WorkflowResultRequirement) (string, error) {
	return ResultDeclarationPromptForProfile(requirements, "")
}

// ResultDeclarationPromptForProfile discloses the exact opted-in receipt/report contract without
// creating evidence or authorizing GitHub approval; historical receipt shapes remain unchanged.
// ResultDeclarationPromptForProfile показывает точный выбранный receipt/report контракт без
// создания evidence либо GitHub approval; прежние формы receipt остаются неизменными.
func ResultDeclarationPromptForProfile(requirements []entity.WorkflowResultRequirement, profile string) (string, error) {
	if profile != "" && !NativeReviewEvidence(profile) {
		return "", ErrResultInvalid
	}
	if len(requirements) < 1 || len(requirements) > 4 {
		return "", ErrResultInvalid
	}
	declaration := entity.WorkflowResultDeclaration{Schema: "kodex.workflow-result.v1"}
	seen := make(map[string]bool, len(requirements))
	for _, requirement := range requirements {
		if !resultKey.MatchString(requirement.Key) || seen[requirement.Key] {
			return "", ErrResultInvalid
		}
		seen[requirement.Key] = true
		result := entity.WorkflowDeclaredResult{Key: requirement.Key}
		switch requirement.Kind {
		case "ARTIFACT":
			result.Source = &entity.WorkflowArtifactSource{Kind: "CURRENT_COMPLETION"}
		case "PULL_REQUEST", "INTEGRATION_RECEIPT", "DEPLOYMENT":
			result.ReceiptRef = "<receiptRef из результата разрешённой интеграции>"
		case "REPOSITORY_FILE":
			if profile != GitHubPDLCV1 {
				return "", ErrResultInvalid
			}
			result.ReceiptRef = "<receiptRef успешной native записи файла>"
			result.HeadReceiptRef = "<receiptRef чтения PR после записи файла>"
			result.ContentReceiptRef = "<receiptRef чтения файла по SHA из этого PR>"
		case "PR_COMMENT":
			if profile != GitHubPDLCV1 {
				return "", ErrResultInvalid
			}
			result.ReceiptRef = "<receiptRef успешного native комментария назначенного PR>"
		case "ARTIFACT_REVIEW":
			result.Source = &entity.WorkflowArtifactSource{Kind: "CAPTURED_ARTIFACT", ArtifactRef: "<artifactRef принятого subject/result>", Revision: 1, Digest: "sha256:<64 строчные шестнадцатеричные цифры принятой ревизии>"}
			result.Verdict = "<PASS или CHANGES_REQUIRED по фактической проверке>"
		case "REVIEW", "QA":
			result.HeadSHA = "<точный headSha принятого результата предшественника>"
			result.Verdict = "<PASS или CHANGES_REQUIRED по фактической проверке>"
			if NativeReviewEvidence(profile) && requirement.Kind == "REVIEW" {
				result.ReceiptRef = "<receiptRef native COMMENT на exact accepted PR/head>"
			}
		default:
			return "", ErrResultInvalid
		}
		declaration.Results = append(declaration.Results, result)
	}
	example, err := json.Marshal(declaration)
	if err != nil {
		return "", ErrResultInvalid
	}
	contract := map[string]any{
		"profile": profile, "format": "application/json", "additionalProperties": false,
		"sourceLookup":      map[string]any{"catalog": "RUN_RESULT", "readOnly": true},
		"finalResponse":     map[string]any{"schema": declaration.Schema, "type": "object", "count": 1},
		"CAPTURED_ARTIFACT": map[string]string{"kind": "CAPTURED_ARTIFACT", "artifactRef": "string", "revision": "integer", "digest": "sha256:[0-9a-f]{64}"},
	}
	if profile == GitHubPDLCV1 {
		contract["REPOSITORY_FILE"] = map[string]string{"headReceiptRef": "github.pull_request.read", "contentReceiptRef": "github.repository.content.read", "contentHash": "source_digest"}
		contract["PR_COMMENT"] = "github.pull_request.comment.create"
	}
	if NativeReviewEvidence(profile) {
		for _, requirement := range requirements {
			if requirement.Kind == "QA" {
				contract["QA"] = map[string]any{
					"schema": "kodex.workflow-qa-report.v1", "maxBytes": 32768,
					"required": []string{"schema", "repository", "pullRequestNumber", "headSha", "verdict", "tests", "findings"},
					"tests":    map[string]string{"name": "string(160)", "command": "string(2048)", "exitCode": "integer(0..255)", "log": "CAPTURED_ARTIFACT"},
					"findings": map[string]string{"key": "string", "summary": "string(2000)"},
					"issue":    map[string]string{"title": "string(256)", "body": "string(8192)", "when": "CHANGES_REQUIRED"},
				}
			}
		}
	}
	metadata, err := json.Marshal(contract)
	if err != nil {
		return "", ErrResultInvalid
	}
	return string(metadata) + "\n" + string(example), nil
}
