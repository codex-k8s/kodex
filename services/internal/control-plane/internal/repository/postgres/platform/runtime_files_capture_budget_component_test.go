package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestRuntimeFileCaptureBudgetComponent claims a run with 407 clean project files and one
// quarantined file on an isolated connection that normally replans every execution. A bounded
// claim must return the complete eligible catalog without changing subsequent session settings.
// TestRuntimeFileCaptureBudgetComponent захватывает запуск с 407 чистыми файлами проекта
// и одним файлом в карантине на изолированном соединении, обычно перепланирующем каждый запрос.
// За отведённое время требуется получить полный разрешённый каталог и сохранить настройки сеанса.
func TestRuntimeFileCaptureBudgetComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig(isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("parse isolated runtime file fixture")
	}
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("create isolated runtime file fixture")
	}
	defer pool.Close()
	repository, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal("configure runtime file fixture")
	}
	configureComponentArtifactScanner(t, repository)
	execute := func(kind command.Kind, key string, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "capture-" + key}, Payload: payload})
		if err != nil {
			t.Fatalf("prepare runtime file capture %s: %v", kind, err)
		}
		return result
	}
	project := execute(command.CreateProject, "project", command.ProjectInput{Name: "Project files", Language: "en"}).Project
	agent := execute(command.CreateAgent, "agent", command.AgentInput{
		ProjectRef: project.Ref, Name: "File reader", Purpose: "Review the available files", RoleDescription: "Reader",
		Instructions: "Review files.\n\n{{task_message}}", InitialCapabilities: []string{runtimecontract.ArtifactCapability},
	}).Agent
	const files = 407
	for index := 0; index <= files; index++ {
		key := "capture-file-" + leftPad(index, 3)
		name, body, state := key+".md", "# Synthetic fixture\n", "CLEAN"
		if index == files {
			name, body, state = key+".exe", "MZ", "QUARANTINED"
		}
		artifact, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: key}, port.ArtifactUpload{
			ProjectRef: project.Ref, FileName: name, MediaType: "application/octet-stream", SizeBytes: int64(len(body)), Reader: strings.NewReader(body),
		})
		if err != nil || artifact.ScanState != state {
			t.Fatalf("prepare file %d: %s %v", index, artifact.ScanState, err)
		}
	}
	run := execute(command.LaunchRun, "launch", command.LaunchRunInput{
		ProjectRef: project.Ref, Task: "Review the project files.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
	}).Run
	if _, err := pool.Exec(ctx, "SELECT set_config('plan_cache_mode','force_custom_plan',false),set_config('join_collapse_limit','5',false)"); err != nil {
		t.Fatal("configure custom planning on isolated connection")
	}
	claimCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	started := time.Now()
	result, err := service.Execute(claimCtx, command.Command{
		Kind: command.ClaimExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "capture-claim"},
		Payload: command.LeaseInput{WorkloadInstance: "capture-runtime", Limit: 1},
	})
	stop()
	t.Logf("runtime file claim: elapsed_ms=%d", time.Since(started).Milliseconds())
	if err != nil || len(result.RuntimeItems) != 1 || stringMap(result.RuntimeItems[0], "runRef") != run.Ref {
		t.Fatalf("claim did not return the run within its budget: %v", err)
	}
	catalog, ok := result.RuntimeItems[0]["fileCatalog"].(runtimecontract.RuntimeFileCatalog)
	if !ok || catalog.Validate() != nil || catalog.Total != files {
		t.Fatalf("unexpected file catalog: count=%d", catalog.Total)
	}
	var clean int
	if err := pool.QueryRow(ctx, `SELECT count(DISTINCT entry.file_name)
		FROM control_plane.runtime_file_catalog_entries entry
		JOIN control_plane.runtime_file_catalogs catalog ON catalog.id=entry.catalog_id
		WHERE catalog.ref=$1 AND catalog.frozen AND entry.purpose='PROJECT'
			AND entry.file_name LIKE 'capture-file-%.md'`, catalog.Ref).Scan(&clean); err != nil || clean != files {
		t.Fatal("frozen catalog did not contain exactly the clean project files")
	}
	var planner, limit string
	if err := pool.QueryRow(ctx, queryWorkflowEvidencePlanRead).Scan(&planner); err != nil || planner != "force_custom_plan" {
		t.Fatal("file capture changed connection planning mode")
	}
	if err := pool.QueryRow(ctx, queryWorkflowSnapshotJoinRead).Scan(&limit); err != nil || limit != "5" {
		t.Fatal("file capture changed connection join limit")
	}
}

// TestRuntimeFileCapturePlanScopeComponent checks both transaction-local options at the insert,
// before any subsequent statement and after rollback on one disposable PostgreSQL connection.
// TestRuntimeFileCapturePlanScopeComponent проверяет оба параметра при вставке, до последующих
// команд и после отката на одном соединении с одноразовой PostgreSQL.
func TestRuntimeFileCapturePlanScopeComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	connection, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal("acquire isolated planner connection")
	}
	defer connection.Release()
	settings := func(t *testing.T) (string, string) {
		t.Helper()
		var planner, limit string
		if err := connection.QueryRow(ctx, queryWorkflowEvidencePlanRead).Scan(&planner); err != nil {
			t.Fatal("read runtime capture planner mode")
		}
		if err := connection.QueryRow(ctx, queryWorkflowSnapshotJoinRead).Scan(&limit); err != nil {
			t.Fatal("read runtime capture join limit")
		}
		return planner, limit
	}
	initialPlanner, initialLimit := settings(t)
	for _, outcome := range []string{"success", "sql-failure"} {
		t.Run(outcome, func(t *testing.T) {
			tx, err := connection.Begin(ctx)
			if err != nil {
				t.Fatal("begin isolated capture transaction")
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, "SELECT set_config('plan_cache_mode','force_custom_plan',true),set_config('join_collapse_limit','5',true)"); err != nil {
				t.Fatal("set caller planning mode")
			}
			err = withRuntimeFileCapturePlan(ctx, tx, func() error {
				if planner, limit := settings(t); planner != "force_generic_plan" || limit != "1" {
					t.Fatal("capture retained repeated custom planning")
				}
				if outcome == "sql-failure" {
					_, err := tx.Exec(ctx, "SELECT 1/0")
					return err
				}
				_, err := tx.Exec(ctx, queryRuntimeFilesCaptureEntries, pgx.StrictNamedArgs{
					"catalog_id": "00000000-0000-4000-8000-000000000001", "inputs": "[]", "skills": "[]",
				})
				return err
			})
			if outcome == "sql-failure" {
				var rejected *pgconn.PgError
				if !errors.As(err, &rejected) || rejected.Code != "22012" {
					t.Fatal("capture lost original SQL failure")
				}
			} else if err != nil {
				t.Fatal("execute empty capture")
			} else if planner, limit := settings(t); planner != "force_custom_plan" || limit != "5" {
				t.Fatal("capture leaked planner settings into the next statement")
			}
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal("rollback capture transaction")
			}
			if planner, limit := settings(t); planner != initialPlanner || limit != initialLimit {
				t.Fatal("capture leaked planner settings after rollback")
			}
		})
	}
}
