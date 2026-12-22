package platform

import (
	_ "embed"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgconn"
)

// queryProjectPurgeInstallationBinding links one installation request to a revoked project binding in a rollback-only fixture.
// queryProjectPurgeInstallationBinding связывает одну заявку установки с отозванным назначением проекта только в тестовой транзакции с откатом.
//
//go:embed testdata/sql/project_purge_installation_binding.sql
var queryProjectPurgeInstallationBinding string

// queryProjectPurgeInstallationReadback fingerprints both pending requests under the same installation owner and returns the project receipt state.
// queryProjectPurgeInstallationReadback сверяет обе заявки одного владельца установки по полному отпечатку и возвращает состояние квитанции проекта.
//
//go:embed testdata/sql/project_purge_installation_readback.sql
var queryProjectPurgeInstallationReadback string

// TestProjectPurgeInstallationBoundaryComponent rejects each inconsistent reference before deletion,
// then completes the same receipt without touching either genuine installation request.
// TestProjectPurgeInstallationBoundaryComponent проверяет отказ до удаления при каждой ошибочной ссылке,
// затем завершает ту же квитанцию без изменения двух настоящих заявок установки.
func TestProjectPurgeInstallationBoundaryComponent(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	admin := evidenceRetentionAdministrator(t, ctx, pool.Config().ConnConfig)
	_, service, owner, _, _ := newReadyAssistantComponentService(t, ctx, pool)
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "purge-installation-create"}, Payload: command.ProjectInput{Name: "Project purge boundary", Language: "en"}})
	if err != nil || project.Project == nil {
		t.Fatal("create purge boundary fixture", err)
	}
	ref := project.Project.Ref
	for _, kind := range []command.Kind{command.TrashProject, command.PurgeProject} {
		project, err = service.Execute(ctx, command.Command{Kind: kind, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "purge-installation-" + string(kind), ExpectedVersion: &project.Project.Version},
			Payload:  command.ProjectLifecycleInput{Ref: ref}})
		if err != nil || project.Project == nil {
			t.Fatal("transition purge boundary fixture", kind, err)
		}
	}
	var digest string
	if err := pool.QueryRow(ctx, queryProjectAssistantPurgePrepare, ref).Scan(&digest); err != nil {
		t.Fatal("prepare purge receipt", err)
	}
	for _, offer := range []string{maintenanceBackupOffer, maintenanceAvailabilityOffer} {
		if result, err := admin.Exec(ctx, offer); err != nil || result.RowsAffected() != 1 {
			t.Fatal("offer installation operation", err)
		}
	}
	version := int64(1)
	owner.Permission = "platform.command.maintenance.backup"
	if _, err := service.Execute(ctx, command.Command{Kind: command.RequestInstallationBackup, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "purge-installation-backup", ExpectedVersion: &version},
		Payload:  command.InstallationBackupInput{Action: "CREATE", TargetSHA256: strings.Repeat("a", 64)}}); err != nil {
		t.Fatal("request backup", err)
	}
	owner.Permission = "platform.command.maintenance.availability"
	if _, err := service.Execute(ctx, command.Command{Kind: command.RequestInstallationAvailability, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "purge-installation-availability", ExpectedVersion: &version},
		Payload:  command.InstallationAvailabilityInput{PlanSHA256: strings.Repeat("b", 64)}}); err != nil {
		t.Fatal("request availability change", err)
	}
	var before, after, state string
	if err := admin.QueryRow(ctx, queryProjectPurgeInstallationReadback, ref).Scan(&before, &state); err != nil || state != "OBJECTS_CLEARED" {
		t.Fatal("read pending requests and receipt", err)
	}
	for _, name := range []string{"backup", "availability"} {
		t.Run(name, func(t *testing.T) {
			tx, err := admin.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			var changed int
			if err := tx.QueryRow(ctx, queryProjectPurgeInstallationBinding, ref, name).Scan(&changed); err != nil || changed != 1 {
				t.Fatal("prepare inconsistent binding", err)
			}
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE control_plane_runtime"); err != nil {
				t.Fatal(err)
			}
			_, err = tx.Exec(ctx, queryProjectAssistantPurgeExecute, ref, digest)
			var denied *pgconn.PgError
			if !errors.As(err, &denied) || denied.Code != "P0001" || denied.Message != "project purge crossed installation boundary" {
				t.Fatal("expected installation boundary rejection", err)
			}
		})
	}
	var deleted int
	if err := pool.QueryRow(ctx, queryProjectAssistantPurgeExecute, ref, digest).Scan(&deleted); err != nil {
		t.Fatal("purge with independent installation requests", err)
	}
	if err := admin.QueryRow(ctx, queryProjectPurgeInstallationReadback, ref).Scan(&after, &state); err != nil || state != "DONE" || after != before {
		t.Fatal("project purge changed an installation request or failed to complete", err)
	}
}
