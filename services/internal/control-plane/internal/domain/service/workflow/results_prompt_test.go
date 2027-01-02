package workflow

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestFinalPromptPDLCFileAndCommentUsesClosedParser checks that an employee receives all three
// native file selectors and that the real result parser accepts only substituted receipt locators.
// TestFinalPromptPDLCFileAndCommentUsesClosedParser проверяет передачу сотруднику трёх native
// file selectors и допуск настоящим parser только после подстановки реальных receipt locators.
func TestFinalPromptPDLCFileAndCommentUsesClosedParser(t *testing.T) {
	requirements := pdlcAuthorRequirements()
	prompt, err := ResultDeclarationPromptForProfile(requirements, GitHubPDLCV1)
	if err != nil {
		t.Fatal("PDLC employee result contract unavailable", err)
	}
	example := finalPromptExample(t, prompt)
	if _, err := DecodeDeclarationForProfile(example, requirements, GitHubPDLCV1); err == nil {
		t.Fatal("employee placeholder accepted as native file evidence")
	}
	var declaration entity.WorkflowResultDeclaration
	if json.Unmarshal([]byte(example), &declaration) != nil {
		t.Fatal("PDLC employee example is not JSON")
	}
	declaration.Results[0].ReceiptRef = "erc_file_write000"
	declaration.Results[0].HeadReceiptRef = "erc_file_head0000"
	declaration.Results[0].ContentReceiptRef = "erc_file_content0"
	declaration.Results[2].ReceiptRef = "erc_pr_comment00"
	raw, err := json.Marshal(declaration)
	if err != nil {
		t.Fatal("encode substituted PDLC employee declaration")
	}
	if _, err := DecodeDeclarationForProfile(string(raw), requirements, GitHubPDLCV1); err != nil {
		t.Fatal("employee PDLC declaration rejected by actual parser", err)
	}
	for _, required := range []string{GitHubPDLCV1, "headReceiptRef", "contentReceiptRef", "github.pull_request.read", "github.repository.content.read", "source_digest", "PR_COMMENT", "github.pull_request.comment.create"} {
		if !strings.Contains(prompt, required) {
			t.Fatal("employee PDLC instructions lost native evidence contract", required)
		}
	}
	for _, profile := range []string{"", GitHubReviewQAV1, "GITHUB_PDLC_V2"} {
		if _, err := ResultDeclarationPromptForProfile(requirements, profile); err == nil {
			t.Fatal("historical or unknown profile acquired PDLC employee instructions")
		}
	}
}

// finalPromptExample extracts the single final JSON example consumed by the model, rather than
// rebuilding a test-only declaration which might silently diverge from the actual instructions.
// finalPromptExample извлекает единственный финальный JSON-пример, доступный модели, вместо
// создания отдельной тестовой декларации, которая могла бы расходиться с инструкциями.
func finalPromptExample(t *testing.T, prompt string) string {
	t.Helper()
	var examples []string
	for _, line := range strings.Split(prompt, "\n") {
		if !json.Valid([]byte(line)) {
			t.Fatal("result contract contains hidden instructions")
		}
		if strings.HasPrefix(line, `{"schema":"kodex.workflow-result.v1"`) {
			examples = append(examples, line)
		}
	}
	if len(examples) != 1 {
		t.Fatal("one final declaration example required")
	}
	return examples[0]
}

// TestFinalPromptArtifactExamplesUseClosedParser proves both published artifact selector forms
// pass the production parser while the observed extra requirement fields still fail closed.
// TestFinalPromptArtifactExamplesUseClosedParser проверяет обе формы файлового селектора тем же
// parser, сохраняя отказ для лишних полей требований из наблюдавшегося неуспешного ответа.
func TestFinalPromptArtifactExamplesUseClosedParser(t *testing.T) {
	requirements := []entity.WorkflowResultRequirement{{Key: "analysis_file", Kind: "ARTIFACT", FileName: "release-scope.md", MediaType: "text/markdown"}}
	prompt, err := ResultDeclarationPrompt(requirements)
	if err != nil {
		t.Fatal(err)
	}
	example := finalPromptExample(t, prompt)
	if _, err := DecodeDeclaration(example, requirements); err != nil {
		t.Fatal("published current-completion example rejected")
	}
	captured := strings.Replace(example, `{"kind":"CURRENT_COMPLETION"}`, `{"kind":"CAPTURED_ARTIFACT","artifactRef":"art_fixture12345","revision":7,"digest":"sha256:`+strings.Repeat("a", 64)+`"}`, 1)
	if _, err := DecodeDeclaration(captured, requirements); err != nil {
		t.Fatal("catalog-substituted captured-artifact example rejected")
	}
	observed := strings.Replace(captured, `"key":"analysis_file"`, `"key":"analysis_file","kind":"ARTIFACT","fileName":"release-scope.md","mediaType":"text/markdown"`, 1)
	if _, err := DecodeDeclaration(observed, requirements); err == nil {
		t.Fatal("observed extra requirement fields became accepted")
	}
	for _, required := range []string{"CURRENT_COMPLETION", "CAPTURED_ARTIFACT", "RUN_RESULT", "integer", "additionalProperties"} {
		if !strings.Contains(prompt, required) {
			t.Fatal("closed artifact instructions missing")
		}
	}
}

// TestFinalPromptExternalSelectorsAreNotEvidence keeps placeholders structurally distinct from
// usable receipts or commits; only explicit fixture substitutions satisfy the closed parser.
// TestFinalPromptExternalSelectorsAreNotEvidence отличает обозначения от допустимых receipts
// и коммитов; только явная подстановка тестовых данных удовлетворяет закрытому parser.
func TestFinalPromptExternalSelectorsAreNotEvidence(t *testing.T) {
	for _, kind := range []string{"PULL_REQUEST", "INTEGRATION_RECEIPT", "DEPLOYMENT", "REVIEW", "QA"} {
		t.Run(kind, func(t *testing.T) {
			requirements := []entity.WorkflowResultRequirement{{Key: "proof", Kind: kind}}
			prompt, err := ResultDeclarationPrompt(requirements)
			if err != nil {
				t.Fatal(err)
			}
			example := finalPromptExample(t, prompt)
			if _, err := DecodeDeclaration(example, requirements); err == nil {
				t.Fatal("placeholder accepted as evidence selector")
			}
			var declaration entity.WorkflowResultDeclaration
			if json.Unmarshal([]byte(example), &declaration) != nil {
				t.Fatal("invalid example JSON")
			}
			result := &declaration.Results[0]
			if kind == "REVIEW" || kind == "QA" {
				result.HeadSHA, result.Verdict = strings.Repeat("a", 40), "CHANGES_REQUIRED"
			} else {
				result.ReceiptRef = "erc_fixture12345"
			}
			encoded, err := json.Marshal(declaration)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeDeclaration(string(encoded), requirements); err != nil {
				t.Fatal("fixture-substituted external selector rejected")
			}
		})
	}
}

// TestFinalPromptRejectsAmbiguousRequirements prevents malformed published selector sets from
// producing instructions that suggest duplicate, unknown or caller-injected result fields.
// TestFinalPromptRejectsAmbiguousRequirements запрещает выдавать инструкции по повреждённому
// набору ключей с повторениями, неизвестными типами либо внедрёнными полями.
func TestFinalPromptRejectsAmbiguousRequirements(t *testing.T) {
	for _, requirements := range [][]entity.WorkflowResultRequirement{
		nil,
		{{Key: "proof", Kind: "UNKNOWN"}},
		{{Key: `proof"}`, Kind: "ARTIFACT"}},
		{{Key: "proof", Kind: "ARTIFACT"}, {Key: "proof", Kind: "QA"}},
		make([]entity.WorkflowResultRequirement, 5),
	} {
		if prompt, err := ResultDeclarationPrompt(requirements); err == nil || prompt != "" {
			t.Fatal("malformed requirements produced final instructions")
		}
	}
}

// TestReviewPromptArtifactSourceRoundTrip feeds the advertised fields into the real parser
// and keeps catalog metadata outside the selector even when the reviewer requests changes.
// TestReviewPromptArtifactSourceRoundTrip подставляет опубликованные поля в настоящий декодер
// и проверяет, что сведения о каталоге остаются вне ссылки даже при возврате на доработку.
func TestReviewPromptArtifactSourceRoundTrip(t *testing.T) {
	requirements := []entity.WorkflowResultRequirement{
		{Key: "check", Kind: "ARTIFACT_REVIEW", SubjectStepKey: "author", SubjectResultKey: "balance"},
		{Key: "summary", Kind: "ARTIFACT", FileName: "review.md", MediaType: "text/markdown"},
	}
	for _, profile := range []string{"", GitHubReviewQAV1, GitHubPDLCV1} {
		prompt, err := ResultDeclarationPromptForProfile(requirements, profile)
		if err != nil {
			t.Fatal(err)
		}
		line, _, _ := strings.Cut(prompt, "\n")
		var metadata struct {
			Source map[string]any `json:"CAPTURED_ARTIFACT"`
		}
		if json.Unmarshal([]byte(line), &metadata) != nil || len(metadata.Source) != 4 {
			t.Fatalf("profile %q: expected exactly four source fields", profile)
		}
		source := metadata.Source
		if source["kind"] != "CAPTURED_ARTIFACT" || source["artifactRef"] != "string" || source["revision"] != "integer" || source["digest"] != "sha256:[0-9a-f]{64}" {
			t.Fatalf("profile %q: invalid captured artifact shape", profile)
		}
		source["artifactRef"], source["revision"], source["digest"] = "art_fixture12345", 1, "sha256:"+strings.Repeat("a", 64)
		for _, verdict := range []string{"CHANGES_REQUIRED", "PASS"} {
			raw, err := json.Marshal(source)
			if err != nil {
				t.Fatal(err)
			}
			value := `{"schema":"kodex.workflow-result.v1","results":[{"key":"check","source":` + string(raw) + `,"verdict":"` + verdict + `"},{"key":"summary","source":{"kind":"CURRENT_COMPLETION"}}]}`
			if _, err := DecodeDeclarationForProfile(value, requirements, profile); err != nil {
				t.Fatalf("profile %q: advertised source rejected: %v", profile, err)
			}
			withCatalog := strings.Replace(value, `"artifactRef":`, `"catalog":"RUN_RESULT","artifactRef":`, 1)
			if _, err := DecodeDeclarationForProfile(withCatalog, requirements, profile); err == nil {
				t.Fatal("catalog metadata admitted inside closed artifact source")
			}
		}
	}
}
