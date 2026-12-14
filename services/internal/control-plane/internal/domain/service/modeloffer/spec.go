package modeloffer

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

var (
	// planKey bounds one account's stable tariff plan name.
	// planKey ограничивает устойчивое название тарифного плана аккаунта.
	planKey = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	// currencyCode requires an explicit ISO-style currency code for priced plans.
	// currencyCode требует явный код валюты формата ISO для платных планов.
	currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)
	// amount accepts canonical non-negative decimals, including a real explicit zero.
	// amount принимает канонические неотрицательные десятичные значения, включая явный ноль.
	amount = regexp.MustCompile(`^(0|[1-9][0-9]{0,13})(\.[0-9]{1,15})?$`)
	// cacheDuration limits the accepted cache-write term to a compact unit and positive quantity.
	// cacheDuration ограничивает срок записи кеша компактной единицей и положительным числом.
	cacheDuration = regexp.MustCompile(`^[1-9][0-9]{0,7}[smhd]$`)
)

// ValidIdentity checks a bounded model ID and plan identity without interpreting either as a runtime grant.
// ValidIdentity проверяет ограниченные ID модели и плана без предоставления права исполнения.
func ValidIdentity(modelID, plan string) bool {
	return modelID != "" && validText(modelID, 256) && planKey.MatchString(plan)
}

// ValidSpec checks comparable limits, tri-state capabilities and nonoverlapping exact price terms.
// ValidSpec проверяет согласованность лимитов, три состояния возможностей и уникальные точные ставки.
func ValidSpec(spec entity.ProviderModelOfferSpec) bool {
	if spec.Title == "" || !validText(spec.Title, 160) || !validText(spec.Family, 128) ||
		!validNames(spec.InputModalities, 64) || !validNames(spec.OutputModalities, 64) || !validNames(spec.ReasoningEfforts, 32) || len(spec.Tariffs) > 64 {
		return false
	}
	states := []string{"SUPPORTED", "UNSUPPORTED", "UNKNOWN"}
	for _, state := range []string{spec.Tools, spec.StructuredOutput, spec.Streaming} {
		if !slices.Contains(states, state) {
			return false
		}
	}
	for _, limit := range []*int64{spec.ContextTokens, spec.InputTokens, spec.OutputTokens, spec.ReasoningBudgetMin, spec.ReasoningBudgetMax} {
		if limit != nil && (*limit < 0 || *limit > 1000000000000) {
			return false
		}
	}
	if exceeds(spec.InputTokens, spec.ContextTokens) || exceeds(spec.OutputTokens, spec.ContextTokens) || exceeds(spec.ReasoningBudgetMin, spec.ReasoningBudgetMax) {
		return false
	}
	switch spec.PricingKind {
	case "UNKNOWN", "SUBSCRIPTION":
		return spec.Currency == "" && len(spec.Tariffs) == 0
	case "METERED", "CONDITIONAL":
		return currencyCode.MatchString(spec.Currency) && len(spec.Tariffs) > 0 && validTariffs(spec.Tariffs)
	default:
		return false
	}
}

// exceeds compares two explicit limits; missing measurements do not impose an implicit zero.
// exceeds сравнивает два явных лимита. Отсутствие значения не накладывает нулевую границу.
func exceeds(left, right *int64) bool {
	return left != nil && right != nil && *left > *right
}

// validText excludes leading/trailing whitespace and control characters from normalized offer fields.
// validText исключает пробелы по краям и управляющие символы из нормализованных полей.
func validText(value string, maximum int) bool {
	return len(value) <= maximum && utf8.ValidString(value) && strings.TrimSpace(value) == value && strings.IndexFunc(value, unicode.IsControl) < 0
}

// validNames limits repeated fields and preserves distinct normalized values.
// validNames ограничивает повторяющиеся поля и сохраняет разные нормализованные значения.
func validNames(values []string, maximum int) bool {
	if len(values) > 16 {
		return false
	}
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if value == "" || !validText(value, maximum) || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

// validTariffs rejects ambiguous duplicate prices and fields that do not apply to their charge direction.
// validTariffs отклоняет неоднозначные дубли ставок и поля, неприменимые к виду начисления.
func validTariffs(terms []entity.ModelDiscoveryTariff) bool {
	seen := make(map[[5]string]bool, len(terms))
	for _, term := range terms {
		key := [5]string{term.Direction, term.Modality, term.Unit, term.Cache, term.TTL}
		if seen[key] || !amount.MatchString(term.Amount) ||
			!slices.Contains([]string{"INPUT", "OUTPUT", "CACHE_READ", "CACHE_WRITE", "CACHE_STORAGE", "REASONING", "REQUEST"}, term.Direction) ||
			!slices.Contains([]string{"text", "image", "audio", "video", "web_search"}, term.Modality) ||
			!slices.Contains([]string{"MILLION_TOKENS", "MILLION_CHARACTERS", "IMAGE", "MEGAPIXEL", "SECOND", "MINUTE", "THOUSAND_REQUESTS"}, term.Unit) ||
			!slices.Contains([]string{"", "DEFAULT", "EXPLICIT"}, term.Cache) {
			return false
		}
		if strings.HasPrefix(term.Direction, "CACHE_") != (term.Cache != "") || term.TTL != "" && (term.Direction != "CACHE_WRITE" || !cacheDuration.MatchString(term.TTL)) {
			return false
		}
		seen[key] = true
	}
	return true
}
