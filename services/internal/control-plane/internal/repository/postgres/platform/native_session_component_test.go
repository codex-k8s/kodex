package platform

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestNativeSessionOwnerComponent drives real owner commands and PostgreSQL CAS with synthetic worker metadata.
// It proves no engine/file/S3 custody; those boundaries have independent native and worker qualification.
// TestNativeSessionOwnerComponent выполняет настоящие owner commands и PostgreSQL CAS с synthetic worker metadata.
// Не доказывает engine/file/S3 custody: эти границы квалифицируются отдельно.
func TestNativeSessionOwnerComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	var constraintDigests []byte
	if err := pool.QueryRow(ctx, `SELECT jsonb_object_agg(conname,md5(pg_get_constraintdef(oid))) FROM pg_constraint WHERE conrelid IN ('control_plane.session_storage'::regclass,'control_plane.session_archives'::regclass) AND conname IN ('session_storage_native_shape','session_storage_native_writer','session_storage_native_writer_state','session_archives_format_shape')`).Scan(&constraintDigests); err != nil {
		t.Fatal("inspect native constraint metadata", err)
	}
	t.Logf("canonical native constraint digests: %s", constraintDigests)
	r, err := New(pool, "openai-codex", "gpt-5", objectstoragetest.New())
	if err != nil {
		t.Fatal(err)
	}
	configureComponentArtifactScanner(t, r)
	configureComponentProviderAndRoleImages(t, r)
	profile := runtimecontract.ModelProviderConfiguration{Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp", ProviderID: "synthetic", BaseURL: "https://model.example.invalid/v1", AddressCIDRs: []string{"192.0.2.1/32"}, Models: []runtimecontract.ModelProviderModel{{ID: "gpt-5", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}}}
	if r.ConfigureModelProvider(profile, "gpt-5") != nil || r.Bootstrap(ctx) != nil {
		t.Fatal("bootstrap native owner fixture")
	}
	seedObservedCatalogFixture(t, ctx, r, func(observation *port.ProviderModelCatalogObservation) {
		observation.Models = []port.ProviderModelCatalogRecord{{ID: "gpt-5"}}
	})
	owner, worker := resolveRunLaunchComponentPrincipals(t, ctx, r)
	service, err := platformservice.New(r)
	if err != nil {
		t.Fatal(err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "native-project"}, Payload: command.ProjectInput{Name: "Native owner fixture", Purpose: "Synthetic checkpoint lifecycle", Language: "ru"}})
	if err != nil || project.Project == nil {
		t.Fatal("create native project", err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "native-agent", "Native specialist")
	launched, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "native-launch"}, Payload: command.LaunchRunInput{ProjectRef: project.Project.Ref, Title: "Native checkpoint", Task: "Return the synthetic marker.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}})
	if err != nil || launched.Run == nil {
		t.Fatal("launch native run", err)
	}
	claimed, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "native-claim-1"}, Payload: command.LeaseInput{WorkloadInstance: "native-owner-fixture", Limit: 1}})
	if err != nil || len(claimed.RuntimeItems) != 1 {
		t.Fatalf("claim native writer: items=%d err=%v", len(claimed.RuntimeItems), err)
	}
	lease := claimed.RuntimeItems[0]
	var organizationID string
	if pool.QueryRow(ctx, `SELECT organization_id::text FROM control_plane.projects WHERE ref=$1`, project.Project.Ref).Scan(&organizationID) != nil {
		t.Fatal("read synthetic owner identity")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, sourceErr := nativeSessionSource(ctx, tx, scope{organizationID: organizationID}, lease)
	_ = tx.Rollback(ctx)
	if !errors.Is(sourceErr, errs.ErrConflict) {
		t.Fatal("unconfirmed initial writer allowed an empty recovery", sourceErr)
	}
	payload := command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64), Success: true, ResultSummary: "Synthetic native result", Usage: turnUsageFixture()}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "native-missing"}, Payload: payload}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("native success accepted without state", err)
	}
	path, _ := runtimecontract.NativeSessionExportPath("ses_NativeOwner", 1)
	checkpoint := runtimecontract.NativeSessionCheckpoint{SessionID: "ses_NativeOwner", Version: runtimecontract.OpenCodeVersion, Generation: 1, RelativePath: path, SHA256: strings.Repeat("d", 64), SizeBytes: 100}
	payload.NativeSession = &checkpoint
	for i := 0; i < 2; i++ {
		completed, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "native-complete"}, Payload: payload})
		if err != nil || completed.Run == nil || completed.Run.State != "SUCCEEDED" {
			t.Fatal("native complete/replay failed", err)
		}
	}
	continued, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "native-next"}, Payload: command.SessionTurnInput{SessionRef: launched.Run.SessionRef, RunRef: launched.Run.Ref, Task: "Continue with fresh instructions."}})
	if err != nil || continued.Run == nil {
		t.Fatal("authorize next native turn", err)
	}
	claimed, err = service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "native-claim-2"}, Payload: command.LeaseInput{WorkloadInstance: "native-owner-fixture", Limit: 1}})
	if err != nil || len(claimed.RuntimeItems) != 1 {
		t.Fatalf("claim native continuation: items=%d err=%v", len(claimed.RuntimeItems), err)
	}
	var stored map[string]any
	raw, err := json.Marshal(claimed.RuntimeItems[0])
	if err != nil || json.Unmarshal(raw, &stored) != nil {
		t.Fatal("decode native claim")
	}
	// The owner supplies an exact prior checkpoint rather than inventing a new session from text.
	// Owner передаёт exact prior checkpoint, а не создаёт новую session из текста.
	raw, err = json.Marshal(stored["nativeSession"])
	got, decodeErr := runtimecontract.DecodeNativeSessionCheckpoint(raw)
	if err != nil || decodeErr != nil || got != checkpoint {
		t.Fatal("owner lost exact native checkpoint", decodeErr)
	}
	lease = claimed.RuntimeItems[0]
	var version int64
	if pool.QueryRow(ctx, `SELECT version FROM control_plane.runs WHERE ref=$1`, continued.Run.Ref).Scan(&version) != nil {
		t.Fatal("read current synthetic run version")
	}
	cancelled, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "native-stop", ExpectedVersion: &version}, Payload: command.RunCommandInput{RunRef: continued.Run.Ref, Reason: "Synthetic stop"}})
	if err != nil || cancelled.Run == nil || cancelled.Run.State != "CANCELLED" {
		t.Fatal("stop native execution", err)
	}
	input := port.WorkMessageInput{RunRef: launched.Run.Ref, Mode: "STEER", SessionRefs: []string{launched.Run.SessionRef}}
	preview, err := service.PreflightWorkMessageAttachments(ctx, owner, value.Mutation{IdempotencyKey: "native-stop-preview"}, input)
	if err != nil || len(preview.Recipients) != 1 || preview.Recipients[0].State != "FAILED" || preview.Recipients[0].Reason != "SESSION_STOP_PENDING" {
		t.Fatal("preflight permitted continuation before writer stop was confirmed", err)
	}
	input.Text = "Continue after stop confirmation."
	refused, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "native-stop-write"}, input)
	if !errors.Is(err, errs.ErrConflict) || refused.Ref != "" {
		t.Fatal("send accepted an unconfirmed stopped writer", err)
	}
	messages, err := service.ListWorkMessages(ctx, owner, query.Filter{ResourceRef: launched.Run.Ref, Limit: 5})
	if err != nil || len(messages) != 0 {
		t.Fatal("refused continuation changed the delivery ledger", err)
	}
	checkpoint.Generation = 2
	checkpoint.RelativePath, _ = runtimecontract.NativeSessionExportPath(checkpoint.SessionID, 2)
	checkpoint.SHA256 = strings.Repeat("e", 64)
	payload = command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64), Success: true, ResultSummary: "Observed result after owner stop", Usage: turnUsageFixture(), NativeSession: &checkpoint}
	wrong := payload
	wrong.Fence = "fnc_foreign"
	if _, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "native-late-foreign"}, Payload: wrong}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("foreign stopped-writer fence accepted", err)
	}
	for i := 0; i < 2; i++ {
		fact, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "native-late-fact"}, Payload: payload})
		if err != nil || fact.Run == nil || fact.Run.State != "CANCELLED" || fact.Graph == nil || fact.Runtime["nativeCheckpointRecorded"] != true {
			t.Fatal("stopped checkpoint revived the run or was lost", err)
		}
	}
	input.Text = ""
	preview, err = service.PreflightWorkMessageAttachments(ctx, owner, value.Mutation{IdempotencyKey: "native-stopped-preview"}, input)
	if err != nil || len(preview.Recipients) != 1 || (preview.Recipients[0].State != "ACCEPTED" && preview.Recipients[0].Reason != "ATTACHMENT_ACCESS_DENIED") {
		t.Fatal("confirmed stop did not restore continuation eligibility", err)
	}
	continued, err = service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "native-explicit-resume"}, Payload: command.SessionTurnInput{SessionRef: launched.Run.SessionRef, RunRef: continued.Run.Ref, Task: "Explicitly resume the stopped native session."}})
	if err != nil || continued.Run == nil {
		t.Fatal("explicitly resume native session", err)
	}
	claimed, err = service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "native-claim-3"}, Payload: command.LeaseInput{WorkloadInstance: "native-owner-fixture", Limit: 1}})
	if err != nil || len(claimed.RuntimeItems) != 1 {
		t.Fatalf("claim after stop: items=%d err=%v", len(claimed.RuntimeItems), err)
	}
	raw, _ = json.Marshal(claimed.RuntimeItems[0]["nativeSession"])
	got, decodeErr = runtimecontract.DecodeNativeSessionCheckpoint(raw)
	if decodeErr != nil || got != checkpoint {
		t.Fatal("explicit resume lost stopped writer history", decodeErr)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "native-stale-after-new-writer"}, Payload: payload}); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("old checkpoint overwrote a newer native writer", err)
	}
	lease = claimed.RuntimeItems[0]
	checkpoint.Generation = 3
	checkpoint.RelativePath, _ = runtimecontract.NativeSessionExportPath(checkpoint.SessionID, 3)
	checkpoint.SHA256 = strings.Repeat("f", 64)
	failure := command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64), SafeErrorCode: "RUNTIME_UNAVAILABLE", NativeSession: &checkpoint}
	failed, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "native-failed-with-checkpoint"}, Payload: failure})
	if err != nil || failed.Run == nil || failed.Run.State != "FAILED" {
		t.Fatal("register interrupted turn with a settled checkpoint", err)
	}
	var savedGeneration int64
	if err := pool.QueryRow(ctx, `SELECT storage.content_generation FROM control_plane.session_storage storage
JOIN control_plane.sessions session ON session.id=storage.session_id
WHERE session.ref=$1 AND storage.state='LIVE' AND storage.native_writer_lease_ref IS NULL`, launched.Run.SessionRef).Scan(&savedGeneration); err != nil || savedGeneration != 3 {
		t.Fatalf("interrupted turn lost its checkpoint: generation=%d err=%v", savedGeneration, err)
	}
	failedRef := failed.Run.Ref
	read, err := service.GetRun(ctx, owner, failedRef)
	if err != nil || read.SessionRef != launched.Run.SessionRef || !slices.Contains(read.NextActions, "ADD_TURN") {
		t.Fatalf("failed turn with the confirmed checkpoint lost continuation: %v, %v", read.NextActions, err)
	}
	read, _, err = service.GetRunGraph(ctx, owner, failedRef)
	if err != nil || !slices.Contains(read.NextActions, "ADD_TURN") {
		t.Fatalf("graph lost continuation for the failed turn: %v, %v", read.NextActions, err)
	}
	events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: failedRef, Limit: 500})
	if err != nil || !slices.ContainsFunc(events, func(event entity.RunEvent) bool {
		return event.Delta.Run != nil && event.Delta.Run.State == "FAILED" && slices.Contains(event.Delta.Run.NextActions, "ADD_TURN")
	}) {
		t.Fatal("terminal event lost continuation for the failed turn", err)
	}
	_, err = service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "native-resume-failed"}, Payload: command.SessionTurnInput{SessionRef: launched.Run.SessionRef, RunRef: failedRef, Task: "New instructions after failure."}})
	if err != nil {
		t.Fatal("resume the failed turn with a new task", err)
	}
	read, err = service.GetRun(ctx, owner, failedRef)
	if err != nil || slices.Contains(read.NextActions, "ADD_TURN") {
		t.Fatalf("failed turn remained continuable while a new turn was queued: %v, %v", read.NextActions, err)
	}
}
