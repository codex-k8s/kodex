package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"time"

	"github.com/pressly/goose/v3"
)

const (
	// workspaceBackupUpgradeCommand selects the explicit stopped-owner compatibility path, never ordinary up.
	// workspaceBackupUpgradeCommand выбирает явный compatibility path остановленного owner, а не обычный up.
	workspaceBackupUpgradeCommand = "up-workspace-backup-compatible"
	// githubBackupUpgradeCommand selects only the exact043 backup ACL maintenance boundary before immutable044; it does not replay an applied migration.
	// githubBackupUpgradeCommand выбирает только точную043 backup ACL maintenance boundary перед неизменной044; применённая миграция не повторяется.
	githubBackupUpgradeCommand = "up-github-repository-scope-backup-compatible"
	// sentryUpgradeCommand applies only045, even when later migration files are present in the same image.
	// sentryUpgradeCommand применяет только045, даже если image содержит файлы последующих миграций.
	sentryUpgradeCommand = "up-sentry-observability"
	// sentryBackupUpgradeCommand requires exact canonical044/045 and independent bounded ACL cleanup without replaying an applied045.
	// sentryBackupUpgradeCommand требует exact canonical044/045 и независимый bounded ACL cleanup без повторного применения045.
	sentryBackupUpgradeCommand = "up-sentry-observability-backup-maintenance"
	// telegramUpgradeCommand clamps normal migration to046 even when later source migrations exist.
	// telegramUpgradeCommand ограничивает normal migration схемой046 даже при наличии следующих source migrations.
	telegramUpgradeCommand = "up-telegram-notifications"
	// telegramBackupUpgradeCommand admits only canonical045/046, retaining exact grants and independent bounded cleanup.
	// telegramBackupUpgradeCommand допускает только canonical045/046, сохраняя exact grants и независимый bounded cleanup.
	telegramBackupUpgradeCommand = "up-telegram-notifications-backup-maintenance"
	// workspaceBackupRestoreCommand repairs only the closed backup SELECT set after an interrupted maintenance command.
	// workspaceBackupRestoreCommand восстанавливает только закрытый набор backup SELECT после прерванного обслуживания.
	workspaceBackupRestoreCommand = "restore-workspace-backup-acl"
	// workspaceBackupCleanupBudget gives ACL restoration its own bounded context after caller cancellation.
	// workspaceBackupCleanupBudget выделяет восстановлению ACL отдельный ограниченный context после отмены caller.
	workspaceBackupCleanupBudget = 30 * time.Second
)

// workspaceBackupStatements embeds only fixed maintenance SQL and a read-only version selector.
// No caller-supplied query, role, schema or target table can enter this registry.
// workspaceBackupStatements встраивает только fixed maintenance SQL и read-only selector версии.
// Caller не может передать в реестр запрос, роль, схему или целевую таблицу.
//
//go:embed workspace_backup_sql/*.sql
var workspaceBackupStatements embed.FS

// validPostgresCommand closes dispatch over the existing diagnostic commands and registered exact maintenance operations.
// validPostgresCommand замыкает dispatch на прежние diagnostic commands и зарегистрированные точные maintenance operations.
func validPostgresCommand(command string) bool {
	switch command {
	case artifactRetentionGrantCommand, workflowFileProvenanceCommand, personalIntegrationsUpgradeCommand, personalIntegrationsBackupUpgradeCommand:
		return true
	case inspectBackupACLCommand, repairBackupACLCommand:
		return true
	case "check", "up", "status", workspaceBackupUpgradeCommand, githubBackupUpgradeCommand, sentryUpgradeCommand, sentryBackupUpgradeCommand, telegramUpgradeCommand, telegramBackupUpgradeCommand, workspaceBackupRestoreCommand:
		return true
	default:
		return false
	}
}

// executeWorkspaceBackupStatement commits one exact ACL transition; failed or unknown commits are never retried.
// Catalog and authority failures roll back the same transaction, including every preceding REVOKE.
// executeWorkspaceBackupStatement фиксирует один exact ACL transition; ошибочный либо неизвестный commit не повторяется.
// Catalog и authority failures откатывают ту же транзакцию, включая все предшествующие REVOKE.
func executeWorkspaceBackupStatement(ctx context.Context, database *sql.DB, filename string) error {
	statement, err := workspaceBackupStatements.ReadFile("workspace_backup_sql/" + filename)
	if err != nil {
		return err
	}
	tx, err := database.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, string(statement)); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// restoreWorkspaceBackupACL admits only known committed schema heads and then validates the applicable schema and privileges in the write transaction.
// A late failure preserves the prior grants by rollback; an unknown schema never receives a compatibility fallback.
// restoreWorkspaceBackupACL принимает только известные committed schema heads и проверяет applicable schema и privileges в write transaction.
// Поздний отказ сохраняет прежние grants через rollback; неизвестная схема не получает compatibility fallback.
func restoreWorkspaceBackupACL(ctx context.Context, database *sql.DB) error {
	selector, err := workspaceBackupStatements.ReadFile("workspace_backup_sql/version.sql")
	if err != nil {
		return err
	}
	var version int64
	if err := database.QueryRowContext(ctx, string(selector)).Scan(&version); err != nil {
		return err
	}
	file, err := workspaceBackupRestoreFile(version)
	if err != nil {
		return err
	}
	return executeWorkspaceBackupStatement(ctx, database, file)
}

// workspaceBackupRestoreFile limits both ordinary and reviewed repairs to the same registered schema versions.
// RU: workspaceBackupRestoreFile допускает для обоих вариантов ремонта только один реестр версий схемы.
func workspaceBackupRestoreFile(version int64) (string, error) {
	switch version {
	case 20261026001500, 20261026001600, 20261026001700, 20261027000100, 20261028000100, 20261029000100, 20261029000200, 20261029000300, 20261030000100, 20261105000100, 20261106000100, 20261107000100, 20261108000100, 20261109000100, 20261113000100, 20261114120000, 20261114130000, 20261114140000, 20261114150000, 20261114160000, 20261114170000:
		return fmt.Sprintf("restore_%d.sql", version), nil
	default:
		return "", errors.New("workspace backup restore schema is not registered")
	}
}

// upgradeWorkspaceWithBackupCompatibility temporarily removes only the approved backup SELECT set, runs Goose once, and restores it.
// Successful normalization is followed by bounded restoration even when migration fails or the caller cancels.
// An unknown normalization commit stops before Goose; the operator must inspect and use the exact restore command.
// upgradeWorkspaceWithBackupCompatibility временно снимает только разрешённый backup SELECT, запускает Goose один раз и возвращает его.
// После успешной normalization bounded restoration выполняется даже при ошибке migration или отмене caller.
// Неизвестный normalization commit останавливает вход в Goose; оператор проверяет outcome и использует exact restore command.
func upgradeWorkspaceWithBackupCompatibility(ctx context.Context, database *sql.DB) error {
	return executeWorkspaceBackupUpgrade(ctx, database, func(ctx context.Context, database *sql.DB) error {
		return goose.UpToContext(ctx, database, "migrations", 20261028000100)
	})
}

// executeWorkspaceBackupUpgrade keeps the single migration effect separate from independently cancellable ACL cleanup.
// Its callback seam permits native cancellation tests without substituting database transactions or catalog assertions.
// executeWorkspaceBackupUpgrade отделяет единственный migration effect от independently cancellable ACL cleanup.
// Callback позволяет проверить native cancellation без подмены database transactions или catalog assertions.
func executeWorkspaceBackupUpgrade(ctx context.Context, database *sql.DB, migrate func(context.Context, *sql.DB) error) error {
	return executeBackupUpgradeWithStatement(ctx, database, "normalize.sql", migrate)
}

// executeBackupUpgradeWithStatement runs a registered normalization or read-only preflight once and always attempts independent bounded forward ACL restoration after its confirmed commit; unknown commits stop before migration.
// executeBackupUpgradeWithStatement выполняет зарегистрированную normalization либо read-only preflight один раз и всегда пробует независимое bounded forward восстановление ACL после подтверждённого commit; неизвестный commit останавливает вход в миграцию.
func executeBackupUpgradeWithStatement(ctx context.Context, database *sql.DB, normalization string, migrate func(context.Context, *sql.DB) error) error {
	switch normalization {
	case "normalize.sql", "normalize_20261113000100.sql", "check_sentry_20261114120000_backup.sql", "check_telegram_20261114130000_backup.sql",
		"check_integrations_20261114140000_backup.sql", "check_integrations_20261114150000_backup.sql", "check_integrations_20261114160000_backup.sql":
	default:
		return errors.New("backup normalization is not registered")
	}
	if err := executeWorkspaceBackupStatement(ctx, database, normalization); err != nil {
		return err
	}
	migrationErr := migrate(ctx, database)
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), workspaceBackupCleanupBudget)
	defer stop()
	return errors.Join(migrationErr, restoreWorkspaceBackupACL(cleanup, database))
}

// upgradeGitHubWithBackupCompatibility preserves immutable044 and advances only an exact043 known backup ACL variant through bounded normalization, one Goose call and forward canonical restoration. An already applied044 is read/restored without replaying Goose.
// upgradeGitHubWithBackupCompatibility сохраняет неизменную044 и переводит только точную043 известную backup ACL qualification через bounded normalization, один Goose и forward canonical restore. Применённая044 читается/восстанавливается без повторного Goose.
func upgradeGitHubWithBackupCompatibility(ctx context.Context, database *sql.DB) error {
	selector, err := workspaceBackupStatements.ReadFile("workspace_backup_sql/version.sql")
	if err != nil {
		return err
	}
	var version int64
	if err := database.QueryRowContext(ctx, string(selector)).Scan(&version); err != nil {
		return err
	}
	if version == 20261114120000 {
		return restoreWorkspaceBackupACL(ctx, database)
	}
	if version != 20261113000100 {
		return errors.New("GitHub backup upgrade predecessor is not registered")
	}
	return executeBackupUpgradeWithStatement(ctx, database, "normalize_20261113000100.sql", func(ctx context.Context, database *sql.DB) error {
		return goose.UpToContext(ctx, database, "migrations", 20261114120000)
	})
}
