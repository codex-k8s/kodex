// Package app composes backup-controller commands, readiness, workers and bounded shutdown.
// RU: Package app собирает команды backup-controller, готовность, workers и ограниченное завершение.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/codex-k8s/kodex/libs/go/httpserver"
	sharedobservability "github.com/codex-k8s/kodex/libs/go/observability"
	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/configspec"
	serviceobservability "github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/observability"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/postgresbackup"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/runner"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/s3backup"
)

// Run validates command configuration, handles fingerprint-only requests or starts the controller.
// RU: Run проверяет настройки команды, выполняет только вычисление fingerprint либо запускает контроллер.
func Run(lifecycle, shutdownBase context.Context, command, buildVersion string) error {
	config, err := loadConfig(command)
	if err != nil {
		return err
	}
	if command == "fingerprint-targets" {
		targets, err := configspec.LoadRestoreTargets(config.RestoreTargetsFile, config.Environment)
		if err != nil {
			return err
		}
		digest, err := configspec.FingerprintTargets(targets)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"targetSetSha256": digest})
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{}))
	sharedMetrics := sharedobservability.NewMetrics(metricsSubsystem, buildVersion, map[string]string{})
	metrics, err := serviceobservability.New(sharedMetrics)
	if err != nil {
		return errors.New("register backup-controller metrics")
	}
	controller, err := buildRunner(lifecycle, config, command, buildVersion, metrics)
	if err != nil {
		return err
	}
	if command != "serve" {
		return runOnce(lifecycle, controller, config, command)
	}
	return serve(lifecycle, shutdownBase, controller, config, sharedMetrics, metrics, logger)
}

// buildRunner selects the command's protected credential set and wires S3, PostgreSQL and business metrics.
// RU: buildRunner выбирает защищённые реквизиты команды и связывает S3, PostgreSQL и бизнес-метрики.
func buildRunner(ctx context.Context, config Config, command, buildVersion string,
	metrics *serviceobservability.Metrics) (*runner.Runner, error) {
	credentials := configspec.Credentials{SchemaVersion: 1}
	if command == "serve" || command == "backup" || command == "backup-reviewed" || command == "inspect-backup-policy" {
		loaded, err := configspec.LoadCredentials(config.CredentialsFile, config.Environment)
		if err != nil {
			return nil, err
		}
		credentials = loaded
	} else {
		loaded, err := configspec.LoadRepositoryCredentials(config.RepositoryCredentialsFile, config.Environment)
		if err != nil {
			return nil, err
		}
		credentials.Destination = loaded.Destination
	}
	destination, err := s3backup.NewClient(ctx, credentials.Destination)
	if err != nil {
		return nil, err
	}
	repository, err := s3backup.NewRepository(destination, config.RepositoryPrefix)
	if err != nil {
		return nil, err
	}
	postgres, err := postgresbackup.New(config.MaximumDatabaseBytes)
	if err != nil {
		return nil, err
	}
	return runner.New(postgres, repository, credentials, config.WorkDirectory,
		buildVersion, config.ReleaseRevision, metrics)
}

// runOnce executes one bounded backup, verify, retention or owner-approved restore-drill command.
// RU: runOnce выполняет одну ограниченную команду копирования, проверки, хранения либо подтверждённого восстановления.
func runOnce(ctx context.Context, controller *runner.Runner, config Config, command string) error {
	if command == "inspect-verification" {
		read, cancel := context.WithTimeout(ctx, config.BackupTimeout)
		defer cancel()
		result, err := controller.InspectVerification(read, config.BackupID)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if command == "list-verified" || command == "inspect-candidate" || command == "inspect-backup" || command == "inspect-restore-drill" || command == "preflight-restore" || command == "inspect-restore-targets" || command == "inspect-restore-cleanup" || command == "cleanup-restore-drill" {
		read, cancel := context.WithTimeout(ctx, config.StartupTimeout)
		defer cancel()
		var result any
		var err error
		switch command {
		case "list-verified":
			var ids []string
			ids, err = controller.ListVerifiedMetadata(read)
			result = struct {
				Complete  bool     `json:"complete"`
				BackupIDs []string `json:"backupIds"`
			}{Complete: true, BackupIDs: ids}
		case "inspect-candidate":
			result, err = controller.InspectCandidate(read, config.BackupID)
		case "inspect-backup":
			result, err = controller.InspectBackup(read, config.BackupID)
		case "inspect-restore-drill":
			result, err = controller.InspectRestore(read, config.BackupID, config.RestoreID, config.ExpectedApprovalID, config.ExpectedTargetSHA256)
		case "preflight-restore":
			targets, loadErr := configspec.LoadRestoreTargets(config.RestoreTargetsFile, config.Environment)
			if loadErr != nil {
				return loadErr
			}
			err = controller.PreflightRestore(read, targets)
			result = struct {
				State string `json:"state"`
			}{State: "EMPTY_TARGETS_READY"}
		case "inspect-restore-targets", "inspect-restore-cleanup", "cleanup-restore-drill":
			approval, loadErr := loadRestoreTargetApproval(command, config.RestoreApprovalFile, time.Now().UTC())
			if loadErr != nil {
				return loadErr
			}
			targets, loadErr := configspec.LoadRestoreTargets(config.RestoreTargetsFile, config.Environment)
			if loadErr != nil {
				return loadErr
			}
			mode := s3backup.TargetComplete
			if command == "cleanup-restore-drill" {
				mode = s3backup.TargetCleanup
			} else if command == "inspect-restore-cleanup" {
				mode = s3backup.TargetCleanupReadback
			}
			var count int
			count, err = controller.InspectRestoreTarget(read, approval, targets, mode)
			state := "RESTORED_CONTENT_PRESENT"
			if mode != s3backup.TargetComplete {
				state = "REMAINING"
				if count == 0 {
					state = "EMPTY"
				}
			}
			result = struct {
				Operation        string `json:"operation"`
				State            string `json:"state"`
				RemainingObjects int    `json:"remainingObjects"`
			}{Operation: command, State: state, RemainingObjects: count}
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	operation, cancel := context.WithTimeout(ctx, config.BackupTimeout)
	defer cancel()
	switch command {
	case "inspect-backup-policy", "inspect-retention", "backup-reviewed", "retain-reviewed":
		scope := runner.RetentionScope{Policy: runner.Policy{MinimumAge: config.RetentionMinimumAge, Keep: config.RetentionKeep},
			Environment: config.Environment, Prefix: config.RepositoryPrefix, Backup: command == "inspect-backup-policy" || command == "backup-reviewed"}
		if command == "inspect-backup-policy" || command == "inspect-retention" {
			result, err := controller.InspectRetention(operation, scope)
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(result)
		}
		id, err := controller.ApplyReviewed(operation, scope, config.ReviewedRetentionSHA256)
		return writeReviewedResult(json.NewEncoder(os.Stdout), id, config.ReviewedRetentionSHA256, err)
	case "backup":
		if err := controller.Check(operation); err != nil {
			return err
		}
		if _, err := controller.Backup(operation); err != nil {
			return err
		}
		return controller.Retain(operation, runner.Policy{MinimumAge: config.RetentionMinimumAge, Keep: config.RetentionKeep})
	case "verify-reviewed":
		return controller.VerifyReviewed(operation, config.BackupID, config.ReviewedManifestSHA256)
	case "verify":
		return controller.Verify(operation, config.BackupID)
	case "retain":
		return controller.Retain(operation, runner.Policy{MinimumAge: config.RetentionMinimumAge, Keep: config.RetentionKeep})
	case "restore-drill", "restore-drill-reviewed":
		approval, err := configspec.LoadRestoreApproval(config.RestoreApprovalFile, time.Now().UTC())
		if err != nil {
			return err
		}
		targets, err := configspec.LoadRestoreTargets(config.RestoreTargetsFile, config.Environment)
		if err != nil {
			return err
		}
		if command == "restore-drill-reviewed" {
			expires, parseErr := time.Parse(time.RFC3339Nano, config.ExpectedApprovalExpiry)
			if parseErr != nil || !approval.ExpiresAt.Equal(expires) ||
				config.Environment != "staging" || approval.ApprovalID != config.ExpectedApprovalID || approval.RestoreID != config.RestoreID ||
				approval.BackupID != config.BackupID || approval.TargetSetSHA256 != config.ExpectedTargetSHA256 {
				return errors.New("reviewed restore approval binding changed")
			}
			return controller.RestoreReviewed(operation, approval, targets, config.ReviewedManifestSHA256)
		}
		return controller.RestoreDrill(operation, approval, targets)
	default:
		return errors.New("backup-controller one-shot command is invalid")
	}
}

// serve passes the startup barrier before exposing readiness and joining technical and backup workers at shutdown.
// RU: serve проходит стартовый барьер до публикации готовности и дожидается технического и backup workers при остановке.
func serve(lifecycle, shutdownBase context.Context, controller *runner.Runner, config Config,
	sharedMetrics *sharedobservability.Metrics, metrics *serviceobservability.Metrics, logger *slog.Logger) error {
	startup, cancelStartup := context.WithTimeout(lifecycle, config.StartupTimeout)
	defer cancelStartup()
	if err := controller.Check(startup); err != nil {
		return fmt.Errorf("backup-controller startup barrier failed: %w", err)
	}
	readiness := serviceruntime.NewReadiness()
	readiness.Set(true, "ready")
	sharedMetrics.SetReady(true)
	status := newStatusStore()
	backupID, lastBackup, lastRestore, err := controller.Readback(startup)
	if err != nil {
		return fmt.Errorf("backup-controller startup readback failed: %w", err)
	}
	status.initialize(backupID, lastBackup)
	if !lastBackup.IsZero() {
		metrics.SetLastSuccessfulBackup(lastBackup)
	}
	if !lastRestore.IsZero() {
		metrics.SetLastVerifiedRestore(lastRestore)
	}
	technical, err := httpserver.New(httpserver.Config{
		Address: config.TechnicalListen, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaximumHeaderBytes: 32 << 10,
		MaximumConnections: 128,
	}, readiness, sharedMetrics.PrometheusHandler(), httpserver.ExactGETRoute{
		Path: "/status", ContentType: "application/json", Handler: status,
	})
	if err != nil {
		return err
	}
	if err := technical.Listen(); err != nil {
		return err
	}
	workers := serviceruntime.StartWorkers(lifecycle,
		technical.Worker(),
		monitorReadiness(controller, readiness, sharedMetrics, metrics, logger, config),
		runBackupLoop(controller, metrics, status, logger, config),
	)
	err = workers.Wait(context.WithoutCancel(lifecycle))
	readiness.Set(false, "stopping")
	sharedMetrics.SetReady(false)
	workers.Stop()
	shutdownErr := serviceruntime.RunShutdown(shutdownBase,
		serviceruntime.ShutdownOperation{Name: "backup workers", Timeout: config.ShutdownTimeout / 2, Run: workers.Wait},
		serviceruntime.ShutdownOperation{Name: "technical HTTP", Timeout: config.ShutdownTimeout / 2, Run: technical.Shutdown},
	)
	return errors.Join(err, shutdownErr)
}

// monitorReadiness periodically checks dependencies and readback before updating readiness and last-success gauges.
// RU: monitorReadiness периодически проверяет зависимости и readback до обновления готовности и метрик последних успехов.
func monitorReadiness(controller *runner.Runner, readiness *serviceruntime.Readiness,
	sharedMetrics *sharedobservability.Metrics, serviceMetrics *serviceobservability.Metrics,
	logger *slog.Logger, config Config) serviceruntime.Worker {
	return func(ctx context.Context) error {
		ticker := time.NewTicker(config.ReadinessInterval)
		defer ticker.Stop()
		for {
			check, cancel := context.WithTimeout(ctx, config.StartupTimeout)
			err := controller.Check(check)
			if err == nil {
				_, lastBackup, lastRestore, readbackErr := controller.Readback(check)
				err = readbackErr
				if !lastBackup.IsZero() {
					serviceMetrics.SetLastSuccessfulBackup(lastBackup)
				}
				if !lastRestore.IsZero() {
					serviceMetrics.SetLastVerifiedRestore(lastRestore)
				}
			}
			cancel()
			if err == nil {
				if readiness.Set(true, "ready") {
					logger.InfoContext(ctx, "backup controller readiness restored")
				}
				sharedMetrics.SetReady(true)
			} else {
				if readiness.Set(false, "dependency_unavailable") {
					logger.With(errorclass.Cause(err)).WarnContext(ctx, "backup controller readiness lost", "error_class", "dependency")
				}
				sharedMetrics.SetReady(false)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	}
}

// backupCycleController supplies the schedule check, backup and retention operations of the periodic cycle.
// RU: backupCycleController предоставляет проверку расписания, копирование и хранение для периодического цикла.
type backupCycleController interface {
	// Schedule reads the due verdict and latest verified backup together.
	// RU: Schedule читает решение о сроке и последнюю проверенную копию вместе.
	Schedule(context.Context, time.Duration) (runner.BackupSchedule, error)
	// Backup returns the attempt identifier and verified completion evidence on success.
	// RU: Backup возвращает идентификатор попытки и при успехе свидетельство проверенного завершения.
	Backup(context.Context) (runner.BackupResult, error)
	// Retain applies the configured retention policy after a successful backup.
	// RU: Retain применяет настроенную политику хранения после успешного копирования.
	Retain(context.Context, runner.Policy) error
}

// runBackupLoop schedules due backups, accounts for retention after success and reports degraded transitions.
// RU: runBackupLoop запускает положенные по сроку копии, учитывает retention после успеха и сообщает о деградации.
func runBackupLoop(controller backupCycleController, metrics *serviceobservability.Metrics,
	status *statusStore, logger *slog.Logger, config Config) serviceruntime.Worker {
	return func(ctx context.Context) error {
		interval := config.BackupInterval / 12
		if interval > 15*time.Minute {
			interval = 15 * time.Minute
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var previousFailure, operationFailure backupCycleFailure
		for {
			operation, cancel := context.WithTimeout(ctx, config.BackupTimeout)
			schedule, err := controller.Schedule(operation, config.BackupInterval)
			cycleErr := err
			failure := operationFailure
			switch {
			case err != nil:
				failure = backupCycleFailure{stage: "schedule_read"}
				status.record(failure, false, runner.BackupResult{})
			case schedule.Due:
				if status.record(operationFailure, true, schedule.Latest) {
					metrics.SetLastSuccessfulBackup(schedule.Latest.CompletedAt)
				}
				backup, backupErr := controller.Backup(operation)
				cycleErr = backupErr
				backupSucceeded := backupErr == nil
				failure = backupCycleFailure{stage: runner.BackupFailureStage(backupErr)}
				if failure.stage == "lock_acquire" {
					failure.reason = s3backup.OperationLockFailureReason(backupErr)
				}
				if backupSucceeded {
					if err := controller.Retain(operation, runner.Policy{
						MinimumAge: config.RetentionMinimumAge, Keep: config.RetentionKeep,
					}); err != nil {
						cycleErr = err
						failure.stage = "retention"
					}
				}
				operationFailure = failure
				status.record(failure, false, backup)
			default:
				if operationFailure.reason == s3backup.LockFailureBusy && schedule.Latest.VerifiedAfter(status.lastVerifiedAt()) {
					operationFailure = backupCycleFailure{}
				}
				failure = operationFailure
				if status.record(failure, false, schedule.Latest) {
					metrics.SetLastSuccessfulBackup(schedule.Latest.CompletedAt)
				}
				metrics.BackupFinished("skipped")
			}
			cancel()
			if previousFailure != failure {
				if failure.stage == "" {
					logger.InfoContext(ctx, "backup controller cycle restored")
				} else {
					attributes := []slog.Attr{slog.String("error_class", "backup"), slog.String("failure_stage", failure.stage)}
					if failure.reason != "" {
						attributes = append(attributes, slog.String("failure_reason", failure.reason))
					}
					if cycleErr != nil {
						attributes = append(attributes, errorclass.Cause(cycleErr))
					}
					logger.LogAttrs(ctx, slog.LevelWarn, "backup controller cycle degraded", attributes...)
				}
				previousFailure = failure
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	}
}

// writeReviewedResult exposes the verified ID even when retention fails and keeps the command unsuccessful.
// RU: writeReviewedResult возвращает проверенный ID даже при сбое хранения и сохраняет ошибку команды.
func writeReviewedResult(encoder *json.Encoder, id, digest string, operationErr error) error {
	if operationErr != nil && id == "" {
		return operationErr
	}
	response := map[string]string{"backupId": id, "digest": digest}
	if operationErr != nil {
		response["status"] = "BACKUP_VERIFIED_RETENTION_UNCONFIRMED"
	}
	return errors.Join(operationErr, encoder.Encode(response))
}
