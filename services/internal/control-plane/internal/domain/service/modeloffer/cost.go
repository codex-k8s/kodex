package modeloffer

import (
	"math/big"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// EstimateObservedTokens calculates the decimal subtotal for disjoint observed token buckets under one exact simple tariff.
// EstimateObservedTokens вычисляет десятичную сумму по отдельным измеренным категориям токенов на одном точном простом тарифе.
func EstimateObservedTokens(spec entity.ProviderModelOfferSpec, usage entity.TokenUsage) (string, bool) {
	if spec.PricingKind != "METERED" || !ValidSpec(spec) || !usage.Valid() || usage.Completeness == runtimecontract.UsageUnknown ||
		usage.TotalTokens <= 0 || usage.TotalTokens > 1_000_000_000_000 ||
		usage.InputTokens > usage.TotalTokens || usage.OutputTokens != usage.TotalTokens-usage.InputTokens ||
		usage.CachedInputTokens > usage.InputTokens || usage.CacheWriteInputTokens > usage.InputTokens-usage.CachedInputTokens ||
		usage.ReasoningOutputTokens > usage.OutputTokens {
		return "", false
	}
	counts := map[string]int64{
		"INPUT":       usage.InputTokens - usage.CachedInputTokens - usage.CacheWriteInputTokens,
		"OUTPUT":      usage.OutputTokens,
		"CACHE_READ":  usage.CachedInputTokens,
		"CACHE_WRITE": usage.CacheWriteInputTokens,
		"REASONING":   usage.ReasoningOutputTokens,
	}
	rates := make(map[string]*big.Rat, len(counts))
	for _, tariff := range spec.Tariffs {
		count, applicable := counts[tariff.Direction]
		if !applicable || tariff.Modality != "text" || tariff.Unit != "MILLION_TOKENS" {
			return "", false
		}
		if count == 0 && tariff.Direction != "INPUT" && tariff.Direction != "OUTPUT" {
			continue
		}
		if rates[tariff.Direction] != nil || tariff.TTL != "" || tariff.Cache == "EXPLICIT" {
			return "", false
		}
		value, ok := new(big.Rat).SetString(tariff.Amount)
		if !ok {
			return "", false
		}
		rates[tariff.Direction] = value
	}
	if rates["INPUT"] == nil || rates["OUTPUT"] == nil {
		return "", false
	}
	if rates["REASONING"] != nil {
		counts["OUTPUT"] -= counts["REASONING"]
	} else {
		// При отсутствии отдельной цены токены рассуждений уже находятся в измеренном выходе.
		counts["REASONING"] = 0
	}
	total := new(big.Rat)
	for direction, count := range counts {
		if count == 0 {
			continue
		}
		if rates[direction] == nil {
			return "", false
		}
		cost := new(big.Rat).Mul(rates[direction], big.NewRat(count, 1_000_000))
		total.Add(total, cost)
	}
	return strings.TrimRight(strings.TrimRight(total.FloatString(21), "0"), "."), true
}
