package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testBoundWorkspacePreMainRelease proves the controller-only observation, the terminal lease
// barrier, native holder cleanup and replay without rewriting an existing checkpoint.
// testBoundWorkspacePreMainRelease проверяет доверенное наблюдение контроллера, обязательное
// закрытие аренды, освобождение native writer и повтор без перезаписи имеющегося checkpoint.
func testBoundWorkspacePreMainRelease(t *testing.T, ctx context.Context, pool *pgxpool.Pool, service *platformservice.Service,
	worker, observer value.Principal, input command.WorkspaceObservationInput, ack runtimecontract.WorkspaceWriterAcknowledgement,
	preserveNative bool, independentlyCompleted *runtimecontract.NativeSessionCheckpoint,
) {
	t.Helper()
	readNative := func() (string, string) {
		t.Helper()
		var content, holder string
		if err := pool.QueryRow(ctx, `SELECT COALESCE((to_jsonb(native)-ARRAY['native_writer_lease_ref','native_writer_revision_id','version','updated_at'])::text,''),
			COALESCE(native.native_writer_lease_ref,'') FROM control_plane.sessions s
			LEFT JOIN control_plane.session_storage native ON native.session_id=s.id AND native.organization_id=s.organization_id
			WHERE s.ref=$1`, ack.Scope.SessionRef).Scan(&content, &holder); err != nil {
			t.Fatal("read isolated native checkpoint", err)
		}
		return content, holder
	}
	previous, original := readNative()
	if previous == "" || original != input.LeaseRef {
		t.Fatal("fixture did not bind the exact native holder")
	}
	observe := func(actor value.Principal, key string, payload command.WorkspaceObservationInput) (command.Result, error) {
		return service.Execute(ctx, command.Command{Kind: command.ObserveWorkspace, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "test-bound-pre-main-" + input.LeaseRef + key}, Payload: payload})
	}
	released := input
	released.Phase, released.PodUID, released.PVCUID = runtimecontract.WorkspaceObserveReleased, "", ""
	if _, err := observe(observer, "-no-proof", released); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("release without saved proof was not forbidden", err)
	}
	encoded, err := runtimecontract.EncodeWorkspaceQuiescence(runtimecontract.WorkspaceQuiescence{Schema: runtimecontract.WorkspaceQuiescenceSchema,
		Scope: ack.Scope, WorkspaceRef: ack.WorkspaceRef, Generation: ack.Generation, Writer: ack.Writer, Joined: true, StoppedBeforeMain: true})
	if err != nil {
		t.Fatal("encode controller proof", err)
	}
	quiescent := input
	quiescent.Phase, quiescent.Quiescence = runtimecontract.WorkspaceObserveQuiescent, encoded
	if _, err := observe(worker, "-wrong-operation", quiescent); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("other runtime operation supplied controller proof", err)
	}
	stale := quiescent
	stale.WorkspaceGeneration++
	if _, err := observe(observer, "-wrong-workspace-generation", stale); err == nil {
		t.Fatal("wrong workspace generation supplied controller proof")
	}
	stale = quiescent
	stale.Generation++
	if _, err := observe(observer, "-wrong-lease-generation", stale); err == nil {
		t.Fatal("wrong lease generation supplied controller proof")
	}
	if result, err := observe(observer, "-known-join", quiescent); err != nil ||
		stringMap(result.Runtime, "workspaceStorageState") != "CHECKPOINT_PENDING" || result.Runtime["workspaceWriterReleased"] != false {
		t.Fatal("exact controller proof did not enter checkpoint pending", err)
	}
	if _, err := observe(observer, "-still-claimed", released); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("a still claimed lease freed the native holder", err)
	}
	if current, holder := readNative(); current != previous || holder != input.LeaseRef {
		t.Fatal("rejected release changed native custody")
	}
	completion := command.CompleteExecutionInput{LeaseRef: input.LeaseRef, Fence: input.Fence, Generation: input.Generation,
		SafeErrorCode: "RUNTIME_UNAVAILABLE", ResultSummary: "i18n:RUNTIME_STARTUP_TIMEOUT"}
	if independentlyCompleted != nil {
		completion.NativeSession, completion.Usage = independentlyCompleted, turnUsageFixture()
	}
	terminal, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "test-bound-pre-main-failed-" + input.LeaseRef}, Payload: completion})
	if err != nil || terminal.Run == nil || terminal.Run.State != "FAILED" {
		t.Fatal("owner did not close the failed execution", err)
	}
	if independentlyCompleted != nil {
		// An independently saved checkpoint already released the native writer before the workspace callback.
		// Самостоятельная запись checkpoint уже освободила native writer до callback рабочего каталога.
		current, holder := readNative()
		if current == "" || holder != "" {
			t.Fatal("owner fixture did not create an independent checkpoint receipt")
		}
		previous, preserveNative = current, true
	}
	for index := 0; index < 2; index++ {
		received, err := observe(observer, "-release", released)
		if err != nil || received.Runtime["workspaceWriterReleased"] != true || received.Runtime["workspaceCurrentTuple"] != true {
			t.Fatal("exact release or its replay failed", err)
		}
		current, holder := readNative()
		if holder != "" || preserveNative && current != previous || !preserveNative && current != "" {
			t.Fatal("release failed to retire the writer or rewrote native checkpoint content")
		}
	}
}
