package platform

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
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
	if _, err := pool.Exec(ctx, "SELECT set_config('plan_cache_mode','force_custom_plan',false)"); err != nil {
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
	reader := runtimeFilesTestPrincipal(t, ctx, repository, "manifest")
	execution := runtimeFilesTestContext(t, result.RuntimeItems[0], runtimecontract.FilePurposeProject)
	page := query.Page{Size: 100}
	seen := make(map[string]bool, files)
	for offset := 0; offset < files; offset += int(page.Size) {
		started = time.Now()
		part, err := service.GetExecutionFileManifest(ctx, reader, execution, page)
		t.Logf("runtime file manifest: offset=%d elapsed_ms=%d", offset, time.Since(started).Milliseconds())
		if err != nil || part.Total != files || len(part.Items) != min(int(page.Size), files-offset) {
			t.Fatalf("manifest page at %d: total=%d count=%d err=%v", offset, part.Total, len(part.Items), err)
		}
		for _, item := range part.Items {
			if seen[item.Name] || !strings.HasSuffix(item.Name, ".md") {
				t.Fatal("duplicate or quarantined file in manifest")
			}
			seen[item.Name] = true
		}
		if (part.Next != "") != (len(seen) < files) {
			t.Fatalf("incorrect continuation after %d files", len(seen))
		}
		page.Token = part.Next
	}
	var clean int
	if err := pool.QueryRow(ctx, `SELECT count(DISTINCT entry.file_name)
		FROM control_plane.runtime_file_catalog_entries entry
		JOIN control_plane.runtime_file_catalogs catalog ON catalog.id=entry.catalog_id
		WHERE catalog.ref=$1 AND catalog.frozen AND entry.purpose='PROJECT'
			AND entry.file_name LIKE 'capture-file-%.md'`, catalog.Ref).Scan(&clean); err != nil || clean != files {
		t.Fatal("frozen catalog did not contain exactly the clean project files")
	}
	var planner string
	if err := pool.QueryRow(ctx, queryWorkflowEvidencePlanRead).Scan(&planner); err != nil || planner != "force_custom_plan" {
		t.Fatal("file capture changed connection planning mode")
	}
}
