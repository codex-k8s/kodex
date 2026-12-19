package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"maps"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/modeloffer"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// runEventEvidence keeps provider measurements and owner-derived estimates distinct at the common event writer.
// runEventEvidence разделяет измерения провайдера и вычисленные владельцем оценки в общем writer событий.
type runEventEvidence struct {
	stageTiming      *entity.RunStageTiming
	modelMeasurement *runtimecontract.ModelMeasurement
	modelCost        *entity.ModelCostEstimate
}

// valid restricts each evidence kind to its own event and excludes unrelated user/tool projections.
// valid ограничивает каждый вид доказательства его событием и исключает посторонние пользовательские данные и инструменты.
func (evidence runEventEvidence) valid(eventType string, message *entity.RunMessage, invocationRef string) bool {
	if message != nil || invocationRef != "" {
		return false
	}
	if timing := evidence.stageTiming; timing != nil {
		if evidence.modelMeasurement != nil || evidence.modelCost != nil || (timing.DeadlineAt == nil) == (timing.PausedSeconds == nil) {
			return false
		}
		if timing.Stage == "IMAGE_PREPARATION" {
			return eventType == "NODE_STATE_CHANGED" && (timing.PausedSeconds == nil || *timing.PausedSeconds > 0 && *timing.PausedSeconds <= runtimecontract.MaximumRuntimeStageSeconds)
		}
		return eventType == "TURN_PROGRESS" && (timing.Stage == "POD_STARTUP" || timing.Stage == "TURN") && timing.DeadlineAt != nil
	}
	if evidence.modelMeasurement != nil {
		return evidence.modelCost == nil && eventType == "TURN_PROGRESS" && evidence.modelMeasurement.Validate() == nil
	}
	return evidence.modelCost != nil && eventType == "TURN_COMPLETED"
}

var (
	// queryProviderModelTariffPins reads at most two active account/model offers to detect plan ambiguity.
	// queryProviderModelTariffPins читает до двух действующих предложений аккаунта и модели для обнаружения неоднозначного плана.
	//go:embed sql/provider_model_offers__tariff_pins.sql
	queryProviderModelTariffPins string
	// queryPinnedProviderModelTariff resolves the immutable, owner-assigned offer using exact execution coordinates.
	// queryPinnedProviderModelTariff читает неизменяемое предложение владельца по точным координатам исполнения.
	//go:embed sql/provider_model_offers__read_pinned_tariff.sql
	queryPinnedProviderModelTariff string
)

// providerModelTariffPin stores an exact offer version without copying rates into runner configuration.
// providerModelTariffPin хранит точную версию предложения без копирования ставок в настройки раннера.
type providerModelTariffPin struct {
	Ref     string `json:"ref"`
	Version int32  `json:"version"`
	Plan    string `json:"plan"`
}

// runtimeSnapshotWithTariff adds a private accounting pin to the stored owner revision only when the exact account/model has one active plan.
// runtimeSnapshotWithTariff добавляет закрытую привязку учёта в сохраняемую ревизию только при одном плане точных аккаунта и модели.
func runtimeSnapshotWithTariff(ctx context.Context, tx pgx.Tx, current scope, accountID, model string, snapshot map[string]any) (map[string]any, error) {
	rows, err := tx.Query(ctx, queryProviderModelTariffPins, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "account_id": accountID, "model_id": model,
	})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	var pin providerModelTariffPin
	count := 0
	for rows.Next() {
		if rows.Scan(&pin.Ref, &pin.Version, &pin.Plan) != nil {
			return nil, errs.ErrUnavailable
		}
		count++
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	if count != 1 {
		return snapshot, nil
	}
	stored := maps.Clone(snapshot)
	stored["modelTariffPin"] = pin
	return stored, nil
}

// estimateRuntimeModelCost estimates only observed counters using the tariff frozen when the current runtime revision was claimed.
// estimateRuntimeModelCost оценивает только измеренные счётчики по тарифу, закреплённому при захвате текущей runtime-ревизии.
func estimateRuntimeModelCost(ctx context.Context, tx pgx.Tx, current scope, lease map[string]any, generation int64, usage entity.TokenUsage) (*entity.ModelCostEstimate, error) {
	revisionID := stringMap(lease, "runtimeRevisionID")
	value := &entity.ModelCostEstimate{State: "UNKNOWN", MeasurementRef: "usage_" + digestBytes([]byte(revisionID))[:32]}
	if usage.TotalTokens <= 0 {
		return value, nil
	}
	var spec entity.ProviderModelOfferSpec
	var raw []byte
	err := tx.QueryRow(ctx, queryPinnedProviderModelTariff, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "revision_id": revisionID, "run_id": stringMap(lease, "runID"), "generation": generation,
	}).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return value, nil
	}
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	if json.Unmarshal(raw, &spec) != nil {
		return value, nil
	}
	if amount, ok := modeloffer.EstimateObservedTokens(spec, usage); ok {
		value.State, value.Amount, value.Currency = "ESTIMATED", amount, spec.Currency
	}
	return value, nil
}
