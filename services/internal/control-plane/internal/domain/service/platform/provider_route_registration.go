package platform

import (
	"context"
	"regexp"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/modelcatalog"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// providerRouteRegistrationRef bounds the public registration locator before owner resolution.
// providerRouteRegistrationRef ограничивает публичную ссылку заявки до разрешения владельца.
var providerRouteRegistrationRef = regexp.MustCompile(`^preg_[A-Za-z0-9_-]{24}$`)

// providerPlanDigest restricts confirmations to a canonical SHA-256 from the installation review.
// providerPlanDigest ограничивает подтверждение каноническим SHA-256 из проверки установки.
var providerPlanDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// normalizeProviderRouteRegistrationCommand binds idempotency to canonical input or to the exact
// conditional cancellation version before the owner transaction.
// normalizeProviderRouteRegistrationCommand связывает идемпотентность с канонической заявкой или
// точной версией условной отмены до транзакции владельца.
func normalizeProviderRouteRegistrationCommand(input *command.Command) error {
	payload, ok := input.Payload.(command.ProviderRouteRegistrationInput)
	if !ok || (input.Kind != command.ApproveProviderRouteRegistration && payload.PlanSHA256 != "") ||
		(input.Kind != command.DeclineProviderRouteRegistration && payload.ReasonCode != "") {
		return errs.ErrInvalid
	}
	switch input.Kind {
	case command.SubmitProviderRouteRegistration:
		registration, err := modelcatalog.DecodeRegistration(payload.Document)
		if err != nil || payload.Ref != "" || input.Mutation.ExpectedVersion != nil {
			return errs.ErrInvalid
		}
		exact, _, err := registration.Canonical()
		if err != nil {
			return errs.ErrInvalid
		}
		input.Payload = command.ProviderRouteRegistrationInput{Document: exact}
	case command.CancelProviderRouteRegistration, command.ApproveProviderRouteRegistration, command.DeclineProviderRouteRegistration:
		version := input.Mutation.ExpectedVersion
		if !providerRouteRegistrationRef.MatchString(payload.Ref) || len(payload.Document) != 0 || version == nil || *version < 1 {
			return errs.ErrInvalid
		}
		if input.Kind == command.ApproveProviderRouteRegistration && !providerPlanDigest.MatchString(payload.PlanSHA256) {
			return errs.ErrInvalid
		}
		if input.Kind == command.DeclineProviderRouteRegistration {
			switch payload.ReasonCode {
			case "NETWORK_POLICY", "UNSUPPORTED_MODELS", "DUPLICATE_ROUTE", "BUSINESS_POLICY":
			default:
				return errs.ErrInvalid
			}
		}
		input.Payload = command.ProviderRouteRegistrationInput{Ref: payload.Ref, ExpectedVersion: *version, PlanSHA256: payload.PlanSHA256, ReasonCode: payload.ReasonCode}
	default:
		return errs.ErrInvalid
	}
	return nil
}

// ListProviderRouteRegistrations resolves the organization principal before reading its request list.
// ListProviderRouteRegistrations разрешает субъекта организации до чтения её списка заявок.
func (service *Service) ListProviderRouteRegistrations(ctx context.Context, principal value.Principal) (entity.ProviderRoutePage, error) {
	principal, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ProviderRoutePage{}, err
	}
	return service.repository.ListProviderRouteRegistrations(ctx, principal)
}
