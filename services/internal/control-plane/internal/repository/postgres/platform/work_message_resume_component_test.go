package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestCoordinatorWorkMessageResumeComponent uses real PostgreSQL owner claims to prove a finished
// manager and the newest eligible session of its employee can receive one broadcast with no
// duplicate delivery or rerun of the published process.
// TestCoordinatorWorkMessageResumeComponent через PostgreSQL проверяет общую доставку завершившимся
// координатору и в последнюю пригодную сессию сотрудника без дубля или перезапуска этапов.
func TestCoordinatorWorkMessageResumeComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, payload any, version *int64) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "chat-coordinator-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("execute %s: %v", kind, err)
		}
		return result
	}
	if !t.Run("identical_ordinary_user_input_is_preserved", func(t *testing.T) {
		const userTask = "i18n:WORK_MESSAGE_PUMP"
		project := execute(command.CreateProject, owner, "ordinary-task-project", command.ProjectInput{
			Name: "Ordinary message fixture", Language: "en",
		}, nil).Project
		agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "ordinary-task-agent", "Ordinary task agent")
		run := execute(command.LaunchRun, owner, "launch-ordinary-same-task", command.LaunchRunInput{
			ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: userTask,
		}, nil).Run
		item := claimComponentExecution(t, ctx, service, worker, run.Ref, "ordinary-same-task")
		events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run.Ref})
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range events {
			if message := event.Delta.Message; message != nil && message.Phase == "USER" && message.Text == userTask && event.Actor.Kind == "USER" {
				completeClaimedExecution(t, ctx, service, worker, item, "ordinary-same-task", false)
				return
			}
		}
		t.Fatal("ordinary user input was removed from the history")
	}) {
		return
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Coordinator chat fixture", Language: "en"}, nil).Project
	manager := createLifecycleAgent(t, ctx, service, owner, project.Ref, "chat-pinned-manager", "Manager")
	specialist := createLifecycleAgent(t, ctx, service, owner, project.Ref, "chat-pinned-specialist", "Specialist")
	manager = *execute(command.ChangeAgentCapability, owner, "allow-delegation", command.AgentBindingInput{
		AgentRef: manager.Ref, BindingRef: "platform.run.delegate", Enabled: true,
	}, &manager.Version).Agent
	publish := func(key, mode string) *entity.Workflow {
		t.Helper()
		draft := entity.WorkflowVersion{ExecutionMode: mode, Name: "Workflow " + key, Purpose: "One bounded report",
			CoordinatorAgentRef: manager.Ref, Concurrency: 1, TimeoutSeconds: 240, CompletionCriteria: "Report exists",
			ResultSchema: map[string]any{}, Steps: []entity.WorkflowStep{{Key: "report", Position: 1, Name: "Report",
				AgentRef: specialist.Ref, Instructions: "Prepare the report", ExpectedResult: "A report", TimeoutSeconds: 120}}}
		if mode == "SERVER_DAG_V1" {
			draft.Steps[0].RequiredCapabilityKeys = []string{runtimecontract.ArtifactCapability}
			draft.Steps[0].ResultRequirements = []entity.WorkflowResultRequirement{{Key: "report", Kind: "ARTIFACT", FileName: "report.md", MediaType: "text/markdown"}}
		} else {
			draft.Concurrency = 2
			draft.Steps = append(draft.Steps, entity.WorkflowStep{
				Key: "review", Position: 2, Name: "Review", AgentRef: specialist.Ref,
				Instructions: "Review the report", ExpectedResult: "Review notes", TimeoutSeconds: 120,
			})
		}
		workflow := execute(command.CreateWorkflow, owner, key+"-create", command.WorkflowInput{ProjectRef: project.Ref,
			Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: manager.Ref, Draft: &draft}, nil).Workflow
		workflow = execute(command.ValidateWorkflow, owner, key+"-validate", command.WorkflowInput{Ref: workflow.Ref}, &workflow.Version).Workflow
		return execute(command.PublishWorkflow, owner, key+"-publish", command.WorkflowInput{Ref: workflow.Ref}, &workflow.Version).Workflow
	}
	launch := func(key string, workflow *entity.Workflow) *entity.Run {
		t.Helper()
		return execute(command.LaunchRun, owner, key, command.LaunchRunInput{ProjectRef: project.Ref,
			Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}, Task: "Create one report."}, nil).Run
	}
	leaseInput := func(row map[string]any) command.LeaseInput {
		return command.LeaseInput{LeaseRef: stringMap(row, "leaseRef"), Fence: stringMap(row, "fence"), Generation: runtimeRevisionMapInt64(row, "generation")}
	}
	workflow := publish("coordinated", "MANAGER_DRIVEN")
	root := launch("launch-coordinated", workflow)
	managerLease := claimComponentExecution(t, ctx, service, worker, root.Ref, "chat-pinned-manager")
	pin := leaseInput(managerLease)
	child := execute(command.DelegateExecution, worker, "delegate-report", command.DelegateInput{
		LeaseRef: pin.LeaseRef, Fence: pin.Fence, Generation: pin.Generation, TargetAgentRef: specialist.Ref,
		WorkflowStepKey: "report", Task: "Write one synthetic report.",
	}, nil).Run
	latestChild := execute(command.DelegateExecution, worker, "delegate-review", command.DelegateInput{
		LeaseRef: pin.LeaseRef, Fence: pin.Fence, Generation: pin.Generation, TargetAgentRef: specialist.Ref,
		WorkflowStepKey: "review", Task: "Review the synthetic report.",
	}, nil).Run
	if latestChild.SessionRef == child.SessionRef {
		t.Fatal("fixture did not create distinct sessions for the employee")
	}
	childLease := claimComponentExecution(t, ctx, service, worker, child.Ref, "chat-pinned-specialist")
	latestChildLease := claimComponentExecution(t, ctx, service, worker, latestChild.Ref, "chat-pinned-specialist-review")
	completeClaimedExecution(t, ctx, service, worker, managerLease, "chat-pinned-manager-done", false)
	completeClaimedExecution(t, ctx, service, worker, childLease, "chat-pinned-specialist-done", false)
	completeClaimedExecution(t, ctx, service, worker, latestChildLease, "chat-pinned-specialist-review-done", false)
	callback := claimComponentExecution(t, ctx, service, worker, root.Ref, "chat-pinned-manager-callback")
	completeClaimedExecution(t, ctx, service, worker, callback, "chat-pinned-callback-done", false)
	before, originalGraph, err := service.GetRunGraph(ctx, owner, root.Ref)
	if err != nil || before.State != "SUCCEEDED" {
		t.Fatalf("original workflow did not complete: %v state=%s", err, before.State)
	}
	send := func(key, rootRef string, sessions ...string) entity.WorkMessage {
		t.Helper()
		message, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: key}, platformrepo.WorkMessageInput{
			RunRef: rootRef, Mode: "STEER", Text: "Summarize what you already did.", SessionRefs: sessions,
		})
		if err != nil {
			t.Fatal(err)
		}
		return message
	}
	if !t.Run("coordinator_pre_credential_expiry_keeps_native_checkpoint", func(t *testing.T) {
		message := send("coordinator-prepared-first", root.Ref, root.SessionRef)
		var pumpRef string
		if err := pool.QueryRow(ctx, `SELECT d.recovery_run_ref
			FROM control_plane.work_message_deliveries d JOIN control_plane.work_messages m ON m.id=d.message_id
			WHERE m.ref=$1`, message.Ref).Scan(&pumpRef); err != nil || pumpRef == "" {
			t.Fatal("missing coordinator continuation owner run", err)
		}
		item := exercisePreparedWriterProjection(t, ctx, pool, repository, service, worker, "prepared-coordinator-component", pumpRef, root.SessionRef, "")
		if item["workMessagePump"] != true || item["nativeSession"] == nil || stringMap(item, "agentRef") != manager.Ref {
			t.Fatal("retry lost the exact coordinator and its checkpoint")
		}
		t.Run("pump_input_is_diagnostic", func(t *testing.T) {
			const syntheticTask = "i18n:WORK_MESSAGE_PUMP"
			ordinary, ordinaryCursor, ordinaryComplete, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: pumpRef})
			if err != nil {
				t.Fatal(err)
			}
			debug, debugCursor, debugComplete, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: pumpRef, Debug: true})
			if err != nil || ordinaryCursor != debugCursor || ordinaryComplete != debugComplete || len(ordinary) != len(debug) {
				t.Fatal("diagnostic projection changed event sequence or completeness", err)
			}
			var syntheticInputs int
			for index, event := range debug {
				public := ordinary[index]
				if public.Ref != event.Ref || public.Type != event.Type || public.Sequence != event.Sequence || public.GraphRevision != event.GraphRevision {
					t.Fatal("event identity changed between ordinary and diagnostic projections")
				}
				if node := public.Delta.Node; node != nil && node.InputSummary == syntheticTask {
					t.Fatal("ordinary event leaked a pump node input into the graph")
				}
				if message := event.Delta.Message; message != nil && message.Phase == "USER" && message.Text == syntheticTask {
					syntheticInputs++
					if public.Delta.Message != nil || public.MessageKind != "STATE" || public.Actor.Kind != "PLATFORM" {
						t.Fatal("ordinary history presents a pump task as user input")
					}
				}
			}
			if syntheticInputs == 0 {
				t.Fatal("fixture did not publish the synthetic input in diagnostic history")
			}
			pump, pumpGraph, err := service.GetRunGraph(ctx, owner, pumpRef)
			if err != nil || pump.Ref != pumpRef || pump.Task != "" {
				t.Fatal("ordinary graph allows a fallback bubble from the synthetic task", err)
			}
			for _, node := range pumpGraph.Nodes {
				if node.RunRef == pumpRef && node.InputSummary == syntheticTask {
					t.Fatal("ordinary graph leaked a pump node input")
				}
			}
		})
		claimWorker, recordWorker := worker, worker
		claimWorker.Permission = "platform.runtime.session-deliveries.claim"
		recordWorker.Permission = "platform.runtime.session-deliveries.record"
		intent, err := service.ClaimSessionDelivery(ctx, claimWorker, leaseInput(item))
		if err != nil || intent == nil || intent.Text != message.Text || intent.ReadbackOnly {
			t.Fatal("retry changed the coordinator message or claimed it early", err)
		}
		if err := service.RecordSessionDelivery(ctx, recordWorker, leaseInput(item), runtimecontract.SessionDeliveryReceipt{
			Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, State: "DELIVERED",
		}); err != nil {
			t.Fatal("record exact continuation delivery", err)
		}
		completeClaimedExecution(t, ctx, service, worker, item, "prepared-coordinator-done", false)
	}) {
		return
	}
	_, err = service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "specialist-duplicate-ref"}, platformrepo.WorkMessageInput{
		RunRef: root.Ref, Mode: "STEER", Text: "One message.", SessionRefs: []string{child.SessionRef, latestChild.SessionRef},
	})
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("explicit duplicate employee was not rejected: %v", err)
	}
	setStorage := func(state string) {
		t.Helper()
		if changed, err := pool.Exec(ctx, `UPDATE control_plane.session_storage SET state = $1, version = version + 1
			WHERE session_id = (SELECT id FROM control_plane.sessions WHERE ref = $2)`, state, latestChild.SessionRef); err != nil || changed.RowsAffected() != 1 {
			t.Fatalf("change fixture eligibility: %v", err)
		}
	}
	setStorage("ERROR")
	preview, err := service.PreflightWorkMessageAttachments(ctx, owner, value.Mutation{IdempotencyKey: "coordinator-default-selection"}, platformrepo.WorkMessageInput{
		RunRef: root.Ref, Mode: "STEER",
	})
	if err != nil || len(preview.Recipients) != 2 {
		t.Fatalf("latest eligible preview did not preserve both employees: %v", err)
	}
	for _, recipient := range preview.Recipients {
		if recipient.SessionRef != child.SessionRef && recipient.SessionRef != root.SessionRef {
			t.Fatal("newer ineligible session hid the older eligible recipient")
		}
	}
	setStorage("LIVE")
	message := send("coordinator-broadcast", root.Ref)
	if len(message.Recipients) != 2 || message.Recipients[0].State != "ACCEPTED" || message.Recipients[1].State != "ACCEPTED" {
		t.Fatalf("broadcast did not accept both finished sessions: %+v", message.Recipients)
	}
	for _, recipient := range message.Recipients {
		if recipient.SessionRef != latestChild.SessionRef && recipient.SessionRef != root.SessionRef {
			t.Fatal("default broadcast did not choose the latest eligible session")
		}
	}
	if replay := send("coordinator-broadcast", root.Ref); replay.Ref != message.Ref {
		t.Fatal("broadcast retry created a new logical message")
	}
	claimWorker, recordWorker, authorizeWorker := worker, worker, worker
	claimWorker.Permission = "platform.runtime.session-deliveries.claim"
	recordWorker.Permission = "platform.runtime.session-deliveries.record"
	authorizeWorker.Permission = "platform.runtime.session-deliveries.authorize"
	for index := 0; index < 2; index++ {
		items := execute(command.ClaimExecution, worker, fmt.Sprintf("message-%d", index), command.LeaseInput{WorkloadInstance: "coordinator-chat", Limit: 1}, nil).RuntimeItems
		if len(items) != 1 || items[0]["workMessagePump"] != true || items[0]["nativeSession"] == nil {
			t.Fatalf("missing resumable pump lease at recipient %d", index)
		}
		item := items[0]
		if stringMap(item, "sessionRef") == root.SessionRef {
			delegates, _ := json.Marshal(item["delegationTargets"])
			capabilities, _ := json.Marshal(item["capabilities"])
			pumpRef := stringMap(item, "runRef")
			_, graph, err := service.GetRunGraph(ctx, owner, pumpRef)
			ownedNodes := 0
			for _, node := range graph.Nodes {
				if node.RunRef == pumpRef {
					ownedNodes++
				}
			}
			if err != nil || ownedNodes != 2 || stringMap(item, "agentRef") != manager.Ref || string(delegates) != "[]" || string(capabilities) != "[]" {
				t.Fatalf("coordinator continuation inherited workflow authority or steps: %v owned_nodes=%d", err, ownedNodes)
			}
		}
		intent, err := service.ClaimSessionDelivery(ctx, claimWorker, leaseInput(item))
		if err != nil || intent == nil || intent.Text != message.Text || intent.ReadbackOnly {
			t.Fatalf("immutable delivery was unavailable: %v", err)
		}
		if err := service.AuthorizeSessionDeliveries(ctx, authorizeWorker, leaseInput(item), "MODEL", []string{intent.NativeID}); err != nil {
			t.Fatal(err)
		}
		if err := service.RecordSessionDelivery(ctx, recordWorker, leaseInput(item), runtimecontract.SessionDeliveryReceipt{
			Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, State: "DELIVERED",
		}); err != nil {
			t.Fatal(err)
		}
		completeClaimedExecution(t, ctx, service, worker, item, fmt.Sprintf("chat-pinned-pump-%d", index), false)
	}
	t.Run("coordinator_attachment_uses_only_exact_owner_delivery", func(t *testing.T) {
		configureComponentArtifactScanner(t, repository)
		const content = "Проверка вложения для координатора.\n"
		file, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "coordinator-attachment-file"}, platformrepo.ArtifactUpload{
			ProjectRef: project.Ref, FileName: "coordinator-note.md", MediaType: "text/markdown", SizeBytes: int64(len(content)), Reader: strings.NewReader(content),
		})
		if err != nil {
			t.Fatal("upload immutable fixture", err)
		}
		attachmentSet := finalizedAttachmentSetRef(t, ctx, service, owner, project.Ref, "SESSION_TURN", "coordinator-attachment-set", file.Ref)
		input := platformrepo.WorkMessageInput{RunRef: root.Ref, SessionRefs: []string{root.SessionRef}, Mode: "STEER", AttachmentSetRef: attachmentSet}
		preflight := func(expectedReason string) {
			t.Helper()
			preview, err := service.PreflightWorkMessageAttachments(ctx, owner, value.Mutation{IdempotencyKey: "coordinator-attachment-preflight"}, input)
			if err != nil || preview.Reason != "" || len(preview.Recipients) != 1 || preview.Recipients[0].SessionRef != root.SessionRef ||
				preview.Recipients[0].Reason != expectedReason || (preview.Recipients[0].State == "ACCEPTED") != (expectedReason == "") {
				t.Fatalf("unexpected exact coordinator preflight: recipients=%d error=%v", len(preview.Recipients), err)
			}
		}
		preflight("ATTACHMENT_ACCESS_DENIED")
		if _, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "coordinator-attachment-opt-in-required"}, input); !errors.Is(err, errs.ErrConflict) {
			t.Fatal("coordinator without file capability accepted attachment", err)
		}
		setArtifactCapability := func(key string, enabled bool) {
			t.Helper()
			manager = *execute(command.ChangeAgentCapability, owner, key, command.AgentBindingInput{
				AgentRef: manager.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: enabled,
			}, &manager.Version).Agent
		}
		setArtifactCapability("coordinator-attachment-allowed", true)
		preflight("")
		queue := func(key string) entity.WorkMessage {
			t.Helper()
			message, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: key}, input)
			if err != nil || message.AttachmentSetRef != attachmentSet || len(message.Recipients) != 1 ||
				message.Recipients[0].SessionRef != root.SessionRef || message.Recipients[0].State != "ACCEPTED" {
				t.Fatalf("queue exact coordinator attachment: recipients=%d error=%v", len(message.Recipients), err)
			}
			return message
		}
		claimPump := func(key string) map[string]any {
			t.Helper()
			items := execute(command.ClaimExecution, worker, key, command.LeaseInput{WorkloadInstance: "coordinator-attachments", Limit: 1}, nil).RuntimeItems
			if len(items) != 1 || items[0]["workMessagePump"] != true || items[0]["nativeSession"] == nil ||
				stringMap(items[0], "agentRef") != manager.Ref || stringMap(items[0], "sessionRef") != root.SessionRef {
				t.Fatal("expected one exact coordinator pump with its original checkpoint")
			}
			item := items[0]
			capabilities, _ := json.Marshal(item["capabilities"])
			delegates, _ := json.Marshal(item["delegationTargets"])
			if string(capabilities) != "[]" || string(delegates) != "[]" || stringMap(item, "attachmentSetRef") != "" {
				t.Fatal("attachment delivery widened runtime tools or attached workflow input")
			}
			return item
		}
		queue("coordinator-attachment-positive")
		item := claimPump("coordinator-attachment-claim")
		lease := leaseInput(item)
		intent, err := service.ClaimSessionDelivery(ctx, claimWorker, lease)
		if err != nil || intent == nil || intent.SessionRef != root.SessionRef || len(intent.Attachments) != 1 {
			t.Fatal("coordinator delivery did not receive the exact manifest", err)
		}
		attachment := intent.Attachments[0]
		digest := sha256.Sum256([]byte(content))
		if attachment.Ref != file.Ref || attachment.Name != "coordinator-note.md" || attachment.MediaType != "text/markdown" ||
			attachment.SizeBytes != int64(len(content)) || attachment.SHA256 != hex.EncodeToString(digest[:]) || !attachment.Valid() {
			t.Fatal("coordinator received bytes outside the selected immutable file")
		}
		streamWorker := worker
		streamWorker.Permission = "platform.runtime.execution.artifact.stream"
		checkDeliveryStream(t, ctx, repository, streamWorker, lease, intent, content)
		readService, trace := tracedLeaseReader(t, ctx, repository, queryRuntimeLeaseForUpdateSelectRuntimeLeasesOrganizationIdRef)
		for _, purpose := range []string{"RESUME", "MODEL"} {
			checkRuntimeLeaseUpdate(t, ctx, repository, trace, lease, 30*time.Second, nil, func(ctx context.Context) error {
				return readService.AuthorizeSessionDeliveries(ctx, authorizeWorker, lease, purpose, []string{intent.NativeID})
			})
		}
		if err := service.RecordSessionDelivery(ctx, recordWorker, lease, runtimecontract.SessionDeliveryReceipt{
			Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, State: "DELIVERED",
		}); err != nil {
			t.Fatal("record the exact coordinator attachment", err)
		}
		setArtifactCapability("coordinator-attachment-revoke-current", false)
		if err := service.AuthorizeSessionDeliveries(ctx, authorizeWorker, lease, "MODEL", []string{intent.NativeID}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("an existing pump reused native file access after revocation", err)
		}
		completeClaimedExecution(t, ctx, service, worker, item, "coordinator-attachment-done", false)
		setArtifactCapability("coordinator-attachment-restore", true)
		pending := queue("coordinator-attachment-revoke-before-runtime")
		setArtifactCapability("coordinator-attachment-revoke", false)
		revoked := claimPump("coordinator-attachment-revoke-claim")
		if intent, err := service.ClaimSessionDelivery(ctx, claimWorker, leaseInput(revoked)); err != nil || intent != nil {
			t.Fatal("attachment payload was returned after capability revocation before runtime", err)
		}
		items, err := service.ListWorkMessages(ctx, owner, query.Filter{ResourceRef: root.Ref, AfterSequence: pending.Sequence - 1, Limit: 1})
		if err != nil || len(items) != 1 || items[0].Ref != pending.Ref || len(items[0].Recipients) != 1 ||
			items[0].Recipients[0].State != "FAILED" || items[0].Recipients[0].Reason != "ATTACHMENT_ACCESS_DENIED" {
			t.Fatal("the coordinator has no durable revocation outcome", err)
		}
		completeClaimedExecution(t, ctx, service, worker, revoked, "coordinator-attachment-revoke-done", false)
	})
	after, graph, err := service.GetRunGraph(ctx, owner, root.Ref)
	if err != nil || after.State != "SUCCEEDED" || len(graph.Nodes) != len(originalGraph.Nodes) {
		t.Fatalf("chat modified the finished business run: %v", err)
	}
	works, total, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref})
	if err != nil || total != 1 || len(works) != 1 || works[0].RootRunRef != root.Ref || len(works[0].Sessions) != 3 {
		t.Fatalf("chat pumps did not retain all three historical sessions under one work: %v total=%d", err, total)
	}
	if explicit := send("coordinator-exact-older-session", root.Ref, child.SessionRef); len(explicit.Recipients) != 1 || explicit.Recipients[0].SessionRef != child.SessionRef {
		t.Fatal("explicit selection did not preserve the older session")
	}
	resumed, total, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref, ResourceRef: child.Ref})
	if err != nil || total != 1 || len(resumed) != 1 || len(resumed[0].Sessions) != 3 ||
		resumed[0].Sessions[0].SessionRef != child.SessionRef || resumed[0].Sessions[0].RunRef == child.Ref {
		t.Fatal("the older session did not move to the front after continuation", err)
	}
	for _, work := range []entity.LogicalWork{works[0], resumed[0]} {
		ordinals := make(map[string]int32)
		for _, session := range work.Sessions {
			ordinals[session.SessionRef] = session.TitleOrdinal
		}
		if ordinals[child.SessionRef] != 1 || ordinals[latestChild.SessionRef] != 2 || ordinals[root.SessionRef] != 1 {
			t.Fatal("continuation changed the original session numbers")
		}
	}
	specialist = *execute(command.ChangeAgentCapability, owner, "allow-report-artifact", command.AgentBindingInput{
		AgentRef: specialist.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true,
	}, &specialist.Version).Agent
	server := launch("launch-server", publish("server", "SERVER_DAG_V1"))
	serverWorks, count, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref, ResourceRef: server.Ref})
	if err != nil || len(serverWorks) != 1 || count != 1 || serverWorks[0].RootRunRef != server.Ref {
		t.Fatalf("technical session exclusion lost the logical work: %v count=%d", err, count)
	}
	if len(serverWorks[0].Sessions) != 1 || serverWorks[0].Sessions[0].SessionRef == server.SessionRef || serverWorks[0].Sessions[0].AgentRef != specialist.Ref {
		t.Fatal("server-driven work did not expose only its real employee session")
	}
	_, err = service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "server-technical-root"}, platformrepo.WorkMessageInput{
		RunRef: server.Ref, Mode: "STEER", Text: "Summarize what you already did.", SessionRefs: []string{server.SessionRef},
	})
	if !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("technical server root acquired a delivery: %v", err)
	}
}

// TestWorkMessageResumeComponent exercises durable unclaimed recovery, explicit idle pause and
// resume, and idempotent multi-recipient terminal continuation through actual owner leases.
// TestWorkMessageResumeComponent проверяет восстановление невыданной доставки, явную паузу
// и возобновление, идемпотентное продолжение завершившихся адресатов через настоящие аренды.
func TestWorkMessageResumeComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	_, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, payload any, version *int64) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "chat-resume-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("execute %s: %v", kind, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Resume fixture", Language: "en"}, nil).Project
	manager := createLifecycleAgent(t, ctx, service, owner, project.Ref, "chat-resume-lead", "Lead")
	specialist := createLifecycleAgent(t, ctx, service, owner, project.Ref, "chat-resume-specialist", "Specialist")
	manager = *execute(command.ChangeAgentCapability, owner, "delegate-permission", command.AgentBindingInput{
		AgentRef: manager.Ref, BindingRef: "platform.run.delegate", Enabled: true,
	}, &manager.Version).Agent
	root := execute(command.LaunchRun, owner, "root", command.LaunchRunInput{
		ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}, Task: "Start the bounded fixture.",
	}, nil).Run
	leaseInput := func(row map[string]any) command.LeaseInput {
		return command.LeaseInput{LeaseRef: stringMap(row, "leaseRef"), Fence: stringMap(row, "fence"), Generation: runtimeRevisionMapInt64(row, "generation")}
	}
	rootLease := claimComponentExecution(t, ctx, service, worker, root.Ref, "chat-resume-root")
	pin := leaseInput(rootLease)
	child := execute(command.DelegateExecution, worker, "delegate", command.DelegateInput{
		LeaseRef: pin.LeaseRef, Fence: pin.Fence, Generation: pin.Generation,
		TargetAgentRef: specialist.Ref, Task: "Provide a bounded result.",
	}, nil).Run
	childLease := claimComponentExecution(t, ctx, service, worker, child.Ref, "chat-resume-child")
	send := func(key, mode, body string, sessions ...string) entity.WorkMessage {
		t.Helper()
		message, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "chat-resume-message-" + key},
			platformrepo.WorkMessageInput{RunRef: root.Ref, Mode: mode, Text: body, SessionRefs: sessions})
		if err != nil {
			t.Fatalf("send %s: %v", key, err)
		}
		return message
	}
	queued := send("recover", "QUEUE", "Recover this unclaimed revision.", root.SessionRef)
	completeClaimedExecution(t, ctx, service, worker, childLease, "chat-resume-child-complete", false)
	completeClaimedExecution(t, ctx, service, worker, rootLease, "chat-resume-root-complete", false)
	callbackLease := claimComponentExecution(t, ctx, service, worker, root.Ref, "chat-resume-delegation-callback")
	if callbackLease["workMessagePump"] == true {
		t.Fatal("automatic chat recovery displaced the existing callback turn")
	}
	completeClaimedExecution(t, ctx, service, worker, callbackLease, "chat-resume-delegation-callback-complete", false)
	claimWorker := worker
	claimWorker.Permission = "platform.runtime.session-deliveries.claim"
	recordWorker := worker
	recordWorker.Permission = "platform.runtime.session-deliveries.record"
	authorizeWorker := worker
	authorizeWorker.Permission = "platform.runtime.session-deliveries.authorize"
	claimPump := func(key, expectedSession string) map[string]any {
		t.Helper()
		rows := execute(command.ClaimExecution, worker, key, command.LeaseInput{WorkloadInstance: "chat-resume-fixture", Limit: 1}, nil).RuntimeItems
		if len(rows) != 1 {
			t.Fatalf("claim %s lacked exact private continuation: count=%d", key, len(rows))
		}
		if stringMap(rows[0], "sessionRef") != expectedSession || rows[0]["workMessagePump"] != true || rows[0]["nativeSession"] == nil {
			t.Fatalf("claim %s continued an unexpected execution: session_match=%t pump=%t checkpoint=%t", key,
				stringMap(rows[0], "sessionRef") == expectedSession, rows[0]["workMessagePump"] == true, rows[0]["nativeSession"] != nil)
		}
		return rows[0]
	}
	receive := func(row map[string]any, text string) *runtimecontract.SessionDeliveryIntent {
		t.Helper()
		intent, err := service.ClaimSessionDelivery(ctx, claimWorker, leaseInput(row))
		if err != nil || intent == nil || intent.Text != text || intent.ReadbackOnly {
			t.Fatalf("claim exact durable message: %v", err)
		}
		return intent
	}
	ack := func(row map[string]any, intent *runtimecontract.SessionDeliveryIntent) {
		t.Helper()
		state := runtimecontract.SessionDeliveryReceipt{
			Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, State: "DELIVERED",
		}
		if err := service.RecordSessionDelivery(ctx, recordWorker, leaseInput(row), state); err != nil {
			t.Fatal(err)
		}
	}
	recovered := claimPump("recover-next", root.SessionRef)
	intent := receive(recovered, queued.Text)
	if intent.Mode != "QUEUE" {
		t.Fatal("automatic recovery changed the immutable delivery mode")
	}
	if err := service.AuthorizeSessionDeliveries(ctx, authorizeWorker, leaseInput(recovered), "RESUME", []string{intent.NativeID}); err != nil {
		t.Fatalf("authorize exact checkpointed batch: %v", err)
	}
	if err := service.AuthorizeSessionDeliveries(ctx, authorizeWorker, leaseInput(recovered), "MODEL", []string{intent.NativeID, "msg_" + strings.Repeat("d", 64)}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("unknown native ID did not reject the entire batch: %v", err)
	}
	ack(recovered, intent)
	completeClaimedExecution(t, ctx, service, worker, recovered, "chat-resume-recovered-complete", false)

	fanout := send("fanout", "STEER", "Continue this work in both sessions.", root.SessionRef, child.SessionRef)
	replay := send("fanout", "STEER", fanout.Text, child.SessionRef, root.SessionRef)
	if len(fanout.Recipients) != 2 || fanout.Ref != replay.Ref {
		t.Fatal("terminal broadcast lost its recipients or replay identity")
	}
	stopped := send("stop", "STOP", "", child.SessionRef)
	if len(stopped.Recipients) != 1 || stopped.Recipients[0].State != "STOPPED" {
		t.Fatal("queued session was not paused before a lease")
	}
	parentPump := claimPump("fanout-lead", root.SessionRef)
	ack(parentPump, receive(parentPump, fanout.Text))
	completeClaimedExecution(t, ctx, service, worker, parentPump, "chat-resume-parent-complete", false)
	if idle := execute(command.ClaimExecution, worker, "paused", command.LeaseInput{WorkloadInstance: "chat-resume-fixture", Limit: 1}, nil); len(idle.RuntimeItems) != 0 {
		t.Fatal("scheduler issued a lease while the selected session was paused")
	}
	resumed := send("resume", "RESUME", "", child.SessionRef)
	if len(resumed.Recipients) != 1 || resumed.Recipients[0].State != "RESUMED" || resumed.Text != "" {
		t.Fatal("explicit resume did not reenable the pending queue")
	}
	childPump := claimPump("fanout-specialist", child.SessionRef)
	ack(childPump, receive(childPump, fanout.Text))
	completeClaimedExecution(t, ctx, service, worker, childPump, "chat-resume-specialist-complete", false)
	works, total, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref})
	if err != nil || len(works) != 1 || total != 1 || works[0].RootRunRef != root.Ref ||
		len(works[0].Sessions) != 2 || len(works[0].ExecutionRootRefs) != 4 {
		t.Fatalf("technical deliveries changed the logical work tree: count=%d err=%v", total, err)
	}

	pending := send("idle-cancel", "QUEUE", "Keep this delivery pending.", root.SessionRef)
	pendingPump := claimPump("idle-cancel-claim", root.SessionRef)
	pendingIntent := receive(pendingPump, pending.Text)
	if err := service.RecordSessionDelivery(ctx, recordWorker, leaseInput(pendingPump), runtimecontract.SessionDeliveryReceipt{
		Ref: pendingIntent.Ref, NativeID: pendingIntent.NativeID, ClaimToken: pendingIntent.ClaimToken, State: "ADMITTED",
	}); err != nil {
		t.Fatal(err)
	}
	read := func() entity.WorkMessage {
		t.Helper()
		messages, err := service.ListWorkMessages(ctx, owner, query.Filter{ResourceRef: root.Ref, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range messages {
			if message.Ref == pending.Ref && len(message.Recipients) == 1 {
				return message
			}
		}
		t.Fatal("original delivery disappeared from work history")
		return entity.WorkMessage{}
	}
	admitted := read()
	cancelMutation := value.Mutation{IdempotencyKey: "chat-resume-idle-cancel", ExpectedVersion: &admitted.Version}
	requested, err := service.CancelWorkMessage(ctx, owner, cancelMutation, root.Ref, pending.Ref)
	if err != nil || len(requested.Recipients) != 1 || requested.Recipients[0].State != "CANCEL_PENDING" {
		t.Fatalf("claimed cancellation must wait for native evidence: %v", err)
	}
	assertIdle := func(key string, version int64, state, reason string) {
		t.Helper()
		result := execute(command.ClaimExecution, worker, key, command.LeaseInput{WorkloadInstance: "chat-resume-fixture", Limit: 1}, nil)
		if len(result.RuntimeItems) != 0 {
			t.Fatal("cancellation reconciliation created an execution")
		}
		actual := read()
		if actual.Version != version || actual.Recipients[0].State != state || actual.Recipients[0].Reason != reason {
			t.Fatalf("cancellation readback: version=%d state=%s reason=%s", actual.Version, actual.Recipients[0].State, actual.Recipients[0].Reason)
		}
	}
	setPendingAge := func(seconds int) {
		t.Helper()
		tag, err := pool.Exec(ctx, `UPDATE control_plane.work_message_deliveries
SET poll_after=clock_timestamp()-$2::integer*interval '1 second'
WHERE ref=$1 AND state='CANCEL_PENDING'`, pendingIntent.Ref, seconds)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("set cancellation clock in fixture: %v", err)
		}
	}
	setPendingAge(workMessageIdleCancelGraceSeconds + 1)
	assertIdle("idle-cancel-exact-live-lease", requested.Version, "CANCEL_PENDING", "")
	completeClaimedExecution(t, ctx, service, worker, pendingPump, "chat-resume-idle-cancel-writer-complete", false)
	setPendingAge(0)
	assertIdle("idle-cancel-within-grace", requested.Version, "CANCEL_PENDING", "")
	setPendingAge(workMessageIdleCancelGraceSeconds + 1)
	assertIdle("idle-cancel-reconcile", requested.Version+1, "FAILED", runtimecontract.SessionDeliveryCancelOutcomeUnknown)
	assertIdle("idle-cancel-after-reconcile", requested.Version+1, "FAILED", runtimecontract.SessionDeliveryCancelOutcomeUnknown)
	replayedCancel, err := service.CancelWorkMessage(ctx, owner, cancelMutation, root.Ref, pending.Ref)
	if err != nil || replayedCancel.Ref != pending.Ref || replayedCancel.Version != requested.Version+1 ||
		len(replayedCancel.Recipients) != 1 || replayedCancel.Recipients[0].Reason != runtimecontract.SessionDeliveryCancelOutcomeUnknown {
		t.Fatalf("idempotent cancellation lost the reconciled outcome: %v", err)
	}
}

// TestConfirmedAgentStopComponent binds cancellation to a settled receipt for this turn and
// verifies an unrelated interruption or a real timeout never acquires the cancellation state.
// TestConfirmedAgentStopComponent связывает отмену с квитанцией текущего хода и проверяет,
// что прерывание без квитанции и фактический тайм-аут не превращаются в отмену.
func TestConfirmedAgentStopComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	_, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "confirmed-stop-" + key}, Payload: payload})
		if err != nil {
			t.Fatalf("execute %s: %v", kind, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Stop fixture", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "confirmed-stop-agent", "Lead")
	for _, scenario := range []string{"confirmed", "no-receipt", "timeout"} {
		t.Run(scenario, func(t *testing.T) {
			root := execute(command.LaunchRun, owner, "root-"+scenario, command.LaunchRunInput{
				ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Start the bounded fixture.",
			}).Run
			row := claimComponentExecution(t, ctx, service, worker, root.Ref, "confirmed-stop-"+scenario)
			pin := command.LeaseInput{LeaseRef: stringMap(row, "leaseRef"), Fence: stringMap(row, "fence"), Generation: runtimeRevisionMapInt64(row, "generation")}
			_, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "stop-request-" + scenario}, platformrepo.WorkMessageInput{RunRef: root.Ref, Mode: "STOP", SessionRefs: []string{root.SessionRef}})
			if err != nil {
				t.Fatal(err)
			}
			claim, record := worker, worker
			claim.Permission = "platform.runtime.session-deliveries.claim"
			record.Permission = "platform.runtime.session-deliveries.record"
			intent, err := service.ClaimSessionDelivery(ctx, claim, pin)
			if err != nil || intent == nil || intent.Mode != "STOP" {
				t.Fatalf("claim stop: %v", err)
			}
			if scenario != "no-receipt" {
				receipt := runtimecontract.SessionDeliveryReceipt{Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, State: "STOPPED"}
				if err := service.RecordSessionDelivery(ctx, record, pin, receipt); err != nil {
					t.Fatal(err)
				}
			}
			code, summary, want := "RUNTIME_UNAVAILABLE", "i18n:RUNTIME_INTERRUPTED", "FAILED"
			if scenario == "timeout" {
				code, summary = "RUNTIME_LIMIT_EXCEEDED", "i18n:RUNTIME_LIMIT_EXCEEDED"
			}
			if scenario == "confirmed" {
				want = "CANCELLED"
			}
			result := execute(command.CompleteExecution, worker, "finish-"+scenario, withCompletionFiles(command.CompleteExecutionInput{
				LeaseRef: pin.LeaseRef, Fence: pin.Fence, Generation: pin.Generation, SafeErrorCode: code, ResultSummary: summary,
				Usage: turnUsageFixture(), NativeSession: nativeCheckpointForClaimFixture(row),
			}, nil))
			if scenario == "confirmed" {
				resume, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "stop-resume-empty"}, platformrepo.WorkMessageInput{RunRef: root.Ref, Mode: "RESUME", SessionRefs: []string{root.SessionRef}})
				if err != nil || len(resume.Recipients) != 1 || resume.Recipients[0].State != "RESUMED" {
					t.Fatalf("resume idle session: %v", err)
				}
				if idle := execute(command.ClaimExecution, worker, "empty-resume", command.LeaseInput{WorkloadInstance: "stop-fixture", Limit: 1}); len(idle.RuntimeItems) != 0 {
					t.Fatal("resume repeated an interrupted turn")
				}
			}
			if result.Run.State != want || result.Run.ResultSummary != summary || result.Event.NodeState != want {
				t.Fatalf("run=%s node=%s expected=%s", result.Run.State, result.Event.NodeState, want)
			}
		})
	}
}
