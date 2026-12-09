package opencode

import "github.com/codex-k8s/kodex/libs/go/runtimecontract"

// TurnResult contains bounded output and normalized measurements; it is not a checkpoint or owner receipt.
// TurnResult содержит ограниченный ответ и нормализованные измерения, но не checkpoint или owner receipt.
type TurnResult struct {
	FinalText string
	Usage     runtimecontract.TokenUsage
}

// nativeTokens follows upstream's normalized counters: uncached input excludes cache reads/writes,
// and visible output excludes reasoning. This is accounting, not proof of physical cache reuse.
// nativeTokens соответствует нормализованным counters upstream: input исключает cache read/write,
// visible output исключает reasoning. Это accounting, не доказательство физического cache reuse.
type nativeTokens struct {
	Input, Output, Reasoning int64
	Cache                    struct{ Read, Write int64 } `json:"cache"`
}

// usage validates every upstream counter before combining the known disjoint normalized categories.
// usage проверяет каждый upstream counter до сложения известных непересекающихся категорий.
func (tokens nativeTokens) usage() (runtimecontract.TokenUsage, error) {
	for _, value := range []int64{tokens.Input, tokens.Output, tokens.Reasoning, tokens.Cache.Read, tokens.Cache.Write} {
		if value < 0 || value > 1_000_000_000_000 {
			return runtimecontract.TokenUsage{}, ErrProtocol
		}
	}
	usage := runtimecontract.TokenUsage{InputTokens: tokens.Input + tokens.Cache.Read + tokens.Cache.Write, OutputTokens: tokens.Output + tokens.Reasoning, ReasoningOutputTokens: tokens.Reasoning, CachedInputTokens: tokens.Cache.Read, CacheWriteInputTokens: tokens.Cache.Write}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	if usage.Validate() != nil {
		return runtimecontract.TokenUsage{}, ErrProtocol
	}
	return usage, nil
}
