package modelcatalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/mailpolicy"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// registrationModel contains only the browser registration's model fields in wire order.
// registrationModel содержит только поля модели браузерной заявки в порядке передачи.
type registrationModel struct {
	ID                  string              `json:"id"`
	ContextWindowTokens int                 `json:"context_window_tokens"`
	MaximumOutputTokens int                 `json:"maximum_output_tokens"`
	ReasoningEffort     *registrationEffort `json:"reasoning_effort,omitempty"`
	ThinkingBudget      *int32              `json:"thinking_budget_tokens,omitempty"`
}

// registrationEffort fixes the serialized order independently of the installed configuration type.
// registrationEffort закрепляет порядок в JSON независимо от типа конфигурации установки.
type registrationEffort struct {
	AllowedEfforts []string `json:"allowed_efforts"`
	DefaultEffort  string   `json:"default_effort"`
}

// RegistrationSHA256 returns the compact browser registration fingerprint only for a valid installed
// public route expressible by that registration. It preserves model and effort order and neither
// hashes the installation metadata nor grants access to the route.
// RegistrationSHA256 возвращает отпечаток компактной браузерной заявки для действующего публичного
// маршрута, который она может описать. Функция сохраняет порядок моделей и степеней рассуждений,
// исключает метаданные установки из отпечатка и не выдаёт сетевой допуск.
func RegistrationSHA256(profile runtimecontract.ModelProviderConfiguration) string {
	if profile.Validate() != nil || profile.API == "" || profile.RouteKind == "" ||
		(profile.RouteKind == "DIRECT" && profile.RouteVersion != "") || !strings.HasPrefix(profile.BaseURL, "https://") {
		return ""
	}
	if _, err := runtimecontract.ParseRuntimeWebReadURL(profile.BaseURL); err != nil {
		return ""
	}
	addresses := make([]netip.Addr, 0, len(profile.AddressCIDRs))
	for _, literal := range profile.AddressCIDRs {
		prefix, err := netip.ParsePrefix(literal)
		if err != nil {
			return ""
		}
		addresses = append(addresses, prefix.Addr())
	}
	if mailpolicy.ValidateAddresses(addresses) != nil {
		return ""
	}

	models := make([]registrationModel, 0, len(profile.Models))
	for _, model := range profile.Models {
		if model.CachePolicy != nil || model.ContextPolicy != nil {
			return ""
		}
		projected := registrationModel{
			ID: model.ID, ContextWindowTokens: model.ContextWindowTokens,
			MaximumOutputTokens: model.MaximumOutputTokens, ThinkingBudget: model.ThinkingBudgetTokens,
		}
		if effort := model.ReasoningEffort; effort != nil {
			projected.ReasoningEffort = &registrationEffort{
				AllowedEfforts: effort.AllowedEfforts, DefaultEffort: effort.DefaultEffort,
			}
		}
		models = append(models, projected)
	}
	registration := struct {
		Schema       string              `json:"schema"`
		ProviderID   string              `json:"provider_id"`
		BaseURL      string              `json:"base_url"`
		API          string              `json:"api"`
		RouteKind    string              `json:"route_kind"`
		RouteVersion string              `json:"route_version,omitempty"`
		Models       []registrationModel `json:"models"`
	}{
		Schema: "kodex.model-provider-registration/v1", ProviderID: profile.ProviderID,
		BaseURL: profile.BaseURL, API: profile.API, RouteKind: profile.RouteKind,
		RouteVersion: profile.RouteVersion, Models: models,
	}
	var raw bytes.Buffer
	encoder := json.NewEncoder(&raw)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(registration); err != nil {
		return ""
	}
	sum := sha256.Sum256(bytes.TrimSuffix(raw.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:])
}
