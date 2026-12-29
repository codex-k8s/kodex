package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
)

// TestTelegramFailureEvidence checks both sides of Begin, including retry bounds and contradictions that must never refund a possible send.
// TestTelegramFailureEvidence проверяет обе фазы относительно Begin, пределы повтора и противоречия, при которых нельзя вернуть квоту возможной отправки.
func TestTelegramFailureEvidence(t *testing.T) {
	for _, test := range []struct {
		code                             string
		delay                            int32
		noEffect, unknown, before, after bool
	}{
		{telegramPreflightUnavailable, 0, true, false, true, false},
		{telegramPreflightUnavailable, 3, true, false, false, false},
		{telegramOutcomeUnknown, 0, false, true, true, true},
		{telegramOutcomeUnknown, 0, true, false, false, false},
		{"TELEGRAM_RATE_LIMITED", -1, true, false, false, false},
		{"TELEGRAM_RATE_LIMITED", 0, true, false, false, false},
		{"TELEGRAM_RATE_LIMITED", 1, true, false, true, true},
		{"TELEGRAM_RATE_LIMITED", 3600, true, false, true, true},
		{"TELEGRAM_RATE_LIMITED", 3601, true, false, false, false},
		{"TELEGRAM_RATE_LIMITED", 30, true, true, false, false},
		{"TELEGRAM_RATE_LIMITED", 30, false, false, false, false},
		{"TELEGRAM_CONFIGURATION_INVALID", 0, true, false, true, true},
		{"TELEGRAM_PROVIDER_REJECTED", 0, true, false, true, true},
		{"TELEGRAM_PROVIDER_REJECTED", 1, true, false, false, false},
		{"UNCLASSIFIED", 0, true, false, false, false},
	} {
		payload := command.InteractionDeliveryInput{SafeErrorCode: test.code, RetryAfterSeconds: test.delay, ConfirmedNoEffect: test.noEffect, UnknownOutcome: test.unknown}
		if validTelegramFailure(payload, false) != test.before || validTelegramFailure(payload, true) != test.after {
			t.Errorf("unexpected Telegram completion validation: %+v", test)
		}
	}
}
