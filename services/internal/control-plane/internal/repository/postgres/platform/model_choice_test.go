package platform

import (
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestModelChoiceAfterPolicyExtension verifies that adding models to an existing account keeps
// an earlier single-route session on the primary model and never silently replaces a revoked choice.
// TestModelChoiceAfterPolicyExtension проверяет, что после добавления моделей того же подключения
// сессия с одним прежним маршрутом остаётся на основной модели, а отзыв выбора не вызывает замену.
func TestModelChoiceAfterPolicyExtension(t *testing.T) {
	primary := entity.ProviderAccountCandidate{AccountRef: "shared", Weight: 1, SelectionMode: "BOTH"}
	extra := entity.ProviderAccountCandidate{AccountRef: "shared", Weight: 1, SelectionMode: "BOTH", RuntimeProfileRef: "profile-2", Model: "m2", ProviderDefinitionKey: "provider"}
	config := entity.AgentRuntimeConfiguration{Provider: "provider", Model: "m1", RuntimeProfileRef: "profile-1", ProviderPolicy: entity.ProviderAccountPolicyVersion{Mode: "FIXED", AccountCandidates: []entity.ProviderAccountCandidate{primary, extra}}}
	binding := sessionCatalogBinding{Provider: "provider"}
	got, retained, err := resolveSessionModelCatalogCandidate(primary.AccountRef, config, binding)
	if err != nil || got != primary || retained != nil {
		t.Fatalf("new route displaced primary: %v", err)
	}
	binding.OriginalModel = extra.Model
	binding.OriginalProfile = extra.RuntimeProfileRef
	binding.UserSelected = true
	got, _, err = resolveSessionModelCatalogCandidate(primary.AccountRef, config, binding)
	if err != nil || got != extra {
		t.Fatalf("explicit switch lost: %v", err)
	}
	config.ProviderPolicy.AccountCandidates[1].SelectionMode = ""
	if _, _, err := resolveSessionModelCatalogCandidate(primary.AccountRef, config, binding); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("revoked choice still usable: %v", err)
	}
}

// TestModelChoicePolicyShape rejects manual primaries, unknown modes and repeated targets.
// TestModelChoicePolicyShape отклоняет ручную основную модель, неизвестные режимы и повторные цели.
func TestModelChoicePolicyShape(t *testing.T) {
	primary := entity.ProviderAccountCandidate{AccountRef: "pacc_modelchoice", Weight: 1, SelectionMode: "BOTH"}
	extra := entity.ProviderAccountCandidate{AccountRef: primary.AccountRef, Weight: 1, RuntimeProfileRef: "profile-2", Model: "m2", SelectionMode: manualModelChoice}
	if !validProviderPolicy("FIXED", []entity.ProviderAccountCandidate{primary, extra}) {
		t.Fatal("manual model of primary account rejected")
	}
	if validProviderPolicy("FIXED", []entity.ProviderAccountCandidate{primary, extra, extra}) || validProviderPolicy("WEIGHTED", []entity.ProviderAccountCandidate{primary}) {
		t.Fatal("invalid manual policy accepted")
	}
	for _, mode := range []string{"MANUAL", "UNKNOWN"} {
		primary.SelectionMode = mode
		if validProviderPolicy("FIXED", []entity.ProviderAccountCandidate{primary}) {
			t.Fatalf("primary accepted: %s", mode)
		}
	}
}
