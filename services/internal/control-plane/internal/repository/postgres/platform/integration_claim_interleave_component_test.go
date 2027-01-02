package platform

import (
	"context"
	"testing"

	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// integrationClaimInterleave tags only the losing claimant. The winner uses the original context and a different connection.
// integrationClaimInterleave отмечает только проигравший запрос. Победитель использует исходный контекст и другое соединение.
type integrationClaimInterleave struct{}

// integrationClaimRace records an actual committed lease and the serialization failure of a stale snapshot.
// integrationClaimRace отмечает реальную выдачу аренды и конфликт устаревшего снимка.
type integrationClaimRace struct {
	query     string
	win       func()
	conflicts int
}

// TraceQueryStart commits competing work immediately before the selected lock.
// TraceQueryStart фиксирует изменение конкурентом перед выбранной блокировкой.
func (key integrationClaimInterleave) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if race, ok := ctx.Value(key).(*integrationClaimRace); ok && race.win != nil {
		query := race.query
		if query == "" {
			query = queryWorkersClaimintegrationinvocationsSelectIntegrationInvocationsOrganizationIdState
		}
		if data.SQL != query {
			return ctx
		}
		win := race.win
		race.win = nil
		win()
	}
	return ctx
}

// TraceQueryEnd counts only database conflicts in the marked claim transaction, excluding network and timeout errors.
// TraceQueryEnd считает только конфликты базы в отмеченной транзакции, исключая сетевые ошибки и истечение срока.
func (key integrationClaimInterleave) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if race, ok := ctx.Value(key).(*integrationClaimRace); ok && serializableTransactionConflict(data.Err) {
		race.conflicts++
	}
}

// raceIntegrationClaim verifies both RPC profiles return empty work to the loser without a duplicate lease or provider execution.
// raceIntegrationClaim проверяет в обоих профилях пустой ответ проигравшему без второй аренды и без исполнения у провайдера.
func raceIntegrationClaim(t *testing.T, ctx context.Context, service *platformservice.Service, principal value.Principal, capacity bool) []map[string]any {
	t.Helper()
	var winner []map[string]any
	race := &integrationClaimRace{win: func() {
		var err error
		winner, err = service.ClaimIntegrationInvocations(ctx, principal, "scoped-personal-gateway", 1)
		if err != nil || len(winner) != 1 {
			t.Fatal("competing claim did not win", err)
		}
	}}
	losing := context.WithValue(ctx, integrationClaimInterleave{}, race)
	var loser []map[string]any
	var err error
	if capacity {
		loser, err = service.ClaimIntegrationInvocationsWithCapacity(losing, principal, "losing-gateway", 1, value.IntegrationInvocationDeliveryCapacity{Ordinary: 1})
	} else {
		loser, err = service.ClaimIntegrationInvocations(losing, principal, "losing-gateway", 1)
	}
	if err != nil || len(loser) != 0 || race.conflicts != 1 || len(winner) != 1 || runtimeRevisionMapInt64(winner[0], "generation") != 1 {
		t.Fatalf("losing claim: %v, leases=%d, conflicts=%d, winners=%d", err, len(loser), race.conflicts, len(winner))
	}
	return winner
}
