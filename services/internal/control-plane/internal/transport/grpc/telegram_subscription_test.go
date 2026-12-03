package grpc

import (
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestCastTelegramSubscriptionAudienceAndBounds checks that unlimited values remain absent on the wire and usage remains available.
// TestCastTelegramSubscriptionAudienceAndBounds проверяет пропуск отсутствующих ограничений и сохранение счётчика доставок.
func TestCastTelegramSubscriptionAudienceAndBounds(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	expires := now.Add(time.Hour)
	item := entity.TelegramSubscription{Ref: "tgs_fixture01", ProjectRef: "prj_fixture01", Version: 2, UpdatedAt: now, Personal: true, UsedEffects: 10001}
	unlimited := castTelegramSubscription(item)
	if !unlimited.GetPersonal() || unlimited.GetExpiresAt() != nil || unlimited.GetMaxEffects() != 0 || unlimited.GetUsedEffects() != item.UsedEffects {
		t.Fatal("personal unlimited subscription changed on the wire")
	}

	item.Personal, item.ExpiresAt, item.MaxEffects, item.UsedEffects = false, &expires, 10, 3
	bounded := castTelegramSubscription(item)
	if bounded.GetPersonal() || bounded.GetExpiresAt() == nil || !bounded.GetExpiresAt().AsTime().Equal(expires) ||
		bounded.GetMaxEffects() != 10 || bounded.GetUsedEffects() != 3 || !bounded.GetUpdatedAt().AsTime().Equal(now) {
		t.Fatal("legacy finite project subscription changed on the wire")
	}
}
