package platform

import (
	"reflect"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// reworkMixedResult follows the approved repair of a rejected document attached to an already
// published PR. The author must reuse the original PR receipt. Only the new business review may
// issue a second COMMENT, and its own technical continuation must rejoin that exact comment.
// reworkMixedResult проверяет согласованное исправление отклонённого документа при опубликованном
// PR. Автор обязан использовать прежнюю квитанцию PR. Только новая проверка вправе написать ещё
// один COMMENT. Техническое продолжение этой проверки должно получить именно его квитанцию.
func (fixture *workflowEvidenceNativeFixture) reworkMixedResult(author, review map[string]any, original entity.Artifact, prInput map[string]any, prReceipt, head string) {
	f := fixture.f
	t := f.t
	t.Helper()
	denied := fixture.history(review)
	if len(denied) != 1 || denied[0].Accepted || denied[0].Reason != workflowChangesRequired || len(denied[0].ReviewEvidence) != 2 {
		t.Fatal("mixed rework lost original review")
	}
	manager := fixture.claim(f.managerRef)
	fixture.complete(manager, "Вернуть автору спецификацию. Затем проверить исправленный документ и тот же PR.")
	gate := f.recoveryGate(f.read())
	plan := gate.ReworkPlan
	if plan == nil || plan.SourceStepKey != "check" || plan.SourceAttempt != 1 || len(plan.Authors) != 1 || plan.Authors[0].StepKey != "author" || len(plan.Rechecks) != 1 || plan.Rechecks[0].StepKey != "check" || plan.Authors[0].PreviousAttempt != 1 || plan.Authors[0].NextAttempt != 2 || plan.Rechecks[0].PreviousAttempt != 1 || plan.Rechecks[0].NextAttempt != 2 {
		t.Fatal("mixed rework lost published author and reviewer")
	}
	approval := command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE", Comment: "Исправить текст и повторить проверку."}
	for range 2 {
		f.execute(command.ResolveOwnerGate, "approve-rework", &gate.Version, approval)
	}
	second := fixture.claim(f.agents["author"])
	if stringMap(second, "runRef") == stringMap(author, "runRef") {
		t.Fatal("rework did not start a fresh author")
	}
	previous, err := fixture.resolve(second, fixture.key("read-pr"), "github.pull_request.create", prInput)
	if err != nil || stringMap(previous, "receiptRef") != prReceipt {
		t.Fatal("unchanged PR receipt lost during rework", completionOutcomeClass(err))
	}
	if work, e := f.service.ClaimIntegrationInvocations(f.ctx, fixture.gateway, "mixed-pr-no-duplicate", 1); e != nil || len(work) != 0 {
		t.Fatal("PR reissued during document rework")
	}
	declaration := evidenceDeclaration(entity.WorkflowDeclaredResult{Key: "pr", ReceiptRef: prReceipt}, entity.WorkflowDeclaredResult{Key: "spec", Source: &entity.WorkflowArtifactSource{Kind: "CURRENT_COMPLETION"}})
	revised := fixture.captured(fixture.complete(second, declaration, workflowCaptureProgressArtifact("spec.md", []byte("Исправленный вариант спецификации."))))
	if revised.Ref == original.Ref || revised.Digest == original.Digest {
		t.Fatal("fresh captured document missing")
	}
	recheck := fixture.claim(f.agents["check"])
	if stringMap(recheck, "runRef") == stringMap(review, "runRef") {
		t.Fatal("rework reused rejected reviewer run")
	}
	input := map[string]any{"pull_request_number": 7, "sha": head, "event": "COMMENT", "body": "Checked revised document"}
	invocation, err := fixture.resolve(recheck, fixture.key("next-comment"), "github.pull_request.review.create", input)
	if err != nil {
		t.Fatal("new review comment was not admitted", completionOutcomeClass(err))
	}
	receipt := fixture.finishEffect(invocation, "github-review:92", `{"id":92,"body":"Checked revised document","state":"COMMENTED","commit_id":"`+head+`"}`)
	for _, fact := range denied[0].ReviewEvidence {
		if fact.ReceiptRef == receipt {
			t.Fatal("new review consumed its predecessor receipt")
		}
	}
	verdict := evidenceDeclaration(entity.WorkflowDeclaredResult{Key: "design", Source: evidenceCapturedSource(revised), Verdict: "PASS"}, entity.WorkflowDeclaredResult{Key: "review", HeadSHA: head, Verdict: "PASS", ReceiptRef: receipt})
	fixture.complete(recheck, verdict)
	resumed := fixture.claimOutcome(recheck, f.agents["check"])
	joined, err := fixture.resolve(resumed, fixture.key("read-comment"), "github.pull_request.review.create", input)
	if err != nil || stringMap(joined, "receiptRef") != receipt || stringMap(joined, "invocationRef") != stringMap(invocation, "invocationRef") {
		t.Fatal("fresh review continuation lost its own comment")
	}
	fixture.complete(resumed, verdict)
	accepted := fixture.history(resumed)
	old := fixture.history(review)
	if len(accepted) != 1 || !accepted[0].Accepted || accepted[0].Attempt != 2 || len(accepted[0].Results) != 2 || len(old) != 1 || old[0].Accepted || !reflect.DeepEqual(old[0].ReviewEvidence, denied[0].ReviewEvidence) {
		t.Fatal("rework changed old evidence or failed to admit new review")
	}
	var fileMatched, reviewMatched bool
	for _, fact := range accepted[0].Results {
		switch fact.Key {
		case "design":
			revision, readErr := f.service.GetArtifactRevision(f.ctx, f.owner, fact.ArtifactRef, fact.ArtifactRevision)
			fileMatched = readErr == nil && revision.Ref == revised.CurrentRevisionRef && revision.Revision == revised.Revision && revision.ScanState == "CLEAN" &&
				fact.Kind == "ARTIFACT_REVIEW" && fact.Verdict == "PASS" && fact.ArtifactRef == revised.Ref && revision.Digest == revised.Digest && "sha256:"+fact.Digest == revision.Digest
		case "review":
			reviewMatched = fact.Kind == "REVIEW" && fact.Verdict == "PASS" && fact.ReceiptRef == receipt && fact.Repository == "fixture/repository" && fact.Number == 7 && fact.HeadSHA == head
		}
	}
	if !fileMatched || !reviewMatched {
		t.Fatalf("accepted review mismatch: exact file=%t exact pull request=%t", fileMatched, reviewMatched)
	}
	current, err := f.service.GetRun(f.ctx, f.owner, f.runRef)
	if err != nil || current.State != "SUCCEEDED" {
		t.Fatal("mixed review did not finish after repair")
	}
}
