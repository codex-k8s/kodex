package entity

import "time"

// ProviderRouteRegistration is the organization-visible receipt for a request to install a route.
// Published indicates an installation observation. Account creation still checks the active descriptor.
// ProviderRouteRegistration — квитанция заявки на установку маршрута, доступная внутри организации.
// Published обозначает наблюдение установки. Создание аккаунта проверяет действующий дескриптор.
type ProviderRouteRegistration struct {
	Review             *ProviderRouteReview `json:",omitempty"`
	Ref                string
	ProviderID         string
	DefinitionKey      string
	RegistrationSHA256 string
	State              string
	Version            int64
	ProblemCode        string
	SubmittedAt        time.Time
	UpdatedAt          time.Time
}

// ProviderRouteReview contains only display fields derived from the submitted document and operator evidence.
// ProviderRouteReview содержит только отображаемые поля из заявки и свидетельства установщика.
type ProviderRouteReview struct {
	Step       string
	BaseURL    string
	Protocol   string
	ModelIDs   []string
	Addresses  []string
	PlanSHA256 string
	ExpiresAt  *time.Time
	ReasonCode string
}

// ProviderRoutePage binds the current decision capability to a single list read, even for an empty organization.
// ProviderRoutePage возвращает право решения в одном чтении со списком, в том числе для пустой организации.
type ProviderRoutePage struct {
	Items     []ProviderRouteRegistration
	CanDecide bool
}
