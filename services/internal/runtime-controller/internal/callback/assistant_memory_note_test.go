package callback

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestProjectAssistantMemoryNoteScope checks that only the project assistant's exact target can propose a bounded memory note.
// TestProjectAssistantMemoryNoteScope проверяет, что предложение записи доступно только для точной цели помощника проекта.
func TestProjectAssistantMemoryNoteScope(t *testing.T) {
	project := assistantConfigurationFixture(runtimecontract.AssistantScopeProject)
	fields := map[string]any{"agentRef": project.AgentRef, "noteTitle": "Fixture note", "note": "Fixture text", "retentionUntil": "2026-12-11T00:00:00Z"}
	if !slices.Contains(assistantOperationTypes(project), createProjectAssistantMemoryNote) ||
		!assistantConfigurationParametersAllowed(project, createProjectAssistantMemoryNote, fields) {
		t.Fatal("exact project assistant memory note is unavailable")
	}
	selection := map[string]any{"operation_types": []any{createProjectAssistantMemoryNote}}
	catalog, err := configurationCatalog(project, selection)
	if err != nil {
		t.Fatal("project assistant could not discover its memory note schema", err)
	}
	schemas := catalog.(map[string]any)["operation_schemas"].([]map[string]any)
	if len(schemas) != 1 || assistantSchemaType(schemas[0]) != createProjectAssistantMemoryNote {
		t.Fatal("catalog returned another operation")
	}
	parameters := schemas[0]["properties"].(map[string]any)["parameters"]
	expected := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"agentRef", "noteTitle", "note", "retentionUntil"},
		"properties": map[string]any{
			"agentRef":       map[string]any{"type": "string", "enum": []string{project.AgentRef}},
			"noteTitle":      map[string]any{"type": "string", "minLength": 1, "maxLength": 160},
			"note":           map[string]any{"type": "string", "minLength": 1, "maxLength": 8000},
			"retentionUntil": map[string]any{"type": "string", "format": "date-time"},
		},
	}
	if !reflect.DeepEqual(parameters, expected) {
		t.Fatal("project memory note catalog changed its closed parameters")
	}
	client := &scopedAssistantPlanClient{}
	server := &Server{config: Config{RequestTimeout: time.Second}, control: &controlplaneclient.Client{Runtime: client}}
	_, err = server.proposeAssistantPlan(t.Context(), project, map[string]any{"summary": "Synthetic note", "operations": []any{map[string]any{
		"type": createProjectAssistantMemoryNote, "title": "Remember note", "parameters": fields, "expectedVersion": 99,
	}}}, json.RawMessage(`1`))
	if err != nil || len(client.requests) != 1 || len(client.requests[0].Operations) != 1 {
		t.Fatalf("allowed memory note did not reach the lease-fenced owner: %v", err)
	}
	request := client.requests[0]
	operation := request.Operations[0]
	if operation.GetType().String() != "TYPE_"+createProjectAssistantMemoryNote || operation.GetTargetKind() != "AGENT" ||
		operation.GetTargetRef() != "" || operation.ExpectedVersion != nil || request.GetLeaseRef() != project.LeaseRef || request.GetFence() != project.LeaseFence {
		t.Fatal("callback invented a target version or lost the immutable lease")
	}
	for _, input := range []runtimecontract.RunnerInput{
		{AgentRef: project.AgentRef, ProjectRef: project.ProjectRef},
		{AgentRef: project.AgentRef, AssistantScope: runtimecontract.AssistantScopeSystem, ProjectRef: project.ProjectRef},
		{AgentRef: project.AgentRef, AssistantScope: runtimecontract.AssistantScopeProject},
		{AssistantScope: runtimecontract.AssistantScopeProject, ProjectRef: project.ProjectRef},
	} {
		if slices.Contains(assistantOperationTypes(input), createProjectAssistantMemoryNote) ||
			assistantConfigurationParametersAllowed(input, createProjectAssistantMemoryNote, fields) {
			t.Fatal("memory note operation escaped the exact project assistant scope")
		}
		if _, err := configurationCatalog(input, selection); err == nil {
			t.Fatal("ineligible scope could request the memory note schema")
		}
	}
	for key, value := range map[string]any{"agentRef": "agt_foreign123", "sourceRunRef": "run_foreign123", "note": strings.Repeat("я", 4001), "retentionUntil": "tomorrow"} {
		candidate := make(map[string]any, len(fields)+1)
		for field, item := range fields {
			candidate[field] = item
		}
		candidate[key] = value
		if assistantConfigurationParametersAllowed(project, createProjectAssistantMemoryNote, candidate) {
			t.Fatalf("unapproved memory field accepted: %s", key)
		}
	}
}
