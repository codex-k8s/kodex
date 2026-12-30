package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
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
	empty("blocked")
	configureComponentArtifactScanner(t, repository)
	firstText := execute(command.LaunchRun, owner, "hinted", nil, safe).Run
	firstLease := claimComponentExecution(t, ctx, service, worker, firstText.Ref, "scanner-hinted")
	completeClaimedExecution(t, ctx, service, worker, firstLease, "scanner-hinted", false)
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
