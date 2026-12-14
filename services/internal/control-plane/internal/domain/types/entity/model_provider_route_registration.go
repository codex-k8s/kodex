package entity

import "time"

// ProviderRouteRegistration is the organization-visible receipt for a request to install a route.
// Published indicates an installation observation. Account creation still checks the active descriptor.
// ProviderRouteRegistration — квитанция заявки на установку маршрута, доступная внутри организации.
// Published обозначает наблюдение установки. Создание аккаунта проверяет действующий дескриптор.
type ProviderRouteRegistration struct {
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
