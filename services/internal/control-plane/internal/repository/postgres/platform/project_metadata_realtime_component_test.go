package platform

import (
	"context"
	_ "embed"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repository "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// queryProjectMetadataWakeRows reads project wake identity and aggregate versions
// from the committed outbox in a disposable component database.
// queryProjectMetadataWakeRows читает идентификаторы сигналов проекта и версии
// агрегата из сохранённого outbox в одноразовой компонентной базе.
//
//go:embed testdata/sql/project_metadata_wake_rows.sql
var queryProjectMetadataWakeRows string

// TestProjectMetadataRealtimeComponent verifies a metadata-only owner update
// commits one bound wake, a retry replays it, a stale write emits nothing, and
// trash still emits the full lifecycle invalidation for the same project.
// TestProjectMetadataRealtimeComponent проверяет один связанный сигнал правки,
// повтор квитанции, отсутствие сигнала при устаревшей версии и полную
// инвалидацию каталогов при последующем перемещении того же проекта в корзину.
func TestProjectMetadataRealtimeComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repo := newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
	if err := repo.Bootstrap(ctx); err != nil {
		t.Fatal("bootstrap disposable project metadata fixture", err)
	}
	svc, err := serviceplatform.New(repo)
	if err != nil {
		t.Fatal("construct project metadata service", err)
	}
	owner := resolvedTestPrincipal(t, ctx, repo, repository.ProofPrincipalInput{
		ExternalActorID:  "20000000-0000-4000-8000-000000000001",
		ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload:   "control-api-gateway", Operation: "platform.command.projects.create",
	}, "control-api-gateway")
	created, err := svc.Execute(ctx, command.Command{
		Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "project-metadata-realtime-create"},
		Payload:  command.ProjectInput{Name: "Initial project", Purpose: "Initial purpose", Language: "en"},
	})
	if err != nil || created.Project == nil {
		t.Fatal("create disposable project", err)
	}
	ref, originalVersion := created.Project.Ref, created.Project.Version
	update := command.Command{
		Kind: command.UpdateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "project-metadata-realtime-update", ExpectedVersion: &originalVersion},
		Payload:  command.ProjectInput{Ref: ref, Name: "Renamed project", Purpose: "Updated purpose", Language: "ru"},
	}
	updated, err := svc.Execute(ctx, update)
	if err != nil || updated.Project == nil || updated.Project.Version != originalVersion+1 {
		t.Fatal("save metadata on the expected version", err)
	}
	fetched, err := svc.GetProject(ctx, owner, ref)
	if err != nil || fetched.Name != "Renamed project" || fetched.Purpose != "Updated purpose" || fetched.Language != "ru" ||
		fetched.Version != updated.Project.Version {
		t.Fatal("metadata update did not serve canonical project state", err)
	}
	replayed, err := svc.Execute(ctx, update)
	if err != nil || replayed.Project == nil || replayed.Project.Version != updated.Project.Version {
		t.Fatal("project metadata replay changed the receipt", err)
	}
	update.Mutation.IdempotencyKey = "project-metadata-realtime-stale"
	if _, err := svc.Execute(ctx, update); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatal("stale project update did not close without a wake", err)
	}
	trashed, err := svc.Execute(ctx, command.Command{
		Kind: command.TrashProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "project-metadata-realtime-trash", ExpectedVersion: &updated.Project.Version},
		Payload:  command.ProjectLifecycleInput{Ref: ref},
	})
	if err != nil || trashed.Project == nil || trashed.Project.Lifecycle != "TRASHED" {
		t.Fatal("trash disposable project after metadata update", err)
	}

	rows, err := pool.Query(ctx, queryProjectMetadataWakeRows, ref)
	if err != nil {
		t.Fatal("read committed project wake metadata", err)
	}
	defer rows.Close()
	wantNames := []string{"PROJECT_CHANGED", "PROJECT_METADATA_CHANGED", "PROJECT_CHANGED"}
	wantVersions := []int64{1, updated.Project.Version, trashed.Project.Version}
	for index, wantName := range wantNames {
		var name, projectRef, kind string
		var version int64
		if !rows.Next() {
			t.Fatalf("missing project wake %d", index)
		}
		if err := rows.Scan(&name, &projectRef, &kind, &version); err != nil {
			t.Fatal("scan project wake metadata", err)
		}
		if name != wantName || projectRef != ref || kind != "PROJECT" || version != wantVersions[index] {
			t.Fatalf("project wake %d does not bind the exact type and version", index)
		}
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatal("replayed or stale project update created an additional wake", rows.Err())
	}
}
