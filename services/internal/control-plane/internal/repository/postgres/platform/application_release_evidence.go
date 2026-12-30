package platform

import (
	"bytes"
	"context"

	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// The repository must implement the entire release lifecycle before registration.
// Хранилище обязано поддерживать полный жизненный цикл выпуска до регистрации.
var _ repo.ApplicationReleaseRepository = (*Repository)(nil)

// acceptApplicationAdmission binds verifier-reported signed bytes to the server's claim and policy.
// The dedicated promotion identity independently checks the OCI proof before publication.
// acceptApplicationAdmission связывает подписанные байты проверяющего с арендой и политикой сервера.
// Отдельный исполнитель продвижения независимо проверяет доказательства OCI до публикации.
func (repository *Repository) acceptApplicationAdmission(row *applicationRow, r value.ApplicationResult) error {
	e := &row.evidence
	statement := sshcompose.ApplicationAdmission{ReleaseRef: row.ref, InputSHA256: row.input.InputSHA256, ManifestDigest: e.ManifestDigest,
		Platform: row.input.Platform, ProvenanceSHA256: e.ProvenanceSHA256, SBOMSHA256: r.SBOMSHA256, VulnerabilitySHA256: r.VulnerabilitySHA256,
		PolicyRevision: row.input.PolicyVersion, PolicySHA256: row.input.PolicySHA256, SignatureIdentity: repository.roleImages.ApplicationSignerSHA256, Verdict: r.Outcome}
	expected, err := statement.Canonical()
	if err != nil || !bytes.Equal(expected, r.SignedReceipt) || sshcompose.Digest(expected) != r.AdmissionSHA256 ||
		r.SignatureIdentity != statement.SignatureIdentity || !exactSHA256(r.SignatureSHA256) || !exactManifestDigest(r.AdmissionManifestDigest) ||
		r.PolicySHA256 != statement.PolicySHA256 || r.PolicyRevision != statement.PolicyRevision || r.ProvenanceSHA256 != e.ProvenanceSHA256 || r.ManifestDigest != e.ManifestDigest {
		return errs.ErrForbidden
	}
	e.SBOMSHA256, e.VulnerabilitySHA256, e.SignatureSHA256 = r.SBOMSHA256, r.VulnerabilitySHA256, r.SignatureSHA256
	e.AdmissionSHA256, e.AdmissionManifestDigest, e.SignedReceipt = r.AdmissionSHA256, r.AdmissionManifestDigest, expected
	row.state = "PROMOTION_PENDING"
	if r.Outcome == "REJECTED" {
		row.state = "REJECTED"
	}
	return nil
}

// applicationOutcome accepts evidence for exactly one stage and never retries a possibly completed write.
// applicationOutcome принимает доказательства только одного этапа и не повторяет возможную внешнюю запись.
func (repository *Repository) applicationOutcome(row *applicationRow, stage value.ApplicationStage, r value.ApplicationResult) error {
	expected := repository.transition(stage).active
	if stage == value.ApplicationPromotion && row.state == "AUTHORIZED" {
		expected = "AUTHORIZED"
	}
	if expected == "" || row.state != expected {
		return errs.ErrForbidden
	}
	e := &row.evidence
	e.Code = r.Code
	switch r.Outcome {
	case "UNKNOWN":
		row.state = "UNKNOWN"
	case "FAILED":
		if row.state == "AUTHORIZED" {
			row.state = "UNKNOWN"
			e.Code = "OUTCOME_UNKNOWN"
		} else {
			row.state = "FAILED"
		}
	case "REJECTED", "SUCCEEDED":
		if !exactManifestDigest(r.ManifestDigest) || r.Outcome == "REJECTED" && stage != value.ApplicationAdmission {
			return errs.ErrForbidden
		}
		switch stage {
		case value.ApplicationBuild:
			if !exactSHA256(r.ProvenanceSHA256) {
				return errs.ErrForbidden
			}
			e.ManifestDigest, e.ProvenanceSHA256 = r.ManifestDigest, r.ProvenanceSHA256
			row.state = "ADMISSION_PENDING"
		case value.ApplicationAdmission:
			return repository.acceptApplicationAdmission(row, r)
		case value.ApplicationPromotion:
			if row.state != "AUTHORIZED" || r.ManifestDigest != e.ManifestDigest || !exactSHA256(r.PromotionReadbackSHA256) ||
				r.PromotedReference != repository.roleImages.ApplicationPromotedRepository+"@"+e.ManifestDigest || len(e.SignedReceipt) == 0 {
				return errs.ErrForbidden
			}
			e.PromotedReference, e.PromotionReadbackSHA256 = r.PromotedReference, r.PromotionReadbackSHA256
			row.state = "READY"
		default:
			return errs.ErrForbidden
		}
	default:
		return errs.ErrInvalid
	}
	return nil
}

// CompleteApplicationStage protects terminal replay by the full attempt and result, including the idempotency key.
// CompleteApplicationStage защищает повтор результата полным снимком попытки и итога с ключом идемпотентности.
func (repository *Repository) CompleteApplicationStage(ctx context.Context, p value.Principal, stage value.ApplicationStage, a value.ApplicationAttempt, result value.ApplicationResult) (entity.ApplicationReleaseReceipt, error) {
	return applicationTransaction(ctx, repository, p, func(tx pgx.Tx, current scope) (entity.ApplicationReleaseReceipt, error) {
		var empty entity.ApplicationReleaseReceipt
		row, err := repository.lockApplication(ctx, tx, current, applicationSelection{ref: a.ReleaseRef})
		if err != nil {
			return empty, err
		}
		if p.CallerWorkload != string(stage) {
			return empty, errs.ErrForbidden
		}
		hash := jsonValueDigest([]any{stage, a, result})
		if previous, exists := row.evidence.Completed[stage]; exists {
			if previous != hash {
				return empty, errs.ErrConflict
			}
			return row.receipt(), nil
		}
		if !repository.matchesApplicationGrant(row, stage, a) {
			return empty, errs.ErrForbidden
		}
		if err = repository.applicationOutcome(&row, stage, result); err != nil {
			return empty, err
		}
		if row.evidence.Completed == nil {
			row.evidence.Completed = map[value.ApplicationStage]string{}
		}
		row.evidence.Completed[stage] = hash
		row.lease, row.deadline = nil, nil
		if err = applicationWrite(ctx, tx, current, &row); err != nil {
			return empty, err
		}
		return row.receipt(), nil
	})
}
