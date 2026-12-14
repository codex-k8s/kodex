package platform

import (
	"context"
	"errors"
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

// TestProjectAssistantMemoryNoteComponent verifies lease-bound proposal, exact browser approval,
// rejection of stale and forged operations, idempotent application and delivery to a new session.
// TestProjectAssistantMemoryNoteComponent проверяет предложение по lease, точное согласование,
// отказ устаревших и подменённых операций, идемпотентность и получение в новой сессии.
func TestProjectAssistantMemoryNoteComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, system := newWarmTurnComponentFixture(t, ctx, pool, namespacedRoleImageComponentConfig)
	catalog, _ := promotionComponentCatalog(t)
	repository.ConfigureRoleImageCatalog(catalog)
	ownerCommand := func(kind command.Kind, key string, version *int64, payload any) command.Command {
		return command.Command{Kind: kind, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "assistant-memory-" + key, ExpectedVersion: version}, Payload: payload}
	}
	execute := func(input command.Command) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, input)
		if err != nil {
			t.Fatalf("execute memory fixture command %s: %v", input.Kind, err)
		}
		return result
	}
	project := execute(ownerCommand(command.CreateProject, "project", nil, command.ProjectInput{Name: "Memory fixture", Language: "en"})).Project
	profile := execute(ownerCommand(command.CreateProjectAssistant, "profile", nil, command.ProjectAssistantInput{
		ProjectRef: project.Ref, Name: "Memory helper", Purpose: "Memory note fixture", Instructions: "Use the approved project notes only.",
	})).ProjectAssistant
	if profile == nil {
		t.Fatal("project assistant profile missing")
	}
	worker := func(operation string) value.Principal {
		return resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
			ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
			CallerWorkload: "runtime-controller", Operation: operation,
		}, "runtime-controller")
	}
	start := func(key string) (*entity.AssistantConversation, map[string]any) {
		t.Helper()
		conversation := execute(ownerCommand(command.CreateAssistantConversation, key+"-conversation", nil,
			command.AssistantConversationInput{ProjectRef: project.Ref, AssistantScope: "PROJECT"})).Conversation
		execute(ownerCommand(command.AddAssistantTurn, key+"-turn", nil,
			command.AssistantTurnInput{ConversationRef: conversation.Ref, Content: "Synthetic request to remember a project note", DeliveryMode: "QUEUE"}))
		claimed := execute(command.Command{Kind: command.ClaimExecution, Principal: worker("platform.runtime.execution.claim"),
			Mutation: value.Mutation{IdempotencyKey: "assistant-memory-claim-" + key},
			Payload:  command.LeaseInput{WorkloadInstance: "assistant-memory-fixture-" + key, Limit: 10}})
		for _, lease := range claimed.RuntimeItems {
			if stringMap(lease, "sessionRef") == conversation.SessionRef && stringMap(lease, "agentRef") == profile.AgentRef {
				return conversation, lease
			}
		}
		t.Fatal("project assistant execution claim missing")
		return nil, nil
	}
	first, lease := start("first")
	proposer := worker("platform.runtime.assistant.plan.propose")
	note := "Fixture marker: the shared document revision is blue."
	operation := entity.AssistantPlanOperation{Type: createProjectAssistantMemoryNote, Key: "memory", Title: "Remember project note", Summary: "An explicit memory note",
		Parameters: map[string]any{"agentRef": profile.AgentRef, "noteTitle": "Document revision", "note": note, "retentionUntil": time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)}}
	propose := func(key string, candidate entity.AssistantPlanOperation) (command.Result, error) {
		return service.Execute(ctx, command.Command{Kind: command.ProposeAssistantPlan, Principal: proposer,
			Mutation: value.Mutation{IdempotencyKey: "assistant-memory-proposal-" + key},
			Payload: command.ProposeAssistantPlanInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"),
				Generation: lease["generation"].(int64), Summary: candidate.Summary, Operations: []entity.AssistantPlanOperation{candidate}}})
	}
	forged := operation
	forged.Parameters = cloneAssistantFields(operation.Parameters)
	forged.Parameters["agentRef"] = system.Ref
	if _, err := propose("forged", forged); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("project helper reached another agent: %v", err)
	}
	older, err := propose("older", operation)
	if err != nil || older.Plan == nil {
		stage, category, index, _ := errs.AssistantPlanDiagnostic(err)
		t.Fatalf("create older memory plan: %v stage=%s category=%s index=%d", err, stage, category, index)
	}
	olderPayload := command.AssistantPlanInput{PlanRef: older.Plan.Ref, Revision: older.Plan.Revision}
	olderValidated := execute(ownerCommand(command.ValidateAssistantPlan, "validate-older", &older.Plan.Version, olderPayload)).Plan
	if olderValidated == nil || olderValidated.State != "VALID" {
		t.Fatal("older memory plan must be valid before the winner changes the agent")
	}
	proposed, err := propose("selected", operation)
	if err != nil || proposed.Plan == nil || proposed.Plan.State != "DRAFT" {
		t.Fatalf("create selected memory plan: %v", err)
	}
	if proposed.Plan.Operations[0].Target.Ref != profile.AgentRef || proposed.Plan.Operations[0].Target.Name != profile.Name {
		t.Fatal("draft memory plan does not name its authoritative assistant target")
	}
	readMemory := func(want int64) []entity.KodexMemoryRecord {
		t.Helper()
		records, total, _, err := service.ListMemoryRecords(ctx, owner, query.Filter{ProjectRef: project.Ref, Page: query.Page{Size: 10}})
		if err != nil || total != want || len(records) != int(want) {
			t.Fatalf("expected %d authorized memory records, got %d: %v", want, total, err)
		}
		return records
	}
	plan := proposed.Plan
	payload := command.AssistantPlanInput{PlanRef: plan.Ref, Revision: plan.Revision}
	if _, err := service.Execute(ctx, ownerCommand(command.ApplyAssistantPlan, "unconfirmed", &plan.Version, payload)); err == nil {
		t.Fatal("draft memory plan applied without confirmation")
	}
	readMemory(0)
	validated := execute(ownerCommand(command.ValidateAssistantPlan, "validate", &plan.Version, payload)).Plan
	if validated == nil || validated.State != "VALID" {
		t.Fatal("exact memory revision failed validation")
	}
	if _, err := service.Execute(ctx, ownerCommand(command.ApplyAssistantPlan, "wrong-revision", &validated.Version,
		command.AssistantPlanInput{PlanRef: plan.Ref, Revision: plan.Revision + 1})); err == nil {
		t.Fatal("memory plan accepted an unvalidated revision")
	}
	apply := ownerCommand(command.ApplyAssistantPlan, "apply", &validated.Version, payload)
	for i := 0; i < 2; i++ {
		receipt := execute(apply).PlanReceipt
		if receipt == nil || receipt.Outcome != "APPLIED" || len(receipt.Operations) != 1 || receipt.Operations[0].AuditRef == "" {
			t.Fatal("memory plan lost its audited receipt or exact replay")
		}
	}
	record := readMemory(1)[0]
	if record.AgentRef != profile.AgentRef || record.CurrentRevision == nil || record.CurrentRevision.Summary != note {
		t.Fatal("approved note lost its exact data or assistant target")
	}
	stale := execute(ownerCommand(command.ApplyAssistantPlan, "stale", &olderValidated.Version, olderPayload))
	if stale.Plan == nil || stale.Plan.State != "STALE" || stale.PlanReceipt == nil || stale.PlanReceipt.Outcome != "CONFLICT" {
		t.Fatal("agent version changed but earlier memory proposal still applied")
	}
	readMemory(1)
	second, fresh := start("fresh")
	snapshot, ok := fresh["contextSnapshot"].(runtimecontract.RuntimeContextSnapshot)
	if second.SessionRef == first.SessionRef || !ok || len(snapshot.Memories) != 1 ||
		snapshot.Memories[0].RecordRef != record.Ref || snapshot.Memories[0].RevisionRef != record.CurrentRevision.Ref || snapshot.Memories[0].Summary != note {
		t.Fatal("fresh assistant session did not receive the approved memory revision")
	}
}
