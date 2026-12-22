package command

const (
	// ApproveProviderRouteRegistration accepts only the verified plan explicitly selected by the actor.
	// ApproveProviderRouteRegistration принимает лишь проверенный план, явно выбранный пользователем.
	ApproveProviderRouteRegistration Kind = "APPROVE_PROVIDER_ROUTE_REGISTRATION"

	// DeclineProviderRouteRegistration closes the pending request with a non-sensitive reason code.
	// DeclineProviderRouteRegistration закрывает ожидающую заявку с безопасной причиной отказа.
	DeclineProviderRouteRegistration Kind = "DECLINE_PROVIDER_ROUTE_REGISTRATION"

	// SubmitProviderRouteRegistration stores a canonical proposal for an installation decision.
	// SubmitProviderRouteRegistration сохраняет каноническую заявку для решения об установке.
	SubmitProviderRouteRegistration Kind = "SUBMIT_PROVIDER_ROUTE_REGISTRATION"

	// CancelProviderRouteRegistration withdraws a pending proposal before the operator begins installation.
	// CancelProviderRouteRegistration отзывает ожидающую заявку до начала установки оператором.
	CancelProviderRouteRegistration Kind = "CANCEL_PROVIDER_ROUTE_REGISTRATION"
)

// ProviderRouteRegistrationInput identifies one proposal. On submission the service replaces Document
// with its canonical bytes; on cancellation it derives ExpectedVersion from the conditional mutation.
// ProviderRouteRegistrationInput задаёт точную заявку. При подаче сервис заменяет Document
// каноническими байтами. При отмене он получает ExpectedVersion из условной операции.
type ProviderRouteRegistrationInput struct {
	Ref             string
	Document        []byte
	ExpectedVersion int64
	PlanSHA256      string `json:",omitempty"`
	ReasonCode      string `json:",omitempty"`
}
