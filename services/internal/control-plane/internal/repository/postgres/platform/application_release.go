package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// queryApplicationLock locks one eligible invocation and only reads the tree for a builder claim.
// queryApplicationLock блокирует один допустимый вызов и читает дерево только для захвата сборщиком.
//
//go:embed sql/application_release__lock.sql
var queryApplicationLock string

// queryApplicationRegister installs a complete immutable release input under the live source lease.
// queryApplicationRegister закрепляет полный неизменяемый вход при действующей аренде исходников.
//
//go:embed sql/application_release__register.sql
var queryApplicationRegister string

// queryApplicationWrite advances one version and detaches the private tree after the build.
// queryApplicationWrite увеличивает версию на единицу и удаляет закрытое дерево после сборки.
//
//go:embed sql/application_release__write.sql
var queryApplicationWrite string

// queryApplicationExpire closes expired grants without duplicating external actions.
// queryApplicationExpire закрывает просроченные разрешения без повторов внешних действий.
//
//go:embed sql/application_release__expire.sql
var queryApplicationExpire string

// applicationSelection fixes the read path and prevents workers from picking an arbitrary source.
// applicationSelection определяет путь чтения и запрещает исполнителям выбирать произвольные исходники.
type applicationSelection struct {
	binding                   repo.SSHComposeLeaseBinding
	ref, pending, requestHash string
	readSource                bool
}

// applicationGrant stores the fence commitment and original issue pins needed for replay.
// applicationGrant хранит хеш разрешения и исходные параметры выдачи для повтора.
type applicationGrant struct {
	Workload        value.ApplicationStage `json:"workload"`
	Instance        string                 `json:"instance"`
	Ref             string                 `json:"ref"`
	FenceSHA256     string                 `json:"fenceSha256"`
	RequestHash     string                 `json:"requestHash"`
	InitialDeadline time.Time              `json:"initialDeadline"`
}

// applicationEvidence keeps prior request commitments and the exact admitted payload until purge.
// applicationEvidence сохраняет хеши прежних запросов и точный допущенный результат до удаления.
type applicationEvidence struct {
	Claims                                                            map[string]bool                   `json:"claims,omitempty"`
	Completed                                                         map[value.ApplicationStage]string `json:"completed,omitempty"`
	ManifestDigest, ProvenanceSHA256, SBOMSHA256, VulnerabilitySHA256 string
	SignatureSHA256, AdmissionSHA256, AdmissionManifestDigest         string
	PromotedReference, PromotionReadbackSHA256, Code                  string
	SignedReceipt                                                     []byte
}

// applicationRow is the transaction-local owner view, never serialized into a public reply.
// applicationRow представляет состояние владельца внутри транзакции и не выдаётся в открытом ответе.
type applicationRow struct {
	id, ref, nodeID, projectID, connectionID, connectionRef, actorRef, operation, state, invocationState string
	version, generation                                                                                  int64
	now                                                                                                  time.Time
	recovery                                                                                             bool
	invocationExpiry                                                                                     *time.Time
	deadline                                                                                             *time.Time
	snapshot                                                                                             sshcompose.Snapshot
	input                                                                                                sshcompose.ApplicationInput
	lease                                                                                                *applicationGrant
	evidence                                                                                             applicationEvidence
	source                                                                                               []byte
}

// applicationProfile requires the complete installation before a source or worker can be admitted.
// applicationProfile требует завершённой настройки до допуска исходников либо исполнителя.
func (repository *Repository) applicationProfile() bool {
	cfg := repository.roleImages
	return cfg.ApplicationBuilderImage != "" && cfg.ApplicationPromotedRepository != "" && cfg.ApplicationStagingRepository != "" &&
		cfg.ApplicationStagingRepository != cfg.StagingRepository && cfg.ApplicationPromotedRepository != cfg.PromotedRepository &&
		exactSHA256(cfg.ApplicationSignerSHA256) && exactSHA256(cfg.PolicySHA256) && cfg.PolicyRevision > 0 && len(cfg.LeaseSigningKey) >= 32
}

// applicationTransaction returns a result only after the owner has committed every related change.
// applicationTransaction возвращает результат только после фиксации всех связанных изменений владельцем.
func applicationTransaction[T any](ctx context.Context, repository *Repository, p value.Principal, operation func(pgx.Tx, scope) (T, error)) (T, error) {
	var zero T
	if !repository.applicationProfile() {
		return zero, errs.ErrUnavailable
	}
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return zero, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	current, err := resolveScopeFrom(ctx, tx, p, nil)
	if err != nil {
		return zero, err
	}
	result, err := operation(tx, current)
	if err != nil {
		return zero, err
	}
	if err = tx.Commit(ctx); err != nil {
		return zero, serializableTransactionError(err, errs.ErrUnavailable)
	}
	return result, nil
}

// lockApplication re-evaluates the root actor, current project access and all origin revision grants.
// lockApplication повторно проверяет корневого инициатора, доступ к проекту и все разрешения исходной ревизии.
func (repository *Repository) lockApplication(ctx context.Context, tx pgx.Tx, current scope, selection applicationSelection) (applicationRow, error) {
	var row applicationRow
	var bounded, snapshot, input, lease, evidence []byte
	b := selection.binding
	err := tx.QueryRow(ctx, queryApplicationLock, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "read_source": selection.readSource, "gateway": b.InvocationRef != "",
		"release_ref": selection.ref, "invocation_lease": b.LeaseRef, "invocation_generation": b.Generation,
		"invocation_fence": sshcompose.Digest([]byte(b.Fence)), "invocation_instance": b.WorkloadInstance,
		"pending": selection.pending, "request_hash": selection.requestHash,
	}).Scan(&row.id, &row.ref, &row.nodeID, &row.projectID, &row.connectionID, &row.connectionRef, &row.actorRef,
		&row.operation, &bounded, &snapshot, &row.state, &row.version, &row.generation, &input, &lease, &row.deadline, &evidence, &row.source, &row.now, &row.invocationState, &row.invocationExpiry, &row.recovery)
	if errors.Is(err, pgx.ErrNoRows) && selection.pending != "" {
		return applicationRow{}, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return applicationRow{}, errs.ErrForbidden
	}
	if err != nil {
		return applicationRow{}, serializableTransactionError(err, errs.ErrUnavailable)
	}
	actor, err := resolveScopeFrom(ctx, tx, value.Principal{ActorID: row.actorRef, AuthorityTenant: current.organizationRef, CorrelationRef: current.correlationRef}, nil)
	if err != nil {
		return applicationRow{}, err
	}
	if err = repository.requireAccess(ctx, tx, actor, "integration.manage", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: row.connectionRef}); err != nil {
		return applicationRow{}, err
	}
	var fields map[string]any
	if sshcompose.Decode(snapshot, &row.snapshot, 32768) != nil || row.snapshot.Version != sshcompose.ApplicationProtocol || json.Unmarshal(bounded, &fields) != nil {
		return applicationRow{}, errs.ErrForbidden
	}
	resolved, err := repository.resolveSSHComposeSnapshot(ctx, tx, actor, row.projectID, row.nodeID, row.connectionID, row.operation, fields, &row.snapshot)
	if err != nil {
		return applicationRow{}, err
	}
	if row.operation == "ssh.compose.deploy" {
		resolved.DeploymentRef, resolved.DeploymentEffectKey, resolved.DeploymentInputDigest = row.snapshot.DeploymentRef, row.snapshot.DeploymentEffectKey, row.snapshot.DeploymentInputDigest
	}
	if !reflect.DeepEqual(resolved, row.snapshot) {
		return applicationRow{}, errs.ErrForbidden
	}
	if row.state != "" {
		if sshcompose.Decode(input, &row.input, 16384) != nil || sshcompose.Decode(evidence, &row.evidence, 131072) != nil ||
			(lease != nil && sshcompose.Decode(lease, &row.lease, 4096) != nil) || row.input.BuilderImage != repository.roleImages.ApplicationBuilderImage ||
			row.input.StagingRepository != repository.roleImages.ApplicationStagingRepository || row.input.PromotedRepository != repository.roleImages.ApplicationPromotedRepository || row.input.SignerSHA256 != repository.roleImages.ApplicationSignerSHA256 ||
			row.input.PolicySHA256 != repository.roleImages.PolicySHA256 || row.input.PolicyVersion != int64(repository.roleImages.PolicyRevision) {
			return applicationRow{}, errs.ErrForbidden
		}
	}
	return row, nil
}

// receipt projects safe immutable pins and evidence without the lease or registry credentials.
// receipt выдаёт безопасные параметры выпуска и доказательства без аренды и реквизитов реестра.
func (row applicationRow) receipt() entity.ApplicationReleaseReceipt {
	in, e := row.input, row.evidence
	return entity.ApplicationReleaseReceipt{Ref: row.ref, State: row.state, Version: row.version, TargetRef: in.TargetRef, Repository: in.Repository,
		MergedSHA: in.MergedSHA, TreeSHA: in.TreeSHA, SourceSHA256: in.SourceSHA256, RecipeSHA256: in.RecipeSHA256, InputSHA256: in.InputSHA256, Platform: in.Platform,
		ManifestDigest: e.ManifestDigest, ProvenanceSHA256: e.ProvenanceSHA256, SBOMSHA256: e.SBOMSHA256, VulnerabilitySHA256: e.VulnerabilitySHA256,
		SignatureSHA256: e.SignatureSHA256, AdmissionSHA256: e.AdmissionSHA256, AdmissionManifestDigest: e.AdmissionManifestDigest,
		PromotedReference: e.PromotedReference, PromotionReadbackSHA256: e.PromotionReadbackSHA256, Code: e.Code}
}

// RegisterApplicationSource binds an immutable build to the original invocation instead of creating parallel release identifiers.
// RegisterApplicationSource закрепляет неизменяемую сборку за исходным вызовом без параллельных идентификаторов выпуска.
func (repository *Repository) RegisterApplicationSource(ctx context.Context, p value.Principal, b repo.SSHComposeLeaseBinding, key string, source []byte) (entity.ApplicationReleaseReceipt, error) {
	return applicationTransaction(ctx, repository, p, func(tx pgx.Tx, current scope) (entity.ApplicationReleaseReceipt, error) {
		var empty entity.ApplicationReleaseReceipt
		row, err := repository.lockApplication(ctx, tx, current, applicationSelection{ref: b.InvocationRef, binding: b})
		if err != nil {
			return empty, err
		}
		if row.recovery || row.operation != "application.build" || key != b.InvocationRef {
			return empty, errs.ErrForbidden
		}
		cfg := repository.roleImages
		input, err := sshcompose.NewApplicationInput(row.snapshot, source, cfg.ApplicationBuilderImage, cfg.PolicySHA256, int64(cfg.PolicyRevision), cfg.ApplicationStagingRepository, cfg.ApplicationPromotedRepository, cfg.ApplicationSignerSHA256)
		if err != nil {
			return empty, errs.ErrInvalid
		}
		if row.state != "" {
			if row.input != input {
				return empty, errs.ErrConflict
			}
			return row.receipt(), nil
		}
		tag, err := tx.Exec(ctx, queryApplicationRegister, pgx.StrictNamedArgs{"id": row.id, "organization_id": current.organizationID, "input": input, "source": source})
		if err != nil {
			return empty, serializableTransactionError(err, errs.ErrUnavailable)
		}
		if tag.RowsAffected() != 1 {
			return empty, errs.ErrForbidden
		}
		row.state, row.version, row.input = "BUILD_PENDING", 1, input
		return row.receipt(), nil
	})
}

// ReadApplicationRelease protects every read by both the new invocation and the original source authority.
// ReadApplicationRelease проверяет каждый запрос по новому вызову и исходным полномочиям сборки.
func (repository *Repository) ReadApplicationRelease(ctx context.Context, p value.Principal, b repo.SSHComposeLeaseBinding) (entity.ApplicationReleaseReceipt, error) {
	return applicationTransaction(ctx, repository, p, func(tx pgx.Tx, current scope) (entity.ApplicationReleaseReceipt, error) {
		var empty entity.ApplicationReleaseReceipt
		invocation, err := repository.lockApplication(ctx, tx, current, applicationSelection{ref: b.InvocationRef, binding: b})
		if err != nil {
			return empty, err
		}
		if invocation.operation == "application.build" && invocation.state == "BUILD_PENDING" && invocation.version == 1 && invocation.generation == 0 {
			return invocation.receipt(), nil
		}
		if invocation.operation != "application.status" && invocation.operation != "ssh.compose.deploy" || invocation.snapshot.ApplicationReleaseRef == "" {
			return empty, errs.ErrForbidden
		}
		build, err := repository.lockApplication(ctx, tx, current, applicationSelection{ref: invocation.snapshot.ApplicationReleaseRef})
		if err != nil {
			return empty, err
		}
		if invocation.projectID != build.projectID || invocation.connectionID != build.connectionID || invocation.snapshot.Target != build.snapshot.Target ||
			invocation.snapshot.RootRunRef != build.snapshot.RootRunRef || invocation.snapshot.MergedSHA != build.input.MergedSHA || invocation.snapshot.TreeSHA != build.input.TreeSHA ||
			invocation.snapshot.BundleSHA256 != build.input.SourceSHA256 {
			return empty, errs.ErrForbidden
		}
		result := build.receipt()
		if invocation.operation == "ssh.compose.deploy" {
			if build.state != "READY" || invocation.snapshot.DeploymentRef != invocation.ref || invocation.snapshot.Application == nil || invocation.snapshot.Application.ManifestDigest != build.evidence.ManifestDigest || invocation.snapshot.Application.AdmissionSHA256 != build.evidence.AdmissionSHA256 {
				return empty, errs.ErrForbidden
			}
			if invocation.invocationExpiry == nil || !invocation.invocationExpiry.After(invocation.now) {
				return empty, errs.ErrForbidden
			}
			result.TransferExpiresAt = invocation.now.Add(10 * time.Second)
			if invocation.invocationExpiry.Before(result.TransferExpiresAt) {
				result.TransferExpiresAt = *invocation.invocationExpiry
			}
		}
		return result, nil
	})
}
