package modelcatalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/mailpolicy"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

const (
	// registrationSchema identifies the one request format shared by the browser and the installer.
	// registrationSchema обозначает единый формат заявки для браузера и установщика.
	registrationSchema = "kodex.model-provider-registration/v1"

	// maximumRegistrationBytes matches the installation parser's input budget before typed decoding.
	// maximumRegistrationBytes соответствует пределу установщика до типизированного разбора.
	maximumRegistrationBytes = 65_536
)

// ErrInvalidRegistration reports an invalid unprivileged payload without disclosing its details.
// ErrInvalidRegistration обозначает недопустимое содержимое заявки без раскрытия его подробностей.
var ErrInvalidRegistration = errors.New("model provider registration is invalid")

// Registration carries only fields the application user may propose. It cannot designate an
// installation, pick credentials and resolved addresses, or publish a catalog revision.
// Registration содержит только поля, которые пользователь вправе предложить. Заявка не назначает
// установку, реквизиты и разрешённые адреса и не публикует редакцию каталога.
type Registration struct {
	Schema       string              `json:"schema"`
	ProviderID   string              `json:"provider_id"`
	BaseURL      string              `json:"base_url"`
	API          string              `json:"api"`
	RouteKind    string              `json:"route_kind"`
	RouteVersion *string             `json:"route_version,omitempty"`
	ProbeMode    string              `json:"probe_mode,omitempty"`
	Models       []registrationModel `json:"models"`
}

// registrationModel carries the editable limits for a proposed model in the browser's field order.
// registrationModel содержит редактируемые пределы заявленной модели в порядке полей браузера.
type registrationModel struct {
	ID                  string                                      `json:"id"`
	ContextWindowTokens int                                         `json:"context_window_tokens"`
	MaximumOutputTokens int                                         `json:"maximum_output_tokens"`
	ImageInput          bool                                        `json:"image_input,omitempty"`
	ReasoningEffort     *runtimecontract.ModelReasoningEffortPolicy `json:"reasoning_effort,omitempty"`
	ThinkingBudget      *int32                                      `json:"thinking_budget_tokens,omitempty"`
}

// DecodeRegistration validates a bounded, exact request before it may be stored for an installation
// decision. Shape validation rejects aliases, nulls and any operator-owned fields.
// DecodeRegistration проверяет ограниченную заявку перед сохранением для решения об установке.
// Проверка формы отклоняет неоднозначные ключи, null и поля, принадлежащие оператору.
func DecodeRegistration(raw []byte) (Registration, error) {
	var registration Registration
	if len(raw) > maximumRegistrationBytes || internalrpcauth.DecodeExactJSON(raw, &registration) != nil ||
		registration.validate() != nil {
		return Registration{}, ErrInvalidRegistration
	}
	return registration, nil
}

// Canonical encodes a validated registration in the same compact form used to bind the approved
// request to the loaded route. Its fingerprint excludes the installer-selected address pins.
// Canonical кодирует проверенную заявку в компактной форме для привязки решения к загруженному
// маршруту. Отпечаток не включает адреса, назначаемые установщиком.
func (registration Registration) Canonical() ([]byte, string, error) {
	if err := registration.validate(); err != nil {
		return nil, "", err
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(registration); err != nil {
		return nil, "", ErrInvalidRegistration
	}
	raw := bytes.TrimSuffix(encoded.Bytes(), []byte("\n"))
	if len(raw) > maximumRegistrationBytes {
		return nil, "", ErrInvalidRegistration
	}
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), nil
}

// validate shares URL, protocol and model rules with installed descriptors while leaving DNS,
// TLS and effective installation authorization to the operator.
// validate использует правила адреса, протокола и модели установленного дескриптора. Проверку DNS,
// TLS и фактического разрешения на установку выполняет оператор.
func (registration Registration) validate() error {
	if registration.Schema != registrationSchema || registration.Models == nil ||
		(registration.RouteKind == "DIRECT") != (registration.RouteVersion == nil) {
		return ErrInvalidRegistration
	}
	config := runtimecontract.ModelProviderConfiguration{
		ProviderID: registration.ProviderID, BaseURL: registration.BaseURL,
		API: registration.API, RouteKind: registration.RouteKind, ProbeMode: registration.ProbeMode,
		Models: make([]runtimecontract.ModelProviderModel, 0, len(registration.Models)),
	}
	if registration.RouteVersion != nil {
		config.RouteVersion = *registration.RouteVersion
	}
	for _, model := range registration.Models {
		config.Models = append(config.Models, runtimecontract.ModelProviderModel{
			ID: model.ID, ContextWindowTokens: model.ContextWindowTokens, MaximumOutputTokens: model.MaximumOutputTokens,
			ReasoningEffort: model.ReasoningEffort, ThinkingBudgetTokens: model.ThinkingBudget, ImageInput: model.ImageInput,
		})
	}
	if config.ValidateRegistrationFields() != nil {
		return ErrInvalidRegistration
	}
	return nil
}

// RegistrationSHA256 returns the compact browser registration fingerprint only for a valid installed
// route expressible by that registration. Address pins and installation metadata are
// validated independently of this fingerprint.
// RegistrationSHA256 возвращает отпечаток компактной браузерной заявки для действующего
// маршрута, который она может описать. Адреса и метаданные установки проверяются отдельно от отпечатка.
func RegistrationSHA256(profile runtimecontract.ModelProviderConfiguration) string {
	if profile.Validate() != nil {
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
	if !runtimecontract.IsLocalModelProviderURL(profile.BaseURL) && mailpolicy.ValidateAddresses(addresses) != nil {
		return ""
	}

	registration := Registration{
		Schema: registrationSchema, ProviderID: profile.ProviderID,
		BaseURL: profile.BaseURL, API: profile.API, RouteKind: profile.RouteKind, ProbeMode: profile.ProbeMode,
		Models: make([]registrationModel, 0, len(profile.Models)),
	}
	if profile.RouteVersion != "" {
		registration.RouteVersion = &profile.RouteVersion
	}
	for _, model := range profile.Models {
		if model.CachePolicy != nil || model.ContextPolicy != nil {
			return ""
		}
		registration.Models = append(registration.Models, registrationModel{
			ID: model.ID, ContextWindowTokens: model.ContextWindowTokens, MaximumOutputTokens: model.MaximumOutputTokens,
			ReasoningEffort: model.ReasoningEffort, ThinkingBudget: model.ThinkingBudgetTokens, ImageInput: model.ImageInput,
		})
	}
	_, digest, err := registration.Canonical()
	if err != nil {
		return ""
	}
	return digest
}
