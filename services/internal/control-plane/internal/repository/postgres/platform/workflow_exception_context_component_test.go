package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestWorkflowExceptionContextComponent delivers an actual source decision and two exact file
// bodies to the manager without manufacturing a Gate, episode, grant, capture or journal in SQL.
// TestWorkflowExceptionContextComponent передаёт менеджеру настоящее решение и два exact файла,
// не создавая Gate, episode, grant, capture либо journal через SQL.
func TestWorkflowExceptionContextComponent(t *testing.T) {
	for _, mode := range []string{"file-permissions", "owner-cancel", "history-before-manager-claim", "invalid-manager-complete", "owner-revoke", "owner-delete", "owner-expired-lease"} {
		t.Run(mode, func(t *testing.T) { testWorkflowExceptionContext(t, mode) })
	}
}

// testWorkflowExceptionContext uses ordinary owner commands for the complete two-step lifecycle;
// only existing SELECT observers inspect durable provenance. Each mode owns an isolated database.
// testWorkflowExceptionContext выполняет lifecycle двух шагов обычными owner-командами;
// durable provenance читают только существующие SELECT observers. Каждый режим изолирует БД.
func testWorkflowExceptionContext(t *testing.T, mode string) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open isolated exception context database")
	}
	defer pool.Close()
	repository, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	configureComponentArtifactScanner(t, repository)
	f := &workflowRecoveryRegression{t: t, ctx: ctx, pool: pool, repository: repository, service: service, owner: owner, worker: worker, agents: map[string]string{}}
	project := f.execute(command.CreateProject, "context-project", nil, command.ProjectInput{Name: "Exact exception context", Language: "ru"}).Project
	f.projectRef = project.Ref
	manager := createLifecycleAgent(t, ctx, service, owner, project.Ref, "context-manager", "Менеджер")
	producer := createLifecycleAgent(t, ctx, service, owner, project.Ref, "context-producer", "Автор")
	producer = *f.execute(command.ChangeAgentCapability, "context-artifacts", &producer.Version, command.AgentBindingInput{AgentRef: producer.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}).Agent
	draft := entity.WorkflowVersion{ExecutionMode: "SERVER_DAG_V1", Name: "Данные исключения", Purpose: "Передать точные данные, не полномочия.", CoordinatorAgentRef: manager.Ref, Concurrency: 1, TimeoutSeconds: 180, ResultSchema: map[string]any{}, Steps: []entity.WorkflowStep{
		{Key: "analysis", Position: 1, Name: "Анализ", AgentRef: producer.Ref, Instructions: "Создать a.md.", TimeoutSeconds: 90, RequiredCapabilityKeys: []string{runtimecontract.ArtifactCapability}, ResultRequirements: []entity.WorkflowResultRequirement{{Key: "report", Kind: "ARTIFACT", FileName: "a.md", MediaType: "text/markdown"}}},
		{Key: "review", Position: 2, Name: "Проверка", AgentRef: producer.Ref, DependsOn: []string{"analysis"}, Instructions: "Создать b.md.", TimeoutSeconds: 90, RequiredCapabilityKeys: []string{runtimecontract.ArtifactCapability}, HumanGateAfter: true, GateDecisions: []string{"APPROVE", "REQUEST_CHANGES", "REJECT", "CANCEL"}, ResultRequirements: []entity.WorkflowResultRequirement{{Key: "report", Kind: "ARTIFACT", FileName: "b.md", MediaType: "text/markdown"}}},
	}}
	if mode == "file-permissions" {
		f.checkFilePublication(draft, producer)
		return
	}
	workflow := f.execute(command.CreateWorkflow, "context-create", nil, command.WorkflowInput{ProjectRef: project.Ref, Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: manager.Ref, Draft: &draft}).Workflow
	workflow = f.execute(command.ValidateWorkflow, "context-validate", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	workflow = f.execute(command.PublishWorkflow, "context-publish", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	initiator := owner
	var fileBinding *entity.AccessBinding
	if mode == "owner-revoke" {
		var subject string
		initiator, subject = previewAuthorityActor(t, ctx, repository, service, owner, "context-limited-initiator", []string{"project.view", "agent.view", "agent.launch", "workflow.view", "workflow.launch", "run.view", "artifact.upload", "artifact.bind", "artifact.delete"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
		fileBinding = previewAuthorityGrant(t, ctx, service, owner, "context-files", subject, []string{"artifact.view", "artifact.download"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	}
	launch, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: initiator, Mutation: value.Mutation{IdempotencyKey: "context-launch"}, Payload: command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}, Task: "Подготовить и проверить документы."}})
	if err != nil || launch.Run == nil {
		t.Fatal("launch native context workflow", completionOutcomeClass(err))
	}
	root := launch.Run
	f.runRef = root.Ref
	for index, name := range []string{"a.md", "b.md"} {
		claims := f.claims("context-claim-" + name)
		if len(claims) != 1 || stringMap(claims[0], "agentRef") != producer.Ref {
			t.Fatal("context fixture did not claim exact published producer")
		}
		workflowExceptionArtifactWriteAuthority(t, f, producer, claims[0])
		payload := withCompletionFiles(command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(claims[0]), LeaseRef: stringMap(claims[0], "leaseRef"), Fence: stringMap(claims[0], "fence"), Generation: runtimeRevisionMapInt64(claims[0], "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: `{"schema":"kodex.workflow-result.v1","results":[{"key":"report","source":{"kind":"CURRENT_COMPLETION"}}]}`}, []completionFileFixture{workflowCaptureProgressArtifact(name, []byte("Точные данные "+name+"\n"))})
		if mode == "invalid-manager-complete" && index == 1 {
			payload.ResultSummary = "Not a closed result declaration; the captured file remains data."
		}
		// Replay independently decodes the same wire bytes; owner preparation may mutate its private artifact slice.
		// Replay независимо декодирует те же wire bytes; owner preparation может менять свой private artifact slice.
		wire, err := json.Marshal(payload)
		if err != nil {
			t.Fatal("encode immutable context completion intent")
		}
		complete := func() {
			t.Helper()
			var fresh command.CompleteExecutionInput
			if json.Unmarshal(wire, &fresh) != nil {
				t.Fatal("decode immutable context completion intent")
			}
			fresh.Stream = payload.Stream
			f.execute(command.CompleteExecution, "context-complete-"+name, nil, fresh)
		}
		complete()
		before := f.read()
		complete()
		if !reflect.DeepEqual(before, f.read()) {
			t.Fatal("completion replay duplicated context lineage")
		}
	}
	if mode == "history-before-manager-claim" {
		// Advance an accepted dependency through the owner before the manager can freeze its catalog.
		// Владелец создаёт новую версию уже принятой зависимости до фиксации каталога менеджера.
		files, total, next, err := service.ListArtifacts(ctx, owner, query.Filter{
			ProjectRef: project.Ref, Query: "a.md", Page: query.Page{Size: 10},
		})
		if err != nil || total != 1 || len(files) != 1 || next != "" || files[0].FileName != "a.md" || files[0].Revision != 1 {
			t.Fatal("exact accepted dependency was not found before manager claim", completionOutcomeClass(err))
		}
		workflowExceptionAdvanceRevision(t, f, entity.ExecutionFileDescriptor{ArtifactRef: files[0].Ref, Revision: files[0].Revision})
	}
	// Freeze only the two workflow results even when similarly named files already exist.
	// Каталог должен включать только два результата процесса даже при совпадении имён.
	var outsiders []entity.Artifact
	if mode == "owner-delete" {
		other := f.execute(command.CreateProject, "context-other", nil, command.ProjectInput{Name: "Другой проект", Language: "ru"}).Project
		for _, sample := range []struct {
			projectRef, verdict string
		}{{other.Ref, "CLEAN"}, {project.Ref, "QUARANTINED"}} {
			if err := repository.ConfigureArtifactScanner(componentArtifactScanner{infected: sample.verdict == "QUARANTINED"}); err != nil {
				t.Fatal("configure context scanner")
			}
			file, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "context-other-" + sample.verdict}, port.ArtifactUpload{
				ProjectRef: sample.projectRef, FileName: "b.md", MediaType: "text/markdown", SizeBytes: 5, Reader: strings.NewReader("other"),
			})
			if err != nil || file.ScanState != sample.verdict {
				t.Fatal("context exclusion fixture has unexpected admission", completionOutcomeClass(err))
			}
			outsiders = append(outsiders, file)
		}
		configureComponentArtifactScanner(t, repository)
	}
	var sourceGate entity.OwnerGate
	const comment = "Исправить AR01 и SEC01.\nСохранить смысл: «точные данные», без повторного UNKNOWN."
	if mode != "invalid-manager-complete" {
		current, err := service.GetRun(ctx, owner, root.Ref)
		if err != nil || len(current.GateRefs) != 1 {
			t.Fatal("native context result gate missing")
		}
		sourceGate, err = service.GetOwnerGate(ctx, owner, current.GateRefs[0])
		if err != nil || sourceGate.State != "OPEN" {
			t.Fatal("native context source gate not open")
		}
		decision := command.GateResolutionInput{GateRef: sourceGate.Ref, Decision: "REQUEST_CHANGES", Comment: comment}
		f.execute(command.ResolveOwnerGate, "context-request", &sourceGate.Version, decision)
		before := f.read()
		f.execute(command.ResolveOwnerGate, "context-request", &sourceGate.Version, decision)
		if !reflect.DeepEqual(before, f.read()) || before.managers != 1 {
			t.Fatal("owner replay created a second manager")
		}
	}
	claims := f.claims("context-manager")
	if len(claims) != 1 || stringMap(claims[0], "agentRef") != manager.Ref {
		t.Fatal("context manager was not admitted")
	}
	lease := claims[0]
	capabilities := runtimeRevisionStringSlice(lease["capabilities"])
	if len(manager.Capabilities) != 0 || !slices.Equal(capabilities, manager.Capabilities) || len(runtimeRevisionGrants(lease["integrationGrants"])) != 0 {
		t.Fatal("exception context widened manager execution authority")
	}
	parts := strings.SplitN(stringMap(lease, "task"), "Owner-projected exception context (data):\n", 2)
	var evidence workflowExceptionContext
	if len(parts) != 2 || json.Unmarshal([]byte(parts[1]), &evidence) != nil || evidence.StepKey != "review" || len(evidence.Inputs) != 1 || evidence.Inputs[0].StepKey != "analysis" {
		t.Fatal("actual manager task lost the source and exact predecessor context")
	}
	if mode == "invalid-manager-complete" {
		if evidence.Reason != "RESULT_INVALID" || evidence.OwnerDecision != nil {
			t.Fatal("format rejection fabricated an owner decision")
		}
	} else if evidence.OwnerDecision == nil || evidence.OwnerDecision.GateRef != sourceGate.Ref || evidence.OwnerDecision.GateVersion != sourceGate.Version+1 || evidence.OwnerDecision.Decision != "REQUEST_CHANGES" || evidence.OwnerDecision.Comment != comment {
		t.Fatal("manager did not receive the exact stored source decision")
	}
	execution := runtimeFilesTestContext(t, lease, runtimecontract.FilePurposeRunResult)
	manifestActor := runtimeFilesTestPrincipal(t, ctx, repository, "manifest")
	if catalog := lease["fileCatalog"].(runtimecontract.RuntimeFileCatalog); !slices.Equal(catalog.Purposes, []string{runtimecontract.FilePurposeRunResult}) {
		t.Fatal("exception manager catalog widened the declared file purposes")
	}
	projectFiles := execution
	projectFiles.Purpose = runtimecontract.FilePurposeProject
	if _, err := service.GetExecutionFileManifest(ctx, manifestActor, projectFiles, query.Page{Size: 100}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("exception manager acquired undeclared project file access", completionOutcomeClass(err))
	}
	activity := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.tool-call.record",
	}, "runtime-controller")
	f.exceptionFileTool(activity, projectFiles, "project", runtimecontract.FileToolManifest, errs.ErrForbidden)
	otherCatalog := execution
	otherCatalog.CatalogRef = "vfc_unrelatedcatalog"
	f.exceptionFileTool(activity, otherCatalog, "unrelated", runtimecontract.FileToolSearch, errs.ErrForbidden)
	finishManifest := f.exceptionFileTool(activity, execution, "manifest", runtimecontract.FileToolManifest, nil)
	page, err := service.GetExecutionFileManifest(ctx, manifestActor, execution, query.Page{Size: 100})
	if err != nil || page.Total != 2 || len(page.Items) != 2 || page.Next != "" {
		t.Fatalf("manager catalog does not contain exactly source and dependency files: outcome=%s total=%d items=%d next=%t", completionOutcomeClass(err), page.Total, len(page.Items), page.Next != "")
	}
	finishManifest()
	finishSearch := f.exceptionFileTool(activity, execution, "search", runtimecontract.FileToolSearch, nil)
	found, err := service.SearchExecutionFiles(ctx, runtimeFilesTestPrincipal(t, ctx, repository, "search"), execution, "b.md", query.Page{Size: 20})
	if err != nil || len(found.Items) != 1 || found.Items[0].Name != "b.md" || found.Items[0].Revision != 1 {
		t.Fatal("exception discovery did not return the exact submitted file", completionOutcomeClass(err))
	}
	finishSearch()
	reader := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.artifact.read"}, "runtime-controller")
	metadataActor := runtimeFilesTestPrincipal(t, ctx, repository, "metadata")
	for index, file := range page.Items {
		if file.Name != "a.md" && file.Name != "b.md" {
			t.Fatal("manager received an unrelated file")
		}
		expected := []byte("Точные данные " + file.Name + "\n")
		digest := sha256.Sum256(expected)
		if file.Digest != "sha256:"+hex.EncodeToString(digest[:]) || file.Revision != 1 {
			t.Fatal("manager catalog changed exact producing content pins")
		}
		exact := query.ExecutionFileRef{EntryRef: file.EntryRef, ArtifactRef: file.ArtifactRef, Revision: file.Revision, Digest: file.Digest}
		if _, err := service.GetExecutionFileMetadata(ctx, metadataActor, execution, exact); err != nil {
			t.Fatal("manager exact metadata denied", completionOutcomeClass(err))
		}
		preview, err := service.PreviewExecutionFile(ctx, runtimeFilesTestPrincipal(t, ctx, repository, "preview"), execution, exact, 16384)
		if err != nil || preview.Truncated || preview.Text != string(expected) {
			t.Fatal("manager exact preview bytes changed", completionOutcomeClass(err))
		}
		finishRead := f.exceptionFileTool(activity, execution, "read"+strconv.Itoa(index), runtimecontract.FileToolRead, nil)
		download, err := service.ReadExecutionArtifact(ctx, reader, execution.LeaseRef, execution.Fence, execution.Generation, file.ArtifactRef)
		if err != nil {
			t.Fatal("manager source bytes denied", completionOutcomeClass(err))
		}
		body, readErr := io.ReadAll(io.LimitReader(download.Reader, int64(len(expected))+1))
		closeErr := download.Reader.Close()
		if readErr != nil || closeErr != nil || !bytes.Equal(body, expected) {
			t.Fatal("manager source bytes changed")
		}
		finishRead()
		forged := exact
		forged.Revision++
		if _, err := service.GetExecutionFileMetadata(ctx, metadataActor, execution, forged); !errors.Is(err, errs.ErrNotFound) {
			t.Fatal("undeclared revision was accepted", completionOutcomeClass(err))
		}
		if mode == "owner-cancel" && file.Name == "b.md" {
			workflowExceptionAdvanceRevision(t, f, file)
			old, err := service.PreviewExecutionFile(ctx, runtimeFilesTestPrincipal(t, ctx, repository, "preview"), execution, exact, 16384)
			if err != nil || old.Text != string(expected) || old.Metadata.File.Revision != file.Revision {
				t.Fatal("new owner revision displaced the exact frozen producer body", completionOutcomeClass(err))
			}
		}
	}
	for _, outside := range outsiders {
		if _, err := service.ReadExecutionArtifact(ctx, reader, execution.LeaseRef, execution.Fence, execution.Generation, outside.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatal("manager opened an unrelated or quarantined file", completionOutcomeClass(err))
		}
	}
	if mode == "owner-revoke" || mode == "owner-delete" {
		denied := page.Items
		if mode == "owner-revoke" {
			f.execute(command.RevokeAccessBinding, "context-revoke", &fileBinding.Version, command.AccessBindingInput{BindingRef: fileBinding.Ref})
		} else {
			denied = page.Items[:1]
			file := denied[0]
			impact, err := service.GetArtifactImpact(ctx, owner, file.ArtifactRef, "DELETE")
			if err != nil || !impact.Permitted || impact.ActiveRuntimeCount == 0 {
				t.Fatal("live manager is missing from file deletion impact", completionOutcomeClass(err))
			}
			f.execute(command.DeleteArtifact, "context-delete", &file.Version, command.ArtifactLifecycleInput{ArtifactRef: file.ArtifactRef, ImpactDigest: impact.Digest})
			remaining, err := service.SearchExecutionFiles(ctx, runtimeFilesTestPrincipal(t, ctx, repository, "search"), execution, file.Name, query.Page{Size: 20})
			if err != nil || remaining.Total != 0 || len(remaining.Items) != 0 {
				t.Fatal("deleted context file remained searchable", completionOutcomeClass(err))
			}
		}
		visible, err := service.GetExecutionFileManifest(ctx, manifestActor, execution, query.Page{Size: 100})
		expected := page.Items[len(denied):]
		if err != nil || visible.Total != int64(len(expected)) || visible.Catalog.Digest != page.Catalog.Digest ||
			!slices.EqualFunc(visible.Items, expected, func(a, b entity.ExecutionFileDescriptor) bool { return a.EntryRef == b.EntryRef }) {
			t.Fatal("manager manifest did not reflect current file eligibility", completionOutcomeClass(err))
		}
		for _, file := range denied {
			exact := query.ExecutionFileRef{EntryRef: file.EntryRef, ArtifactRef: file.ArtifactRef, Revision: file.Revision, Digest: file.Digest}
			if _, err := service.GetExecutionFileMetadata(ctx, metadataActor, execution, exact); !errors.Is(err, errs.ErrNotFound) {
				t.Fatal("ineligible exact file metadata remained readable", completionOutcomeClass(err))
			}
			if _, err := service.PreviewExecutionFile(ctx, runtimeFilesTestPrincipal(t, ctx, repository, "preview"), execution, exact, 16384); !errors.Is(err, errs.ErrNotFound) {
				t.Fatal("ineligible exact file preview remained readable", completionOutcomeClass(err))
			}
			if _, err := service.ReadExecutionArtifact(ctx, reader, execution.LeaseRef, execution.Fence, execution.Generation, file.ArtifactRef); !errors.Is(err, errs.ErrNotFound) {
				t.Fatal("ineligible exact file bytes remained readable", completionOutcomeClass(err))
			}
		}
	} else if mode == "owner-expired-lease" {
		// Canonical leases last thirty seconds; no database clock or lease row is rewritten.
		// Канонический lease живёт тридцать секунд; часы БД и строки lease не меняются.
		timer := time.NewTimer(31 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			t.Fatal("context lease expiry budget exceeded")
		}
		if _, err := service.GetExecutionFileManifest(ctx, manifestActor, execution, query.Page{Size: 100}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatal("expired manager lease retained file access", completionOutcomeClass(err))
		}
		f.exceptionFileTool(activity, execution, "expired", runtimecontract.FileToolManifest, errs.ErrForbidden)
		if pending := f.claims("context-reclaim-before-native-stop"); len(pending) != 0 {
			t.Fatal("expired manager was replaced before native writer reconciliation")
		}
		checkpoint := f.execute(command.CompleteExecution, "context-expired-native-checkpoint", nil, command.CompleteExecutionInput{
			NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: execution.LeaseRef, Fence: execution.Fence,
			Generation: execution.Generation, Success: true, ResultSummary: "Stopped native manager checkpoint", Usage: turnUsageFixture(),
		})
		if checkpoint.Runtime["nativeCheckpointRecorded"] != true {
			t.Fatal("expired native manager checkpoint was not recorded")
		}
		fresh := f.claims("context-reclaim")
		if len(fresh) != 1 || stringMap(fresh[0], "nodeRef") != stringMap(lease, "nodeRef") || stringMap(fresh[0], "leaseRef") == stringMap(lease, "leaseRef") || runtimeRevisionMapInt64(fresh[0], "generation") <= runtimeRevisionMapInt64(lease, "generation") {
			t.Fatal("manager recovery did not create a fresh fenced lease")
		}
		freshCatalog := runtimeFilesTestContext(t, fresh[0], runtimecontract.FilePurposeRunResult)
		if current, err := service.GetExecutionFileManifest(ctx, manifestActor, freshCatalog, query.Page{Size: 100}); err != nil || len(current.Items) != 2 {
			t.Fatal("fresh manager generation lost exact context files", completionOutcomeClass(err))
		}
		lease, execution = fresh[0], freshCatalog
	} else if mode == "invalid-manager-complete" {
		f.complete("context-manager-finished", lease, "", false)
		f.exceptionFileTool(activity, execution, "complete", runtimecontract.FileToolManifest, errs.ErrForbidden)
		if _, err := service.GetExecutionFileManifest(ctx, manifestActor, execution, query.Page{Size: 100}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatal("completed manager retained file access", completionOutcomeClass(err))
		}
	}
	current, err := service.GetRun(ctx, owner, root.Ref)
	if err != nil {
		t.Fatal("read context root for cancellation")
	}
	f.execute(command.CancelRun, "context-cancel", &current.Version, command.RunCommandInput{RunRef: root.Ref})
	f.exceptionFileTool(activity, execution, "cancel", runtimecontract.FileToolManifest, errs.ErrForbidden)
	if _, err := service.GetExecutionFileManifest(ctx, manifestActor, execution, query.Page{Size: 100}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("cancelled manager retained file access", completionOutcomeClass(err))
	}
	history, err := service.GetRun(ctx, owner, stringMap(lease, "runRef"))
	if err != nil || history.Task != stringMap(lease, "task") {
		t.Fatal("context cancellation erased the immutable manager task")
	}
	if len(f.claims("context-no-resurrection")) != 0 {
		t.Fatal("cancelled context re-admitted model work")
	}
}

// workflowExceptionArtifactWriteAuthority checks configured agent and frozen RR capability pins,
// then independently checks the root initiator's exact fresh upload permission without changing state.
// workflowExceptionArtifactWriteAuthority проверяет configured agent и frozen RR capability pins,
// затем независимо проверяет fresh upload право root initiator, не меняя состояние.
func workflowExceptionArtifactWriteAuthority(t *testing.T, f *workflowRecoveryRegression, producer entity.Agent, claim map[string]any) {
	t.Helper()
	if !slices.Equal(producer.Capabilities, []string{runtimecontract.ArtifactCapability}) ||
		!slices.Equal(runtimeRevisionStringSlice(claim["capabilities"]), producer.Capabilities) {
		t.Fatal("producer configured and frozen artifact capability pins differ")
	}
	// Match Service.principal: the transport proof carries UUID identities, while
	// resolveScope accepts only the current public references resolved by the owner.
	// Повторяем Service.principal: transport proof содержит UUID, а resolveScope
	// принимает только текущие публичные ссылки, разрешённые владельцем состояния.
	principal, err := f.repository.ResolvePrincipal(f.ctx, f.worker)
	if err != nil {
		t.Fatal("resolve artifact authority principal", completionOutcomeClass(err))
	}
	current, err := f.repository.resolveScope(f.ctx, principal)
	if err != nil {
		t.Fatal("resolve artifact authority observer", completionOutcomeClass(err))
	}
	// The production authority query locks agent/actor rows against concurrent revocation.
	// Production-запрос полномочий блокирует строки agent/actor от конкурентного отзыва.
	tx, err := f.pool.BeginTx(f.ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatal("begin artifact authority observer", completionOutcomeClass(err))
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	lease, err := f.repository.lease(f.ctx, tx, current, command.LeaseInput{LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: runtimeRevisionMapInt64(claim, "generation")}, false)
	if err != nil {
		t.Fatal("resolve exact artifact authority lease", completionOutcomeClass(err))
	}
	var allowed bool
	var actorRef string
	if err := tx.QueryRow(f.ctx, queryRuntimeCompleteexecutionSelectAgentCapability, current.organizationID,
		runtimecontract.ArtifactCapability, lease["nodeID"], lease["leaseID"]).Scan(&allowed, &actorRef, nil); err != nil || !allowed {
		t.Fatal("configured agent and stored RR deny artifact capability", completionOutcomeClass(err))
	}
	current.actorRef = actorRef
	if err := f.repository.requireArtifactUploadAccess(f.ctx, tx, current, stringMap(lease, "projectRef")); err != nil {
		t.Fatal("fresh root initiator upload permission denied", completionOutcomeClass(err))
	}
}

// workflowExceptionAdvanceRevision creates a distinct revision through the actual project assistant
// proposal, owner validation and apply path. It never inserts revision/content rows or supplies a scan receipt.
// workflowExceptionAdvanceRevision создаёт отдельную ревизию через настоящий proposal помощника,
// owner validation и apply. Helper не вставляет revision/content строки и не задаёт scan receipt.
func workflowExceptionAdvanceRevision(t *testing.T, f *workflowRecoveryRegression, file entity.ExecutionFileDescriptor) {
	t.Helper()
	profile := f.execute(command.CreateProjectAssistant, "context-revision-helper", nil, command.ProjectAssistantInput{ProjectRef: f.projectRef, Name: "Проверка версии", Purpose: "Создать одну новую ревизию с подтверждением владельца.", Instructions: "Не менять исходную историю."}).ProjectAssistant
	if profile == nil {
		t.Fatal("native revision helper missing")
	}
	agent, err := f.service.GetAgent(f.ctx, f.owner, profile.AgentRef)
	if err != nil {
		t.Fatal("read native revision helper")
	}
	f.execute(command.ChangeAgentCapability, "context-revision-capability", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true})
	conversation := f.execute(command.CreateAssistantConversation, "context-revision-conversation", nil, command.AssistantConversationInput{AssistantScope: "PROJECT", ProjectRef: f.projectRef, Context: entity.AssistantContextDescriptor{EntityKind: "FILE", EntityRef: file.ArtifactRef}}).Conversation
	f.execute(command.AddAssistantTurn, "context-revision-turn", nil, command.AssistantTurnInput{ConversationRef: conversation.Ref, Content: "Сохранить отдельную новую версию этого материала.", DeliveryMode: "QUEUE"})
	var lease map[string]any
	for _, candidate := range f.claims("context-revision-claim") {
		if stringMap(candidate, "sessionRef") == conversation.SessionRef {
			lease = candidate
		}
	}
	if lease == nil {
		t.Fatal("native revision helper did not claim its own turn")
	}
	operation := entity.AssistantPlanOperation{Key: "new-version", Type: createProjectFileRevision, Title: "Отдельная версия", Summary: "Не подменять ранее принятый файл.", Parameters: map[string]any{"artifactRef": file.ArtifactRef, "mediaType": "text/markdown", "content": "Иная версия после manager snapshot.\n"}}
	plan := executeWorkerAssistantPlan(t, f.ctx, f.service, f.worker, lease, "context-revision-proposal", operation).Plan
	if plan == nil {
		t.Fatal("native revision proposal missing")
	}
	validated := f.execute(command.ValidateAssistantPlan, "context-revision-validate", &plan.Version, command.AssistantPlanInput{PlanRef: plan.Ref, Revision: plan.Revision}).Plan
	if validated == nil || validated.State != "VALID" {
		t.Fatal("native revision proposal did not validate")
	}
	applied := f.execute(command.ApplyAssistantPlan, "context-revision-apply", &validated.Version, command.AssistantPlanInput{PlanRef: validated.Ref, Revision: validated.Revision})
	if applied.PlanReceipt == nil || applied.PlanReceipt.Outcome != "APPLIED" || len(applied.PlanReceipt.Operations) != 1 || applied.PlanReceipt.Operations[0].ArtifactRevision == nil || applied.PlanReceipt.Operations[0].ArtifactRevision.Revision != file.Revision+1 {
		t.Fatal("native revision apply did not produce one distinct receipt")
	}
	f.complete("context-revision-finished", lease, "", false)
}

// exceptionFileTool requires the same admission as a callback before it may read a file.
// Its completion records the final projection for the same lease and immutable catalog.
// exceptionFileTool проверяет допуск вызова до чтения файла так же, как обработчик раннера.
// Возвращённая функция регистрирует завершение для той же аренды и неизменяемого каталога.
func (f *workflowRecoveryRegression) exceptionFileTool(activity value.Principal, execution query.ExecutionFileContext, label, tool string, denied error) func() {
	f.t.Helper()
	input := command.RunToolCallInput{
		LeaseRef: execution.LeaseRef, Fence: execution.Fence, Generation: execution.Generation,
		CallRef: "tcl_exception" + label, Tool: tool, GrantRef: execution.CatalogRef,
		SafeParameters: map[string]any{"purpose": execution.Purpose}, State: "RUNNING", Revision: 1,
	}
	record := func() {
		f.t.Helper()
		result, err := f.service.Execute(f.ctx, command.Command{
			Kind: command.RecordRunToolCall, Principal: activity, Payload: input,
			Mutation: value.Mutation{IdempotencyKey: "exception-file-" + label + "-" + input.State},
		})
		if denied != nil {
			if !errors.Is(err, denied) {
				f.t.Fatalf("unexpected exception file admission for %s: %s", label, completionOutcomeClass(err))
			}
			return
		}
		if err != nil || result.Event == nil || result.Event.ToolCall == nil || result.Event.ToolCall.GrantRef != input.GrantRef ||
			result.Event.ToolCall.State != input.State || result.Event.ToolCall.Tool != tool {
			f.t.Fatalf("exception file projection %s %s failed: %s", label, input.State, completionOutcomeClass(err))
		}
	}
	record()
	return func() {
		f.t.Helper()
		input.State, input.Revision, input.DurationMS, input.SafeResult = "SUCCEEDED", 2, 1, tool+":completed"
		record()
	}
}

// checkFilePublication verifies that a saved artifact requirement cannot be approved without
// a step-level capability and that a grant revoked after validation stops publication.
// checkFilePublication проверяет отказ при отсутствии явного разрешения этапа на выдачу файла
// и невозможность публикации после отзыва права сотрудника между проверкой и публикацией.
func (f *workflowRecoveryRegression) checkFilePublication(draft entity.WorkflowVersion, producer entity.Agent) {
	f.t.Helper()
	draft.Steps[1].RequiredCapabilityKeys = nil
	workflow := f.execute(command.CreateWorkflow, "files-create", nil, command.WorkflowInput{
		ProjectRef: f.projectRef, Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: draft.CoordinatorAgentRef, Draft: &draft,
	}).Workflow
	input := command.WorkflowInput{Ref: workflow.Ref}
	deny := func(kind command.Kind, key string) {
		f.t.Helper()
		_, err := f.service.Execute(f.ctx, command.Command{
			Kind: kind, Principal: f.owner, Payload: input,
			Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &workflow.Version},
		})
		if !errors.Is(err, errs.ErrInvalid) {
			f.t.Fatalf("unexpected workflow publication outcome %s: %s", key, completionOutcomeClass(err))
		}
		saved, err := f.service.GetWorkflow(f.ctx, f.owner, workflow.Ref)
		if err != nil || saved.Version != workflow.Version || saved.State != workflow.State || saved.Published != nil {
			f.t.Fatal("rejected command changed workflow publication")
		}
	}
	deny(command.ValidateWorkflow, "file-step-missing")
	draft.Steps[1].RequiredCapabilityKeys = []string{runtimecontract.ArtifactCapability}
	workflow = f.execute(command.UpdateWorkflow, "files-step-update", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref, Draft: &draft}).Workflow
	workflow = f.execute(command.ValidateWorkflow, "files-validate", &workflow.Version, input).Workflow
	binding := command.AgentBindingInput{AgentRef: producer.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: false}
	revoked := f.execute(command.ChangeAgentCapability, "files-revoke", &producer.Version, binding).Agent
	deny(command.PublishWorkflow, "file-agent-revoked")
	binding.Enabled = true
	f.execute(command.ChangeAgentCapability, "files-restore", &revoked.Version, binding)
	published := f.execute(command.PublishWorkflow, "files-publish", &workflow.Version, input).Workflow
	if published == nil || published.Published == nil || len(published.Published.Steps) != 2 {
		f.t.Fatal("explicitly restored file producer could not publish the saved workflow")
	}
}
