package access

import (
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestEvaluateRestrictsAgentAndProjectInstance checks exact agent access while denying another
// agent and the same locator in a different project; denial must not reveal a binding ref.
// TestEvaluateRestrictsAgentAndProjectInstance проверяет доступ к точному агенту и отказ для
// другого агента и того же адресата в другом проекте; отказ не раскрывает ref привязки.
func TestEvaluateRestrictsAgentAndProjectInstance(t *testing.T) {
	subject := entity.AccessSubject{Ref: "usr_alice", Kind: "USER", Active: true}
	binding := entity.AccessBinding{
		Ref: "abnd_agent_a", State: "ACTIVE", Subject: subject,
		RoleVersion: entity.AccessRoleVersion{Ref: "arv_launcher", RoleRef: "arole_launcher", PermissionKeys: []string{"agent.view", "agent.launch"}},
		Scope:       entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: "prj_a", ResourceKind: "AGENT", ResourceRef: "agt_a"},
	}
	now := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		target  entity.AccessScope
		allowed bool
	}{
		{name: "exact agent", target: entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: "prj_a", ResourceKind: "AGENT", ResourceRef: "agt_a"}, allowed: true},
		{name: "other agent", target: entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: "prj_a", ResourceKind: "AGENT", ResourceRef: "agt_b"}},
		{name: "same agent locator in other project", target: entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: "prj_b", ResourceKind: "AGENT", ResourceRef: "agt_a"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			decision := Evaluate(subject, "agent.launch", test.target, "", []entity.AccessBinding{binding}, now)
			if decision.Allowed != test.allowed {
				t.Fatalf("unexpected decision: allowed=%v explanation=%#v", decision.Allowed, decision.Explanation)
			}
			if !test.allowed && (len(decision.Explanation) != 1 || decision.Explanation[0].Code != "NO_ALLOW_BINDING" || decision.Explanation[0].BindingRef != "") {
				t.Fatalf("denial exposed binding details: %#v", decision.Explanation)
			}
		})
	}
}

// TestEvaluateRestrictsOrganizationIntegrationInstance accepts an organization integration
// instance and proves that its binding cannot authorize a different integration.
// TestEvaluateRestrictsOrganizationIntegrationInstance допускает организационный экземпляр
// интеграции и доказывает, что его привязка не разрешает доступ к другой интеграции.
func TestEvaluateRestrictsOrganizationIntegrationInstance(t *testing.T) {
	subject := entity.AccessSubject{Ref: "usr_alice", Kind: "USER", Active: true}
	binding := entity.AccessBinding{
		Ref: "abnd_integration_a", State: "ACTIVE", Subject: subject,
		RoleVersion: entity.AccessRoleVersion{Ref: "arv_integration", RoleRef: "arole_integration", PermissionKeys: []string{"integration.manage"}},
		Scope:       entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: "int_a"},
	}
	now := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC)

	if err := ValidateScope(binding.Scope); err != nil {
		t.Fatalf("organization integration scope was rejected: %v", err)
	}
	if decision := Evaluate(subject, "integration.manage", binding.Scope, "", []entity.AccessBinding{binding}, now); !decision.Allowed {
		t.Fatalf("exact integration binding was not applied: %#v", decision)
	}
	other := entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: "int_b"}
	if decision := Evaluate(subject, "integration.manage", other, "", []entity.AccessBinding{binding}, now); decision.Allowed {
		t.Fatalf("integration binding escaped its exact instance: %#v", decision)
	}
}

// TestEnvironmentPrivilegedManageIsScopedToProjectAndEnvironment checks privileged environment
// permission metadata and an exact project environment binding, including denial for its
// neighbor.
// TestEnvironmentPrivilegedManageIsScopedToProjectAndEnvironment проверяет метаданные
// привилегированного управления средой и привязку точной проектной среды, включая отказ для
// соседней.
func TestEnvironmentPrivilegedManageIsScopedToProjectAndEnvironment(t *testing.T) {
	t.Parallel()
	definition, present := Permission("environment.privileged.manage")
	if !present {
		t.Fatal("environment privileged permission is absent from the closed registry")
	}
	if definition.Risk != "ADMIN" || definition.OwnerConditionSupported {
		t.Fatalf("environment privileged permission metadata = %#v", definition)
	}
	if !contains(definition.AllowedScopes, "PROJECT") || !contains(definition.AllowedScopes, "RESOURCE_INSTANCE") ||
		!contains(definition.ResourceKinds, "PROJECT") || !contains(definition.ResourceKinds, "RUNTIME_ENVIRONMENT") {
		t.Fatalf("environment privileged permission scope = %#v", definition)
	}

	subject := entity.AccessSubject{Ref: "usr_owner", Kind: "USER", Active: true}
	binding := entity.AccessBinding{
		Ref: "abnd_environment", State: "ACTIVE", Subject: subject,
		RoleVersion: entity.AccessRoleVersion{PermissionKeys: []string{"environment.privileged.manage"}},
		Scope:       entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: "prj_a", ResourceKind: "RUNTIME_ENVIRONMENT", ResourceRef: "renv_a"},
	}
	now := time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)
	if decision := Evaluate(subject, "environment.privileged.manage", binding.Scope, "", []entity.AccessBinding{binding}, now); !decision.Allowed {
		t.Fatalf("exact RuntimeEnvironment permission was rejected: %#v", decision)
	}
	other := entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: "prj_a", ResourceKind: "RUNTIME_ENVIRONMENT", ResourceRef: "renv_b"}
	if decision := Evaluate(subject, "environment.privileged.manage", other, "", []entity.AccessBinding{binding}, now); decision.Allowed {
		t.Fatalf("RuntimeEnvironment permission escaped its exact instance: %#v", decision)
	}
}

// TestSensitivePermissionsAreSeparatedByExactResource verifies explicit sensitive
// permission/resource pairs and rejects obsolete broad run and artifact permission keys.
// TestSensitivePermissionsAreSeparatedByExactResource проверяет явные пары чувствительных
// разрешений и ресурсов и отсутствие устаревших широких ключей запусков и артефактов.
func TestSensitivePermissionsAreSeparatedByExactResource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		permission string
		resource   string
	}{
		{permission: "run.cancel", resource: "RUN"},
		{permission: "session.cancel", resource: "SESSION"},
		{permission: "prompt.full.view", resource: "SESSION"},
		{permission: "artifact.delete", resource: "ARTIFACT"},
		{permission: "artifact.restore", resource: "ARTIFACT"},
		{permission: "artifact.purge", resource: "ARTIFACT"},
		{permission: "image.build", resource: "ROLE_IMAGE"},
		{permission: "image.promote", resource: "ROLE_IMAGE"},
	}
	for _, test := range tests {
		t.Run(test.permission, func(t *testing.T) {
			definition, present := Permission(test.permission)
			if !present || !contains(definition.ResourceKinds, test.resource) {
				t.Fatalf("permission %q does not cover %q: %#v", test.permission, test.resource, definition)
			}
		})
	}
	if _, present := Permission("run.cancel.any"); present {
		t.Fatal("broad run.cancel.any permission must not remain in the registry")
	}
	if _, present := Permission("artifact.manage"); present {
		t.Fatal("broad artifact.manage permission must not remain in the registry")
	}
}

// TestProjectViewCoversExactRoleImage proves that project.view includes a role image when its
// resolved instance belongs to the allowed project.
// TestProjectViewCoversExactRoleImage доказывает, что project.view охватывает ролевой образ, чей
// разрешённый экземпляр принадлежит допустимому проекту.
func TestProjectViewCoversExactRoleImage(t *testing.T) {
	t.Parallel()
	definition, present := Permission("project.view")
	if !present || !contains(definition.ResourceKinds, "ROLE_IMAGE") {
		t.Fatalf("project.view does not cover exact role images: %#v", definition)
	}
	subject := entity.AccessSubject{Kind: "USER", Ref: "usr_viewer"}
	binding := entity.AccessBinding{
		State: "ACTIVE", Subject: subject,
		RoleVersion: entity.AccessRoleVersion{PermissionKeys: []string{"project.view"}},
		Scope:       entity.AccessScope{Kind: "PROJECT", ProjectRef: "prj_allowed"},
	}
	target := entity.AccessScope{
		Kind: "RESOURCE_INSTANCE", ProjectRef: "prj_allowed",
		ResourceKind: "ROLE_IMAGE", ResourceRef: "imgrec_allowed",
	}
	if decision := Evaluate(subject, "project.view", target, "", []entity.AccessBinding{binding}, time.Now().UTC()); !decision.Allowed {
		t.Fatalf("project-scoped viewer cannot read an exact role image: %#v", decision)
	}
}

// TestValidateScopeRequiresProjectForProjectOwnedResourceInstance rejects an agent without a
// project and an organization integration incorrectly narrowed by a project locator.
// TestValidateScopeRequiresProjectForProjectOwnedResourceInstance отклоняет агента без проекта и
// организационную интеграцию с ошибочно указанным проектным адресатом.
func TestValidateScopeRequiresProjectForProjectOwnedResourceInstance(t *testing.T) {
	if err := ValidateScope(entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "AGENT", ResourceRef: "agt_a"}); err == nil {
		t.Fatal("project-owned agent scope without project was accepted")
	}
	if err := ValidateScope(entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: "prj_a", ResourceKind: "INTEGRATION", ResourceRef: "int_a"}); err == nil {
		t.Fatal("organization-owned integration scope with project was accepted")
	}
}

// TestEvaluateAppliesBoundedWindowAndOIDCGroup checks inherited and direct OIDC group bindings
// inside their time window and denial at the exclusive end instant.
// TestEvaluateAppliesBoundedWindowAndOIDCGroup проверяет унаследованную и прямую привязки OIDC
// группы внутри временного окна и отказ в исключённый момент его окончания.
func TestEvaluateAppliesBoundedWindowAndOIDCGroup(t *testing.T) {
	now := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC)
	from, until := now.Add(-time.Minute), now.Add(time.Minute)
	subject := entity.AccessSubject{Ref: "usr_alice", Kind: "USER", Active: true, OIDCGroupRefs: []string{"grp_operators"}}
	binding := entity.AccessBinding{
		Ref: "abnd_group", State: "ACTIVE", Subject: entity.AccessSubject{Ref: "grp_operators", Kind: "OIDC_GROUP", Active: true},
		RoleVersion: entity.AccessRoleVersion{PermissionKeys: []string{"agent.launch"}},
		Scope:       entity.AccessScope{Kind: "RESOURCE_KIND", ProjectRef: "prj_a", ResourceKind: "AGENT"},
		Conditions:  entity.AccessConditions{ValidFrom: &from, ValidUntil: &until},
	}
	target := entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: "prj_a", ResourceKind: "AGENT", ResourceRef: "agt_a"}
	if decision := Evaluate(subject, "agent.launch", target, "", []entity.AccessBinding{binding}, now); !decision.Allowed || decision.Explanation[0].Code != "OIDC_GROUP_BINDING" {
		t.Fatalf("active group binding was not applied: %#v", decision)
	}
	directGroup := entity.AccessSubject{Ref: "grp_operators", Kind: "OIDC_GROUP", Active: true}
	if decision := Evaluate(directGroup, "agent.launch", target, "", []entity.AccessBinding{binding}, now); !decision.Allowed || decision.Explanation[0].Code != "OIDC_GROUP_BINDING" {
		t.Fatalf("direct group access explanation did not apply its binding: %#v", decision)
	}
	if decision := Evaluate(subject, "agent.launch", target, "", []entity.AccessBinding{binding}, until); decision.Allowed {
		t.Fatalf("expired group binding was applied: %#v", decision)
	}
}

// TestValidateBindingRechecksPermissionRegistry rejects obsolete or scope-incompatible permissions
// on previously stored versions even when the remaining keys permit the target project.
// TestValidateBindingRechecksPermissionRegistry отклоняет устаревшие и несовместимые с областью права
// сохранённых версий даже при наличии других ключей, разрешающих целевой проект.
func TestValidateBindingRechecksPermissionRegistry(t *testing.T) {
	t.Parallel()
	input := command.AccessBindingInput{SubjectRef: "user", SubjectKind: "USER", RoleVersionRef: "version", Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: "project"}}
	role := entity.AccessRoleVersion{Name: "Project member", AllowedScopes: []string{"PROJECT"}, PermissionKeys: []string{"project.view"}}
	if err := ValidateBinding(input, role, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"artifact.manage", "run.cancel.any", "unknown", "organization.view", "project.view"} {
		role.PermissionKeys = []string{"project.view", key}
		if err := ValidateBinding(input, role, time.Now()); err == nil {
			t.Errorf("grant accepted %s", key)
		}
	}
}
