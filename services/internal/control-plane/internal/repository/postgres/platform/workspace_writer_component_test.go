package platform

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestWorkspaceWriterOwnerComponent uses real owner commands and immutable RR/lease rows for V2 writer custody.
// The physical Pod/PVC observations are disposable controller fixtures; no real model, cluster or object store is invoked.
// TestWorkspaceWriterOwnerComponent использует настоящие owner commands и immutable RR/lease rows для V2 writer custody.
// Physical Pod/PVC observations — disposable controller fixtures; настоящая модель, кластер и object store не вызываются.
func TestWorkspaceWriterOwnerComponent(t *testing.T) {
	testWorkspaceWriterOwnerComponent(t, false)
}

// TestWorkspacePreMainWriterOwnerComponent follows a bound initialization failure through
// terminal owner completion, exact physical release and checkpoint of the preserved workspace.
// TestWorkspacePreMainWriterOwnerComponent проверяет сбой подготовки после BIND, закрытие
// аренды владельцем, точное физическое освобождение и сохранение снимка рабочего каталога.
func TestWorkspacePreMainWriterOwnerComponent(t *testing.T) {
	t.Run("resume_after_timeout_with_documents", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "restored-documents")
	})
	t.Run("resume_after_switching_account", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, workspaceModelSwitch)
	})
	t.Run("reject_changed_archive_after_timeout", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "restored-changed")
	})
	t.Run("retire_empty_initialization", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "empty")
	})
	t.Run("release_already_closed_native_writer", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "checkpoint-already-saved")
	})
}

// testWorkspaceWriterOwnerComponent runs the complete custody lifecycle for an employee or a
// workflow coordinator using the same observations, fencing, checkpoint and restore assertions.
// testWorkspaceWriterOwnerComponent проводит полный custody lifecycle сотрудника либо
// координатора с одинаковыми проверками observations, fencing, checkpoint и restore.
func testWorkspaceWriterOwnerComponent(t *testing.T, workflowMode bool) {
	t.Helper()
	runWorkspaceWriterOwnerComponent(t, workflowMode, "")
}

// runWorkspaceWriterOwnerComponent reuses the real owner fixture for regular and pre-main release.
// runWorkspaceWriterOwnerComponent использует общую проверку владельца для обычного освобождения
// писателя и остановки до запуска основных контейнеров.
func runWorkspaceWriterOwnerComponent(t *testing.T, workflowMode bool, preMain string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open workspace owner fixture", err)
	}
	defer pool.Close()
	var repository *Repository
	restoreDocuments := preMain == "restored-documents" || preMain == "restored-changed" || preMain == workspaceModelSwitch
	if preMain == workspaceModelSwitch {
		repository, _ = newTwoRouteProviderFixture(t, ctx, pool, workspaceAlternativeModel)
	} else {
		repository = newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
		if restoreDocuments {
			configureComponentArtifactScanner(t, repository)
		}
	}
	configuration := repository.roleImages
	configuration.RoleRuntimeContractRevision = runtimecontract.WorkspaceStorageRuntimeContractRevision
	configuration.WorkspaceStorageProfile = runtimecontract.WorkspaceStorageProfile
	if err := repository.ConfigureRoleImages(configuration); err != nil {
		t.Fatal("configure exact workspace ABI", err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal("bootstrap workspace owner fixture", err)
	}
	if err := repository.Ready(ctx); err != nil {
		t.Fatal("workspace owner schema is not ready", err)
	}
	if preMain == workspaceModelSwitch {
		seedObservedCatalogFixture(t, ctx, repository, func(observation *port.ProviderModelCatalogObservation) {
			model := repository.defaultRuntimeModel
			if observation.AccountRef == workspaceAlternativeAccount {
				model = workspaceAlternativeModel
			}
			observation.Models = []port.ProviderModelCatalogRecord{{ID: model}}
		})
	} else {
		seedObservedCatalogFixture(t, ctx, repository)
	}
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal("construct workspace owner service", err)
	}
	owner := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.runs.launch"}, "control-api-gateway")
	worker := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject",
		ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim"}, "runtime-controller")
	observer := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject",
		ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: runtimecontract.WorkspaceObservationOperation}, "runtime-controller")
	execute := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "workspace-owner-" + key}, Payload: payload})
		if err != nil {
			t.Fatalf("workspace owner command %s failed: %v", key, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Устойчивый рабочий каталог", Language: "ru"}).Project
	if project == nil {
		t.Fatal("workspace project was not returned")
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "workspace-owner-agent", "Разработчик")
	granted, grantErr := service.Execute(ctx, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "workspace-owner-artifact", ExpectedVersion: &agent.Version},
		Payload:  command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}})
	if grantErr != nil || granted.Agent == nil {
		t.Fatal("grant explicit workspace authority", grantErr)
	}
	agent = *granted.Agent
	if preMain == "text-review-before-release" {
		grant, err := service.Execute(ctx, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "enable-text-review", ExpectedVersion: &agent.Version},
			Payload:  command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.TextReviewCapability, Enabled: true}})
		if err != nil || grant.Agent == nil {
			t.Fatal("grant text review", err)
		}
		agent = *grant.Agent
	}
	var waitingConnection string
	if preMain == "gate-before-checkpoint" || preMain == "evicted-before-checkpoint" || preMain == "provider-before-checkpoint" || preMain == "lost-writer" {
		connection := execute(command.CreateConnection, owner, "gate-connection", command.ConnectionInput{
			DefinitionKey: "synthetic", Name: "Workspace journal", PublicConfiguration: map[string]any{"journal": "workspace"},
		}).Connection
		var version int64
		if err := pool.QueryRow(ctx, bootstrapComponentConnectIntegrationQuery, connection.Ref).Scan(&version); err != nil {
			t.Fatal("connect synthetic workspace journal", err)
		}
		if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "workspace-journal-grant", ExpectedVersion: &version},
			Payload: command.IntegrationGrantInput{ApprovalPolicy: "HUMAN_EACH_EFFECT", ConnectionRef: connection.Ref,
				CapabilityKey: "synthetic.journal.write", AgentRef: agent.Ref, Enabled: true},
		}); err != nil {
			t.Fatal("grant synthetic workspace journal", err)
		}
		waitingConnection = connection.Ref
	}
	if preMain == "snapshot-exhausted" {
		delegation, err := service.Execute(ctx, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "snapshot-delegation", ExpectedVersion: &agent.Version},
			Payload:  command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: "platform.run.delegate", Enabled: true},
		})
		if err != nil || delegation.Agent == nil {
			t.Fatal("grant explicit fixture delegation", err)
		}
		agent = *delegation.Agent
	}
	target := entity.RunTarget{Type: "AGENT", Ref: agent.Ref}
	var workflowVersionRef string
	if workflowMode {
		target, workflowVersionRef = testWorkspaceWorkflowTarget(t, ctx, service, owner, project.Ref, agent, execute)
	}
	launch := command.LaunchRunInput{ProjectRef: project.Ref,
		Title: "Сохранить рабочие исходники", Task: "Подготовить небольшой сервис", Target: target}
	if restoreDocuments {
		launch.AttachmentSetRef = workspaceDocumentPair(t, ctx, service, owner, project.Ref)
	}
	run := execute(command.LaunchRun, owner, "launch", launch).Run
	if run == nil {
		t.Fatal("workspace run was not returned")
	}
	claimed := claimPreparedWorkspaceComponent(t, ctx, repository, service, worker, "workspace-owner-controller", run.Ref, execute)
	if len(claimed.RuntimeItems) != 1 {
		t.Fatalf("expected one V2 execution claim, got %d", len(claimed.RuntimeItems))
	}
	item := claimed.RuntimeItems[0]
	if !slices.Contains(runtimeRevisionStringSlice(item["capabilities"]), runtimecontract.ArtifactCapability) {
		t.Fatal("runtime revision lost the owner's artifact capability for its own workspace")
	}
	binding, err := runtimeWorkspaceSnapshotBinding(item)
	if err != nil || binding == nil {
		t.Fatal("owner did not assign workspace binding", err)
	}
	if !t.Run("profile_off_mismatched_workspace_rejected", func(t *testing.T) {
		testWorkspaceProfileOffRejectsMismatchedRow(t, ctx, repository, service, owner, project.Ref, binding.WorkspaceRef)
	}) {
		return
	}
	if binding.Generation != 1 || binding.Scope.AgentRef != agent.Ref || binding.Scope.SessionRef != run.SessionRef {
		t.Fatal("workspace binding does not match assigned employee session")
	}
	if workflowMode {
		testWorkflowWorkspaceScope(t, ctx, pool, binding, workflowVersionRef)
	}
	if binding.VolumeReady == nil || binding.VolumeReady.Preparation.PVCUID != "00000000-0000-4000-8000-000000000010" {
		t.Fatal("model snapshot omitted its accepted physical preparation")
	}
	payload := command.WorkspaceObservationInput{LeaseRef: stringMap(item, "leaseRef"), Fence: stringMap(item, "fence"), Generation: runtimeRevisionMapInt64(item, "generation"),
		RuntimeRevisionDigest: stringMap(item, "revisionDigest"), ExecutionBindingDigest: strings.Repeat("c", 64),
		WorkspaceRef: binding.WorkspaceRef, WorkspaceGeneration: binding.Generation, Phase: runtimecontract.WorkspaceObserveBind,
		PodUID: "00000000-0000-4000-8000-000000000009", PVCUID: "00000000-0000-4000-8000-000000000010"}
	var firstAck string
	if !t.Run("fresh_bind", func(t *testing.T) {
		result := execute(command.ObserveWorkspace, observer, "bind", payload)
		firstAck = stringMap(result.Runtime, "workspaceWriterAck")
		if stringMap(result.Runtime, "workspaceStorageState") != "WRITING" || firstAck == "" {
			t.Fatal("owner did not acknowledge current writer")
		}
	}) {
		return
	}
	if preMain == "startup-timeout" {
		assertWorkspaceBindReplay(t, ctx, service, pool, run.Ref, observer, worker, owner, payload, firstAck)
	}
	bound := execute(command.ObserveWorkspace, observer, "bind", payload)
	ack, err := runtimecontract.DecodeWorkspaceWriterAcknowledgement([]byte(stringMap(bound.Runtime, "workspaceWriterAck")))
	if err != nil || ack.Scope != binding.Scope || ack.Generation != binding.Generation {
		t.Fatal("bound writer receipt lost exact scope", err)
	}
	if preMain == "startup-timeout" {
		mutation := value.Mutation{IdempotencyKey: "startup-durable-queue"}
		message := port.WorkMessageInput{RunRef: run.Ref, SessionRefs: []string{run.SessionRef}, Mode: "QUEUE", Text: "Preserve the accepted request."}
		queued, err := service.SendWorkMessage(ctx, owner, mutation, message)
		if err != nil || len(queued.Recipients) != 1 || queued.Recipients[0].State != "ACCEPTED" {
			t.Fatal("could not queue input during startup", err)
		}
		result := execute(command.CompleteExecution, worker, "startup-timeout", command.CompleteExecutionInput{
			LeaseRef: payload.LeaseRef, Fence: payload.Fence, Generation: payload.Generation,
			SafeErrorCode: "RUNTIME_UNAVAILABLE", ResultSummary: "i18n:RUNTIME_STARTUP_TIMEOUT",
		})
		if result.Run == nil || result.Run.State != "FAILED" {
			t.Fatal("startup timeout did not close the run")
		}
		block := payload
		block.Phase, block.PodUID, block.PVCUID = runtimecontract.WorkspaceObserveBlocked, "", ""
		block.BlockReason = "WRITER_JOIN_UNCONFIRMED"
		if observed := execute(command.ObserveWorkspace, observer, "unconfirmed-stop", block); observed.Runtime["workspaceStorageState"] != "BLOCKED" {
			t.Fatal("unconfirmed stop did not block the workspace")
		}
		assertWorkspaceRetryBlocked(t, ctx, service, owner, *run, "STORAGE_NOT_LIVE")
		replay, err := service.SendWorkMessage(ctx, owner, mutation, message)
		if err != nil || replay.Ref != queued.Ref || replay.Version != queued.Version || len(replay.Recipients) != 1 || replay.Recipients[0].State != "ACCEPTED" {
			t.Fatal("startup timeout changed the queued request", err)
		}
		return
	}
	if preMain == "text-review-before-release" {
		call := command.RunToolCallInput{
			LeaseRef: payload.LeaseRef, Fence: payload.Fence, Generation: payload.Generation,
			Tool: runtimecontract.TextReviewTool, CapabilityRef: runtimecontract.TextReviewCapability, CallRef: "tcl_review_early",
			SafeParameters: map[string]any{"purpose": "Проверить поставку", "source": "CURRENT_FINAL"}, State: "RUNNING", Revision: 1,
		}
		execute(command.RecordRunToolCall, worker, "select-start", call)
		call.State, call.SafeResult, call.Revision = "SUCCEEDED", "PENDING_FINAL", 2
		execute(command.RecordRunToolCall, worker, "select-end", call)
		answer := "Поставка к 14 часам."
		execute(command.ReportExecutionProgress, worker, "reply", command.LeaseInput{
			LeaseRef: payload.LeaseRef, Fence: payload.Fence, Generation: payload.Generation,
			Message: &entity.RunMessage{Ref: "msg_review_early", Revision: 1, Text: answer, Phase: "FINAL"},
		})
		native := nativeCheckpointForClaimFixture(item)
		native.WorkspaceRef, native.WorkspaceGeneration = binding.WorkspaceRef, binding.Generation
		execute(command.CompleteExecution, worker, "complete", command.CompleteExecutionInput{
			LeaseRef: payload.LeaseRef, Fence: payload.Fence, Generation: payload.Generation,
			NativeSession: native, Usage: turnUsageFixture(), Success: true, ResultSummary: answer,
		})
		gates, _, _, err := service.ListOwnerGates(ctx, owner, query.Filter{ProjectRef: project.Ref, State: "OPEN"})
		if err != nil || len(gates) != 1 {
			t.Fatal("expected one open review", err)
		}
		gate := gates[0]
		if _, err = service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "early-decision", ExpectedVersion: &gate.Version},
			Payload:  command.GateResolutionInput{GateRef: gate.Ref, Decision: "REQUEST_CHANGES", Comment: "Перенести на 16 часов."}}); err != nil {
			t.Fatal("resolve review before writer release", err)
		}
		if _, err = service.Execute(ctx, command.Command{Kind: command.ObserveWorkspace, Principal: observer,
			Mutation: value.Mutation{IdempotencyKey: "workspace-owner-bind"}, Payload: payload}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("old writer must not bind to a new attempt", err)
		}
		joined, err := runtimecontract.EncodeWorkspaceQuiescence(runtimecontract.WorkspaceQuiescence{Schema: runtimecontract.WorkspaceQuiescenceSchema,
			Scope: ack.Scope, WorkspaceRef: ack.WorkspaceRef, Generation: ack.Generation, Writer: ack.Writer, Joined: true})
		if err != nil {
			t.Fatal(err)
		}
		quiescent := payload
		quiescent.Phase, quiescent.Quiescence = runtimecontract.WorkspaceObserveQuiescent, joined
		execute(command.ObserveWorkspace, observer, "review-joined", quiescent)
		released := payload
		released.Phase, released.PodUID, released.PVCUID = runtimecontract.WorkspaceObserveReleased, "", ""
		execute(command.ObserveWorkspace, observer, "review-released", released)
		claimer := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.tasks.claim")
		testWorkspaceCheckpointOwner(t, ctx, repository, service, pool, owner, claimer, binding, run.Ref, "RUNNING")
		return
	}
	if restoreDocuments {
		native := nativeCheckpointForClaimFixture(item)
		native.WorkspaceRef, native.WorkspaceGeneration = binding.WorkspaceRef, binding.Generation
		joined, err := runtimecontract.EncodeWorkspaceQuiescence(runtimecontract.WorkspaceQuiescence{Schema: runtimecontract.WorkspaceQuiescenceSchema,
			Scope: ack.Scope, WorkspaceRef: ack.WorkspaceRef, Generation: ack.Generation, Writer: ack.Writer, Joined: true})
		if err != nil {
			t.Fatal(err)
		}
		quiescent := payload
		quiescent.Phase, quiescent.Quiescence = runtimecontract.WorkspaceObserveQuiescent, joined
		earlyContinuation := preMain == "restored-documents"
		if !earlyContinuation {
			execute(command.ObserveWorkspace, observer, "documents-joined", quiescent)
		}
		done := execute(command.CompleteExecution, worker, "documents-complete", command.CompleteExecutionInput{LeaseRef: payload.LeaseRef,
			Fence: payload.Fence, Generation: payload.Generation, Success: true, ResultSummary: "Read the documents.", Usage: turnUsageFixture(), NativeSession: native})
		if done.Run == nil || done.Run.State != "SUCCEEDED" {
			t.Fatal("failed to complete first request with two documents")
		}
		if earlyContinuation {
			next := launchWorkspaceContinuation(execute, owner, binding, target, "")
			if next == nil || next.Ref == run.Ref {
				t.Fatal("expected a separate continuation")
			}
			checkSaving := func() {
				t.Helper()
				view, err := service.GetRun(ctx, owner, next.Ref)
				if err != nil || view.QueueReason != "SAVING_WORKSPACE" {
					t.Fatalf("continuation waiting for volume release: state=%s hint=%q error=%v", view.State, view.QueueReason, err)
				}
			}
			checkSaving()
			execute(command.ObserveWorkspace, observer, "documents-joined", quiescent)
			checkSaving()
		}
		released := payload
		released.Phase, released.PodUID, released.PVCUID = runtimecontract.WorkspaceObserveReleased, "", ""
		execute(command.ObserveWorkspace, observer, "documents-released", released)
		claimer := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.tasks.claim")
		testWorkspaceCheckpointOwner(t, ctx, repository, service, pool, owner, claimer, binding, run.Ref, "SUCCEEDED")
		testWorkspaceRestoreOwner(t, ctx, repository, service, pool, owner, worker, observer, binding, payload, target, execute, preMain)
		return
	}
	if preMain == "expired-before-checkpoint" || waitingConnection != "" {
		testExpiredWorkspaceWriter(t, ctx, repository, service, pool, owner, worker, observer, payload, ack, item, binding, *run, execute, waitingConnection, preMain)
		return
	}
	if preMain != "" && preMain != "snapshot-exhausted" {
		var existingCompletion *runtimecontract.NativeSessionCheckpoint
		if preMain == "checkpoint-already-saved" {
			existingCompletion = nativeCheckpointForClaimFixture(item)
			existingCompletion.WorkspaceRef, existingCompletion.WorkspaceGeneration = binding.WorkspaceRef, binding.Generation
		}
		testBoundWorkspacePreMainRelease(t, ctx, pool, service, worker, observer, payload, ack, false, existingCompletion)
		claimer := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.tasks.claim")
		testWorkspaceCheckpointOwner(t, ctx, repository, service, pool, owner, claimer, binding, run.Ref, "FAILED")
		if existingCompletion != nil && !t.Failed() {
			t.Run("retry_claims_new_runtime_revision_after_marked_release", func(t *testing.T) {
				testWorkspaceRestoreOwner(t, ctx, repository, service, pool, owner, worker, observer, binding, payload, target, execute, "")
			})
		}
		return
	}
	t.Run("foreign_writer_rejected", func(t *testing.T) {
		foreign := payload
		foreign.WorkspaceRef = "wks_foreign000"
		if _, err := service.Execute(ctx, command.Command{Kind: command.ObserveWorkspace, Principal: observer,
			Mutation: value.Mutation{IdempotencyKey: "workspace-owner-foreign"}, Payload: foreign}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("foreign workspace was not rejected", err)
		}
	})
	var healthySession string
	if preMain == "snapshot-exhausted" {
		healthySession = prepareWorkspaceSnapshotPeer(t, ctx, repository, service, owner, worker, observer, project.Ref, payload, execute)
	}
	currentRun, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil {
		t.Fatal("read running workspace run", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "workspace-owner-cancel", ExpectedVersion: &currentRun.Version},
		Payload:  command.RunCommandInput{RunRef: run.Ref}}); err != nil {
		t.Fatal("cancel workspace run", err)
	}
	t.Run("bound_writer_cannot_retire_as_unbound", func(t *testing.T) {
		unbound, _ := unboundStopForClaimFixture(t, item, binding)
		if _, err := service.Execute(ctx, command.Command{Kind: command.ObserveWorkspace, Principal: observer, Mutation: value.Mutation{IdempotencyKey: "bound-cannot-unbind"}, Payload: unbound}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("bound writer discarded ACK or history", err)
		}
	})
	t.Run("terminal_bind_replay_rejected", func(t *testing.T) {
		if _, err := service.Execute(ctx, command.Command{Kind: command.ObserveWorkspace, Principal: observer,
			Mutation: value.Mutation{IdempotencyKey: "workspace-owner-bind"}, Payload: payload}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("terminal bind receipt restored authority", err)
		}
	})
	blocked := payload
	blocked.Phase, blocked.BlockReason = runtimecontract.WorkspaceObserveBlocked, "POD_MISSING"
	blocked.PodUID, blocked.PVCUID = "", ""
	blockResult := execute(command.ObserveWorkspace, observer, "blocked", blocked)
	if stringMap(blockResult.Runtime, "workspaceStorageState") != "BLOCKED" {
		t.Fatal("unknown writer was not retained")
	}
	if preMain == "" {
		assertWorkspaceRetryBlocked(t, ctx, service, owner, *run, "WORKSPACE_WRITER_UNCONFIRMED")
	}
	released := blocked
	released.Phase, released.BlockReason = runtimecontract.WorkspaceObserveReleased, ""
	t.Run("missing_join_blocks_release", func(t *testing.T) {
		if _, err := service.Execute(ctx, command.Command{Kind: command.ObserveWorkspace, Principal: observer,
			Mutation: value.Mutation{IdempotencyKey: "workspace-owner-no-join"}, Payload: released}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("missing join did not return closed authority failure", err)
		}
		var state string
		var released, joined bool
		if err := pool.QueryRow(ctx, `SELECT state,writer_released,quiescence_record IS NOT NULL
			FROM control_plane.session_workspace_storage WHERE ref=$1`, binding.WorkspaceRef).Scan(&state, &released, &joined); err != nil ||
			state != "BLOCKED" || released || joined {
			t.Fatal("rejected release changed writer custody", err)
		}
	})
	joined, err := runtimecontract.EncodeWorkspaceQuiescence(runtimecontract.WorkspaceQuiescence{Schema: runtimecontract.WorkspaceQuiescenceSchema,
		Scope: ack.Scope, WorkspaceRef: ack.WorkspaceRef, Generation: ack.Generation, Writer: ack.Writer, Joined: true})
	if err != nil {
		t.Fatal("encode positive controller join fixture", err)
	}
	quiescent := payload
	quiescent.Phase, quiescent.Quiescence = runtimecontract.WorkspaceObserveQuiescent, joined
	if !t.Run("late_join_preserves_terminal", func(t *testing.T) {
		result := execute(command.ObserveWorkspace, observer, "quiescent", quiescent)
		if stringMap(result.Runtime, "workspaceStorageState") != "CHECKPOINT_PENDING" {
			t.Fatal("matching late join was not accepted")
		}
	}) {
		return
	}
	claimPrincipal := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.tasks.claim")
	t.Run("checkpoint_requires_released_writer", func(t *testing.T) {
		items, err := service.ClaimSessionArchiveTasks(ctx, claimPrincipal, "workspace-checkpoint-fixture", 1)
		if err != nil || len(items) != 0 {
			t.Fatal("checkpoint claimed before physical release acknowledgement", err)
		}
	})
	t.Run("released_writer_and_immutable_block_receipt", func(t *testing.T) {
		result := execute(command.ObserveWorkspace, observer, "released", released)
		if result.Runtime["workspaceWriterReleased"] != true || stringMap(result.Runtime, "workspaceStorageState") != "CHECKPOINT_PENDING" {
			t.Fatal("positive released writer was not recorded")
		}
		replayed := execute(command.ObserveWorkspace, observer, "blocked", blocked)
		if stringMap(replayed.Runtime, "workspaceCommittedPhase") != runtimecontract.WorkspaceObserveBlocked ||
			stringMap(replayed.Runtime, "workspaceStorageState") != "CHECKPOINT_PENDING" || replayed.Runtime["workspaceWriterReleased"] != true {
			t.Fatal("historical receipt was rewritten or current tuple lost")
		}
		terminal, err := service.GetRun(ctx, owner, run.Ref)
		if err != nil || terminal.State != "CANCELLED" {
			t.Fatal("storage-only observation reopened cancelled run", err)
		}
	})
	// A native continuation also needs its stopped-writer export, independently of file custody.
	// Native continuation требует export остановленного writer независимо от custody файлов.
	checkpoint := nativeCheckpointForClaimFixture(item)
	checkpoint.WorkspaceRef, checkpoint.WorkspaceGeneration = binding.WorkspaceRef, binding.Generation
	fact := execute(command.CompleteExecution, worker, "stopped-native-checkpoint", command.CompleteExecutionInput{
		LeaseRef: payload.LeaseRef, Fence: payload.Fence, Generation: payload.Generation,
		Success: true, ResultSummary: "Synthetic stopped native checkpoint", Usage: turnUsageFixture(), NativeSession: checkpoint})
	if fact.Run == nil || fact.Run.State != "CANCELLED" || fact.Runtime["nativeCheckpointRecorded"] != true {
		t.Fatal("native checkpoint revived cancelled run or was not recorded")
	}
	if preMain == "snapshot-exhausted" {
		exerciseWorkspaceSnapshotAdmission(t, ctx, repository, service, pool, owner, claimPrincipal, *project, *run, healthySession)
		return
	}
	testWorkspaceCheckpointOwner(t, ctx, repository, service, pool, owner, claimPrincipal, binding, run.Ref, "CANCELLED")
	var restoreProfile bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('control_plane.session_archive_tasks_workspace_restore') IS NOT NULL").Scan(&restoreProfile); err != nil {
		t.Fatal("read disposable restore profile", err)
	}
	if restoreProfile && !t.Failed() {
		if !t.Run("restore_owner_generation", func(t *testing.T) {
			testWorkspaceRestoreOwner(t, ctx, repository, service, pool, owner, worker, observer, binding, payload, target, execute, "")
		}) {
			return
		}
	}
	t.Run("physical_cancel_and_past_fact", func(t *testing.T) {
		testWorkspaceVolumeCancellationOwner(t, ctx, repository, service, owner, worker, project.Ref, agent.Ref)
	})
	if workflowMode && !t.Failed() {
		t.Run("changed_workflow_version_conflict", func(t *testing.T) {
			testWorkflowWorkspaceVersionConflict(t, ctx, repository, service, owner, target.Ref, binding, execute)
		})
	}
}

// workspaceDocumentPair finalizes two independent synthetic Office uploads using the owner API.
// workspaceDocumentPair фиксирует два независимых тестовых документа Office через команды владельца.
func workspaceDocumentPair(t *testing.T, ctx context.Context, service *platformservice.Service, owner value.Principal, projectRef string) string {
	t.Helper()
	var refs []string
	for _, name := range []string{"first.docx", "second.docx"} {
		var buffer bytes.Buffer
		writer := zip.NewWriter(&buffer)
		for part, content := range map[string]string{
			"[Content_Types].xml": `<Types><Override ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
			"word/document.xml":   "<document>" + name + "</document>",
		} {
			entry, err := writer.Create(part)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		file, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "workspace-upload-" + name}, port.ArtifactUpload{
			ProjectRef: projectRef, FileName: name, MediaType: "application/octet-stream", SizeBytes: int64(buffer.Len()), Reader: bytes.NewReader(buffer.Bytes())})
		if err != nil || file.ScanState != "CLEAN" {
			t.Fatal("failed to upload synthetic document", err)
		}
		refs = append(refs, file.Ref)
	}
	return finalizedAttachmentSetRef(t, ctx, service, owner, projectRef, "RUN_INPUT", "workspace-documents", refs...)
}
