package platform

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// resultFolderFault tracks the first immutable version and injects one fault at the second leaf.
// resultFolderFault запоминает первую неизменяемую версию и воспроизводит один сбой на втором файле.
type resultFolderFault struct {
	objectstorage.Store
	first objectstorage.Receipt
	scans int
	mode  string
}

// Put refuses the second write when requested, leaving the first version for the real cleanup path.
// Put по запросу отклоняет вторую запись, оставляя первую версию для штатной очистки.
func (fault *resultFolderFault) Put(ctx context.Context, input objectstorage.PutInput) (objectstorage.Receipt, error) {
	if fault.mode == "storage" && fault.first.Key != "" {
		return objectstorage.Receipt{}, io.ErrUnexpectedEOF
	}
	receipt, err := fault.Store.Put(ctx, input)
	if err == nil && fault.first.Key == "" {
		fault.first = receipt
	}
	return receipt, err
}

// Ready can simulate an outage after one scan, before the next file is consumed.
// Ready имитирует сбой после первой проверки, до приёма следующего файла.
func (fault *resultFolderFault) Ready(ctx context.Context) error {
	if fault.mode == "offline" && fault.scans > 0 {
		return errs.ErrUnavailable
	}
	return ctx.Err()
}

// ScanReader varies only the second synthetic verdict to exercise rollback after an accepted leaf.
// ScanReader меняет только второй синтетический вердикт для проверки отката после принятия первого файла.
func (fault *resultFolderFault) ScanReader(ctx context.Context, reader io.Reader, size int64) (value.ArtifactScan, error) {
	fault.scans++
	scanner := componentArtifactScanner{}
	if fault.scans == 2 {
		switch fault.mode {
		case "infected", "limit":
			scanner.infected = true
		case "digest":
			scanner.mismatch = true
		case "unavailable":
			scanner.err = io.ErrUnexpectedEOF
		}
	}
	report, err := scanner.ScanReader(ctx, reader, size)
	report.ArchiveFileLimit = fault.mode == "limit" && fault.scans == 2
	return report, err
}

// checkResultFolderRollback requires absence of partially published files, receipts, events and object versions.
// checkResultFolderRollback требует отсутствия частичных файлов, квитанций, событий и версий объектов.
func checkResultFolderRollback(t *testing.T, ctx context.Context, repository *Repository, publish func(string, string) error, proof func(string) completionReceiptProof) {
	t.Helper()
	originalStore, originalScanner := repository.objects, repository.artifactScanner
	defer func() { repository.objects, repository.artifactScanner = originalStore, originalScanner }()
	for _, test := range []struct {
		mode string
		want error
	}{
		{"unavailable", errs.ErrUnavailable}, {"digest", errs.ErrConflict}, {"storage", errs.ErrUnavailable},
	} {
		fault := &resultFolderFault{Store: originalStore, mode: test.mode}
		repository.objects, repository.artifactScanner = fault, fault
		key := "folder-refusal-" + test.mode
		if err := publish(key, "report.md"); !errors.Is(err, test.want) || fault.scans != 2 || fault.first.Key == "" {
			t.Fatalf("fault %s not reached or ignored: scans=%d err=%v", test.mode, fault.scans, err)
		}
		if _, err := originalStore.Head(ctx, fault.first.Key, fault.first.VersionID); !errors.Is(err, objectstorage.ErrNotFound) {
			t.Fatalf("staged object survived %s: %v", test.mode, err)
		}
		state := proof(key)
		if state.Artifacts != 0 || state.Revisions != 0 || state.ArtifactEvents != 0 || state.Turns != 0 || state.Receipts != 0 {
			t.Fatalf("partial result committed after %s: %+v", test.mode, state)
		}
	}
}

// checkResultFolderVisibility follows exact ACL grants and deletions through VFS and revision downloads.
// checkResultFolderVisibility сверяет точные допуски и удаления через VFS и скачивание конкретных версий.
func checkResultFolderVisibility(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner, reader value.Principal, tree query.Filter, leaves []entity.VFSNode) {
	t.Helper()
	resolved, err := repository.ResolvePrincipal(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.GetArtifact(ctx, owner, leaves[0].EntityRef)
	if err != nil {
		t.Fatal(err)
	}
	root := tree
	root.ResourceRef = "/projects/" + tree.ProjectRef + "/runs/" + first.RunRef + "/workspace/results"
	root.Query = ""
	root.VFSKinds = nil
	// check checks that both directory and leaf counts follow the current grants and active revisions.
	// check проверяет соответствие числа каталогов и файлов действующим правам и активным версиям.
	check := func(actor value.Principal, expected int) {
		t.Helper()
		nodes, count, _, err := service.ListVFSNodes(ctx, actor, root)
		if err != nil || count != int64(min(expected, 1)) || len(nodes) != min(expected, 1) {
			t.Fatalf("root folder count: %d want %d err=%v", count, min(expected, 1), err)
		}
		files, count, _, err := service.SearchVFS(ctx, actor, tree)
		if err != nil || count != int64(expected) || len(files) != expected {
			t.Fatalf("visible leaves: %d want %d err=%v", count, expected, err)
		}
	}
	// download verifies an immutable revision's access, size and digest after each transition.
	// download проверяет доступ, размер и хеш неизменяемой версии после каждого перехода.
	download := func(actor value.Principal, allowed bool) {
		t.Helper()
		content, err := service.DownloadArtifactRevision(ctx, actor, first.Ref, first.CurrentRevisionRef, "DOWNLOAD")
		if err != nil {
			if !allowed && (errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden)) {
				return
			}
			t.Fatal("wrong download outcome", err)
		}
		defer content.Reader.Close()
		if !allowed {
			t.Fatal("download after revocation")
		}
		data, err := io.ReadAll(io.LimitReader(content.Reader, 32))
		if err != nil || int64(len(data)) != first.SizeBytes || fmt.Sprintf("sha256:%x", sha256.Sum256(data)) != first.Digest {
			t.Fatal("result bytes changed", err)
		}
	}
	check(reader, 0)
	download(reader, false)
	artifactGrant := previewAuthorityGrant(t, ctx, service, owner, "folder-file-reader", resolved.ActorID, []string{"artifact.view", "artifact.download"}, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "ARTIFACT", ResourceRef: first.Ref, ProjectRef: tree.ProjectRef})
	check(reader, 0)
	// checkLinks tests visibility of the related run independently of the artifact grant.
	// checkLinks проверяет видимость связанного запуска отдельно от права на файл.
	checkLinks := func(visible bool) {
		t.Helper()
		expectedRun, expectedSession, expectedNode, expectedFolder := "", "", "", ""
		var expectedCount int64
		if visible {
			expectedRun, expectedSession, expectedNode, expectedFolder = first.RunRef, first.SessionRef, first.NodeRef, first.FolderPath
			expectedCount = 1
		}
		restricted, err := service.GetArtifact(ctx, reader, first.Ref)
		if err != nil || restricted.FolderPath != expectedFolder || restricted.RunRef != expectedRun || restricted.SessionRef != expectedSession || restricted.NodeRef != expectedNode {
			t.Errorf("artifact details do not match run visibility=%v: %v", visible, err)
		}
		filter := query.Filter{ProjectRef: tree.ProjectRef, Query: first.FileName}
		files, count, _, err := service.ListArtifacts(ctx, reader, filter)
		if err != nil || count != 1 || len(files) != 1 || files[0].Ref != first.Ref || files[0].RunRef != expectedRun || files[0].SessionRef != expectedSession || files[0].NodeRef != expectedNode || files[0].FolderPath != expectedFolder {
			t.Errorf("artifact list does not match run visibility=%v: count=%d err=%v", visible, count, err)
		}
		filter.ResourceRef = first.RunRef
		files, count, cursor, err := service.ListArtifacts(ctx, reader, filter)
		if err != nil || count != expectedCount || int64(len(files)) != expectedCount || cursor != "" {
			t.Errorf("run filter does not match run visibility=%v: count=%d err=%v", visible, count, err)
		}
	}
	checkLinks(false)
	current, tx, err := repository.beginScopedSnapshotRead(ctx, resolved)
	if err != nil {
		t.Fatal(err)
	}
	replayed := first
	replay := &command.Result{Event: &entity.RunEvent{Delta: entity.RunEventDelta{Artifact: &replayed}}}
	err = projectArtifactResults(ctx, tx, current, replay)
	_ = tx.Rollback(ctx)
	if err != nil || replay.Event.Delta.Artifact == nil || replay.Event.Delta.Artifact.FolderPath != "" || replayed.RunRef != "" || replayed.SessionRef != "" || replayed.NodeRef != "" {
		t.Error("event replay disclosed run details without run access", err)
	}
	runGrant := previewAuthorityGrant(t, ctx, service, owner, "folder-run-reader", resolved.ActorID, []string{"run.view"}, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "RUN", ResourceRef: first.RunRef, ProjectRef: tree.ProjectRef})
	check(reader, 1)
	checkLinks(true)
	download(reader, true)
	events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: first.RunRef, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if item := event.Delta.Artifact; item != nil && item.Ref == first.Ref {
			found = true
			if first.FolderPath == "" || item.FolderPath != first.FolderPath {
				t.Fatal("event and authorized result folder disagree")
			}
		}
	}
	if !found {
		t.Fatal("missing nested result event")
	}
	for _, grant := range []*entity.AccessBinding{runGrant, artifactGrant} {
		if _, err := service.Execute(ctx, command.Command{Kind: command.RevokeAccessBinding, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "folder-revoke-" + grant.Ref, ExpectedVersion: &grant.Version}, Payload: command.AccessBindingInput{BindingRef: grant.Ref}}); err != nil {
			t.Fatal(err)
		}
		check(reader, 0)
		if grant == runGrant {
			checkLinks(false)
		}
	}
	download(reader, false)
	for index, leaf := range leaves {
		item, err := service.GetArtifact(ctx, owner, leaf.EntityRef)
		if err != nil {
			t.Fatal(err)
		}
		impact, err := service.GetArtifactImpact(ctx, owner, item.Ref, "DELETE")
		if err != nil || !impact.Permitted {
			t.Fatal("delete result denied", err)
		}
		input := command.Command{Kind: command.DeleteArtifact, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "delete-result-" + item.Ref, ExpectedVersion: &item.Version}, Payload: command.ArtifactLifecycleInput{ArtifactRef: item.Ref, ImpactDigest: impact.Digest}}
		if index+1 == len(leaves) {
			// Два клиента видят одинаковые версию и состав последней ветки.
			// Только одна независимая команда может удалить последний файл.
			start := make(chan struct{})
			results := make(chan error, 2)
			for _, suffix := range []string{"-one", "-two"} {
				request := input
				request.Mutation.IdempotencyKey += suffix
				go func() {
					<-start
					_, err := service.Execute(ctx, request)
					results <- err
				}()
			}
			close(start)
			a, b := <-results, <-results
			if a != nil {
				a, b = b, a
			}
			if a != nil || !(errors.Is(b, errs.ErrVersionMismatch) || errors.Is(b, errs.ErrConflict)) {
				t.Fatal("last file deleted twice or neither command committed", a, b)
			}
		} else if _, err := service.Execute(ctx, input); err != nil {
			t.Fatal(err)
		}
		check(owner, len(leaves)-index-1)
		download(owner, false)
	}
	deleted, err := service.GetArtifact(ctx, owner, first.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.RestoreArtifact, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "folder-restore", ExpectedVersion: &deleted.Version}, Payload: command.ArtifactLifecycleInput{ArtifactRef: first.Ref}}); err != nil {
		t.Fatal(err)
	}
	check(owner, 1)
	download(owner, true)
	check(reader, 0)
}
