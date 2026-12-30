package platform

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// scannerOutageStream changes readiness after the object upload but before the owner commit.
// scannerOutageStream меняет готовность после записи объекта, до фиксации результата владельцем.
type scannerOutageStream struct {
	command.CompletionStream
	offline func()
}

// Finish forwards the stream status and simulates scanner loss only on complete delivery.
// Finish передаёт исходный статус потока и имитирует сбой сканера только после полной передачи.
func (stream scannerOutageStream) Finish() error {
	if err := stream.CompletionStream.Finish(); err != nil {
		return err
	}
	stream.offline()
	return nil
}

// TestRuntimeScannerAdmissionComponent simulates outages across queue, live execution and continuation.
// An isolated PostgreSQL owner must preserve the blocked candidate and publish its result only once.
// TestRuntimeScannerAdmissionComponent имитирует сбои сканера в очереди, активном ходе и при продолжении.
// В изолированной PostgreSQL владелец сохраняет кандидата и публикует его результат ровно один раз.
func TestRuntimeScannerAdmissionComponent(t *testing.T) {
	t.Run("text_after_blocked_pages", testScannerClaimPages)
	t.Run("prepared_text_report", testScannerPreparedTextReport)
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	execute := newComponentCommandExecutor(t, ctx, service, "scanner-")
	offline := func() {
		t.Helper()
		if err := repository.ConfigureArtifactScanner(componentArtifactScanner{readyErr: errs.ErrUnavailable}); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(kind command.Kind, actor value.Principal, key string, payload any) {
		t.Helper()
		_, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "scanner-" + key}, Payload: payload})
		if !errors.Is(err, errs.ErrArtifactScannerUnavailable) {
			t.Fatalf("%s returned %v", kind, err)
		}
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Scanner", Language: "ru"}).Project
	writer := createLifecycleAgent(t, ctx, service, owner, project.Ref, "scanner-writer", "Writer")
	text := createLifecycleAgent(t, ctx, service, owner, project.Ref, "scanner-text", "Text")
	execute(command.ChangeAgentCapability, owner, "files", &writer.Version, command.AgentBindingInput{AgentRef: writer.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true})
	input := command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: writer.Ref}, Task: "Скажи привет"}
	key := "scanner-receipt"
	upload := func() (entity.Artifact, error) {
		return service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: key}, platformrepo.ArtifactUpload{ProjectRef: project.Ref, FileName: "notes.txt", MediaType: "text/plain", SizeBytes: 5, Reader: strings.NewReader("notes")})
	}
	original, err := upload()
	if err != nil {
		t.Fatal(err)
	}
	pending := execute(command.LaunchRun, owner, "pending", nil, input).Run
	offline()
	if !errors.Is(service.CheckUploadStream(ctx, owner, "scanner-new", false), errs.ErrArtifactScannerUnavailable) || !errors.Is(service.CheckUploadStream(ctx, owner, key, true), errs.ErrArtifactScannerUnavailable) {
		t.Fatal("new upload or cross-operation receipt passed admission")
	}
	if err := service.CheckUploadStream(ctx, owner, key, false); err != nil {
		t.Fatal(err)
	}
	replayed, replayErr := upload()
	if replayErr != nil || replayed.Ref != original.Ref {
		t.Fatalf("confirmed upload replay failed: %v", replayErr)
	}
	empty := func(key string) {
		t.Helper()
		if len(execute(command.ClaimExecution, worker, key, nil, command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}).RuntimeItems) != 0 {
			t.Fatal("unexpected claim")
		}
	}
	empty("offline")
	refused(command.LaunchRun, owner, "refused", input)
	safe := input
	safe.Target.Ref, safe.Task = text.Ref, "Напиши слово «скачать»"
	simple := execute(command.LaunchRun, owner, "safe", nil, safe).Run
	lease := claimComponentExecution(t, ctx, service, worker, simple.Ref, "scanner-simple")
	if result := completeClaimedExecution(t, ctx, service, worker, lease, "scanner-simple", false); result.Run.State != "SUCCEEDED" {
		t.Fatal("text execution failed during scanner outage")
	}
	empty("finish-pass")
	empty("blocked")
	firstText := execute(command.LaunchRun, owner, "hinted", nil, safe).Run
	firstLease := claimComponentExecution(t, ctx, service, worker, firstText.Ref, "scanner-hinted")
	completeClaimedExecution(t, ctx, service, worker, firstLease, "scanner-hinted", false)
	configureComponentArtifactScanner(t, repository)
	secondText := execute(command.LaunchRun, owner, "restored", nil, safe).Run
	lease = claimComponentExecution(t, ctx, service, worker, pending.Ref, "scanner-pending")
	offline()
	content := []byte("result")
	digest := sha256.Sum256(content)
	files := []completionFileFixture{{FileName: "result.txt", MediaType: "text/plain", Content: content, SizeBytes: int64(len(content)), SHA256: hex.EncodeToString(digest[:])}}
	done := withCompletionFiles(command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, ResultSummary: "Result", Usage: turnUsageFixture(), NativeSession: nativeCheckpointForClaimFixture(lease)}, files)
	refused(command.CompleteExecution, worker, "publish", done)
	configureComponentArtifactScanner(t, repository)
	store := &completionProbeStore{Store: repository.objects}
	repository.objects = store
	staged := done
	staged.Stream = scannerOutageStream{CompletionStream: done.Stream, offline: offline}
	refused(command.CompleteExecution, worker, "publish", staged)
	repository.objects = store.Store
	if store.puts != 1 || store.deletes != 1 {
		t.Fatal("scanner loss at commit did not clean up the staged version")
	}
	state, err := service.GetRun(ctx, owner, pending.Ref)
	if err != nil || state.State != "RUNNING" || len(state.ArtifactRefs) != 0 {
		t.Fatal("blocked output changed the run", err)
	}
	configureComponentArtifactScanner(t, repository)
	published := execute(command.CompleteExecution, worker, "publish", nil, done).Run
	if published.State != "SUCCEEDED" || len(published.ArtifactRefs) != 1 {
		t.Fatal("completion did not publish exactly one result")
	}
	ref := published.ArtifactRefs[0]
	secondLease := claimComponentExecution(t, ctx, service, worker, secondText.Ref, "scanner-restored")
	completeClaimedExecution(t, ctx, service, worker, secondLease, "scanner-restored", false)
	empty("duplicate")
	offline()
	refused(command.AddSessionTurn, owner, "next", command.SessionTurnInput{SessionRef: pending.SessionRef, RunRef: pending.Ref, Task: "Продолжай"})
	configureComponentArtifactScanner(t, repository)
	input.AttachmentSetRef = finalizedAttachmentSetRef(t, ctx, service, owner, project.Ref, "RUN_INPUT", "scanner-set", ref)
	next := execute(command.LaunchRun, owner, "consumer", nil, input).Run
	lease = claimComponentExecution(t, ctx, service, worker, next.Ref, "scanner-consumer")
	reader := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.artifact.read"}, "runtime-controller")
	offline()
	download, err := service.ReadExecutionArtifact(ctx, reader, stringMap(lease, "leaseRef"), stringMap(lease, "fence"), runtimeRevisionMapInt64(lease, "generation"), ref)
	if download.Reader != nil {
		download.Reader.Close()
		t.Fatal("received file during scanner outage")
	}
	if !errors.Is(err, errs.ErrArtifactScannerUnavailable) {
		t.Fatal("unexpected read refusal", err)
	}
	configureComponentArtifactScanner(t, repository)
	download, err = service.ReadExecutionArtifact(ctx, reader, stringMap(lease, "leaseRef"), stringMap(lease, "fence"), runtimeRevisionMapInt64(lease, "generation"), ref)
	if err != nil {
		t.Fatal("read after recovery", err)
	}
	download.Reader.Close()
	completeClaimedExecution(t, ctx, service, worker, lease, "scanner-consumer", false)
	empty("final")
}

// testScannerClaimPages queues the same file-enabled agent under two principals in separate sessions.
// Only the second principal lacks file authority. Each text turn must pass despite older blocked pages.
// testScannerClaimPages ставит одного сотрудника с файлами в очередь от двух инициаторов в разных сессиях.
// Только у второго нет прав на файлы. Каждый текстовый ход должен пройти за предыдущими заблокированными страницами.
func testScannerClaimPages(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	execute := newComponentCommandExecutor(t, ctx, service, "pages-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Scanner pages", Language: "ru"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "scanner-pages", "Queue")
	execute(command.ChangeAgentCapability, owner, "files", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true})
	identity := platformrepo.ProofPrincipalInput{ExternalActorID: "20000000-0000-4000-8000-000000006421", ExternalTenantID: "20000000-0000-4000-8000-000000000002", ExternalDisplayName: "scanner-pages-actor", CallerWorkload: "control-api-gateway", Operation: "platform.runs.launch"}
	if _, err := repository.ResolveProofAuthority(ctx, identity); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("unbound actor: %v", err)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{Query: identity.ExternalDisplayName}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatalf("actor registration: %v", err)
	}
	previewAuthorityGrant(t, ctx, service, owner, "scanner-pages-text", subjects[0].Ref, []string{"project.view", "agent.view", "agent.launch", "run.view"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	actor := resolvedTestPrincipal(t, ctx, repository, identity, "control-api-gateway")
	input := command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Напиши слово"}
	var blocked, text []string
	for page := range 4 {
		configureComponentArtifactScanner(t, repository)
		for range 16 {
			blocked = append(blocked, execute(command.LaunchRun, owner, fmt.Sprintf("file-%d", len(blocked)), nil, input).Run.Ref)
		}
		if err := repository.ConfigureArtifactScanner(componentArtifactScanner{readyErr: errs.ErrUnavailable}); err != nil {
			t.Fatal(err)
		}
		text = append(text, execute(command.LaunchRun, actor, fmt.Sprintf("text-%d", page), nil, input).Run.Ref)
	}
	claim := func(key string) []map[string]any {
		t.Helper()

		return execute(command.ClaimExecution, worker, key, nil, command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1, SchedulingCapacity: scannerClaimCapacity()}).RuntimeItems
	}
	completed := 0
	for poll := range 12 {
		items := claim(fmt.Sprintf("poll-%d", poll))
		if len(items) == 0 {
			continue
		}
		if len(items) != 1 || stringMap(items[0], "runRef") != text[completed] {
			t.Fatal("wrong execution during scanner outage")
		}
		if capabilities, ok := items[0]["capabilities"].([]string); !ok || contains(capabilities, runtimecontract.ArtifactCapability) {
			t.Fatal("text turn gained file authority")
		}
		t.Logf("text after %d blocked tasks claimed on poll %d", 16*(completed+1), poll+1)
		if result := completeClaimedExecution(t, ctx, service, worker, items[0], fmt.Sprintf("pages-text-%d", completed), false); result.Run.State != "SUCCEEDED" {
			t.Fatal("text did not complete")
		}
		completed++
		if completed == len(text) {
			break
		}
	}
	if completed != len(text) {
		t.Fatalf("text starved behind %d blocked tasks after 12 polls", 16*(completed+1))
	}
	// A direct run starts its process immediately. Only the execution node waits for a lease.
	// У прямого запуска процесс стартует сразу. В очереди аренды находится узел исполнения.
	for _, ref := range blocked {
		run, graph, err := service.GetRunGraph(ctx, owner, ref)
		if err != nil || run.State != "RUNNING" {
			t.Fatalf("blocked run changed: %v", err)
		}
		executions := 0
		for _, node := range graph.Nodes {
			if node.Type == "AGENT_EXECUTION" {
				executions++
				if node.State != "QUEUED" {
					t.Fatalf("blocked execution left queue: %s", node.State)
				}
			}
		}
		if executions != 1 {
			t.Fatal("blocked execution missing or duplicated")
		}
	}
	// A queued text turn must stop qualifying immediately if its actor gains file access.
	// После выдачи прав на файлы уже поставленный в очередь текст теряет исключение.
	late := execute(command.LaunchRun, actor, "late-text", nil, input).Run
	grant := previewAuthorityGrant(t, ctx, service, owner, "scanner-pages-extended", subjects[0].Ref,
		[]string{"artifact.view", "artifact.download", "artifact.upload", "artifact.bind"},
		entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	for poll := range 5 {
		if len(claim(fmt.Sprintf("extended-%d", poll))) != 0 {
			t.Fatal("claim reused stale text-only permissions")
		}
	}
	execute(command.RevokeAccessBinding, owner, "remove-files", &grant.Version, command.AccessBindingInput{BindingRef: grant.Ref})
	var resumed []map[string]any
	for poll := range 5 {
		resumed = claim(fmt.Sprintf("limited-%d", poll))
		if len(resumed) != 0 {
			break
		}
	}
	if len(resumed) != 1 || stringMap(resumed[0], "runRef") != late.Ref || contains(runtimeRevisionStringSlice(resumed[0]["capabilities"]), runtimecontract.ArtifactCapability) {
		t.Fatal("next pass did not recheck narrowed permissions")
	}
	completeClaimedExecution(t, ctx, service, worker, resumed[0], "pages-late", false)
	if len(claim("blocked-head")) != 0 {
		t.Fatal("blocked head unexpectedly claimed")
	}
	configureComponentArtifactScanner(t, repository)
	items := claim("restored")
	if len(items) != 1 || stringMap(items[0], "runRef") != blocked[0] {
		t.Fatal("recovery skipped oldest execution")
	}
	if !contains(runtimeRevisionStringSlice(items[0]["capabilities"]), runtimecontract.ArtifactCapability) {
		t.Fatal("recovered execution lost file authority")
	}
	completeClaimedExecution(t, ctx, service, worker, items[0], "pages-restored", false)
	next := claim("next")
	if len(next) != 1 || stringMap(next[0], "runRef") != blocked[1] {
		t.Fatal("second poll duplicated or skipped a recovered execution")
	}
	completeClaimedExecution(t, ctx, service, worker, next[0], "pages-next", false)
}

// scannerClaimCapacity enables the sixteen-row resource queue without artificial capacity pressure.
// scannerClaimCapacity включает очередь из шестнадцати кандидатов без искусственной нехватки ресурсов.
func scannerClaimCapacity() *command.RuntimeSchedulingCapacity {
	return &command.RuntimeSchedulingCapacity{ObservedAt: time.Now(), Overhead: command.RuntimeNodeCapacity{CPU: 50, Memory: 128 << 20, Pods: 1}, Nodes: []command.RuntimeNodeCapacity{{CPU: 8000, Memory: 16 << 30, Ephemeral: 20 << 30, Pods: 50, TotalCPU: 8000, TotalMemory: 16 << 30, TotalEphemeral: 20 << 30, TotalPods: 50}}}
}

// lockScannerPreparation holds the queued execution in a competing transaction without changing owner state.
// lockScannerPreparation удерживает узел исполнения в конкурирующей транзакции без изменения состояния.
//
//go:embed testdata/sql/runtime_scanner_lock_preparation.sql
var lockScannerPreparation string

// testScannerPreparedTextReport uses independent replica cursors and one shared PostgreSQL owner.
// A pending handoff must survive page movement and a concurrent node lock without issuing a sibling offer.
// testScannerPreparedTextReport использует независимые позиции двух реплик и общую PostgreSQL.
// Подготовка переживает переход страницы и конкуренцию за узел без выдачи соседней работы вместо неё.
func testScannerPreparedTextReport(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	peer := newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
	second, err := platformservice.New(peer)
	if err != nil {
		t.Fatal(err)
	}
	execute := newComponentCommandExecutor(t, ctx, service, "prepared-text-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Image queue", Language: "ru"}).Project
	writer := createLifecycleAgent(t, ctx, service, owner, project.Ref, "preparation-writer", "Writer")
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "preparation-text", "Text")
	execute(command.ChangeAgentCapability, owner, "files", &writer.Version, command.AgentBindingInput{AgentRef: writer.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true})
	launch := func(ref, key string) string {
		t.Helper()
		return execute(command.LaunchRun, owner, key, nil, command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: ref}, Task: "Текст"}).Run.Ref
	}
	for i := range 16 {
		launch(writer.Ref, fmt.Sprintf("file-%d", i))
	}
	claim := func(s *platformservice.Service, key string, payload command.LeaseInput) command.Result {
		t.Helper()
		payload.SchedulingCapacity = scannerClaimCapacity()
		return newComponentCommandExecutor(t, ctx, s, "prepared-text-")(command.ClaimExecution, worker, key, nil, payload)
	}
	request := command.LeaseInput{WorkloadInstance: "controller-primary", Limit: 1, ImagePreparationSupported: true, ImagePreparationScheduling: true}
	ready := func(work runtimecontract.RuntimeImagePreparationWork) *runtimecontract.RuntimeImagePreparationObservation {
		return &runtimecontract.RuntimeImagePreparationObservation{RuntimeImagePreparationReceipt: runtimecontract.RuntimeImagePreparationReceipt{
			TaskRef: work.TaskRef, TaskAttempt: work.TaskAttempt, InputDigest: work.InputDigest, ObservedAtUnix: time.Now().Unix(),
			PodUID: "30000000-0000-4000-8000-000000000001", NodeUID: "30000000-0000-4000-8000-000000000002",
			NodeName: "prepared.fixture.invalid", RoleImage: work.RoleImage, RelayImage: work.RelayImage,
		}}
	}
	fileOffer := claim(service, "file-offer", request)
	if fileOffer.ImagePreparation == nil || len(fileOffer.RuntimeItems) != 0 {
		t.Fatal("file did not prepare before the scanner outage")
	}
	file := *fileOffer.ImagePreparation
	request.PreviousImagePreparationRef = file.TaskRef
	expires := func() time.Time {
		t.Helper()
		var until time.Time
		var node string
		if err := pool.QueryRow(ctx, lockScannerPreparation, file.TaskRef, file.NodeRef).Scan(&node, &until); err != nil || node != file.NodeRef {
			t.Fatal("read current file preparation", err)
		}
		return until
	}
	initial := expires()
	for _, replica := range []*Repository{repository, peer} {
		if err := replica.ConfigureArtifactScanner(componentArtifactScanner{readyErr: errs.ErrUnavailable}); err != nil {
			t.Fatal(err)
		}
	}
	first, next := launch(agent.Ref, "first"), launch(agent.Ref, "second")
	launch(agent.Ref, "third")
	if !initial.After(time.Now()) {
		t.Fatal("file report expired before the outage check")
	}
	report := request
	report.ImagePreparationFence = fileOffer.ImagePreparationFence
	report.ImagePreparation = ready(file)
	for i, replica := range []*platformservice.Service{service, second} {
		denied := claim(replica, fmt.Sprintf("file-report-%d", i), report)
		if denied.ImagePreparation != nil || len(denied.RuntimeItems) != 0 || denied.PreviousImagePreparationRetired || !expires().Equal(initial) {
			t.Fatal("scanner refusal replaced or renewed the current preparation")
		}
	}
	if tag, err := pool.Exec(ctx, expireImagePreparationFixtureClaim, file.TaskRef); err != nil || tag.RowsAffected() != 1 || !expires().Before(time.Now()) {
		t.Fatal("expire file reporting claim only", err)
	}
	for i, replica := range []*platformservice.Service{service, second} {
		if result := claim(replica, fmt.Sprintf("head-%d", i), request); result.ImagePreparation != nil || len(result.RuntimeItems) != 0 {
			t.Fatal("file admitted during outage")
		}
	}
	offer := claim(service, "offer", request)
	if offer.ImagePreparation == nil || offer.ImagePreparation.RunRef != first || len(offer.RuntimeItems) != 0 {
		t.Fatal("first text did not receive an image preparation")
	}
	work := *offer.ImagePreparation
	request.PreviousImagePreparationRef = work.TaskRef
	request.ImagePreparationFence = offer.ImagePreparationFence
	request.ImagePreparation = ready(work)
	locked, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = locked.Rollback(ctx) }()
	var node string
	var reportUntil time.Time
	if err := locked.QueryRow(ctx, lockScannerPreparation, work.TaskRef, work.NodeRef).Scan(&node, &reportUntil); err != nil || node != work.NodeRef || !reportUntil.After(time.Now()) {
		t.Fatal("lock current preparation", err)
	}
	busy := claim(service, "contended", request)
	if err := locked.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if busy.ImagePreparation != nil || len(busy.RuntimeItems) != 0 || busy.PreviousImagePreparationRetired {
		t.Error("a competing lock replaced the current preparation")
	}
	accepted := claim(second, "handoff", request)
	if accepted.ImagePreparation != nil || len(accepted.RuntimeItems) != 1 || stringMap(accepted.RuntimeItems[0], "runRef") != first ||
		accepted.RuntimeItems[0]["preparedImages"] != *request.ImagePreparation {
		t.Fatal("second replica skipped the ready report behind its cursor")
	}
	read, err := service.GetRun(ctx, owner, first)
	if err != nil || read.State != "RUNNING" || read.StartedAt == nil || read.QueueReason != "" {
		t.Fatal("execution did not start or retained image preparation state")
	}
	execute(command.CancelRun, owner, "cancel-admitted", &read.Version, command.RunCommandInput{RunRef: first})
	repeated := claim(second, "stale", request)
	if repeated.ImagePreparation == nil || repeated.ImagePreparation.RunRef != next || len(repeated.RuntimeItems) != 0 {
		t.Fatal("stale previous reference restarted the scan or repeated handoff")
	}
}
