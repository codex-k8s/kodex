package platform

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// testAutomationFileEvent reads the native terminal event in an isolated component database.
// testAutomationFileEvent читает реальное событие завершения в отдельной базе теста.
//
//go:embed testdata/sql/automation_files__event.sql
var testAutomationFileEvent string

// testAutomationFileDelivered replaces the external receiver only in this isolated test.
// testAutomationFileDelivered заменяет внешнего получателя только в этом изолированном тесте.
//
//go:embed testdata/sql/automation_files__delivered.sql
var testAutomationFileDelivered string

// testAutomationFileRevision creates a distinct immutable version without rewriting the issued original.
// testAutomationFileRevision создаёт отдельную неизменяемую версию без изменения выданного оригинала.
//
//go:embed testdata/sql/automation_files__revision.sql
var testAutomationFileRevision string

// fileVerifier compares the exact identity and envelope handed to the secret owner without using any credentials.
// fileVerifier сверяет идентичность и сообщение для владельца ключей без использования реквизитов.
type fileVerifier struct{ expected string }

// VerifyAutomation implements only an exact fixture comparison and never authenticates real signatures.
// VerifyAutomation выполняет только проверку тестовой строки и не удостоверяет настоящие подписи.
func (v fileVerifier) VerifyAutomation(_ context.Context, rev entity.IntegrationCredentialRevision, message, signature []byte) (bool, error) {
	return rev.Ref == "receiver-fixture" && string(message) == v.expected && bytes.Equal(signature, make([]byte, 32)), nil
}

// TestAutomationFilesComponent launches and completes a native run before selecting published originals, binding a local input,
// and checking receiver and access revocation with a synthetic delivery outcome.
// TestAutomationFilesComponent запускает и завершает реальный запуск, выбирает опубликованные оригиналы,
// привязывает местный ввод и проверяет отзыв доступа при синтетическом исходе доставки.
func TestAutomationFilesComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	r, svc, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	if err := r.ConfigureInteractionPublicOrigin("https://hooks.example.test"); err != nil {
		t.Fatal(err)
	}
	execute := newComponentCommandExecutor(t, ctx, svc, "automation-files-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Files", Language: "ru"}).Project
	agent := createLifecycleAgent(t, ctx, svc, owner, project.Ref, "producer", "Исполнитель")
	enabled := execute(command.ChangeAgentCapability, owner, "enable", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}).Agent
	target, s := publishFileRule(t, ctx, r, owner, project.Ref, entity.RunTarget{Type: "AGENT", Ref: enabled.Ref, Version: enabled.Version}, []automation.File{{Path: "reports", Mode: "LINK", Required: true}, {Path: "small.md", Mode: "INLINE", Required: true}})
	run := execute(command.LaunchRun, owner, "start", nil, command.LaunchRunInput{ProjectRef: project.Ref, Task: "Produce public results", Target: entity.RunTarget{Type: "AGENT", Ref: enabled.Ref}}).Run
	lease := execute(command.ClaimExecution, worker, "claim", nil, command.LeaseInput{WorkloadInstance: "automation-files", Limit: 1}).RuntimeItems[0]
	body := bytes.Repeat([]byte("report. "), 65540)
	report := workflowCaptureProgressArtifact("report.md", body)
	report.FolderPath = "reports/2026"
	files := []completionFileFixture{report, workflowCaptureProgressArtifact("small.md", []byte("tiny")), workflowCaptureProgressArtifact("hidden.md", []byte("private"))}
	execute(command.CompleteExecution, worker, "complete", nil, withCompletionFiles(command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease),
		LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: "done"}, files))
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var eventID string
	if err = tx.QueryRow(ctx, testAutomationFileEvent, run.Ref).Scan(&eventID); err != nil {
		t.Fatal("event", err)
	}
	payload, pins, err := r.prepareAutomationFiles(ctx, tx, s, project.Ref, run.Ref, "delivery_1", target, []byte(`{"ticket":false}`))
	if err != nil {
		t.Fatal("prepare", err)
	}
	var outputs struct {
		Files []automationOutput `json:"files"`
	}
	var pinned []automationPin
	if json.Unmarshal(payload, &outputs) != nil || json.Unmarshal(pins, &pinned) != nil || len(pinned) != 2 || len(outputs.Files) != 2 || outputs.Files[0].Path != "reports/2026/report.md" || outputs.Files[0].URL != r.interactionPublicOrigin+"/api/v1/hooks/files/delivery_1/"+pinned[0].Link || outputs.Files[1].Content == nil || *outputs.Files[1].Content != base64.StdEncoding.EncodeToString([]byte("tiny")) || bytes.Contains(payload, []byte("hidden")) {
		t.Fatal("unexpected output")
	}
	if err = r.checkAutomationFiles(ctx, tx, s, project.Ref, run.Ref, pins); err != nil {
		t.Fatal("recheck", err)
	}
	local := automation.Target{Kind: "AGENT", Files: target.Files}
	_, localPins, err := r.prepareAutomationFiles(ctx, tx, s, project.Ref, run.Ref, "", local, []byte("{}"))
	if err != nil {
		t.Fatal("local", err)
	}
	set, err := r.automationAttachmentSet(ctx, tx, s, project.Ref, run.Ref, localPins)
	if err != nil {
		t.Fatal("local set", err)
	}
	if sealed, e := r.resolveFinalizedAttachmentSet(ctx, tx, s, s.authorityProjectID, set, "RUN_INPUT", false); e != nil || sealed.ItemCount != 2 {
		t.Fatal("invalid finalized set", e)
	}
	if err = writeAutomation(ctx, tx, automationAddBranch, "action_1234", eventID, target.Key, target.Kind, target.ConnectionRef, target.ConnectionVersion, "QUEUED", "", "delivery_1", payload, pins); err != nil {
		t.Fatal("enqueue", err)
	}
	if err = writeAutomation(ctx, tx, automationRouteEvent, eventID, "ROUTED", ""); err != nil {
		t.Fatal("routing", err)
	}
	if err = writeAutomation(ctx, tx, testAutomationFileDelivered, "delivery_1"); err != nil {
		t.Fatal("outcome", err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	principal := interactionDeliveryFixturePrincipal(t, ctx, r, "platform.interactions.automations.download")
	stamp := time.Now().Unix()
	req := value.AutomationFileRequest{DeliveryID: "delivery_1", FileRef: pinned[0].Link, Offset: 524285, Limit: 15, Signature: value.AutomationSignature{DeliveryID: "delivery_1", TimestampSeconds: stamp, Origin: r.interactionPublicOrigin, Signature: make([]byte, 32)}}
	r.ConfigureAutomationVerifier(fileVerifier{expected: "v1\n" + strconv.FormatInt(stamp, 10) + "\ndelivery_1\n" + outputs.Files[0].URL + "\n" + `{"offset":524285,"limit":15}`})
	download := func(request value.AutomationFileRequest, success bool) {
		t.Helper()
		part, e := svc.DownloadAutomationFile(ctx, principal, request)
		if success && (e != nil || !bytes.Equal(part.Content, body[524285:524300]) || part.Size != int64(len(body)) || part.SHA256 != report.SHA256) || !success && (e == nil || len(part.Content) != 0) {
			t.Fatalf("download success=%t error=%v", success, e)
		}
	}
	download(req, true)
	forged := req
	forged.Offset++
	download(forged, false)
	forged = req
	forged.FileRef = "foreign_file_123"
	download(forged, false)
	reader := contextProjectReader(t, ctx, r, svc, owner, project.Ref, "AUTOMATION_FILES")
	actor, err := r.ResolvePrincipal(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	binding := receiptAccessBinding(t, ctx, svc, owner, actor.ActorID, "automation-files-reader", []string{"agent.view", "agent.launch", "run.view", "artifact.upload", "artifact.view", "artifact.download", "artifact.bind"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	readerScope, readTx := openComponentScopeTransaction(t, ctx, r, reader)
	defer readTx.Rollback(ctx)
	readerScope.authorityProjectID = s.authorityProjectID
	if e := r.checkAutomationFiles(ctx, readTx, readerScope, project.Ref, run.Ref, pins); !errors.Is(e, errs.ErrNotFound) {
		t.Fatal("other private source exposed", e)
	}
	if err = readTx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	private := execute(command.LaunchRun, reader, "reader-start", nil, command.LaunchRunInput{ProjectRef: project.Ref, Task: "Produce a report", Target: entity.RunTarget{Type: "AGENT", Ref: enabled.Ref}}).Run
	lease = execute(command.ClaimExecution, worker, "reader-claim", nil, command.LeaseInput{WorkloadInstance: "automation-files", Limit: 1}).RuntimeItems[0]
	execute(command.CompleteExecution, worker, "reader-complete", nil, withCompletionFiles(command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease),
		LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: "done"}, files))
	readTx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer readTx.Rollback(ctx)
	_, readerPins, err := r.prepareAutomationFiles(ctx, readTx, readerScope, project.Ref, private.Ref, "delivery_3", target, []byte("{}"))
	if err != nil {
		t.Fatal("reader original", err)
	}
	if err = r.checkAutomationFiles(ctx, readTx, readerScope, project.Ref, private.Ref, readerPins); err != nil {
		t.Fatal("reader permission", err)
	}
	if err = readTx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	execute(command.RevokeAccessBinding, owner, "reader-revoke", &binding.Version, command.AccessBindingInput{BindingRef: binding.Ref})
	readTx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer readTx.Rollback(ctx)
	if err = r.checkAutomationFiles(ctx, readTx, readerScope, project.Ref, private.Ref, readerPins); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("revoked permission", err)
	}
	if err = readTx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	pinned[0].Revision++
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err = writeAutomation(ctx, tx, testAutomationFileRevision, pinned[0].Ref, "CLEAN"); err != nil {
		t.Fatal("hidden version", err)
	}
	if err = r.checkAutomationFiles(ctx, tx, s, project.Ref, run.Ref, asJSON(pinned)); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("foreign revision admitted", err)
	}
	if err = writeAutomation(ctx, tx, testAutomationFileRevision, pinned[1].Ref, "QUARANTINED"); err != nil {
		t.Fatal("quarantine", err)
	}
	if _, _, err = r.prepareAutomationFiles(ctx, tx, s, project.Ref, run.Ref, "delivery_2", target, []byte("{}")); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("quarantined version admitted", err)
	}
	if err = writeAutomation(ctx, tx, automationToggleReceiver, s.organizationID, s.authorityProjectID, target.ConnectionRef, false, target.ConnectionVersion); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	download(req, false)
}

// assertWorkflowDelivery exercises the same terminal DAG for external delivery and local chaining.
// It cannot substitute a child run or a different immutable revision for the selected result.
// assertWorkflowDelivery проверяет доставку и запуск по итогам одного и того же завершённого графа.
// Вместо выбранного результата нельзя подставить дочерний запуск или другую версию файла.
func assertWorkflowDelivery(t *testing.T, ctx context.Context, r *Repository, owner, restricted value.Principal, project, run string, final workflowDispatchProof) {
	t.Helper()
	if err := r.ConfigureInteractionPublicOrigin("https://hooks.example.test"); err != nil {
		t.Fatal(err)
	}
	s, tx := openComponentScopeTransaction(t, ctx, r, owner)
	defer tx.Rollback(ctx)
	s.authorityProjectID = mustProjectID(ctx, tx, s.organizationID, project)
	target := automation.Target{Kind: "WEBHOOK", Files: []automation.File{{Path: "review-a.md", Mode: "LINK", Required: true}}}
	_, files, err := r.prepareAutomationFiles(ctx, tx, s, project, run, "delivery_1", target, []byte("{}"))
	if err != nil {
		t.Fatal("accepted child output missing from workflow", err)
	}
	var pins []automationPin
	node := workflowDispatchStep(t, final, "review-a")
	result := node.History[0].Results[0]
	if json.Unmarshal(files, &pins) != nil || len(pins) != 1 || pins[0].Ref != result.ArtifactRef || pins[0].RevisionRef != result.ArtifactRevision || pins[0].Link == "" {
		t.Fatal("delivery did not pin the exact accepted review")
	}
	if err = r.checkAutomationFiles(ctx, tx, s, project, run, files); err != nil {
		t.Fatal("delivery recheck", err)
	}
	other, otherTx := openComponentScopeTransaction(t, ctx, r, restricted)
	defer otherTx.Rollback(ctx)
	other.authorityProjectID = s.authorityProjectID
	if err = r.checkAutomationFiles(ctx, otherTx, other, project, run, files); err == nil {
		t.Fatal("missing run permission allowed delivery")
	}
	if err = r.checkAutomationFiles(ctx, tx, s, project, node.RunRef, files); err == nil {
		t.Fatal("child run substituted for root")
	}
	pins[0].RevisionRef = workflowDispatchStep(t, final, "producer").History[0].Results[0].ArtifactRevision
	if err = r.checkAutomationFiles(ctx, tx, s, project, run, asJSON(pins)); err == nil {
		t.Fatal("wrong workflow revision allowed delivery")
	}
	target.Kind = "AGENT"
	_, local, err := r.prepareAutomationFiles(ctx, tx, s, project, run, "", target, []byte("{}"))
	if err != nil {
		t.Fatal("local workflow delivery", err)
	}
	if set, err := r.automationAttachmentSet(ctx, tx, s, project, run, local); err != nil || set == "" {
		t.Fatal("workflow result not available to the next task", err)
	}
}

// publishFileRule registers a real result subscriber in the isolated project before a terminal transition.
// publishFileRule создаёт настоящую подписку на итог в изолированном проекте до завершения запуска.
func publishFileRule(t *testing.T, ctx context.Context, r *Repository, owner value.Principal, project string, source entity.RunTarget, files []automation.File) (automation.Target, scope) {
	t.Helper()
	s, tx := openComponentScopeTransaction(t, ctx, r, owner)
	defer tx.Rollback(ctx)
	s.authorityProjectID = mustProjectID(ctx, tx, s.organizationID, project)
	receiver, err := r.changeReceiver(ctx, tx, s, command.Command{Kind: command.CreateAutomationReceiver}, command.AutomationInput{
		Receiver: &entity.AutomationReceiver{Name: "Example", Origin: "https://receiver.example.test", Path: "/hook", AuthScheme: "HMAC_SHA256"},
		Signing:  &entity.IntegrationCredentialRevision{Ref: "receiver-fixture"}})
	if err != nil {
		t.Fatal("receiver", err)
	}
	target := automation.Target{Key: "files", Kind: "WEBHOOK", ConnectionRef: receiver.Ref, ConnectionVersion: receiver.Version, Files: files}
	def := automation.Definition{Name: "Files", MaxConcurrent: 1, MaxAttempts: 1, Source: automation.Source{Kind: "RUN_FINISHED", TargetType: source.Type, TargetRef: source.Ref, TargetVersion: source.Version, Outcomes: []string{"SUCCEEDED", "FAILED", "CANCELLED"}},
		Routing: automation.Routing{Mode: "FIRST", Branches: []automation.Branch{{Key: target.Key}}}, Targets: []automation.Target{target}}
	rule, err := r.newAutomationRule(ctx, tx, s, &def)
	if err != nil {
		t.Fatal("draft", err)
	}
	_, err = r.changeRule(ctx, tx, s, command.Command{Kind: command.PublishAutomationRule, Mutation: value.Mutation{ExpectedVersion: &rule.Version}}, command.AutomationInput{RuleRef: rule.Ref})
	if err != nil {
		t.Fatal("publication", err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return target, s
}

// testAutomationOutcome counts completion events and checks the exact root version without mutating state.
// testAutomationOutcome считает итоговые события и сверяет точную версию корня без изменения данных.
//
//go:embed testdata/sql/automation_files__outcome.sql
var testAutomationOutcome string

// TestAutomationGateOutcomeComponent verifies that owner rejection, cancellation and approval each
// capture just their actual terminal version, even with parallel gates and a repeated decision.
// TestAutomationGateOutcomeComponent проверяет, что отказ, отмена и одобрение фиксируют только
// свою терминальную версию, в том числе при параллельных согласованиях и повторе решения.
func TestAutomationGateOutcomeComponent(t *testing.T) {
	for _, tc := range []struct{ decision, state string }{{"REJECT", "FAILED"}, {"CANCEL", "CANCELLED"}, {"APPROVE", "SUCCEEDED"}} {
		t.Run(tc.decision, func(t *testing.T) {
			f := newWorkflowGateRegression(t, false, true)
			run, err := f.service.GetRun(f.ctx, f.owner, f.runRef)
			if err != nil {
				t.Fatal(err)
			}
			workflow, err := f.service.GetWorkflow(f.ctx, f.owner, run.Target.Ref)
			if err != nil || workflow.Published == nil {
				t.Fatal("missing published workflow", err)
			}
			run.Target.Version = int64(workflow.Published.VersionNumber)
			target, current := publishFileRule(t, f.ctx, f.repository, f.owner, f.projectRef, run.Target, []automation.File{{Path: "a.md", Mode: "INLINE", Required: true}})
			leases := f.claims("gate-files")
			if len(leases) != 2 {
				t.Fatal("missing parallel approvals")
			}
			for _, lease := range leases {
				file := "a.md"
				if stringMap(lease, "agentRef") == f.agents["b"] {
					file = "b.md"
				}
				f.complete("complete-"+file, lease, file, true)
			}
			waiting, err := f.service.GetRun(f.ctx, f.owner, f.runRef)
			if err != nil || len(waiting.GateRefs) != 2 || waiting.State != "WAITING_HUMAN" {
				t.Fatal("expected both result gates", err)
			}
			check := func(expected int, wantFile bool) {
				t.Helper()
				var count int
				var aligned bool
				if e := f.pool.QueryRow(f.ctx, testAutomationOutcome, f.runRef).Scan(&count, &aligned); e != nil || count != expected || aligned != (expected == 1) {
					t.Fatalf("unexpected workflow event count=%d matches=%t error=%v", count, aligned, e)
				}
				tx, e := f.pool.Begin(f.ctx)
				if e != nil {
					t.Fatal(e)
				}
				defer tx.Rollback(f.ctx)
				_, _, e = f.repository.prepareAutomationFiles(f.ctx, tx, current, f.projectRef, f.runRef, "delivery_1", target, []byte("{}"))
				if wantFile && e != nil || !wantFile && !errors.Is(e, errs.ErrNotFound) {
					t.Fatalf("workflow artifact availability mismatch, expected=%t error=%v", wantFile, e)
				}
			}
			check(0, false)
			for i, ref := range waiting.GateRefs {
				gate, e := f.service.GetOwnerGate(f.ctx, f.owner, ref)
				if e != nil {
					t.Fatal(e)
				}
				decision := "APPROVE"
				if i == 1 {
					decision = tc.decision
				}
				for range 2 {
					f.execute(command.ResolveOwnerGate, "resolve-"+ref, &gate.Version, command.GateResolutionInput{GateRef: ref, Decision: decision})
				}
				check(i, i == 1 && decision == "APPROVE")
			}
			if got := f.read().state; got != tc.state {
				t.Fatalf("unexpected state %s", got)
			}
		})
	}
}

// testAutomationSibling places a claimed notification and an external write on the sibling gate.
// testAutomationSibling закрепляет за соседним согласованием уведомление в работе и внешнюю запись.
//
//go:embed testdata/sql/automation_files__sibling.sql
var testAutomationSibling string

// testAutomationSiblingStatus checks lease closure and the single bound progress event on replay.
// testAutomationSiblingStatus проверяет отзыв аренд и единственное событие вызова при повторе решения.
//
//go:embed testdata/sql/automation_files__sibling_status.sql
var testAutomationSiblingStatus string

// TestAutomationSiblingClosureComponent resolves the first of two gates while the other still
// has work in progress. Both decisions must preserve evidence of an uncertain external write.
// TestAutomationSiblingClosureComponent закрывает первое согласование при незавершённых действиях
// второго. Оба решения должны сохранить сведения о записи с неизвестным результатом.
func TestAutomationSiblingClosureComponent(t *testing.T) {
	for _, decision := range []string{"REJECT", "CANCEL"} {
		for _, started := range []bool{false, true} {
			want := "CANCELLED"
			if started {
				want = "UNKNOWN_OUTCOME"
			}
			t.Run(decision+"/"+want, func(t *testing.T) {
				f := newWorkflowGateRegression(t, false, true)
				for _, lease := range f.claims("gate-siblings") {
					file := "a.md"
					if stringMap(lease, "agentRef") == f.agents["b"] {
						file = "b.md"
					}
					f.complete("complete-"+file, lease, file, true)
				}
				run, err := f.service.GetRun(f.ctx, f.owner, f.runRef)
				if err != nil || len(run.GateRefs) != 2 {
					t.Fatal("expected sibling gates", err)
				}
				gate, err := f.service.GetOwnerGate(f.ctx, f.owner, run.GateRefs[0])
				if err != nil {
					t.Fatal(err)
				}
				connection := f.execute(command.CreateConnection, "sibling-connection", nil, command.ConnectionInput{
					DefinitionKey: "mattermost", Name: "Уведомления", PublicConfiguration: map[string]any{
						"base_url": "https://mattermost.example.test", "team_name": "customer-success", "channel_name": "ai-results",
					},
				}).Connection
				seedInteractionCredential(t, f.ctx, f.pool, connection.Ref, "sibling")
				if _, err := f.pool.Exec(f.ctx, testAutomationSibling, run.GateRefs[1], connection.Ref, started); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					f.execute(command.ResolveOwnerGate, "resolve-first", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: decision})
					var delivery, invocation string
					var released, fenced bool
					var events int
					if err := f.pool.QueryRow(f.ctx, testAutomationSiblingStatus, f.runRef).Scan(&delivery, &released, &invocation, &fenced, &events); err != nil {
						t.Fatal(err)
					}
					if delivery != want || !released || invocation != "UNKNOWN_OUTCOME" || !fenced || events != 1 {
						t.Fatalf("sibling notification %s closed=%t write %s closed=%t events=%d", delivery, released, invocation, fenced, events)
					}
				}
			})
		}
	}
}
