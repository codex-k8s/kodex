package integrationpackage

import "testing"

// TestConnectionMinimumApprovalPolicy covers all relative strengths and checks that a connection cannot expand its package's choices.
// TestConnectionMinimumApprovalPolicy проверяет все уровни согласования и запрет расширять варианты пакета настройкой подключения.
func TestConnectionMinimumApprovalPolicy(t *testing.T) {
	policies := []string{string(ApprovalNone), string(ApprovalHumanScoped), string(ApprovalHumanEachEffect)}
	capability := Capability{AllowedApprovalPolicies: policies}
	for minimumIndex, minimum := range policies {
		for selectedIndex, selected := range policies {
			if got, want := capability.AllowsApprovalPolicyAtLeast(selected, minimum), selectedIndex >= minimumIndex; got != want {
				t.Errorf("selected %s, minimum %s: got %t, want %t", selected, minimum, got, want)
			}
			if !capability.AllowsApprovalPolicyAtLeast(selected, "") {
				t.Errorf("inherited rule rejected declared choice %s", selected)
			}
		}
	}
	capability.AllowedApprovalPolicies = policies[1:]
	if capability.AllowsApprovalPolicyAtLeast(string(ApprovalNone), "") ||
		capability.AllowsApprovalPolicyAtLeast(string(ApprovalHumanEachEffect), string(ApprovalNone)) ||
		capability.AllowsApprovalPolicyAtLeast(string(ApprovalHumanEachEffect), "UNKNOWN") ||
		capability.AllowsApprovalPolicyAtLeast("UNKNOWN", string(ApprovalHumanScoped)) {
		t.Fatal("unrecognized or undeclared choice changed package authority")
	}
}

// TestConfigurableApprovalPoliciesSeparateRiskFromConsent checks all declared choices without weakening legacy profiles or accepting an undeclared policy.
// TestConfigurableApprovalPoliciesSeparateRiskFromConsent проверяет объявленные варианты без ослабления legacy profiles и без допуска необъявленной policy.
func TestConfigurableApprovalPoliciesSeparateRiskFromConsent(t *testing.T) {
	definition := Package{Spec: Spec{Adapter: string(AdapterGitLab)}}
	for _, risk := range []Risk{RiskRead, RiskWrite, RiskSensitive, RiskDestructive} {
		for _, selected := range []ApprovalPolicy{ApprovalNone, ApprovalHumanEachEffect, ApprovalHumanScoped} {
			capability := Capability{Risk: string(risk), ApprovalPolicy: string(selected),
				AllowedApprovalPolicies: []string{"NONE", "HUMAN_EACH_EFFECT", "HUMAN_SCOPED"},
				ApprovalScope:           &ApprovalScopeContract{Name: "repository", RequiredInputPaths: []string{}},
			}
			if !validCapabilityApprovalPolicies(&definition, capability) || definition.ValidateInvocationApprovalPolicy(capability, string(selected), []byte(`{}`)) != nil {
				t.Fatalf("explicit configurable policy refused: %s/%s", risk, selected)
			}
			capability.AllowedApprovalPolicies = []string{"HUMAN_EACH_EFFECT"}
			if definition.ValidateInvocationApprovalPolicy(capability, "NONE", []byte(`{}`)) == nil || definition.ValidateInvocationApprovalPolicy(capability, "UNKNOWN", []byte(`{}`)) == nil {
				t.Fatal("scope metadata granted a policy missing from the declared set")
			}
		}
	}
	legacy := Capability{Risk: "READ", ApprovalPolicy: "NONE", AllowedApprovalPolicies: []string{"NONE", "HUMAN_EACH_EFFECT"}}
	if validCapabilityApprovalPolicies(&definition, legacy) {
		t.Fatal("legacy READ inherited new human policy authority")
	}
	legacy.Risk = "WRITE"
	if validCapabilityApprovalPolicies(&definition, legacy) {
		t.Fatal("legacy WRITE inherited autonomous authority")
	}
}

// TestConfigurableApprovalPoliciesRejectMalformedSets requires a declared default and bounded unique known choices even in the explicit new profile.
// TestConfigurableApprovalPoliciesRejectMalformedSets требует объявленный default и ограниченный набор уникальных известных вариантов даже в новом профиле.
func TestConfigurableApprovalPoliciesRejectMalformedSets(t *testing.T) {
	definition := Package{Spec: Spec{Adapter: string(AdapterGitLab)}}
	for _, allowed := range [][]string{nil, {}, {"UNKNOWN"}, {"NONE", "NONE"}, {"HUMAN_SCOPED"}, {"NONE", "HUMAN_EACH_EFFECT", "HUMAN_SCOPED", "NONE"}} {
		capability := Capability{Risk: "WRITE", ApprovalPolicy: "NONE", AllowedApprovalPolicies: allowed,
			ApprovalScope: &ApprovalScopeContract{Name: "repository", RequiredInputPaths: []string{}},
		}
		if validCapabilityApprovalPolicies(&definition, capability) {
			t.Fatal("invalid configurable approval policy set admitted")
		}
	}
}
