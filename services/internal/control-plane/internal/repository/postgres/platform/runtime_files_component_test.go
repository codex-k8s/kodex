package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// fixtureRuntimeFilesMutateFrozen embeds an intentional frozen-catalog total update that the real
// immutable trigger must reject in the disposable fixture. It is a negative test, not an API to
// extend a runtime catalog grant.
// fixtureRuntimeFilesMutateFrozen встраивает намеренное frozen-catalog total update, отклоняемое
// real immutable trigger в disposable fixture. Это negative test, а не API расширения runtime
// catalog grant.
//
//go:embed testdata/sql/runtime_files_mutate_frozen.sql
var fixtureRuntimeFilesMutateFrozen string

// fixtureRuntimeFilesDiagnoseCapture embeds catalog/entry counts and project artifact
// permission/source-state diagnostics for one fixture catalog ref. It reads metadata for failure
// diagnosis, not object bytes or a new eligibility decision returned to a client.
// fixtureRuntimeFilesDiagnoseCapture встраивает catalog/entry counts и project artifact
// permission/source-state diagnostics одного fixture catalog ref. Читает metadata для диагностики
// ошибки, а не object bytes и новое eligibility decision клиенту.
//
//go:embed testdata/sql/runtime_files_diagnose_capture.sql
var fixtureRuntimeFilesDiagnoseCapture string

// diagnoseRuntimeFiles logs fixture catalog counts and permission/source states, or a
// diagnostic-query error without failing the test itself. The calling assertion determines
// failure; this helper does not repair catalog state or expose file contents.
// diagnoseRuntimeFiles логирует fixture catalog counts и permission/source states либо
// diagnostic-query error, сам не завершая тест ошибкой. Failure определяет assertion caller;
// helper не исправляет catalog state и не раскрывает file contents.
func diagnoseRuntimeFiles(t *testing.T, ctx context.Context, repository *Repository, ref string) {
	t.Helper()
	var total, entries int64
	var permissions, sourceStates []string
	if err := repository.pool.QueryRow(ctx, fixtureRuntimeFilesDiagnoseCapture, ref).Scan(&total, &entries, &permissions, &sourceStates); err != nil {
		t.Logf("catalog diagnostic failed: %v", err)
		return
	}
	t.Logf("catalog counts total=%d entries=%d permissions=%v states=%v", total, entries, permissions, sourceStates)
}

// runtimeFilesTestPrincipal resolves a synthetic runtime-controller fixture principal for the
// supplied runtime-files operation suffix. It uses the owner proof resolver rather than forging
// Principal fields, but does not perform mTLS or prove arbitrary suffixes are valid permissions.
// runtimeFilesTestPrincipal разрешает synthetic runtime-controller fixture principal для
// переданного runtime-files operation suffix. Использует owner proof resolver вместо подделки
// Principal fields, но не выполняет mTLS и не доказывает допустимость произвольного suffix как
// permission.
func runtimeFilesTestPrincipal(t *testing.T, ctx context.Context, repository *Repository, operation string) value.Principal {
	t.Helper()
	return resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.files." + operation,
	}, "runtime-controller")
}

// runtimeFilesTestContext requires a typed validated fileCatalog descriptor in the claim, then
// builds query pins from its ref/digest and the exact lease/fence/generation with caller purpose.
// Missing/invalid catalog aborts the test; the result is a locator, not freshly granted authority.
// runtimeFilesTestContext требует typed validated fileCatalog descriptor в claim, затем строит
// query pins из ref/digest и exact lease/fence/generation с caller purpose. Отсутствующий либо
// неверный catalog завершает тест; результат является locator, а не свежими полномочиями.
func runtimeFilesTestContext(t *testing.T, lease map[string]any, purpose string) query.ExecutionFileContext {
	t.Helper()
	catalog, ok := lease["fileCatalog"].(runtimecontract.RuntimeFileCatalog)
	if !ok || catalog.Validate() != nil {
		t.Fatal("runtime claim omitted exact file catalog descriptor")
	}
	return query.ExecutionFileContext{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"),
		CatalogRef: catalog.Ref, CatalogDigest: catalog.Digest, Purpose: purpose}
}

// testRuntimeFileQueries checks real owner search/manifest/metadata/preview parity, bounded
// literal search/cursors, exact revision/catalog/lease/permission pins and frozen immutability. It
// exercises concurrent-renew retry and sanitized catalog tool-call lifecycle, rejecting private
// parameters, foreign grants and write capability injection, then checks project-file freshness.
// Fixture storage/provider data remain synthetic; no runner tool or live API is used.
// testRuntimeFileQueries проверяет real owner search/manifest/metadata/preview parity, bounded
// literal search/cursors, exact revision/catalog/lease/permission pins и frozen immutability.
// Проверяет concurrent-renew retry и очищенный catalog tool-call lifecycle с отказом private
// parameters, foreign grants и write capability injection, затем project-file freshness. Fixture
// storage/provider data synthetic; runner tool и live API не используются.
func testRuntimeFileQueries(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, lease map[string]any) {
	t.Helper()
	execution := runtimeFilesTestContext(t, lease, runtimecontract.FilePurposeWorkspaceInput)
	searcher := runtimeFilesTestPrincipal(t, ctx, repository, "search")
	reader := runtimeFilesTestPrincipal(t, ctx, repository, "metadata")
	previewer := runtimeFilesTestPrincipal(t, ctx, repository, "preview")
	manifestReader := runtimeFilesTestPrincipal(t, ctx, repository, "manifest")
	first, err := service.SearchExecutionFiles(ctx, searcher, execution, "", query.Page{Size: 1})
	if err != nil || first.Total != 2 || len(first.Items) != 1 || first.Next == "" {
		diagnoseRuntimeFiles(t, ctx, repository, execution.CatalogRef)
		t.Fatalf("search exact input catalog: count=%d total=%d err=%v", len(first.Items), first.Total, err)
	}
	t.Run("catalog locked read survives concurrent lease renew", func(t *testing.T) {
		testRuntimeFilesConcurrentLeaseRenew(t, ctx, repository, lease, first)
	})
	second, err := service.SearchExecutionFiles(ctx, searcher, execution, "", query.Page{Size: 1, Token: first.Next})
	if err != nil || second.Total != 2 || len(second.Items) != 1 || second.Next != "" || second.Items[0].EntryRef == first.Items[0].EntryRef {
		t.Fatalf("search second input page: count=%d total=%d err=%v", len(second.Items), second.Total, err)
	}
	if _, err := service.SearchExecutionFiles(ctx, searcher, execution, "different query", query.Page{Size: 1, Token: first.Next}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("query-substituted cursor accepted: %v", err)
	}
	empty, err := service.SearchExecutionFiles(ctx, searcher, execution, "%", query.Page{Size: 1})
	if err != nil || empty.Total != 0 || len(empty.Items) != 0 {
		t.Fatalf("literal wildcard changed search scope: count=%d err=%v", len(empty.Items), err)
	}
	manifest, err := service.GetExecutionFileManifest(ctx, manifestReader, execution, query.Page{Size: 100})
	if err != nil || manifest.Total != first.Total || len(manifest.Items) != 2 || manifest.Catalog.Digest != first.Catalog.Digest {
		t.Fatalf("manifest differs from authorized search: count=%d err=%v", len(manifest.Items), err)
	}
	file := first.Items[0]
	exact := query.ExecutionFileRef{EntryRef: file.EntryRef, ArtifactRef: file.ArtifactRef, Revision: file.Revision, Digest: file.Digest}
	metadata, err := service.GetExecutionFileMetadata(ctx, reader, execution, exact)
	if err != nil || metadata.File != file || metadata.Catalog.Digest != execution.CatalogDigest {
		t.Fatalf("exact metadata mismatch: %v", err)
	}
	preview, err := service.PreviewExecutionFile(ctx, previewer, execution, exact, 16384)
	if err != nil || preview.Truncated || int64(len(preview.Text)) != file.SizeBytes {
		t.Fatalf("bounded text preview failed: %v", err)
	}
	hash := sha256.Sum256([]byte(preview.Text))
	if preview.Digest != "sha256:"+hex.EncodeToString(hash[:]) || preview.Digest != file.Digest {
		t.Fatal("preview content commitment differs")
	}
	prefix, err := service.PreviewExecutionFile(ctx, previewer, execution, exact, 3)
	if err != nil || !prefix.Truncated || len(prefix.Text) > 3 {
		t.Fatalf("bounded prefix failed: %v", err)
	}
	for _, alter := range []func(*query.ExecutionFileContext){
		func(context *query.ExecutionFileContext) { context.Fence = "wrong-fence" },
		func(context *query.ExecutionFileContext) { context.Generation++ },
		func(context *query.ExecutionFileContext) { context.CatalogDigest = strings.Repeat("0", 64) },
		func(context *query.ExecutionFileContext) { context.CatalogRef = "vfc_0000000000000000" },
	} {
		wrong := execution
		alter(&wrong)
		if _, err := service.GetExecutionFileMetadata(ctx, reader, wrong, exact); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("substituted execution pin accepted: %v", err)
		}
	}
	wrongFile := exact
	wrongFile.Revision++
	if _, err := service.GetExecutionFileMetadata(ctx, reader, execution, wrongFile); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("substituted file revision accepted: %v", err)
	}
	if _, err := service.GetExecutionFileMetadata(ctx, previewer, execution, exact); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("wrong exact permission accepted: %v", err)
	}
	if _, err := service.PreviewExecutionFile(ctx, previewer, execution, exact, 16385); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("oversize preview accepted: %v", err)
	}
	// Временная попытка изменения должна отклоняться реальным immutable trigger.
	if _, err := repository.pool.Exec(ctx, fixtureRuntimeFilesMutateFrozen, execution.CatalogRef); err == nil {
		t.Fatal("frozen runtime catalog accepted mutation")
	}
	activity := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.tool-call.record",
	}, "runtime-controller")
	projection := command.RunToolCallInput{LeaseRef: execution.LeaseRef, Fence: execution.Fence, Generation: execution.Generation,
		CallRef: "tcl_filefixture1", Tool: runtimecontract.FileToolSearch, GrantRef: execution.CatalogRef,
		SafeParameters: map[string]any{"purpose": execution.Purpose}, State: "SUCCEEDED", Revision: 2, DurationMS: 1, SafeResult: "completed"}
	recorded, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: activity,
		Mutation: value.Mutation{IdempotencyKey: "runtime-files-activity-1"}, Payload: projection})
	if err != nil || recorded.Event == nil || recorded.Event.ToolCall == nil || recorded.Event.ToolCall.CapabilityRef != "" || recorded.Event.ToolCall.GrantRef != execution.CatalogRef {
		t.Fatalf("read-only catalog tool activity failed: %v", err)
	}
	// Полное постраничное чтение использует тот же frozen catalog grant и
	// фиксирует lifecycle без body, offset, filename или digest в activity.
	readProjection := projection
	readProjection.CallRef, readProjection.Tool = "tcl_fullreadfixture1", runtimecontract.FileToolRead
	readProjection.State, readProjection.Revision, readProjection.DurationMS, readProjection.SafeResult = "RUNNING", 1, 0, ""
	for _, phase := range []string{"running", "complete"} {
		if phase == "complete" {
			readProjection.State, readProjection.Revision, readProjection.DurationMS, readProjection.SafeResult = "SUCCEEDED", 2, 1, "read_file:completed"
		}
		readRecorded, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: activity,
			Mutation: value.Mutation{IdempotencyKey: "runtime-full-file-activity-" + phase}, Payload: readProjection})
		if err != nil || readRecorded.Event == nil || readRecorded.Event.ToolCall == nil || readRecorded.Event.ToolCall.GrantRef != execution.CatalogRef || readRecorded.Event.ToolCall.Tool != runtimecontract.FileToolRead {
			t.Fatalf("full file catalog lifecycle activity failed: %v", err)
		}
	}
	t.Run("event page checks current run and file authority", func(t *testing.T) {
		testRunFileReadPreview(t, ctx, repository, service, owner, activity, readProjection, recorded.Event.RunRef, execution.CatalogDigest, file, preview.Text)
	})
	readProjection.SafeParameters = map[string]any{"purpose": execution.Purpose, "offset_bytes": 0}
	if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: activity,
		Mutation: value.Mutation{IdempotencyKey: "runtime-full-file-activity-sensitive"}, Payload: readProjection}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("file byte range entered activity projection: %v", err)
	}
	readProjection.SafeParameters = map[string]any{"purpose": execution.Purpose}
	readProjection.GrantRef = "vfc_foreignfullfile1"
	if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: activity,
		Mutation: value.Mutation{IdempotencyKey: "runtime-full-file-activity-foreign"}, Payload: readProjection}); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("foreign full file catalog grant entered activity: %v", err)
	}
	projection.SafeParameters = map[string]any{"purpose": execution.Purpose, "query": "private query must not be retained"}
	if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: activity,
		Mutation: value.Mutation{IdempotencyKey: "runtime-files-activity-sensitive"}, Payload: projection}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("file query was allowed into activity projection: %v", err)
	}
	projection.SafeParameters = map[string]any{"purpose": execution.Purpose}
	projection.CapabilityRef = runtimecontract.ArtifactCapability
	if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: activity,
		Mutation: value.Mutation{IdempotencyKey: "runtime-files-activity-write-capability"}, Payload: projection}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("read-only catalog was treated as write capability: %v", err)
	}
	testRuntimeProjectFiles(t, ctx, repository, service, owner, lease)
}

// testRuntimeProjectFiles verifies a pinned project catalog permits exact old bytes, excludes
// files uploaded after capture and closes both search visibility and body access after
// authoritative deletion. It uses caller fixture service/store and does not expand the old catalog
// or prove physical purge.
// testRuntimeProjectFiles проверяет exact old bytes через pinned project catalog, исключение
// файлов после capture и закрытие search visibility и body access после authoritative deletion.
// Использует caller fixture service/store, не расширяет прежний catalog и не доказывает physical
// purge.
func testRuntimeProjectFiles(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, lease map[string]any) {
	t.Helper()
	execution := runtimeFilesTestContext(t, lease, runtimecontract.FilePurposeProject)
	searcher := runtimeFilesTestPrincipal(t, ctx, repository, "search")
	reader := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.artifact.read",
	}, "runtime-controller")
	page, err := service.SearchExecutionFiles(ctx, searcher, execution, "same.txt", query.Page{Size: 10})
	if err != nil || len(page.Items) != 1 || page.Total != 1 {
		t.Fatalf("project file snapshot is unavailable: count=%d err=%v", len(page.Items), err)
	}
	file := page.Items[0]
	download, err := service.ReadExecutionArtifact(ctx, reader, execution.LeaseRef, execution.Fence, execution.Generation, file.ArtifactRef)
	if err != nil {
		t.Fatalf("catalog project file body grant failed: %v", err)
	}
	body, readErr := io.ReadAll(download.Reader)
	closeErr := download.Reader.Close()
	if readErr != nil || closeErr != nil || string(body) != "alpha" || download.Artifact.Digest != file.Digest {
		t.Fatal("project file body pin differs")
	}
	late, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "runtime-files-after-capture"}, platformrepo.ArtifactUpload{
		ProjectRef: stringMap(lease, "projectRef"), FileName: "after-runtime-catalog.txt", MediaType: "text/plain", SizeBytes: 4, Reader: strings.NewReader("late"),
	})
	if err != nil {
		t.Fatalf("create file after catalog capture: %v", err)
	}
	page, err = service.SearchExecutionFiles(ctx, searcher, execution, late.FileName, query.Page{Size: 10})
	if err != nil || page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("old runtime catalog included a new file: count=%d err=%v", len(page.Items), err)
	}
	if _, err := service.ReadExecutionArtifact(ctx, reader, execution.LeaseRef, execution.Fence, execution.Generation, late.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("new file bypassed pinned body grant: %v", err)
	}
	testRuntimeFileCapabilityRevoke(t, ctx, repository, service, owner, lease, file)
	impact, err := service.GetArtifactImpact(ctx, owner, file.ArtifactRef, "DELETE")
	if err != nil || !impact.Permitted {
		t.Fatalf("unbound project file delete impact: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.DeleteArtifact, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-files-delete-visible", ExpectedVersion: &file.Version},
		Payload:  command.ArtifactLifecycleInput{ArtifactRef: file.ArtifactRef, ImpactDigest: impact.Digest}}); err != nil {
		t.Fatalf("delete common project file: %v", err)
	}
	page, err = service.SearchExecutionFiles(ctx, searcher, execution, "same.txt", query.Page{Size: 10})
	if err != nil || page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("deleted file remained in runtime search: count=%d err=%v", len(page.Items), err)
	}
	if _, err := service.ReadExecutionArtifact(ctx, reader, execution.LeaseRef, execution.Fence, execution.Generation, file.ArtifactRef); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("deleted project file retained body grant: %v", err)
	}
}

// testRuntimeSkillFileManifest reads the exact SKILL-purpose catalog manifest and asserts nonempty
// or empty eligibility according to the caller fixture expectation, logging diagnostics on
// mismatch. It does not read skill file bytes, run the skill or authorize publishing it.
// testRuntimeSkillFileManifest читает exact SKILL-purpose catalog manifest и проверяет nonempty
// либо empty eligibility по caller fixture expectation с диагностикой при несовпадении. Не читает
// skill file bytes, не исполняет skill и не разрешает её публикацию.
func testRuntimeSkillFileManifest(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, lease map[string]any, available bool) {
	t.Helper()
	execution := runtimeFilesTestContext(t, lease, runtimecontract.FilePurposeSkill)
	reader := runtimeFilesTestPrincipal(t, ctx, repository, "manifest")
	result, err := service.GetExecutionFileManifest(ctx, reader, execution, query.Page{Size: 100})
	if err != nil {
		t.Fatalf("read Skill file manifest: %v", err)
	}
	if available && (result.Total < 1 || len(result.Items) < 1) || !available && (result.Total != 0 || len(result.Items) != 0) {
		diagnoseRuntimeFiles(t, ctx, repository, execution.CatalogRef)
		t.Fatalf("Skill binding eligibility differs: count=%d total=%d available=%t", len(result.Items), result.Total, available)
	}
}

// testRuntimeFileCapabilityRevoke revokes the live agent grant after catalog capture and
// requires both empty discovery and exact content paths to fail without changing frozen pins.
// It restores the fixture grant through the owner command within an independent cleanup budget.
// testRuntimeFileCapabilityRevoke отзывает текущий grant после capture каталога и требует
// отказа пустого поиска и точного чтения без изменения frozen pins. Grant возвращается
// командой владельца с независимым ограниченным бюджетом cleanup.
func testRuntimeFileCapabilityRevoke(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, lease map[string]any, file entity.ExecutionFileDescriptor) {
	t.Helper()
	manifestReader := runtimeFilesTestPrincipal(t, ctx, repository, "manifest")
	searcher := runtimeFilesTestPrincipal(t, ctx, repository, "search")
	metadataReader := runtimeFilesTestPrincipal(t, ctx, repository, "metadata")
	previewer := runtimeFilesTestPrincipal(t, ctx, repository, "preview")
	bodyReader := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.artifact.read"}, "runtime-controller")
	agent, err := service.GetAgent(ctx, owner, stringMap(lease, "agentRef"))
	if err != nil {
		t.Fatal("read agent before file capability revoke", err)
	}
	_, err = service.Execute(ctx, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-files-revoke-live", ExpectedVersion: &agent.Version},
		Payload:  command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: false}})
	if err != nil {
		t.Fatal("revoke live file capability", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		current, readErr := service.GetAgent(cleanup, owner, agent.Ref)
		if readErr != nil {
			t.Error("read agent for file grant restoration", readErr)
			return
		}
		_, restoreErr := service.Execute(cleanup, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "runtime-files-restore-live", ExpectedVersion: &current.Version},
			Payload:  command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}})
		if restoreErr != nil {
			t.Error("restore fixture file grant", restoreErr)
		}
	}()
	for _, purpose := range []string{runtimecontract.FilePurposeProject, runtimecontract.FilePurposeWorkspaceInput, runtimecontract.FilePurposeRunResult} {
		execution := runtimeFilesTestContext(t, lease, purpose)
		// Discovery must be denied even when no entry matches; an empty list is not a current grant.
		// Discovery отклоняется и при отсутствии совпадений; пустой список не является текущим grant.
		if _, err := service.GetExecutionFileManifest(ctx, manifestReader, execution, query.Page{Size: 1}); !errors.Is(err, errs.ErrNotFound) {
			t.Errorf("revoked %s manifest remained available: %v", purpose, err)
		}
		if _, err := service.SearchExecutionFiles(ctx, searcher, execution, "absent-revoked-file", query.Page{Size: 1}); !errors.Is(err, errs.ErrNotFound) {
			t.Errorf("revoked %s empty search remained available: %v", purpose, err)
		}
	}
	execution := runtimeFilesTestContext(t, lease, runtimecontract.FilePurposeProject)
	exact := query.ExecutionFileRef{EntryRef: file.EntryRef, ArtifactRef: file.ArtifactRef, Revision: file.Revision, Digest: file.Digest}
	if _, err := service.GetExecutionFileMetadata(ctx, metadataReader, execution, exact); !errors.Is(err, errs.ErrNotFound) {
		t.Errorf("revoked metadata remained available: %v", err)
	}
	if _, err := service.PreviewExecutionFile(ctx, previewer, execution, exact, 16384); !errors.Is(err, errs.ErrNotFound) {
		t.Errorf("revoked preview remained available: %v", err)
	}
	if result, err := service.ReadExecutionArtifact(ctx, bodyReader, execution.LeaseRef, execution.Fence, execution.Generation, file.ArtifactRef); !errors.Is(err, errs.ErrNotFound) {
		if result.Reader != nil {
			_ = result.Reader.Close()
		}
		t.Errorf("revoked body remained available: %v", err)
	}
}
