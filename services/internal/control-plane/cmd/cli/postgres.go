package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

const (
	// postgresPingBudget bounds the single initial probe independently of the migration's caller budget.
	// postgresPingBudget ограничивает единственный начальный ping независимо от caller budget миграции.
	postgresPingBudget = 10 * time.Second
	// postgresCheckCompleted is the only successful check output and contains no connection metadata.
	// postgresCheckCompleted является единственным успешным выводом check без метаданных соединения.
	postgresCheckCompleted = "PostgreSQL connection check completed"
	// githubBackupUpgradeCompleted confirms both the exact044 schema and successful canonical ACL cleanup; rejoin uses this receipt without replaying Goose.
	// githubBackupUpgradeCompleted подтверждает точную044 и успешный canonical ACL cleanup; rejoin использует этот receipt без повторного Goose.
	githubBackupUpgradeCompleted = "GitHub repository scope backup migration completed at version 20261114120000"
	// sentryBackupUpgradeCompleted confirms exact045 and successful canonical ACL cleanup, including a read-only rejoin after a lost acknowledgement.
	// sentryBackupUpgradeCompleted подтверждает exact045 и успешный canonical ACL cleanup, включая read-only rejoin после потерянного acknowledgement.
	sentryBackupUpgradeCompleted = "Sentry observability backup migration completed at version 20261114130000"
	// telegramBackupUpgradeCompleted confirms exact046 and independent canonical backup cleanup without replaying Goose.
	// telegramBackupUpgradeCompleted подтверждает exact046 и независимый canonical backup cleanup без повторного Goose.
	telegramBackupUpgradeCompleted = "Telegram notifications backup migration completed at version 20261114140000"
)

// postgresCLIDependencies separates database construction and Goose entry for offline lifecycle tests.
// Production callbacks never retry migration SQL or expose a generic database command interface.
// postgresCLIDependencies разделяет создание database и вход в Goose для автономных lifecycle tests.
// Production callbacks не повторяют SQL миграций и не предоставляют универсальный интерфейс команд БД.
type postgresCLIDependencies struct {
	open    func(*pgx.ConnConfig) *sql.DB
	migrate func(context.Context, *sql.DB, string) error
}

// runPostgres parses the selected DSN, opens a handle and performs one bounded initial PingContext.
// Check returns before Goose setup/calls; up/status run once with the original caller context.
// runPostgres разбирает выбранный DSN, открывает handle и делает один ограниченный начальный PingContext.
// Check возвращается до настройки и вызовов Goose; up/status работают однократно с исходным caller context.
func runPostgres(ctx context.Context, command string, output io.Writer, dependencies postgresCLIDependencies) error {
	if !validPostgresCommand(command) {
		return cliFailure(stageArguments, nil)
	}
	if err := ctx.Err(); err != nil {
		return cliFailure(stageDatabaseConnect, err)
	}
	dsnFile := strings.TrimSpace(os.Getenv("CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE"))
	if dsnFile == "" {
		return cliFailure(stageConfiguration, nil)
	}
	raw, err := os.ReadFile(dsnFile)
	if err != nil {
		return cliFailure(stageDSNRead, err)
	}
	dsn := strings.TrimSpace(string(raw))
	if dsn == "" {
		return cliFailure(stageConfiguration, nil)
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return cliFailure(stageDSNParse, err)
	}
	if command == inspectBackupACLCommand || command == repairBackupACLCommand {
		if config.TLSConfig == nil || config.TLSConfig.RootCAs == nil || config.TLSConfig.InsecureSkipVerify ||
			config.TLSConfig.ServerName != config.Host || len(config.Fallbacks) != 0 {
			return cliFailure(stageConfiguration, nil)
		}
	}
	database := dependencies.open(config)
	defer database.Close()
	probe, cancel := context.WithTimeout(ctx, postgresPingBudget)
	err = probe.Err()
	if err == nil {
		err = database.PingContext(probe)
	}
	if err == nil {
		err = probe.Err()
	}
	cancel()
	if err != nil {
		return cliFailure(stageDatabaseConnect, err)
	}
	if err := ctx.Err(); err != nil {
		return cliFailure(stageDatabaseConnect, err)
	}
	if command == inspectBackupACLCommand || command == repairBackupACLCommand {
		if err := reviewedBackupACL(ctx, database, command, os.Getenv("CONTROL_PLANE_EXPECTED_BACKUP_ACL_SHA256"), output); err != nil {
			return cliFailure(stageMigration, err)
		}
		return nil
	}
	if command == "check" {
		if _, err := fmt.Fprintln(output, postgresCheckCompleted); err != nil {
			return cliFailure(stageOutput, err)
		}
		return nil
	}
	if err := dependencies.migrate(ctx, database, command); err != nil {
		return cliFailure(stageMigration, err)
	}
	if command == workflowFileProvenanceCommand {
		if _, err := fmt.Fprintln(output, workflowFileProvenanceReceipt); err != nil {
			return cliFailure(stageOutput, err)
		}
	}
	if command == artifactRetentionGrantCommand {
		if _, err := fmt.Fprintln(output, artifactRetentionGrantCompleted); err != nil {
			return cliFailure(stageOutput, err)
		}
	}
	if command == personalIntegrationsBackupUpgradeCommand {
		if _, err := fmt.Fprintln(output, personalIntegrationsBackupUpgradeReceipt); err != nil {
			return cliFailure(stageOutput, err)
		}
	}
	if command == githubBackupUpgradeCommand {
		if _, err := fmt.Fprintln(output, githubBackupUpgradeCompleted); err != nil {
			return cliFailure(stageOutput, err)
		}
	}
	if command == sentryBackupUpgradeCommand {
		if _, err := fmt.Fprintln(output, sentryBackupUpgradeCompleted); err != nil {
			return cliFailure(stageOutput, err)
		}
	}
	if command == telegramBackupUpgradeCommand {
		if _, err := fmt.Fprintln(output, telegramBackupUpgradeCompleted); err != nil {
			return cliFailure(stageOutput, err)
		}
	}
	return nil
}

// openPostgresDatabase constructs the lazy pgx database/sql handle without claiming connectivity.
// openPostgresDatabase создаёт ленивый pgx database/sql handle без утверждения о готовом соединении.
func openPostgresDatabase(config *pgx.ConnConfig) *sql.DB { return stdlib.OpenDB(*config) }

// applyPostgresMigrations is the sole Goose entry, reserved for up/status after successful ping.
// Status can initialize Goose version state and is deliberately excluded from connection-only check.
// applyPostgresMigrations является единственным входом в Goose для up/status после успешного ping.
// Status может инициализировать состояние версий Goose и намеренно исключён из connection-only check.
func applyPostgresMigrations(ctx context.Context, database *sql.DB, command string) error {
	if !validPostgresCommand(command) || command == "check" {
		return cliFailure(stageArguments, nil)
	}
	if command == inspectBackupACLCommand || command == repairBackupACLCommand {
		return cliFailure(stageArguments, nil)
	}
	if command == workspaceBackupRestoreCommand {
		return restoreWorkspaceBackupACL(ctx, database)
	}
	goose.SetBaseFS(migrations)
	if err := goose.SetDialect("postgres"); err != nil {
		return cliFailure(stageDialect, err)
	}
	if command == "status" {
		return goose.StatusContext(ctx, database, "migrations")
	}
	if command == workflowFileProvenanceCommand {
		return upgradeWorkflowFileProvenance(ctx, database)
	}
	if command == artifactRetentionGrantCommand {
		return upgradeArtifactRetentionGrant(ctx, database)
	}
	if command == personalIntegrationsUpgradeCommand || command == personalIntegrationsBackupUpgradeCommand {
		return upgradePersonalIntegrationCohort(ctx, database, command == personalIntegrationsBackupUpgradeCommand)
	}
	if command == githubBackupUpgradeCommand {
		return upgradeGitHubWithBackupCompatibility(ctx, database)
	}
	if command == sentryBackupUpgradeCommand {
		return upgradeSentryWithCanonicalBackup(ctx, database)
	}
	if command == telegramBackupUpgradeCommand {
		return upgradeTelegramWithCanonicalBackup(ctx, database)
	}
	if command == telegramUpgradeCommand {
		return goose.UpToContext(ctx, database, "migrations", 20261114140000)
	}
	if command == sentryUpgradeCommand {
		return goose.UpToContext(ctx, database, "migrations", 20261114130000)
	}
	if command == workspaceBackupUpgradeCommand {
		return upgradeWorkspaceWithBackupCompatibility(ctx, database)
	}
	return goose.UpContext(ctx, database, "migrations")
}

// readControlPlaneSchemaHead reads the durable Goose head without initializing or modifying the version table.
// readControlPlaneSchemaHead читает зафиксированную версию Goose без создания или изменения таблицы версий.
func readControlPlaneSchemaHead(ctx context.Context, database *sql.DB) (int64, error) {
	selector, err := workspaceBackupStatements.ReadFile("workspace_backup_sql/version.sql")
	if err != nil {
		return 0, err
	}
	var version int64
	err = database.QueryRowContext(ctx, string(selector)).Scan(&version)
	return version, err
}
