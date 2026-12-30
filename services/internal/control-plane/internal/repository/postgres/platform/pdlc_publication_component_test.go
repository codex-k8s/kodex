package platform

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// pdlcPublication carries only the references returned by commands on one disposable project.
// pdlcPublication хранит только ссылки, полученные командами в одном одноразовом проекте.
type pdlcPublication struct {
	*workflowEvidenceNativeFixture
	fixture                         *sshComposeComponentFixture
	parent, session, task, head     string
	issue, change, review, qaDigest string
	guide, reportFile               entity.Artifact
}

// preparePDLCPublication adds distinct support, coordination, review and QA employees. Only
// the disposable project's owner can grant each operation or decide individual write gates.
// preparePDLCPublication добавляет отдельных сотрудников поддержки, координации, ревью и QA.
// Операции назначает и согласует отдельные записи только владелец одноразового проекта.
func preparePDLCPublication(f *workflowRecoveryRegression, fixture *sshComposeComponentFixture, github entity.IntegrationConnection, draft *entity.WorkflowVersion) *pdlcPublication {
	p := &pdlcPublication{workflowEvidenceNativeFixture: &workflowEvidenceNativeFixture{f: f, connection: github, gateway: fixture.principal(f.t, "integration-gateway", "platform.runtime.integrations.claim")}, fixture: fixture}
	for _, role := range []struct {
		key          string
		capabilities []string
	}{
		{"coordinator", []string{"platform.run.delegate", "platform.run.launch"}},
		{"support", nil}, {"review", nil}, {"qa", []string{runtimecontract.ArtifactCapability}},
	} {
		employee := createLifecycleAgent(f.t, f.ctx, f.service, f.owner, f.projectRef, "pdlc-role-"+role.key, "PDLC "+role.key)
		for _, key := range role.capabilities {
			employee = *f.execute(command.ChangeAgentCapability, p.key("pdlc-capability"), &employee.Version, command.AgentBindingInput{AgentRef: employee.Ref, BindingRef: key, Enabled: true}).Agent
		}
		f.agents[role.key] = employee.Ref
	}
	for _, grant := range []struct{ role, operation, policy string }{
		{"support", "github.issue.read", "NONE"}, {"support", "github.issue.create", "HUMAN_EACH_EFFECT"}, {"support", "github.issue.comment.create", "HUMAN_EACH_EFFECT"},
		{"a", "github.repository.content.create", "HUMAN_EACH_EFFECT"},
		{"review", "github.pull_request.read", "NONE"}, {"review", "github.pull_request.review.create", "NONE"},
		{"qa", "github.repository.content.read", "NONE"},
	} {
		p.connection = *f.execute(command.ChangeIntegrationGrant, p.key("pdlc-grant"), &p.connection.Version, command.IntegrationGrantInput{ConnectionRef: github.Ref, AgentRef: f.agents[grant.role], CapabilityKey: grant.operation, Enabled: true, ApprovalPolicy: grant.policy}).Connection
	}
	draft.ResultEvidenceProfile = workflowservice.GitHubReviewQAV1
	draft.Name = "Публикация инструкции CSV"
	qa := workflowEvidenceQARequirements(false)
	qa[2].SubjectStepKey = "a"
	merge, deploy := draft.Steps[1], draft.Steps[2]
	merge.Position, deploy.Position = 4, 5
	merge.DependsOn = []string{"a", "review", "qa"}
	draft.Steps = []entity.WorkflowStep{draft.Steps[0],
		{Key: "review", Name: "Независимое ревью", Position: 2, DependsOn: []string{"a"}, AgentRef: f.agents["review"], Instructions: "Проверить изменения и отправить комментарий к точному коммиту.", TimeoutSeconds: 120, RequiredCapabilityKeys: []string{"github.pull_request.read", "github.pull_request.review.create"}, ResultRequirements: []entity.WorkflowResultRequirement{{Key: "review", Kind: "REVIEW", SubjectStepKey: "a"}}},
		{Key: "qa", Name: "Проверка инструкции", Position: 3, DependsOn: []string{"a", "review"}, AgentRef: f.agents["qa"], Instructions: "Сверить текст инструкции на проверенном коммите.", TimeoutSeconds: 120, RequiredCapabilityKeys: []string{runtimecontract.ArtifactCapability, "github.repository.content.read"}, ResultRequirements: qa},
		merge, deploy}
	return p
}

// effect exercises the gateway's native lease; only its provider response is synthetic.
// effect проверяет штатную аренду шлюза. Синтетическим остаётся ответ провайдера.
func (p *pdlcPublication) effect(lease map[string]any, operation string, input map[string]any, provider, summary string, gated bool) (string, map[string]any) {
	f := p.f
	f.t.Helper()
	invocation, err := p.resolve(lease, p.key("pdlc-action"), operation, input)
	if err != nil || gated != (stringMap(invocation, "gateRef") != "") {
		f.t.Fatal("unexpected admission", operation, completionOutcomeClass(err))
	}
	receipt := p.finishEffect(invocation, provider, summary)
	state, err := f.service.GetIntegrationInvocation(f.ctx, f.worker, stringMap(invocation, "invocationRef"))
	var result map[string]any
	if err != nil || stringMap(state, "effectReceiptRef") != receipt || json.Unmarshal([]byte(stringMap(state, "resultSummary")), &result) != nil {
		f.t.Fatal("provider result missing", operation)
	}
	return receipt, result
}

// coordinator requires callbacks to reach the original session, including after child publication.
// coordinator проверяет возврат в исходную сессию, включая завершение дочерней публикации.
func (p *pdlcPublication) coordinator() map[string]any {
	lease := p.claim(p.f.agents["coordinator"])
	if p.session == "" {
		p.session = stringMap(lease, "sessionRef")
	}
	if p.session == "" || stringMap(lease, "sessionRef") != p.session || stringMap(lease, "runRef") != p.parent {
		p.f.t.Fatal("wrong session after delegation")
	}
	return lease
}

// delegate binds one child to the coordinator's current lease, then closes that exact turn.
// delegate привязывает поручение к текущей аренде координатора и завершает этот ход.
func (p *pdlcPublication) delegate(manager map[string]any, role, task string) map[string]any {
	f := p.f
	child := p.fixture.execute(f.t, f.worker, command.DelegateExecution, p.key("pdlc-delegate"), nil, command.DelegateInput{LeaseRef: stringMap(manager, "leaseRef"), Fence: stringMap(manager, "fence"), Generation: runtimeRevisionMapInt64(manager, "generation"), TargetAgentRef: f.agents[role], Task: task})
	p.complete(manager, "Поручение передано сотруднику.")
	lease := p.claim(f.agents[role])
	if stringMap(lease, "runRef") != child.Run.Ref || !strings.Contains(stringMap(lease, "task"), task) {
		f.t.Fatal("delegate did not receive the exact task")
	}
	return lease
}

// launch follows the support inquiry into a delegated file change and pinned publication.
// launch связывает обращение, поручение изменить файл и запуск опубликованного процесса.
func (p *pdlcPublication) launch(workflow string) {
	f := p.f
	p.parent = f.execute(command.LaunchRun, "pdlc-request", nil, command.LaunchRunInput{ProjectRef: f.projectRef, Target: entity.RunTarget{Type: "AGENT", Ref: f.agents["coordinator"]}, Task: "Разобрать обращение #1 об импорте длинных идентификаторов в CSV."}).Run.Ref
	f.runRef = p.parent
	support := p.delegate(p.coordinator(), "support", "Прочитать обращение #1 и поставить задачу.")
	_, question := p.effect(support, "github.issue.read", map[string]any{"issue_number": 1}, "github-issue:1", `{"number":1,"body":"How can I import a long ID?"}`, false)
	if stringMap(question, "body") != "How can I import a long ID?" {
		f.t.Fatal("support inquiry lost its original text")
	}
	var issue map[string]any
	p.issue, issue = p.effect(support, "github.issue.create", map[string]any{"title": "CSV guide", "body": "#1: " + stringMap(question, "body")}, "github-issue:2", `{"number":2,"title":"CSV guide","state":"open"}`, true)
	p.task = fmt.Sprintf("Closes #%v", issue["number"])
	if p.task != "Closes #2" {
		f.t.Fatal("issue number missing in support reply")
	}
	p.complete(support, p.task+" "+p.issue)
	author := p.delegate(p.coordinator(), "a", p.task+" — добавить guide.md в qa-ssh.")
	text := []byte("Import ID as text.\n")
	var change map[string]any
	p.change, change = p.effect(author, "github.repository.content.create", map[string]any{"path": "guide.md", "branch": "qa-ssh", "message": p.task, "content_base64": base64.StdEncoding.EncodeToString(text)}, "github-commit:"+strings.Repeat("a", 40), `{"sha":"`+strings.Repeat("a", 40)+`","path":"guide.md"}`, true)
	p.head = stringMap(change, "sha")
	p.guide = p.captured(p.complete(author, p.change+" "+p.head, workflowCaptureProgressArtifact("guide.md", text)))
	manager := p.coordinator()
	launcher := f.worker
	launcher.Permission = "platform.runtime.execution.workflow.launch"
	input := workflowCatalogLaunchInput(f.t, f.service, launcher, manager, workflow, p.task+" "+p.head+" "+p.guide.Digest)
	launched := p.fixture.execute(f.t, launcher, command.LaunchWorkflowExecution, "pdlc-workflow", nil, input)
	p.complete(manager, "Выпуск передан процессу.")
	f.runRef = launched.Run.Ref
}

// read checks that the participant's file is still available at the same captured revision.
// read проверяет доступность файла сотрудника в исходной сохранённой редакции.
func (p *pdlcPublication) read(file entity.Artifact) []byte {
	f := p.f
	download, err := f.service.DownloadArtifactRevision(f.ctx, f.owner, file.Ref, file.CurrentRevisionRef, "DOWNLOAD")
	if err != nil {
		f.t.Fatal("captured file inaccessible", file.FileName, completionOutcomeClass(err))
	}
	body, err := io.ReadAll(io.LimitReader(download.Reader, 8192))
	if closeErr := download.Reader.Close(); err != nil || closeErr != nil || len(body) == 0 || file.Digest != "sha256:"+workflowResultSHA(body) {
		f.t.Fatal("captured revision changed", file.FileName)
	}
	return body
}

// verify binds the independent COMMENT and a byte comparison to the exact PR head. QA must
// capture its log before referencing it in a separate report, through two fresh leases.
// verify связывает независимый комментарий и побайтовое сравнение с точным коммитом PR.
// Сначала QA сохраняет журнал, затем по новой аренде выпускает отдельный отчёт со ссылкой на него.
func (p *pdlcPublication) verify(author map[string]any, head, receipt string) {
	f := p.f
	attempts := p.history(author)
	if p.head != head || !strings.Contains(stringMap(author, "task"), p.task+" "+p.head+" "+p.guide.Digest) || len(attempts) != 1 || !attempts[0].Accepted || len(attempts[0].Results) != 1 {
		f.t.Fatal("PR acceptance lost the delegated change")
	}
	pr := attempts[0].Results[0]
	if pr.ReceiptRef != receipt || pr.HeadSHA != head || pr.Number != 7 || pr.Repository != "example/project" {
		f.t.Fatal("accepted PR differs from candidate")
	}
	reviewer := p.claim(f.agents["review"])
	if _, err := p.resolve(reviewer, p.key("early-merge"), "github.pull_request.merge", map[string]any{"pull_request_number": pr.Number, "sha": head, "merge_method": "merge"}); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
		f.t.Fatal("expected merge authorization denial for reviewer", completionOutcomeClass(err))
	}
	_, pull := p.effect(reviewer, "github.pull_request.read", map[string]any{"pull_request_number": pr.Number}, "github-pull:7", string(asJSON(map[string]any{"number": 7, "sha": head, "head": "qa-ssh", "base": "main", "state": "open", "draft": false})), false)
	if stringMap(pull, "sha") != p.head || stringMap(pull, "head") != "qa-ssh" || stringMap(pull, "base") != "main" {
		f.t.Fatal("wrong review candidate")
	}
	body := "Verified the CSV import guide."
	input := map[string]any{"pull_request_number": pr.Number, "sha": head, "event": "COMMENT", "body": body}
	p.review, _ = p.effect(reviewer, "github.pull_request.review.create", input, "github-review:5", string(asJSON(map[string]any{"id": 5, "body": body, "state": "COMMENTED", "commit_id": head})), false)
	declaration := evidenceDeclaration(entity.WorkflowDeclaredResult{Key: "review", HeadSHA: head, Verdict: "PASS", ReceiptRef: p.review})
	p.complete(reviewer, declaration)
	resumed := p.claimOutcome(reviewer, f.agents["review"])
	rejoined, err := p.resolve(resumed, p.key("comment-rejoin"), "github.pull_request.review.create", input)
	if err != nil || stringMap(rejoined, "receiptRef") != p.review {
		f.t.Fatal("rejoined review lost its receipt", completionOutcomeClass(err))
	}
	if work, err := f.service.ClaimIntegrationInvocations(f.ctx, p.gateway, "pdlc-review-no-repeat", 1); err != nil || len(work) != 0 {
		f.t.Fatal("unexpected second review")
	}
	p.complete(resumed, declaration)
	if p.requireVerdict(reviewer, "REVIEW").ReceiptRef != p.review {
		f.t.Fatal("review lost its exact receipt")
	}
	qa := p.claim(f.agents["qa"])
	source := p.read(p.guide)
	digest := "sha256:" + workflowResultSHA(source)
	blob := strings.Repeat("e", 40)
	readReceipt, remote := p.effect(qa, "github.repository.content.read", map[string]any{"path": "guide.md", "ref": head, "maximum_bytes": 4096}, "github-content:"+blob, string(asJSON(map[string]any{"type": "file", "path": "guide.md", "sha": blob, "size": len(source), "text": "Import ID as text.\n", "commit_sha": head, "offset_bytes": 0, "next_offset_bytes": len(source), "eof": true, "source_digest": digest, "chunk_digest": digest})), false)
	if !strings.Contains(stringMap(qa, "task"), digest) || stringMap(remote, "commit_sha") != head || stringMap(remote, "text") != string(source) || stringMap(remote, "source_digest") != digest {
		f.t.Fatal("published guide differs from captured bytes")
	}
	logFile := workflowCaptureProgressArtifact("test-output.txt", []byte(fmt.Sprintf("guide.md %s %s %s PASS\n", head, digest, readReceipt)))
	logFile.MediaType = "text/plain"
	log := p.captured(p.complete(qa, `{"schema":"kodex.workflow-capture-progress.v1","phase":"CAPTURE_PROGRESS","cause":"ARTIFACTS_FOR_CONTINUATION","artifactKeys":["log"]}`, logFile))
	report := workflowservice.QAReport{Schema: "kodex.workflow-qa-report.v1", Repository: pr.Repository, Number: pr.Number, HeadSHA: head, Verdict: "PASS", Tests: []workflowservice.QATest{{Name: "Published guide matches agent artifact", Command: "compare candidate bytes and SHA-256", ExitCode: 0, Log: evidenceCapturedSource(log)}}, Findings: []workflowservice.QAFinding{}}
	file := workflowCaptureProgressArtifact("qa-report.json", asJSON(report))
	file.MediaType = "application/json"
	p.complete(p.claim(f.agents["qa"]), evidenceDeclaration(entity.WorkflowDeclaredResult{Key: "log", Source: evidenceCapturedSource(log)}, entity.WorkflowDeclaredResult{Key: "report", Source: &entity.WorkflowArtifactSource{Kind: "CURRENT_COMPLETION"}}, entity.WorkflowDeclaredResult{Key: "qa", HeadSHA: head, Verdict: "PASS"}), file)
	p.qaDigest = p.requireVerdict(qa, "QA").Digest
	if p.qaDigest != file.SHA256 {
		f.t.Fatal("accepted QA evidence changed the report")
	}
}

// requireVerdict rejects missing or stale accepted evidence before the merge stage.
// requireVerdict отвергает отсутствие или устаревание принятых доказательств до слияния.
func (p *pdlcPublication) requireVerdict(lease map[string]any, kind string) entity.WorkflowAcceptedResult {
	history := p.history(lease)
	if len(history) == 1 && history[0].Accepted {
		for _, r := range history[0].Results {
			if r.Kind == kind && r.Verdict == "PASS" && r.HeadSHA == p.head && r.Number == 7 && r.Repository == "example/project" {
				return r
			}
		}
	}
	p.f.t.Fatal("missing accepted verdict", kind)
	return entity.WorkflowAcceptedResult{}
}

// report retains the owner receipts and distinguishes the reviewed commit from the merged one.
// report сохраняет квитанции владельца и различает коммиты ревью и слияния.
func (p *pdlcPublication) report(sre map[string]any, declaration, merge, deployed, sha, image string) {
	content := strings.Join([]string{p.task, p.issue, p.change, p.head, p.review, p.qaDigest, merge, sha, image, deployed}, "\n") + "\n"
	p.reportFile = p.captured(p.complete(sre, declaration, workflowCaptureProgressArtifact("report.md", []byte(content))))
	if string(p.read(p.reportFile)) != content || sha == p.head {
		p.f.t.Fatal("release report lost immutable coordinates")
	}
}

// publish returns to the original session only after the accepted deployment. The final
// reply also requires its own admission and receipt and cannot reuse merge approval.
// publish возвращается к исходной сессии после принятого выпуска. Для итогового ответа
// требуются свои допуск и квитанция. Решение о слиянии повторно не используется.
func (p *pdlcPublication) publish(accepted entity.WorkflowAcceptedResult) {
	f := p.f
	f.runRef = p.parent
	manager := p.coordinator()
	answer := "Import ID as text. Published guide.md at " + accepted.HeadSHA
	support := p.delegate(manager, "support", answer)
	receipt, _ := p.effect(support, "github.issue.comment.create", map[string]any{"issue_number": 1, "body": answer}, "github-comment:21", `{"id":21,"issue_number":1}`, true)
	p.complete(support, "Ответ опубликован. "+receipt)
	p.complete(p.coordinator(), answer+" "+p.reportFile.Ref+" "+receipt)
	if work, err := f.service.ClaimIntegrationInvocations(f.ctx, p.gateway, "pdlc-no-second-answer", 1); err != nil || len(work) != 0 {
		f.t.Fatal("publication scheduled another provider operation")
	}
	current, _, err := f.service.GetRunGraph(f.ctx, f.owner, p.parent)
	if err != nil || current.State != "SUCCEEDED" || len(f.claims("pdlc-terminal")) != 0 {
		f.t.Fatal("coordinator did not finish the exact release", completionOutcomeClass(err), current.State)
	}
}
