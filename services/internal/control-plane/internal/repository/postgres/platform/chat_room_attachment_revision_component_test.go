package platform

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// testChatRoomAttachmentRevision checks that reopening an old message cannot silently
// substitute a later file revision even when both readers can download it in the project.
// The fixture advances one head and leaves the other attachment in the same message intact.
// testChatRoomAttachmentRevision проверяет, что при повторном открытии старого сообщения
// нельзя незаметно заменить вложение доступной обоим читателям новой редакцией файла.
// В тестовой базе меняется только один файл, второе вложение должно остаться в сообщении.
func testChatRoomAttachmentRevision(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	store := &fileOwnerCountStore{VersionedStore: objectstoragetest.NewVersioned()}
	repository.objects = store
	configureComponentArtifactScanner(t, repository)
	seedObservedCatalogFixture(t, ctx, repository)
	service, owner := newProjectOwnerComponentService(t, ctx, repository)
	execute := newComponentCommandExecutor(t, ctx, service, "room-revision-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Shared files", Language: "en"}).Project.Ref
	member, memberRef := previewAuthorityActor(t, ctx, repository, service, owner, "room-revision-reader",
		[]string{"project.view", "artifact.view", "artifact.download"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project})
	room, err := service.CreateChatRoom(ctx, owner, value.Mutation{IdempotencyKey: "room-revision-create"}, project, "Files", []string{memberRef}, nil)
	if err != nil {
		t.Fatal(err)
	}
	upload := func(body string, revision int64) entity.Artifact {
		t.Helper()
		file, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "room-revision-upload-" + body}, platformrepo.ArtifactUpload{
			ProjectRef: project, FolderPath: "/projects/" + project + "/files", FileName: "document.txt",
			MediaType: "text/plain", SizeBytes: int64(len(body)), Reader: strings.NewReader(body),
		})
		if err != nil || file.Revision != revision || file.CurrentRevisionRef == "" {
			t.Fatalf("upload shared file at revision %d: got revision %d, error %v", revision, file.Revision, err)
		}
		return file
	}
	// Имена совпадают, но у каждого файла своя единственная редакция.
	changed, kept := upload("original", 1), upload("unchanged", 2)
	set := finalizedAttachmentSetRef(t, ctx, service, owner, project, "RUN_INPUT", "room-revision-set", changed.Ref, kept.Ref)
	version := int64(room.Version)
	sent, err := service.SendChatRoomMessage(ctx, owner, value.Mutation{IdempotencyKey: "room-revision-send", ExpectedVersion: &version},
		room.Ref, "Two documents", "", nil, set)
	if err != nil {
		t.Fatal(err)
	}
	check := func(revision int64, expected ...entity.Artifact) {
		t.Helper()
		refs := make([]string, len(expected))
		revisions := make(map[string]string, len(expected))
		for i, file := range expected {
			refs[i] = file.Ref
			revisions[file.Ref] = file.CurrentRevisionRef
		}
		for i, reader := range []value.Principal{owner, member} {
			head, err := service.GetArtifact(ctx, reader, changed.Ref)
			if err != nil || head.Revision != revision || !slices.Contains(head.NextActions, "DOWNLOAD") {
				t.Fatalf("reader %d lost independent project access at revision %d: %v", i, revision, err)
			}
			history, err := service.ReadChatRoom(ctx, reader, room.Ref, "")
			if err != nil || len(history.Items) != 1 || history.Items[0].Ref != sent.Ref || !slices.Equal(history.Items[0].Artifacts, refs) ||
				!maps.Equal(history.Items[0].ArtifactRevisionRefs, revisions) {
				t.Errorf("reader %d received incorrect original attachments at revision %d: %v", i, revision, err)
			}
		}
	}
	check(1, changed, kept)
	advanceFileOwnerFixtureHead(t, ctx, repository, store, resolvedComponentScope(t, ctx, repository, owner), changed, "revised")
	check(2, kept)
}
