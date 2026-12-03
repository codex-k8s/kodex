package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"strconv"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/jackc/pgx/v5"
)

// telegramDeliverySource carries one locked subscription snapshot and a database timestamp for deadline checks.
// telegramDeliverySource содержит снимок одной заблокированной подписки и время базы данных для проверки сроков.
type telegramDeliverySource struct {
	snapshot integrationpackage.TelegramDeliverySnapshot
	id       string
	deadline *time.Time
	now      time.Time
	pending  int64
}

var (
	// queryTelegramSourceCandidate rechecks current project, Run and connection eligibility of the authenticated subscription approver under the owner transaction.
	// queryTelegramSourceCandidate повторно проверяет доступ подписавшего подписку к проекту, Run и подключению внутри owner transaction.
	//go:embed sql/telegram_source_candidate.sql
	queryTelegramSourceCandidate string
	// queryTelegramEnqueueDelivery records one immutable server intent and suppresses repeated source events independently of subscription renewal.
	// queryTelegramEnqueueDelivery записывает одно неизменяемое серверное намерение и подавляет повтор события независимо от продления подписки.
	//go:embed sql/telegram_enqueue_delivery.sql
	queryTelegramEnqueueDelivery string
)

// enqueueTelegramDeliveryTx adds bounded optional work only for a current explicit subscription; stale or absent optional configuration cannot fail the core Run.
// enqueueTelegramDeliveryTx добавляет ограниченную необязательную работу лишь для текущей явной подписки; устаревшая либо отсутствующая настройка не приводит к сбою основного Run.
func (repository *Repository) enqueueTelegramDeliveryTx(ctx context.Context, tx pgx.Tx, current scope, projectID, rootRunID, gateID string) error {
	if projectID == "" || integrationpackage.ValidateTelegramPublicOrigin(repository.interactionPublicOrigin) != nil {
		return nil
	}
	rows, err := tx.Query(ctx, queryTelegramSourceCandidate, pgx.StrictNamedArgs{"organization_id": current.organizationID,
		"project_id": projectID, "root_run_id": rootRunID, "gate_id": gateID})
	if err != nil {
		return errs.ErrUnavailable
	}
	defer rows.Close()
	sources := make([]telegramDeliverySource, 0, 2)
	for rows.Next() {
		var source telegramDeliverySource
		var raw []byte
		snapshot := &source.snapshot
		if err := rows.Scan(&source.id, &snapshot.SubscriptionRef, &snapshot.SubscriptionVersion, &snapshot.ScopeDigest, &raw,
			&source.deadline, &snapshot.ConnectionVersion, &snapshot.DefinitionDigest, &snapshot.CredentialRevisionRef, &snapshot.RunRef,
			&snapshot.SourceRunVersion, &snapshot.ProjectRef, &snapshot.GateRef, &snapshot.GateVersion, &source.now,
			&snapshot.EventType, &source.pending); err != nil || json.Unmarshal(raw, &snapshot.Configuration) != nil {
			return errs.ErrUnavailable
		}
		sources = append(sources, source)
	}
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	rows.Close()
	for _, source := range sources {
		if err := repository.enqueueTelegramSource(ctx, tx, current, source, rootRunID, gateID); err != nil {
			return err
		}
	}
	return nil
}

// enqueueTelegramSource applies the existing per-delivery limits to one exact eligible audience and idempotent source event.
// enqueueTelegramSource применяет действующие ограничения доставки к одной точной области и идемпотентному исходному событию.
func (repository *Repository) enqueueTelegramSource(ctx context.Context, tx pgx.Tx, current scope, source telegramDeliverySource, rootRunID, gateID string) error {
	snapshot := source.snapshot
	configuration, err := integrationpackage.ParseTelegramConfiguration(snapshot.Configuration)
	if err != nil || source.pending >= int64(configuration.QueueLimit) {
		return nil
	}
	snapshot.TemplateKey = "TELEGRAM_" + snapshot.EventType + "_V1"
	snapshot.PublicOrigin = repository.interactionPublicOrigin
	snapshot.ExpiresAt = source.now.UTC().Add(time.Duration(configuration.DeliveryTTLSeconds) * time.Second)
	if source.deadline != nil && source.deadline.Before(snapshot.ExpiresAt) {
		snapshot.ExpiresAt = source.deadline.UTC()
	}
	availableAt, err := integrationpackage.NextAllowedTelegramDelivery(configuration, source.now.UTC())
	if err != nil || !availableAt.Before(snapshot.ExpiresAt) {
		return nil
	}
	digest, err := integrationpackage.TelegramDeliveryDigest(snapshot)
	if err != nil {
		return nil
	}
	sourceKey := "run:" + snapshot.RunRef + ":" + snapshot.EventType
	if gateID != "" {
		sourceKey = "gate:" + snapshot.GateRef + ":" + strconv.FormatInt(snapshot.GateVersion, 10)
	}
	ref, err := newRef("idl")
	if err != nil {
		return errs.ErrUnavailable
	}
	_, err = tx.Exec(ctx, queryTelegramEnqueueDelivery, pgx.StrictNamedArgs{"ref": ref, "subscription_id": source.id,
		"organization_id": current.organizationID, "root_run_id": rootRunID, "template_key": snapshot.TemplateKey,
		"snapshot": asJSON(snapshot), "input_digest": digest, "source_key": sourceKey, "gate_id": gateID,
		"expires_at": snapshot.ExpiresAt, "available_at": availableAt, "subscription_version": snapshot.SubscriptionVersion,
		"event_type": snapshot.EventType})
	if err != nil {
		return errs.ErrUnavailable
	}
	return nil
}
