package integrationpackage

import (
	"encoding/json"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/managedkubernetes"
)

// errApprovalPolicy is the safe refusal for a selected policy or invocation that exceeds package authority.
// errApprovalPolicy — безопасный отказ выбранной политике или вызову, выходящим за полномочия пакета.
var errApprovalPolicy = errors.New("integration approval policy is not allowed")

// AllowsApprovalPolicy checks the exact selected policy against the capability's closed allowed set.
// AllowsApprovalPolicy проверяет точную выбранную политику по закрытому списку разрешений возможности.
func (capability Capability) AllowsApprovalPolicy(selected string) bool {
	if !validApprovalPolicy(selected) {
		return false
	}
	for _, allowed := range capability.AllowedApprovalPolicies {
		if allowed == selected {
			return true
		}
	}
	return false
}

// AllowsApprovalPolicyAtLeast intersects a grant's selected policy and the exact package choices with an optional connection-level minimum.
// AllowsApprovalPolicyAtLeast проверяет политику разрешения по вариантам точного пакета и необязательному минимуму подключения.
func (capability Capability) AllowsApprovalPolicyAtLeast(selected, minimum string) bool {
	if !capability.AllowsApprovalPolicy(selected) {
		return false
	}
	if minimum == "" {
		return true
	}
	return capability.AllowsApprovalPolicy(minimum) && approvalPolicyStrength(selected) >= approvalPolicyStrength(minimum)
}

// approvalPolicyStrength orders existing admitted choices by how much consent a grant requires.
// approvalPolicyStrength упорядочивает существующие допустимые режимы по объёму требуемого согласия.
func approvalPolicyStrength(policy string) int {
	switch ApprovalPolicy(policy) {
	case ApprovalNone:
		return 0
	case ApprovalHumanScoped:
		return 1
	case ApprovalHumanEachEffect:
		return 2
	default:
		return -1
	}
}

// CollaborativeWrite recognizes only listed GitHub write operations from the exact managed adapter and repository scope.
// CollaborativeWrite признаёт только перечисленные операции записи GitHub с точным управляемым адаптером и областью репозитория.
func (definition Package) CollaborativeWrite(capability Capability) bool {
	if definition.Metadata.Key != "github" || definition.Spec.Adapter != string(AdapterGitHub) ||
		definition.Spec.AdapterOwner != string(OwnerIntegrationGateway) || definition.Spec.ExecutionRoute != string(RouteManagedMCP) ||
		capability.ResourceScope.Kind != "GITHUB_REPOSITORY" || capability.Risk != string(RiskWrite) ||
		capability.Key != capability.Operation {
		return false
	}
	switch capability.Operation {
	case "github.issue.create", "github.issue.update", "github.issue.comment.create", "github.issue.comment.update",
		"github.pull_request.create", "github.pull_request.update", "github.pull_request.review.create",
		"github.pull_request.comment.create", "github.pull_request.comment.update", "github.pull_request.ready",
		"github.repository.content.create", "github.repository.content.update":
		return true
	default:
		return false
	}
}

// ValidateInvocationApprovalPolicy rejects selections outside the exact versioned contract; legacy GitHub reviews retain their COMMENT-only autonomous profile.
// ValidateInvocationApprovalPolicy отклоняет выбор вне точного versioned contract; legacy GitHub reviews сохраняют автономный профиль только COMMENT.
func (definition Package) ValidateInvocationApprovalPolicy(capability Capability, selected string, canonicalInput []byte) error {
	if !capability.AllowsApprovalPolicy(selected) {
		return errApprovalPolicy
	}
	if definition.Spec.Adapter == string(AdapterKubernetes) {
		input, _, err := managedkubernetes.DecodeOperationInput(capability.Operation, canonicalInput)
		if validateKubernetesDefinition(definition) != nil || err != nil || managedkubernetes.ValidateInvocationApprovalPolicy(input, capability.Risk, selected) != nil {
			return errApprovalPolicy
		}
	}
	if selected == string(ApprovalNone) && capability.Operation == "github.pull_request.review.create" && capability.ApprovalScope == nil {
		var input struct {
			Event string `json:"event"`
		}
		if !definition.CollaborativeWrite(capability) || json.Unmarshal(canonicalInput, &input) != nil || input.Event != "COMMENT" {
			return errApprovalPolicy
		}
	}
	return nil
}

// validCapabilityApprovalPolicies preserves legacy restrictions while an explicit typed scope contract permits owner-configured policies independently of risk.
// validCapabilityApprovalPolicies сохраняет legacy restrictions; явный typed scope contract допускает owner-configured policies независимо от риска.
// Metadata alone grants no invocation authority: exact shipped/managed revision checks, selected grant policy and native permits remain mandatory.
// Metadata сами не разрешают вызов: обязательны exact shipped/managed revision checks, выбранная grant policy и native permits.
func validCapabilityApprovalPolicies(definition *Package, capability Capability) bool {
	if !validApprovalPolicy(capability.ApprovalPolicy) || len(capability.AllowedApprovalPolicies) < 1 ||
		len(capability.AllowedApprovalPolicies) > 3 || !capability.AllowsApprovalPolicy(capability.ApprovalPolicy) {
		return false
	}
	seen := map[string]bool{}
	for _, policy := range capability.AllowedApprovalPolicies {
		if !validApprovalPolicy(policy) || seen[policy] {
			return false
		}
		seen[policy] = true
		if capability.ApprovalScope != nil {
			continue
		}
		if capability.Risk == string(RiskRead) && policy != string(ApprovalNone) {
			return false
		}
		if capability.Risk != string(RiskRead) && policy == string(ApprovalNone) &&
			!emailMailboxApproval(definition, capability) && !definition.CollaborativeWrite(capability) {
			return false
		}
		if policy == string(ApprovalHumanScoped) && definition.Spec.Adapter != string(AdapterOpenAPIMCP) &&
			!definition.CollaborativeWrite(capability) && !telegramSubscriptionApproval(definition, capability) {
			return false
		}
	}
	if definition.Spec.Adapter == string(AdapterContext7) {
		return capability.Risk == string(RiskRead) && capability.ApprovalPolicy == string(ApprovalNone) &&
			(capability.Operation == "context7.library.resolve" || capability.Operation == "context7.docs.query")
	}
	return true
}

// telegramSubscriptionApproval confines project subscription consent to the fixed system-only Telegram notification operation; it never enables generic agent grants.
// telegramSubscriptionApproval ограничивает согласие проектной подписки фиксированной системной операцией Telegram; generic agent grants не разрешаются.
func telegramSubscriptionApproval(definition *Package, capability Capability) bool {
	return definition.Metadata.Key == "telegram" && definition.Spec.Adapter == string(AdapterTelegram) &&
		capability.Operation == "telegram.notifications" && capability.Risk == string(RiskWrite) &&
		capability.ApprovalPolicy == string(ApprovalHumanScoped) && len(capability.AllowedApprovalPolicies) == 1 &&
		capability.AllowedApprovalPolicies[0] == string(ApprovalHumanScoped)
}

// narrowApprovalPolicies accepts only a nonempty duplicate-free subset of an existing approved policy set.
// narrowApprovalPolicies принимает только непустое множество без дублей внутри ранее утверждённого набора политик.
func narrowApprovalPolicies(candidate, baseline []string) bool {
	allowed := map[string]bool{}
	for _, policy := range baseline {
		allowed[policy] = true
	}
	seen := map[string]bool{}
	for _, policy := range candidate {
		if !allowed[policy] || seen[policy] {
			return false
		}
		seen[policy] = true
	}
	return len(candidate) > 0
}
