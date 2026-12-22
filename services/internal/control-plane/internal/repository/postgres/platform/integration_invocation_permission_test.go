package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestAssignedOpenAPIReadPermission checks both operations in the same imported package.
// TestAssignedOpenAPIReadPermission проверяет обе операции одного импортированного пакета.
func TestAssignedOpenAPIReadPermission(t *testing.T) {
	def, err := integrationpackage.DraftOpenAPIPackage(t.Context(), []byte(openAPIImportComponentSource), integrationpackage.OpenAPIImportOptions{
		Version: "1.0.0", HealthOperationID: "getHealth", Choices: []integrationpackage.OpenAPIImportChoice{
			{OperationID: "getHealth", Risk: "READ", ApprovalPolicy: "NONE"},
			{OperationID: "updateTicket", Risk: "WRITE", ApprovalPolicy: "HUMAN_SCOPED"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	shared := entity.IntegrationCredentialProjectShared
	read := -1
	for i, op := range def.Spec.Capabilities {
		want := "integration.manage"
		if op.OpenAPI.OperationID == "getHealth" {
			read = i
			want = "integration.view"
		}
		if got := assignedInvocationPermission(def, op.Key, shared); got != want {
			t.Fatalf("%s: got %s, want %s", op.Key, got, want)
		}
	}
	if read < 0 || len(def.Spec.Capabilities) != 2 {
		t.Fatal("expected a read and a write")
	}
	key := def.Spec.Capabilities[read].Key
	if assignedInvocationPermission(def, key, entity.IntegrationCredentialInitiatorRequired) != "integration.manage" ||
		assignedInvocationPermission(def, key, "") != "integration.manage" || assignedInvocationPermission(def, "unknown", shared) != "integration.manage" ||
		integrationInvocationActorPermission(def) != "integration.manage" {
		t.Fatal("unassigned or personal operation inherited shared read permission")
	}
	def.Metadata.Origin = integrationpackage.OriginGit
	if assignedInvocationPermission(def, key, shared) != "integration.view" {
		t.Fatal("managed Git import lost read permission")
	}
	for label, change := range map[string]func(*integrationpackage.Package){
		"template":         func(p *integrationpackage.Package) { p.Metadata.Origin = integrationpackage.Origin },
		"other adapter":    func(p *integrationpackage.Package) { p.Spec.Adapter = "GITHUB" },
		"other definition": func(p *integrationpackage.Package) { p.Metadata.Key = "other" },
		"write":            func(p *integrationpackage.Package) { p.Spec.Capabilities[read].Risk = "WRITE" },
		"effect":           func(p *integrationpackage.Package) { p.Spec.Capabilities[read].Execution.Idempotency = "ONE_ATTEMPT" },
		"method":           func(p *integrationpackage.Package) { p.Spec.Capabilities[read].OpenAPI.Method = "POST" },
		"missing":          func(p *integrationpackage.Package) { p.Spec.Capabilities[read].OpenAPI = nil },
		"scope":            func(p *integrationpackage.Package) { p.Spec.Capabilities[read].ResourceScope.Kind = "OTHER" },
	} {
		candidate := def
		candidate.Spec.Capabilities = append([]integrationpackage.Capability(nil), def.Spec.Capabilities...)
		http := *def.Spec.Capabilities[read].OpenAPI
		candidate.Spec.Capabilities[read].OpenAPI = &http
		change(&candidate)
		if assignedInvocationPermission(candidate, key, shared) != "integration.manage" {
			t.Errorf("%s unexpectedly allowed read access", label)
		}
	}
}
