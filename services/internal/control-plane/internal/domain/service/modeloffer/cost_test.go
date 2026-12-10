package modeloffer

import (
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestModelOfferCostSeparatesOverlappingCounters proves exact decimal arithmetic and distinct unknown states.
// TestModelOfferCostSeparatesOverlappingCounters доказывает точную десятичную арифметику и отдельное неизвестное состояние.
func TestModelOfferCostSeparatesOverlappingCounters(t *testing.T) {
	spec := entity.ProviderModelOfferSpec{Title: "Fixture", PricingKind: "METERED", Currency: "USD", Tools: "UNKNOWN", StructuredOutput: "UNKNOWN", Streaming: "UNKNOWN",
		Tariffs: []entity.ModelDiscoveryTariff{
			{Direction: "INPUT", Modality: "text", Unit: "MILLION_TOKENS", Amount: "2"},
			{Direction: "OUTPUT", Modality: "text", Unit: "MILLION_TOKENS", Amount: "8"},
			{Direction: "CACHE_READ", Modality: "text", Unit: "MILLION_TOKENS", Amount: "0.4", Cache: "DEFAULT"},
			{Direction: "CACHE_WRITE", Modality: "text", Unit: "MILLION_TOKENS", Amount: "3", Cache: "DEFAULT"},
			{Direction: "REASONING", Modality: "text", Unit: "MILLION_TOKENS", Amount: "10"},
		}}
	usage := entity.TokenUsage{Completeness: runtimecontract.UsagePartial, TotalTokens: 120, InputTokens: 100, OutputTokens: 20, CachedInputTokens: 30, CacheWriteInputTokens: 20, ReasoningOutputTokens: 5}
	if amount, ok := EstimateObservedTokens(spec, usage); !ok || amount != "0.000342" {
		t.Fatalf("expected disjoint observed token estimate, amount=%s known=%t", amount, ok)
	}
	t.Run("unknown counters", func(t *testing.T) {
		unavailable := usage
		unavailable.Completeness = runtimecontract.UsageUnknown
		if _, ok := EstimateObservedTokens(spec, unavailable); ok {
			t.Fatal("an absent observation became an estimate")
		}
	})
	t.Run("cache overlap", func(t *testing.T) {
		overlap := usage
		overlap.CacheWriteInputTokens = 80
		if _, ok := EstimateObservedTokens(spec, overlap); ok {
			t.Fatal("an overlapping cache observation became an estimate")
		}
	})
	t.Run("unknown TTL", func(t *testing.T) {
		spec.Tariffs[3].TTL = "1h"
		if _, ok := EstimateObservedTokens(spec, usage); ok {
			t.Fatal("a cache write without observed TTL was priced")
		}
		spec.Tariffs[3].TTL = ""
	})
	t.Run("explicit zero", func(t *testing.T) {
		for i := range spec.Tariffs {
			spec.Tariffs[i].Amount = "0"
		}
		if amount, ok := EstimateObservedTokens(spec, usage); amount != "0" || !ok {
			t.Fatalf("explicit zero was lost, amount=%s known=%t", amount, ok)
		}
	})
}
