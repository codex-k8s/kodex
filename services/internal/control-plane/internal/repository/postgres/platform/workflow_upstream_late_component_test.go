package platform

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// upstreamLateEffect tracks the original owner decision and both simultaneous model leases.
// upstreamLateEffect хранит исходное решение владельца и обе одновременные аренды исполнителей.
type upstreamLateEffect struct {
	f                *workflowRecoveryRegression
	documentAttempt  int
	step             string
	reviewer, writer map[string]any
	gate             entity.OwnerGate
}

// prepareLateEffect inserts a document author before the last external action. A reviewer
// and that action both consume the document. Earlier successful actions stay outside the plan.
// prepareLateEffect вставляет автора документа перед последней внешней записью. Рецензент
// и исполнитель записи зависят от документа. Более ранние успешные записи остаются вне плана.
func prepareLateEffect(f *workflowRecoveryRegression, draft *entity.WorkflowVersion, mode string) *upstreamLateEffect {
	f.t.Helper()
	idx := 2
	if mode == "late-merge" {
		idx = 1
	}
	effect := draft.Steps[idx]
	for _, key := range []string{"document", "review"} {
		agent := createLifecycleAgent(f.t, f.ctx, f.service, f.owner, f.projectRef, "late-"+key, "Проверка "+key)
		f.execute(command.ChangeAgentCapability, "late-files-"+key, &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true})
		f.agents[key] = agent.Ref
	}
	draft.ReworkPolicy = "OWNER_APPROVED_UPSTREAM_V1"
	document := entity.WorkflowStep{
		Key:      "document",
		Position: int32(idx + 1), Name: "Документ", Instructions: "Подготовить документ.",
		AgentRef:  f.agents["document"],
		DependsOn: slices.Clone(effect.DependsOn), TimeoutSeconds: 120,
		RequiredCapabilityKeys: []string{runtimecontract.ArtifactCapability},
		ResultRequirements:     []entity.WorkflowResultRequirement{{Key: "report", Kind: "ARTIFACT", FileName: "document.md", MediaType: "text/markdown"}},
	}
	review := entity.WorkflowStep{
		Key:      "review",
		Position: int32(idx + 2), Name: "Проверка", Instructions: "Проверить документ.",
		AgentRef:  f.agents["review"],
		DependsOn: []string{"document"}, TimeoutSeconds: 120,
		RequiredCapabilityKeys: []string{runtimecontract.ArtifactCapability},
		ResultRequirements:     []entity.WorkflowResultRequirement{{Key: "check", Kind: "ARTIFACT_REVIEW", SubjectStepKey: "document", SubjectResultKey: "report"}},
	}
	effect.Position = int32(idx + 3)
	effect.DependsOn = append(effect.DependsOn, "document")
	draft.Steps = append(draft.Steps[:idx], document, review, effect)
	return &upstreamLateEffect{f: f, step: effect.Key, documentAttempt: 1}
}

// claim completes the document and takes both sibling leases before the integration is invoked.
// claim завершает выдачу документа и получает обе аренды до обращения к интеграции.
func (l *upstreamLateEffect) claim(key string) map[string]any {
	f := l.f
	f.t.Helper()
	items := f.claims("late-document")
	if len(items) != 1 || stringMap(items[0], "agentRef") != f.agents["document"] {
		f.t.Fatal("document author missing before parallel review")
	}
	for attempt := 1; attempt < l.documentAttempt; attempt++ {
		prefix := fmt.Sprintf("late-recovery-%d-", attempt)
		f.complete(prefix+"missing", items[0], "document.md", false)
		manager := f.claims(prefix + "manager")
		if len(manager) != 1 || stringMap(manager[0], "agentRef") != f.managerRef {
			f.t.Fatal("missing document did not reach coordinator")
		}
		f.complete(prefix+"analysis", manager[0], "", false)
		gate := f.recoveryGate(f.read())
		if !slices.Contains(gate.AllowedDecisions, "APPROVE") {
			f.t.Fatal("document recovery unavailable before attempt four")
		}
		f.execute(command.ResolveOwnerGate, prefix+"approve", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE", Comment: "Повторить подготовку файла"})
		previous := items[0]
		items = f.claims(prefix + "author")
		if len(items) != 1 || stringMap(items[0], "agentRef") != f.agents["document"] || stringMap(items[0], "runRef") == stringMap(previous, "runRef") {
			f.t.Fatal("fresh document author missing after recovery")
		}
	}
	f.complete("late-document-complete", items[0], "document.md", true)
	for _, item := range f.claims(key) {
		switch stringMap(item, "agentRef") {
		case f.agents[l.step]:
			l.writer = item
		case f.agents["review"]:
			l.reviewer = item
		}
	}
	if l.writer == nil || l.reviewer == nil {
		f.t.Fatal("writer and reviewer were not claimed together")
	}
	return l.writer
}

// openDecision obtains a real negative verdict while the authorized write is still leased.
// openDecision принимает отрицательную рецензию при действующей аренде разрешённой записи.
func (l *upstreamLateEffect) openDecision() {
	f := l.f
	f.t.Helper()
	_, graph, err := f.service.GetRunGraphSnapshot(f.ctx, f.owner, f.runRef)
	if err != nil {
		f.t.Fatal("read document graph")
	}
	var report entity.WorkflowAcceptedResult
	for _, node := range graph.Nodes {
		if node.AgentRef != f.agents["document"] {
			continue
		}
		for _, result := range node.WorkflowResults {
			if int(result.Attempt) == l.documentAttempt && result.Accepted && len(result.Results) == 1 {
				report = result.Results[0]
			}
		}
	}
	revision, err := f.service.GetArtifactRevision(f.ctx, f.owner, report.ArtifactRef, report.ArtifactRevision)
	if err != nil || report.Key != "report" {
		f.t.Fatal("accepted document revision missing")
	}
	summary := entity.WorkflowResultDeclaration{
		Schema: "kodex.workflow-result.v1",
		Results: []entity.WorkflowDeclaredResult{{Key: "check", Verdict: "CHANGES_REQUIRED",
			Source: &entity.WorkflowArtifactSource{Kind: "CAPTURED_ARTIFACT", ArtifactRef: report.ArtifactRef, Revision: revision.Revision, Digest: "sha256:" + report.Digest}}},
	}
	f.execute(command.CompleteExecution, "late-review-complete", nil, command.CompleteExecutionInput{
		NativeSession: nativeCheckpointForClaimFixture(l.reviewer),
		LeaseRef:      stringMap(l.reviewer, "leaseRef"), Fence: stringMap(l.reviewer, "fence"),
		Generation: runtimeRevisionMapInt64(l.reviewer, "generation"),
		Success:    true, Usage: turnUsageFixture(), ResultSummary: string(asJSON(summary)),
	})
	manager := f.claims("late-manager")
	if len(manager) != 1 || stringMap(manager[0], "agentRef") != f.managerRef {
		f.t.Fatal("late-effect manager not admitted beside the writer")
	}
	f.complete("late-manager-complete", manager[0], "", false)
	current := f.read()
	if len(current.episodes) != l.documentAttempt || current.episodes[l.documentAttempt-1].Kind != "UPSTREAM_REWORK" || current.leases != 1 {
		f.t.Fatal("expected one open rework episode while writer is active")
	}
	l.gate = f.recoveryGate(current)
	reason := ""
	next := int32(2)
	approvalError := error(errs.ErrConflict)
	if l.documentAttempt == 4 {
		reason = "WORKFLOW_ATTEMPTS_EXHAUSTED"
		next = 0
		approvalError = errs.ErrForbidden
	}
	plan := l.gate.ReworkPlan
	if plan == nil ||
		plan.SourceStepKey != "review" ||
		plan.BlockReason != reason ||
		len(plan.Authors) != 1 ||
		plan.Authors[0].StepKey != "document" ||
		plan.Authors[0].PreviousAttempt != int32(l.documentAttempt) || plan.Authors[0].NextAttempt != next ||
		len(plan.Rechecks) != 2 ||
		plan.Rechecks[0].StepKey != "review" ||
		plan.Rechecks[1].StepKey != l.step ||
		slices.Contains(l.gate.AllowedDecisions, "APPROVE") != (reason == "") {
		f.t.Fatal("wrong initial decision for pending authorized action")
	}
	l.refuseApproval("late-active", approvalError)
}

// checkProjection requires a fresh read of both public views without advancing the stored decision.
// checkProjection требует обновления обоих публичных представлений без смены сохранённой версии.
func (l *upstreamLateEffect) checkProjection() {
	f := l.f
	f.t.Helper()
	want := *l.gate.ReworkPlan
	want.BlockReason = workflowRepairRequired
	decisions := []string{"REJECT", "CANCEL"}
	check := func(g entity.OwnerGate) {
		f.t.Helper()
		if g.State != "OPEN" ||
			g.Version != l.gate.Version ||
			!reflect.DeepEqual(g.ReworkPlan, &want) ||
			!reflect.DeepEqual(g.AllowedDecisions, decisions) ||
			!reflect.DeepEqual(g.DecisionConsequences, gateConsequences(decisions, false, false, false)) {
			f.t.Fatal("late success did not fence the open rework decision")
		}
	}
	check(f.recoveryGate(f.read()))
	items, _, _, err := f.service.ListOwnerGates(f.ctx, f.owner, query.Filter{ProjectRef: f.projectRef, Page: query.Page{Size: 100}})
	if err != nil {
		f.t.Fatal("list late owner gates")
	}
	for _, gate := range items {
		if gate.Ref == l.gate.Ref {
			check(gate)
			return
		}
	}
	f.t.Fatal("rework decision absent from owner list")
}

// refuseApproval verifies the expected cause and identical durable history after a stale request.
// refuseApproval проверяет причину отказа и неизменность истории при устаревшем одобрении.
func (l *upstreamLateEffect) refuseApproval(key string, expected error) {
	f := l.f
	f.t.Helper()
	before := f.read()
	proof := readWorkflowGateExecutionProof(f.t, f, l.writer)
	_, err := f.service.Execute(f.ctx, command.Command{
		Kind: command.ResolveOwnerGate, Principal: f.owner,
		Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &l.gate.Version},
		Payload:  command.GateResolutionInput{GateRef: l.gate.Ref, Decision: "APPROVE"},
	})
	if !errors.Is(err, expected) || !reflect.DeepEqual(before, f.read()) || proof != readWorkflowGateExecutionProof(f.t, f, l.writer) {
		f.t.Fatal("unexpected stale owner approval outcome", key, completionOutcomeClass(err))
	}
}

// finish verifies that the refusal survives quiescence and both supported terminal paths retain the write.
// finish проверяет отказ после прекращения активной работы и сохранность записи при закрытии графа.
func (l *upstreamLateEffect) finish(receipt string) {
	f := l.f
	f.t.Helper()
	before := f.read()
	history := before.journals[l.step]
	if before.leases != 0 ||
		len(history) != 1 ||
		!history[0].Accepted ||
		len(history[0].Results) == 0 ||
		history[0].Results[0].ReceiptRef != receipt ||
		len(before.episodes) != l.documentAttempt ||
		before.episodes[l.documentAttempt-1].ReworkPlan == nil ||
		before.episodes[l.documentAttempt-1].ReworkPlan.BlockReason != l.gate.ReworkPlan.BlockReason {
		f.t.Fatal("late effect did not finish normally or changed the stored plan")
	}
	l.checkProjection()
	l.refuseApproval("late-stale", errs.ErrForbidden)
	l.refuseApproval("late-stale", errs.ErrForbidden)
	l.checkProjection()
	decision, terminal := "REJECT", "FAILED"
	if l.step == "c" {
		decision, terminal = "CANCEL", "CANCELLED"
	}
	proof := readWorkflowGateExecutionProof(f.t, f, l.writer)
	f.execute(command.ResolveOwnerGate, "late-close", &l.gate.Version, command.GateResolutionInput{GateRef: l.gate.Ref, Decision: decision, Comment: "Сверить исполненное действие отдельно."})
	closed, err := f.service.GetOwnerGate(f.ctx, f.owner, l.gate.Ref)
	after := f.read()
	final := readWorkflowGateExecutionProof(f.t, f, l.writer)
	if err != nil ||
		closed.Version != l.gate.Version+1 ||
		closed.Decision != decision ||
		after.state != terminal ||
		final.allOpen != 0 ||
		final.models != 0 ||
		final.invocations != proof.invocations ||
		final.receipts != proof.receipts ||
		after.physicals != before.physicals ||
		!reflect.DeepEqual(after.journals, before.journals) ||
		len(f.claims("late-after-close")) != 0 {
		f.t.Fatal("terminal decision repeated the write, lost evidence or started new work")
	}
}
