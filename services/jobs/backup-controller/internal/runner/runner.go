// Package runner orchestrates backup, independent verification, retention and owner-gated restore drills.
// RU: Package runner координирует копирование, независимую проверку, хранение и пробное восстановление с подтверждением владельца.
package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/configspec"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/manifest"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/postgresbackup"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/retention"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/s3backup"
	"github.com/google/uuid"
)

// Observer records completed business effects and authoritative readback timestamps.
// RU: Observer учитывает завершённые бизнес-действия и времена авторитетного перечитывания.
type Observer interface {
	// BackupFinished records the final outcome of one backup attempt.
	// RU: BackupFinished фиксирует итог одной попытки копирования.
	BackupFinished(outcome string)
	// DatabaseCompleted counts a completed backup or restore database action.
	// RU: DatabaseCompleted учитывает завершённое действие с БД при копировании либо восстановлении.
	DatabaseCompleted(operation, outcome string)
	// ObjectCompleted counts a completed immutable object action, including partial work before failure.
	// RU: ObjectCompleted учитывает завершённое действие с неизменяемым объектом, включая частичный успех до ошибки.
	ObjectCompleted(operation, outcome string)
	// RetentionFinished records one cleanup evaluation and its already-deleted count.
	// RU: RetentionFinished учитывает одну оценку хранения и число уже удалённых копий.
	RetentionFinished(outcome string, deleted int)
	// RestoreFinished records the final outcome of one owner-gated restore drill.
	// RU: RestoreFinished фиксирует итог одного подтверждённого пробного восстановления.
	RestoreFinished(outcome string)
	// SetLastSuccessfulBackup publishes the most recent independently verified backup time.
	// RU: SetLastSuccessfulBackup публикует время последней независимо проверенной копии.
	SetLastSuccessfulBackup(time.Time)
	// SetLastVerifiedRestore publishes the latest successful restore-drill time.
	// RU: SetLastVerifiedRestore публикует время последнего успешного пробного восстановления.
	SetLastVerifiedRestore(time.Time)
}

// Runner binds PostgreSQL, versioned S3, protected credentials, workspace and a business observer.
// RU: Runner связывает PostgreSQL, версионированный S3, защищённые реквизиты, workspace и бизнес-наблюдатель.
type Runner struct {
	postgres          *postgresbackup.Manager
	repository        *s3backup.Repository
	credentials       configspec.Credentials
	workDirectory     string
	controllerVersion string
	releaseRevision   string
	observer          Observer
	now               func() time.Time
}

// Policy sets a minimum backup age and count to keep before retention may delete anything.
// RU: Policy задаёт минимальный возраст и количество сохраняемых копий до возможного удаления.
type Policy struct {
	MinimumAge time.Duration
	Keep       int
}

const (
	// operationLockTTL bounds the controller's cross-operation S3 lock lifetime.
	// RU: operationLockTTL ограничивает срок общей S3-блокировки операций контроллера.
	operationLockTTL = 25 * time.Hour
	// operationLockReleaseTimeout bounds detached cleanup after cancellation of the parent operation.
	// RU: operationLockReleaseTimeout ограничивает независимую очистку после отмены основной операции.
	operationLockReleaseTimeout = 90 * time.Second
	// operationLockReleaseRetryInterval spaces bounded lock-release retries.
	// RU: operationLockReleaseRetryInterval задаёт паузу между ограниченными попытками освобождения блокировки.
	operationLockReleaseRetryInterval = time.Second
)

// attemptDocument records an immutable start marker for an in-progress backup.
// RU: attemptDocument фиксирует неизменяемую метку начала выполняемой копии.
type attemptDocument struct {
	SchemaVersion int       `json:"schemaVersion"`
	Kind          string    `json:"kind"`
	BackupID      string    `json:"backupId"`
	StartedAt     time.Time `json:"startedAt"`
}

// failureDocument records a coarse failure class without exposing source credentials or raw errors.
// RU: failureDocument фиксирует общий класс отказа без раскрытия исходных реквизитов и сырых ошибок.
type failureDocument struct {
	SchemaVersion int       `json:"schemaVersion"`
	Kind          string    `json:"kind"`
	OperationID   string    `json:"operationId"`
	FailureClass  string    `json:"failureClass"`
	FailedAt      time.Time `json:"failedAt"`
}

// New rejects missing dependencies and creates one runner with a UTC clock for operation receipts.
// RU: New отклоняет отсутствие зависимостей и создаёт runner с UTC-часами для квитанций операций.
func New(postgres *postgresbackup.Manager, repository *s3backup.Repository, credentials configspec.Credentials,
	workDirectory, controllerVersion, releaseRevision string, observer Observer) (*Runner, error) {
	if postgres == nil || repository == nil || observer == nil || workDirectory == "" ||
		controllerVersion == "" || releaseRevision == "" {
		return nil, errors.New("backup runner configuration is invalid")
	}
	return &Runner{postgres: postgres, repository: repository, credentials: credentials,
		workDirectory: workDirectory, controllerVersion: controllerVersion,
		releaseRevision: releaseRevision, observer: observer, now: func() time.Time { return time.Now().UTC() }}, nil
}

// Check validates the destination and all declared S3 and PostgreSQL sources before work.
// RU: Check проверяет назначение и все объявленные S3/PostgreSQL-источники до начала работы.
func (runner *Runner) Check(ctx context.Context) error {
	if err := runner.repository.Check(ctx, runner.credentials.ObjectStores); err != nil {
		return err
	}
	return runner.postgres.Check(ctx, runner.credentials.Databases)
}

// Backup locks the repository, snapshots each source, copies exact objects and publishes verification after readback.
// RU: Backup блокирует репозиторий, снимает копии источников и публикует проверку только после точного перечитывания.
func (runner *Runner) Backup(ctx context.Context) (BackupResult, error) {
	return runner.backup(ctx, nil)
}

// backup holds a single repository lease across the final review, publication and any reviewed retention.
// RU: backup удерживает одну блокировку репозитория от сверки плана до публикации и согласованной очистки.
func (runner *Runner) backup(ctx context.Context, approval *retentionApproval) (result BackupResult, resultErr error) {
	stage := "lock_acquire"
	defer func() {
		if resultErr != nil {
			resultErr = &backupOperationFailure{stage: stage, cause: resultErr}
		}
	}()
	startedAt := runner.now()
	backupID := newBackupID(startedAt)
	result.BackupID = backupID
	lock, err := runner.repository.AcquireOperationLock(ctx, "backup", backupID, startedAt, operationLockTTL)
	if err != nil {
		runner.observer.BackupFinished("error")
		return result, err
	}
	if approval != nil {
		stage = "review"
		review, reviewErr := runner.InspectRetention(ctx, approval.scope)
		if reviewErr == nil {
			reviewErr = approval.match(review)
		}
		if reviewErr != nil {
			runner.observer.BackupFinished("error")
			return result, errors.Join(reviewErr, releaseOperationLock(ctx, lock))
		}
	}
	defer func() {
		releaseErr := releaseOperationLock(ctx, lock)
		if resultErr == nil && releaseErr != nil {
			stage = "lock_release"
		}
		resultErr = errors.Join(resultErr, releaseErr)
		if resultErr == nil || (approval != nil && approval.created == backupID) {
			runner.observer.BackupFinished("success")
			runner.observer.SetLastSuccessfulBackup(result.CompletedAt)
			return
		}
		result.CompletedAt = time.Time{}
		runner.observer.BackupFinished("error")
		failureContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = runner.repository.PutJSON(failureContext,
			path.Join("backups", backupID, "failure.json"), failureDocument{
				SchemaVersion: 1, Kind: "kodex-backup-failure", OperationID: backupID,
				FailureClass: "backup", FailedAt: runner.now(),
			})
	}()
	stage = "workspace"
	directory := filepath.Join(runner.workDirectory, backupID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return result, errors.New("create backup attempt workspace")
	}
	defer os.RemoveAll(directory)
	stage = "attempt_record"
	if _, err := runner.repository.PutJSON(ctx, path.Join("backups", backupID, "attempt.json"), attemptDocument{
		SchemaVersion: 1, Kind: "kodex-backup-attempt", BackupID: backupID, StartedAt: startedAt,
	}); err != nil {
		return result, fmt.Errorf("record backup attempt: %w", err)
	}
	databases := make([]manifest.Database, 0, len(runner.credentials.Databases))
	for _, database := range runner.credentials.Databases {
		stage = "database_snapshot"
		snapshot, err := runner.postgres.Backup(ctx, database, directory)
		if err != nil {
			runner.observer.DatabaseCompleted("backup", "error")
			return result, err
		}
		stage = "database_store"
		dump, err := runner.repository.PutFile(ctx, path.Join("backups", backupID, "postgres", database.Name+".dump"),
			"application/vnd.postgresql.custom", snapshot.DumpPath, snapshot.DumpDigest, snapshot.DumpSize)
		if err != nil {
			runner.observer.DatabaseCompleted("backup", "error")
			return result, fmt.Errorf("store PostgreSQL dump %s: %w", database.Name, err)
		}
		schema, err := runner.repository.PutFile(ctx, path.Join("backups", backupID, "postgres", database.Name+".schema.sql"),
			"application/sql", snapshot.SchemaPath, snapshot.SchemaDigest, snapshot.SchemaSize)
		if err != nil {
			runner.observer.DatabaseCompleted("backup", "error")
			return result, fmt.Errorf("store PostgreSQL schema %s: %w", database.Name, err)
		}
		runner.observer.DatabaseCompleted("backup", "success")
		stage = "workspace"
		if err := os.Remove(snapshot.DumpPath); err != nil {
			return result, fmt.Errorf("remove PostgreSQL dump workspace %s: failed", database.Name)
		}
		if err := os.Remove(snapshot.SchemaPath); err != nil {
			return result, fmt.Errorf("remove PostgreSQL schema workspace %s: failed", database.Name)
		}
		databases = append(databases, manifest.Database{
			Name: snapshot.Name, Engine: "postgresql", ServerVersion: snapshot.ServerVersion,
			SchemaKind: snapshot.SchemaKind, SchemaVersion: snapshot.SchemaVersion,
			SchemaChecksum: snapshot.SchemaDigest, SnapshotStarted: snapshot.StartedAt,
			SnapshotFinished: snapshot.FinishedAt, Dump: dump, Schema: schema,
		})
	}
	stage = "object_copy"
	objects, err := runner.repository.CopyPlatformObjects(ctx, backupID, directory, runner.credentials.ObjectStores)
	for range objects {
		runner.observer.ObjectCompleted("backup", "success")
	}
	if err != nil {
		runner.observer.ObjectCompleted("backup", "error")
		return result, err
	}
	stage = "manifest_store"
	completedAt := runner.now()
	value := manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion, Kind: "kodex-backup", BackupID: backupID,
		State: "complete", ControllerVersion: runner.controllerVersion, ReleaseRevision: runner.releaseRevision,
		StartedAt: startedAt, CompletedAt: completedAt, ConsistencyModel: manifest.BoundedCrashConsistencyModel,
		ConsistencyStarted: startedAt, ConsistencyFinished: completedAt, Databases: databases, PlatformObjects: objects,
		DatabaseCount: len(databases), PlatformObjectCount: len(objects),
	}
	if err := value.Validate(); err != nil {
		return result, err
	}
	manifestReceipt, err := runner.repository.PutJSON(ctx, path.Join("backups", backupID, "manifest.json"), value)
	if err != nil {
		return result, fmt.Errorf("store immutable backup manifest: %w", err)
	}
	stage = "payload_verify"
	if err := runner.repository.Verify(ctx, value, manifestReceipt, directory); err != nil {
		return result, fmt.Errorf("independent backup readback: %w", err)
	}
	verification := manifest.Verification{SchemaVersion: manifest.SchemaVersion, Kind: "kodex-backup-verification",
		BackupID: backupID, Manifest: manifestReceipt, VerifiedAt: runner.now(),
		ObjectCount: len(databases)*2 + len(objects) + 1}
	stage = "receipt_ensure"
	if err := runner.repository.EnsureVerification(ctx, value, manifestReceipt, verification); err != nil {
		return result, fmt.Errorf("store backup verification receipt: %w", err)
	}
	result.CompletedAt = completedAt
	if approval != nil {
		stage = "retention"
		approval.created = backupID
		return result, runner.retainLocked(ctx, approval.scope.Policy, approval, nil)
	}
	return result, nil
}

// Verify rechecks a manifest and all versioned payloads before ensuring its independent verification receipt.
// RU: Verify повторно сверяет манифест и все версионированные данные до записи независимой квитанции проверки.
func (runner *Runner) Verify(ctx context.Context, backupID string) error {
	return runner.verify(ctx, backupID, "")
}

// VerifyReviewed requires the operator's reviewed manifest identity before the first write to the repository.
// VerifyReviewed требует отпечаток просмотренного манифеста ещё до захвата блокировки репозитория.
func (runner *Runner) VerifyReviewed(ctx context.Context, backupID, expected string) error {
	if expected == "" {
		return errors.New("reviewed manifest digest is required")
	}
	return runner.verify(ctx, backupID, expected)
}

// reviewedManifestDigest binds the exact S3 version and content without disclosing the object locator.
// reviewedManifestDigest связывает версию S3 и содержимое, не раскрывая адрес объекта.
func reviewedManifestDigest(receipt manifest.Receipt) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(receipt.ChecksumSHA256+"\n"+receipt.VersionID)))
}

// verify compares the reviewed identity under the same lock as the payload check and immutable receipt write.
// verify сравнивает отпечаток под той же блокировкой, что защищает проверку данных и запись квитанции.
func (runner *Runner) verify(ctx context.Context, backupID, expected string) (resultErr error) {
	lock, err := runner.repository.AcquireOperationLock(ctx, "verify", backupID, runner.now(), operationLockTTL)
	if err != nil {
		return verificationFailure("lock_acquire", err)
	}
	defer func() {
		resultErr = errors.Join(resultErr, verificationFailure("lock_release", releaseOperationLock(ctx, lock)))
	}()
	value, receipt, err := runner.repository.LoadManifest(ctx, backupID)
	if err != nil {
		return verificationFailure("manifest_load", err)
	}
	if expected != "" && reviewedManifestDigest(receipt) != expected {
		return verificationFailure("manifest_load", errors.New("reviewed manifest changed"))
	}
	if err := runner.repository.Verify(ctx, value, receipt, runner.workDirectory); err != nil {
		return verificationFailure("payload_verify", err)
	}
	verification := manifest.Verification{SchemaVersion: manifest.SchemaVersion, Kind: "kodex-backup-verification",
		BackupID: backupID, Manifest: receipt, VerifiedAt: runner.now(),
		ObjectCount: len(value.Databases)*2 + len(value.PlatformObjects) + 1}
	return verificationFailure("receipt_ensure", runner.repository.EnsureVerification(ctx, value, receipt, verification))
}

// Retain deletes only policy-selected backups after a successful restore point exists, counting partial deletions.
// RU: Retain удаляет лишь выбранные политикой копии при наличии проверенной точки восстановления и учитывает частичные удаления.
func (runner *Runner) Retain(ctx context.Context, policy Policy) error {
	return runner.retain(ctx, policy, nil)
}

// retain holds the existing operation lock across plan validation, deletion and interactive readback.
// RU: retain удерживает штатную блокировку при сверке плана, удалении и повторном интерактивном чтении.
func (runner *Runner) retain(ctx context.Context, policy Policy, approval *retentionApproval) (resultErr error) {
	lock, err := runner.repository.AcquireOperationLock(ctx, "retention", newBackupID(runner.now()),
		runner.now(), operationLockTTL)
	if err != nil {
		runner.observer.RetentionFinished("error", 0)
		return err
	}
	return runner.retainLocked(ctx, policy, approval, lock)
}

// retainLocked validates and applies retention, releasing only an independent retention lock owned by this call.
// RU: retainLocked сверяет и применяет правила, освобождая только собственную блокировку отдельной очистки.
func (runner *Runner) retainLocked(ctx context.Context, policy Policy, approval *retentionApproval, owned *s3backup.OperationLock) (resultErr error) {
	outcome := "error"
	deleted := 0
	defer func() {
		if owned != nil {
			resultErr = errors.Join(resultErr, releaseOperationLock(ctx, owned))
		}
		if resultErr != nil {
			outcome = "error"
		}
		runner.observer.RetentionFinished(outcome, deleted)
	}()
	values, drilled, err := runner.repository.Catalog(ctx)
	if err != nil {
		return err
	}
	var selected []string
	if approval == nil {
		selected, err = selectRetention(values, drilled, runner.now(), policy, false)
		if errors.Is(err, retention.ErrNoVerifiedRestorePoint) {
			outcome = "protected"
			return nil
		}
		if err != nil {
			return err
		}
	} else {
		review, err := runner.makeReview(values, drilled, approval.scope, approval.created)
		if err != nil {
			return err
		}
		if err := approval.match(review); err != nil {
			return err
		}
		if review.Protected {
			outcome = "protected"
			return nil
		}
		selected = review.Delete
	}
	for _, backupID := range selected {
		if err := runner.repository.DeleteBackup(ctx, backupID); err != nil {
			return err
		}
		deleted++
	}
	if approval != nil {
		after, _, err := runner.repository.Catalog(ctx)
		if err != nil {
			return err
		}
		if err := verifyRemainder(values, after, selected); err != nil {
			return err
		}
	}
	outcome = "success"
	return nil
}

// RestoreDrill binds targets to owner approval, refuses prior terminal failures and verifies isolated restored data.
// RU: RestoreDrill связывает цели с подтверждением владельца, отклоняет прежние terminal-отказы и проверяет восстановленные данные.
func (runner *Runner) RestoreDrill(ctx context.Context, approval configspec.RestoreApproval, targets configspec.RestoreTargets) error {
	return runner.restoreDrill(ctx, approval, targets, "")
}

// RestoreReviewed binds a desktop restore to the exact reviewed manifest version and content.
// RU: RestoreReviewed привязывает пробу из мастера к точной версии и содержимому проверенного манифеста.
func (runner *Runner) RestoreReviewed(ctx context.Context, approval configspec.RestoreApproval, targets configspec.RestoreTargets, expected string) error {
	if expected == "" {
		return errors.New("reviewed manifest digest is required")
	}
	return runner.restoreDrill(ctx, approval, targets, expected)
}

// admitRestoreIntent checks the full isolated target set for reviewed jobs, then rechecks
// the deadline so a successful but slow preflight cannot authorize a late write.
// RU: admitRestoreIntent проверяет все цели задания мастера и повторно сверяет срок,
// чтобы затянувшаяся проверка не разрешила запись после истечения допуска.
func (runner *Runner) admitRestoreIntent(ctx context.Context, approval configspec.RestoreApproval, targets configspec.RestoreTargets,
	reviewed bool, check func(context.Context, configspec.RestoreTargets) error) error {
	if err := configspec.RequireFreshRestoreApproval(approval, runner.now()); err != nil {
		return err
	}
	if reviewed {
		if err := check(ctx, targets); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return configspec.RequireFreshRestoreApproval(approval, runner.now())
}

// restoreDrill checks the optional manifest pin under lock before accepting prior success or writing intent.
// RU: restoreDrill сверяет заданную версию под блокировкой до признания прежнего успеха и записи намерения.
func (runner *Runner) restoreDrill(ctx context.Context, approval configspec.RestoreApproval, targets configspec.RestoreTargets, expected string) (resultErr error) {
	now := runner.now()
	if err := configspec.RequireFreshRestoreApproval(approval, now); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, approval.ExpiresAt.Sub(now))
	defer cancel()
	defer func() {
		if resultErr == nil {
			runner.observer.RestoreFinished("success")
			return
		}
		runner.observer.RestoreFinished("error")
	}()
	targetDigest, err := configspec.FingerprintTargets(targets)
	if err != nil || targetDigest != approval.TargetSetSHA256 {
		return errors.New("restore target fingerprint does not match owner approval")
	}
	lock, err := runner.repository.AcquireOperationLock(ctx, "restore", approval.RestoreID,
		runner.now(), operationLockTTL)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, releaseOperationLock(ctx, lock)) }()
	requestDigest := manifest.RequestDigest(approval.ApprovalID, approval.RestoreID, approval.BackupID, targetDigest)
	successKey := path.Join("backups", approval.BackupID, "restore-drills", approval.RestoreID+".json")
	value, receipt, err := runner.repository.LoadVerifiedManifest(ctx, approval.BackupID)
	if err != nil {
		return err
	}
	if expected != "" && reviewedManifestDigest(receipt) != expected {
		return errors.New("reviewed restore manifest changed")
	}
	if exists, err := runner.repository.Exists(ctx, successKey); err != nil {
		return err
	} else if exists {
		drill, err := runner.repository.LoadRestoreDrill(ctx, successKey, value)
		if err != nil || drill.RestoreID != approval.RestoreID || drill.ApprovalID != approval.ApprovalID ||
			drill.RequestSHA256 != requestDigest || drill.TargetSetSHA256 != targetDigest {
			return errors.New("existing restore drill does not match owner approval")
		}
		runner.observer.SetLastVerifiedRestore(drill.CompletedAt)
		return nil
	}
	failureKey := path.Join("restores", approval.RestoreID, "failure.json")
	if exists, err := runner.repository.Exists(ctx, failureKey); err != nil {
		return err
	} else if exists {
		return errors.New("restore attempt is terminally failed; a new owner approval is required")
	}
	intent := manifest.RestoreIntent{SchemaVersion: manifest.SchemaVersion, Kind: "kodex-restore-intent",
		RestoreID: approval.RestoreID, ApprovalID: approval.ApprovalID, BackupID: approval.BackupID,
		RequestSHA256: requestDigest, TargetSetSHA256: targetDigest, CreatedAt: runner.now()}
	if err := runner.admitRestoreIntent(ctx, approval, targets, expected != "", runner.PreflightRestore); err != nil {
		return err
	}
	if err := runner.repository.EnsureRestoreIntent(ctx, intent); err != nil {
		return err
	}
	defer func() {
		if resultErr == nil {
			return
		}
		failureContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = runner.repository.PutJSON(failureContext, failureKey, failureDocument{
			SchemaVersion: 1, Kind: "kodex-restore-failure", OperationID: approval.RestoreID,
			FailureClass: "restore", FailedAt: runner.now(),
		})
	}()
	directory := filepath.Join(runner.workDirectory, "restore-"+approval.RestoreID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return errors.New("create restore workspace")
	}
	defer os.RemoveAll(directory)
	targetByName := make(map[string]configspec.RestoreDatabase, len(targets.Databases))
	for _, target := range targets.Databases {
		targetByName[target.Name] = target
	}
	if len(value.Databases) != len(targetByName) {
		return errors.New("restore database target set is incomplete")
	}
	readbacks := make([]manifest.RestoreDatabase, 0, len(value.Databases))
	for _, database := range value.Databases {
		target, targetExists := targetByName[database.Name]
		if !targetExists {
			return errors.New("restore database target does not match backup manifest")
		}
		source := configspec.Database{SchemaKind: database.SchemaKind}
		if database.SchemaKind == "declared" {
			source.DeclaredSchemaVersion = strings.TrimPrefix(database.SchemaVersion, "declared:")
		}
		dumpPath := filepath.Join(directory, database.Name+".dump")
		if err := runner.repository.Download(ctx, database.Dump, dumpPath); err != nil {
			return err
		}
		if err := configspec.RequireFreshRestoreApproval(approval, runner.now()); err != nil {
			return err
		}
		readback, err := runner.postgres.Restore(ctx, target, source, dumpPath, database.SchemaVersion)
		if err != nil {
			runner.observer.DatabaseCompleted("restore", "error")
			return err
		}
		runner.observer.DatabaseCompleted("restore", "success")
		if err := os.Remove(dumpPath); err != nil {
			return errors.New("remove restored PostgreSQL dump workspace")
		}
		readbacks = append(readbacks, manifest.RestoreDatabase{Name: readback.Name,
			SchemaVersion: readback.SchemaVersion, TargetDigest: readback.TargetDigest})
	}
	if err := configspec.RequireFreshRestoreApproval(approval, runner.now()); err != nil {
		return err
	}
	objects, err := runner.repository.RestorePlatformObjects(ctx, value, targets.ObjectStore, directory)
	for range objects {
		runner.observer.ObjectCompleted("restore", "success")
	}
	if err != nil {
		runner.observer.ObjectCompleted("restore", "error")
		return err
	}
	sort.Slice(readbacks, func(i, j int) bool { return readbacks[i].Name < readbacks[j].Name })
	drill := manifest.RestoreDrill{SchemaVersion: manifest.SchemaVersion, Kind: "kodex-restore-drill",
		RestoreID: approval.RestoreID, ApprovalID: approval.ApprovalID, BackupID: approval.BackupID,
		RequestSHA256: requestDigest, TargetSetSHA256: targetDigest, CompletedAt: runner.now(),
		Databases: readbacks, Objects: objects}
	if err := configspec.RequireFreshRestoreApproval(approval, runner.now()); err != nil {
		return err
	}
	if _, err := runner.repository.PutJSON(ctx, successKey, drill); err != nil {
		return err
	}
	if expected != "" {
		saved, err := runner.repository.LoadRestoreDrill(ctx, successKey, value)
		if err != nil || saved.RequestSHA256 != requestDigest || saved.TargetSetSHA256 != targetDigest ||
			saved.ApprovalID != approval.ApprovalID || saved.RestoreID != approval.RestoreID || !saved.CompletedAt.Equal(drill.CompletedAt) {
			return errors.New("reviewed restore receipt could not be confirmed")
		}
	}
	runner.observer.SetLastVerifiedRestore(drill.CompletedAt)
	return nil
}

// BackupResult identifies an attempt and carries its immutable manifest time after successful verification and release.
// RU: BackupResult идентифицирует попытку и содержит время неизменяемого манифеста после успешной проверки и освобождения блокировки.
type BackupResult struct {
	BackupID    string
	CompletedAt time.Time
}

// VerifiedAfter reports whether the result carries a verified backup newer than the supplied observation.
// RU: VerifiedAfter определяет, содержит ли результат проверенную копию новее переданного наблюдения.
func (result BackupResult) VerifiedAfter(observed time.Time) bool {
	return result.BackupID != "" && result.CompletedAt.After(observed)
}

// BackupSchedule joins the due verdict to the exact latest verified backup read in the same catalogue operation.
// RU: BackupSchedule связывает решение о сроке с последней проверенной копией, прочитанной в той же операции каталога.
type BackupSchedule struct {
	Due    bool
	Latest BackupResult
}

// Schedule compares the latest verified manifest time with the interval and returns the evidence used for that decision.
// RU: Schedule сравнивает время последнего проверенного манифеста с интервалом и возвращает свидетельство этого решения.
func (runner *Runner) Schedule(ctx context.Context, interval time.Duration) (BackupSchedule, error) {
	backupID, completedAt, _, err := runner.Readback(ctx)
	if err != nil {
		return BackupSchedule{}, err
	}
	return BackupSchedule{
		Due:    completedAt.IsZero() || !runner.now().Before(completedAt.Add(interval)),
		Latest: BackupResult{BackupID: backupID, CompletedAt: completedAt},
	}, nil
}

// Readback derives latest backup and drill times from the verified repository catalog.
// RU: Readback выводит времена последних копии и восстановления из проверенного каталога репозитория.
func (runner *Runner) Readback(ctx context.Context) (string, time.Time, time.Time, error) {
	values, drilled, err := runner.repository.Catalog(ctx)
	if err != nil {
		return "", time.Time{}, time.Time{}, err
	}
	var backupID string
	var lastBackup, lastRestore time.Time
	for _, value := range values {
		if value.CompletedAt.After(lastBackup) {
			backupID = value.BackupID
			lastBackup = value.CompletedAt
		}
		if drilled[value.BackupID].After(lastRestore) {
			lastRestore = drilled[value.BackupID]
		}
	}
	return backupID, lastBackup, lastRestore, nil
}

// newBackupID combines a UTC timestamp with a random eight-byte UUID prefix.
// RU: newBackupID соединяет UTC-время со случайными первыми восемью байтами UUID.
func newBackupID(now time.Time) string {
	id := uuid.New()
	return now.UTC().Format("20060102T150405Z") + "-" + fmt.Sprintf("%x", id[:8])
}

// releaseOperationLock detaches bounded lock cleanup from a potentially cancelled operation context.
// RU: releaseOperationLock отделяет ограниченную очистку блокировки от возможной отмены контекста операции.
func releaseOperationLock(ctx context.Context, lock *s3backup.OperationLock) error {
	releaseContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), operationLockReleaseTimeout)
	defer cancel()
	return retryOperationLockRelease(releaseContext, operationLockReleaseRetryInterval, lock.Release)
}

// retryOperationLockRelease repeats release until success or deadline and preserves the final observed error.
// RU: retryOperationLockRelease повторяет освобождение до успеха либо срока и сохраняет последнюю наблюдаемую ошибку.
func retryOperationLockRelease(ctx context.Context, retryInterval time.Duration,
	release func(context.Context) error) error {
	if release == nil || retryInterval <= 0 {
		return errors.New("backup repository operation lock release retry is invalid")
	}
	var lastErr error
	for {
		if lastErr != nil && ctx.Err() != nil {
			return lastErr
		}
		if err := release(ctx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		timer := time.NewTimer(retryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return lastErr
		case <-timer.C:
		}
	}
}
