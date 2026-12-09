package entity

import "time"

// ProviderModelOfferSpec is editable metadata and never widens provider route or runtime authorization.
// ProviderModelOfferSpec описывает редактируемые свойства и не расширяет допуск маршрута или исполнения.
type ProviderModelOfferSpec struct {
	Title              string                 `json:"title"`
	Family             string                 `json:"family"`
	ContextTokens      *int64                 `json:"context_tokens,omitempty"`
	InputTokens        *int64                 `json:"input_tokens,omitempty"`
	OutputTokens       *int64                 `json:"output_tokens,omitempty"`
	InputModalities    []string               `json:"input_modalities"`
	OutputModalities   []string               `json:"output_modalities"`
	Tools              string                 `json:"tools"`
	StructuredOutput   string                 `json:"structured_output"`
	Streaming          string                 `json:"streaming"`
	ReasoningEfforts   []string               `json:"reasoning_efforts"`
	ReasoningBudgetMin *int64                 `json:"reasoning_budget_min,omitempty"`
	ReasoningBudgetMax *int64                 `json:"reasoning_budget_max,omitempty"`
	PricingKind        string                 `json:"pricing_kind"`
	Currency           string                 `json:"currency"`
	Tariffs            []ModelDiscoveryTariff `json:"tariffs"`
}

// ProviderModelOffer locates one immutable revision of a model and plan under one exact account.
// ProviderModelOffer обозначает неизменяемую редакцию модели и плана для точного аккаунта.
type ProviderModelOffer struct {
	Ref, AccountRef, DefinitionKey, ModelID, Plan string
	Version                                       int32
	Archived                                      bool
	Spec                                          ProviderModelOfferSpec
	CatalogProviderID, CatalogDigest              string
	CreatedAt                                     time.Time
}

// ProviderModelOfferPage projects the current revisions and the account-specific write decision.
// ProviderModelOfferPage возвращает текущие редакции и решение о записи в конкретный аккаунт.
type ProviderModelOfferPage struct {
	Items   []ProviderModelOffer
	CanEdit bool
}

// ProviderModelOfferCreate supplies a model, plan and optional exact imported source; the owner assigns the account and ref.
// ProviderModelOfferCreate задаёт модель, план и необязательный точный источник импорта. Аккаунт и ref назначает владелец.
type ProviderModelOfferCreate struct {
	ModelID, Plan, CatalogProviderID, CatalogDigest string
	Spec                                            ProviderModelOfferSpec
}
