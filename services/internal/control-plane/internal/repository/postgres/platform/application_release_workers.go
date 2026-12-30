package platform

import (
	"context"
	"crypto/hmac"
	"time"

	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// applicationTransition binds an owner-selected workload to its only allowed queue and lease budget.
// applicationTransition связывает назначенного владельцем исполнителя с его очередью и сроком аренды.
type applicationTransition struct {
	pending, active string
	ttl             time.Duration
}

// transition does not infer a worker role from an arbitrary state or an incoming request payload.
// transition не выводит роль исполнителя из произвольного состояния или полей запроса.
func (repository *Repository) transition(stage value.ApplicationStage) applicationTransition {
	switch stage {
	case value.ApplicationBuild:
		return applicationTransition{"BUILD_PENDING", "BUILDING", repository.roleImages.BuildLeaseDuration}
	case value.ApplicationAdmission:
		return applicationTransition{"ADMISSION_PENDING", "ADMITTING", repository.roleImages.AdmissionClaimTTL}
	case value.ApplicationPromotion:
		return applicationTransition{"PROMOTION_PENDING", "PROMOTING", repository.roleImages.PromotionClaimTTL}
	default:
		return applicationTransition{}
	}
}

// applicationWrite compares the locked version and the database clock once more before publication.
// applicationWrite повторно сверяет заблокированную версию и часы БД перед сохранением результата.
func applicationWrite(ctx context.Context, tx pgx.Tx, current scope, row *applicationRow) error {
	tag, err := tx.Exec(ctx, queryApplicationWrite, pgx.StrictNamedArgs{"id": row.id, "organization_id": current.organizationID, "version": row.version,
		"state": row.state, "generation": row.generation, "lease": row.lease, "deadline": row.deadline, "evidence": row.evidence})
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	if tag.RowsAffected() != 1 {
		return errs.ErrForbidden
	}
	row.version++
	return nil
}

// applicationFence uses a separate purpose and signs the entire immutable attempt identity.
// applicationFence использует отдельное назначение и подписывает все неизменяемые параметры попытки.
func (repository *Repository) applicationFence(row applicationRow) string {
	lease := row.lease
	purpose := "application-release/" + row.state + "/" + row.input.InputSHA256 + "/" + lease.RequestHash + "/" + lease.Ref
	return repository.roleImageToken(purpose, row.ref, 1, uint64(row.generation), uint64(row.snapshot.OriginGeneration), lease.InitialDeadline)
}

// issueApplicationGrant creates a new generation for a single stage, including the final write authorization.
// issueApplicationGrant создаёт отдельное поколение для этапа, включая последнее разрешение записи.
func (repository *Repository) issueApplicationGrant(row *applicationRow, stage value.ApplicationStage, instance, requestHash, state string, ttl time.Duration) error {
	ref, err := newRef("arl")
	if err != nil {
		return errs.ErrUnavailable
	}
	deadline := row.now.Add(ttl).UTC().Truncate(time.Microsecond)
	row.state = state
	row.generation++
	row.deadline = &deadline
	row.lease = &applicationGrant{Workload: stage, Instance: instance, Ref: ref, RequestHash: requestHash, InitialDeadline: deadline}
	row.lease.FenceSHA256 = sshcompose.Digest([]byte(repository.applicationFence(*row)))
	if row.evidence.Claims == nil {
		row.evidence.Claims = map[string]bool{}
	}
	row.evidence.Claims[requestHash] = true
	return nil
}

// applicationAttempt reconstructs the exact committed lease, never replaying a fence across generations.
// applicationAttempt восстанавливает точную сохранённую аренду без переноса разрешения между поколениями.
func (repository *Repository) applicationAttempt(row applicationRow) (value.ApplicationAttempt, error) {
	if row.lease == nil || row.deadline == nil || !row.deadline.After(row.now) {
		return value.ApplicationAttempt{}, errs.ErrForbidden
	}
	fence := repository.applicationFence(row)
	if !hmac.Equal([]byte(sshcompose.Digest([]byte(fence))), []byte(row.lease.FenceSHA256)) {
		return value.ApplicationAttempt{}, errs.ErrForbidden
	}
	return value.ApplicationAttempt{ReleaseRef: row.ref, InputSHA256: row.input.InputSHA256, Instance: row.lease.Instance, LeaseRef: row.lease.Ref,
		Fence: fence, Version: row.version, Attempt: 1, Generation: row.generation, ExpiresAt: row.deadline.UTC()}, nil
}

// matchesApplicationGrant requires the complete attempt and current owner state for every external action.
// matchesApplicationGrant требует точного совпадения попытки и состояния владельца перед внешним действием.
func (repository *Repository) matchesApplicationGrant(row applicationRow, stage value.ApplicationStage, a value.ApplicationAttempt) bool {
	expected, err := repository.applicationAttempt(row)
	if err != nil || row.lease.Workload != stage || !hmac.Equal([]byte(a.Fence), []byte(expected.Fence)) || !expected.ExpiresAt.Equal(a.ExpiresAt) {
		return false
	}
	a.ExpiresAt = expected.ExpiresAt
	return a == expected
}

// ClaimApplicationStage replays the same request only while its exact grant remains active.
// Each later stage receives a fresh generation without access to the private Git tree.
// ClaimApplicationStage повторяет тот же запрос только при действующей исходной аренде.
// Каждый следующий этап получает новое поколение без доступа к закрытому дереву Git.
func (repository *Repository) ClaimApplicationStage(ctx context.Context, p value.Principal, stage value.ApplicationStage, instance, requestID string) (*entity.ApplicationWork, error) {
	if !repository.applicationProfile() {
		return nil, nil
	}
	phase := repository.transition(stage)
	if phase.pending == "" || p.CallerWorkload != string(stage) {
		return nil, errs.ErrForbidden
	}
	hash := jsonValueDigest([]string{string(stage), instance, requestID})
	return applicationTransaction(ctx, repository, p, func(tx pgx.Tx, current scope) (*entity.ApplicationWork, error) {
		if _, err := tx.Exec(ctx, queryApplicationExpire, pgx.StrictNamedArgs{"organization_id": current.organizationID}); err != nil {
			return nil, serializableTransactionError(err, errs.ErrUnavailable)
		}
		row, err := repository.lockApplication(ctx, tx, current, applicationSelection{pending: phase.pending, requestHash: hash, readSource: stage == value.ApplicationBuild})
		if err != nil || row.ref == "" {
			return nil, err
		}
		if row.evidence.Claims[hash] {
			if row.state != phase.active || row.lease == nil || row.lease.Workload != stage || row.lease.Instance != instance || row.lease.RequestHash != hash {
				return nil, errs.ErrConflict
			}
		} else {
			if row.state != phase.pending || row.lease != nil {
				return nil, errs.ErrForbidden
			}
			if err = repository.issueApplicationGrant(&row, stage, instance, hash, phase.active, phase.ttl); err != nil {
				return nil, err
			}
			if err = applicationWrite(ctx, tx, current, &row); err != nil {
				return nil, err
			}
		}
		attempt, err := repository.applicationAttempt(row)
		if err != nil {
			return nil, err
		}
		cfg := repository.roleImages
		work := &entity.ApplicationWork{Attempt: attempt, Receipt: row.receipt(),
			StagingReference: cfg.ApplicationStagingRepository + ":application-" + row.input.InputSHA256,
			PolicyRevision:   row.input.PolicyVersion, PolicySHA256: row.input.PolicySHA256}
		if stage == value.ApplicationBuild {
			input, err := sshcompose.NewApplicationInput(row.snapshot, row.source, cfg.ApplicationBuilderImage, cfg.PolicySHA256, int64(cfg.PolicyRevision), cfg.ApplicationStagingRepository, cfg.ApplicationPromotedRepository, cfg.ApplicationSignerSHA256)
			if err != nil || input != row.input {
				return nil, errs.ErrForbidden
			}
			work.Source, work.BuilderImage = row.source, input.BuilderImage
		} else {
			work.StagingReference = cfg.ApplicationStagingRepository + "@" + row.evidence.ManifestDigest
			work.BuilderImage = row.input.BuilderImage
		}
		if stage == value.ApplicationPromotion {
			work.DestinationRepository = cfg.ApplicationPromotedRepository
		}
		return work, nil
	})
}

// RenewApplicationStage keeps the fence and advances the version for one live, still authorized grant.
// RenewApplicationStage сохраняет разрешение и увеличивает версию при действующей аренде и полномочиях.
func (repository *Repository) RenewApplicationStage(ctx context.Context, p value.Principal, stage value.ApplicationStage, a value.ApplicationAttempt) (value.ApplicationAttempt, error) {
	return applicationTransaction(ctx, repository, p, func(tx pgx.Tx, current scope) (value.ApplicationAttempt, error) {
		var empty value.ApplicationAttempt
		row, err := repository.lockApplication(ctx, tx, current, applicationSelection{ref: a.ReleaseRef})
		if err != nil {
			return empty, err
		}
		phase := repository.transition(stage)
		if stage == value.ApplicationPromotion || p.CallerWorkload != string(stage) || row.state != phase.active || !repository.matchesApplicationGrant(row, stage, a) {
			return empty, errs.ErrForbidden
		}
		deadline := row.now.Add(phase.ttl).UTC().Truncate(time.Microsecond)
		if !deadline.After(*row.deadline) {
			return empty, errs.ErrConflict
		}
		row.deadline = &deadline
		if err = applicationWrite(ctx, tx, current, &row); err != nil {
			return empty, err
		}
		return repository.applicationAttempt(row)
	})
}

// AuthorizeApplicationPromotion rotates the read lease and replays only the exact authorization request.
// AuthorizeApplicationPromotion заменяет аренду чтения и допускает повтор только того же запроса на запись.
func (repository *Repository) AuthorizeApplicationPromotion(ctx context.Context, p value.Principal, a value.ApplicationAttempt, key, manifest string) (value.ApplicationAttempt, error) {
	return applicationTransaction(ctx, repository, p, func(tx pgx.Tx, current scope) (value.ApplicationAttempt, error) {
		var empty value.ApplicationAttempt
		row, err := repository.lockApplication(ctx, tx, current, applicationSelection{ref: a.ReleaseRef})
		if err != nil {
			return empty, err
		}
		if p.CallerWorkload != string(value.ApplicationPromotion) || manifest != row.evidence.ManifestDigest || len(row.evidence.SignedReceipt) == 0 {
			return empty, errs.ErrForbidden
		}
		hash := jsonValueDigest([]any{"authorize", a, key, manifest})
		if row.state == "AUTHORIZED" && row.lease != nil && row.lease.RequestHash == hash {
			return repository.applicationAttempt(row)
		}
		if row.state != "PROMOTING" || !repository.matchesApplicationGrant(row, value.ApplicationPromotion, a) {
			return empty, errs.ErrForbidden
		}
		if err = repository.issueApplicationGrant(&row, value.ApplicationPromotion, a.Instance, hash, "AUTHORIZED", repository.roleImages.PromotionClaimTTL); err != nil {
			return empty, err
		}
		if err = applicationWrite(ctx, tx, current, &row); err != nil {
			return empty, err
		}
		return repository.applicationAttempt(row)
	})
}
