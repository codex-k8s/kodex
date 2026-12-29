package platform

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// chatRoomFileEvent reads the exact committed organization sequence without claiming the outbox entry.
// chatRoomFileEvent читает зафиксированную позицию организации без захвата записи для доставки.
//
//go:embed testdata/sql/chat_room_file_event.sql
var chatRoomFileEvent string

// TestChatRoomFileEventsComponent ties file disclosure and revocation to one catalog refresh each.
// A duplicate, a denied edit or a text message must not trigger another refresh.
// TestChatRoomFileEventsComponent сопоставляет публикацию файла и отзыв доступа с обновлением каталога.
// Повтор, отказ при изменении состава и простой текст не должны обновлять каталог.
func TestChatRoomFileEventsComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	configureComponentArtifactScanner(t, repository)
	seedObservedCatalogFixture(t, ctx, repository)
	service, owner := newProjectOwnerComponentService(t, ctx, repository)
	execute := newComponentCommandExecutor(t, ctx, service, "room-file-events-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Room refresh", Language: "en"}).Project
	member, ref := previewAuthorityActor(t, ctx, repository, service, owner, "room-refresh-member",
		[]string{"artifact.view", "artifact.download"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	target := entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref}
	grant := previewAuthorityGrant(t, ctx, service, owner, "room-project", ref, []string{"project.view"}, target)
	room, err := service.CreateChatRoom(ctx, owner, value.Mutation{IdempotencyKey: "room-refresh-create"}, project.Ref, "Private room", []string{ref}, nil)
	if err != nil {
		t.Fatal(err)
	}
	file, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "room-refresh-upload"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Ref, FileName: "private-fixture.txt", MediaType: "text/plain", SizeBytes: 4, Reader: strings.NewReader("data")})
	if err != nil {
		t.Fatal(err)
	}
	set := finalizedAttachmentSetRef(t, ctx, service, owner, project.Ref, "RUN_INPUT", "room-refresh-input", file.Ref)
	org, cursor, err := service.GetPlatformEventCursor(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	const body = "private message body"
	check := func(event, projectRef, aggregate, kind string) {
		t.Helper()
		if event != "" {
			cursor++
		}
		_, actual, err := service.GetPlatformEventCursor(ctx, owner)
		if err != nil || cursor != actual {
			t.Fatalf("expected cursor %d, got %d: %v", cursor, actual, err)
		}
		if event == "" {
			return
		}
		var name, scope, resource, catalog, payload string
		if err := pool.QueryRow(ctx, chatRoomFileEvent, org, cursor).Scan(&name, &scope, &resource, &catalog, &payload); err != nil {
			t.Fatal(err)
		}
		if name != event || scope != projectRef || resource != aggregate || catalog != kind {
			t.Fatal("unexpected catalog refresh")
		}
		for _, private := range []string{room.Ref, ref, file.FileName, body, set} {
			if strings.Contains(payload, private) {
				t.Fatal("room data in catalog refresh")
			}
		}
	}
	version := int64(room.Version)
	send := value.Mutation{IdempotencyKey: "room-refresh-share", ExpectedVersion: &version}
	edit := value.Mutation{IdempotencyKey: "room-refresh-revoke", ExpectedVersion: &version}
	if _, err := service.SendChatRoomMessage(ctx, owner, value.Mutation{IdempotencyKey: "room-refresh-plain", ExpectedVersion: &version}, room.Ref, body, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ReplaceChatRoomMembers(ctx, member, edit, room.Ref, nil, nil); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("participant edit: %v", err)
	}
	check("", "", "", "")
	for index := range 2 {
		if _, err := service.SendChatRoomMessage(ctx, owner, send, room.Ref, body, "", nil, set); err != nil {
			t.Fatal(err)
		}
		if index == 0 {
			check("ARTIFACT_CHANGED", "", file.Ref, "ARTIFACT")
		} else {
			check("", "", "", "")
		}
	}
	if _, err := service.GetArtifact(ctx, member, file.Ref); err != nil {
		t.Fatal(err)
	}
	// Revoking project visibility hides the reader without editing the stored audience.
	// Отзыв доступа к проекту скрывает читателя без изменения записанного состава.
	execute(command.RevokeAccessBinding, owner, "revoke-reader", &grant.Version, command.AccessBindingInput{BindingRef: grant.Ref})
	visible, err := service.ListChatRooms(ctx, owner, project.Ref, "")
	if err != nil || len(visible.Items) != 1 || len(visible.Items[0].Users) != 1 || visible.Items[0].Users[0].Ref == ref {
		t.Fatalf("revoked reader still in room list: %v", err)
	}
	history, err := service.ReadChatRoom(ctx, owner, room.Ref, "")
	if err != nil || len(history.Room.Users) != 1 || history.Room.Users[0].Ref == ref {
		t.Fatalf("revoked reader still in room details: %v", err)
	}
	_, cursor, err = service.GetPlatformEventCursor(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	for index := range 2 {
		if _, err := service.ReplaceChatRoomMembers(ctx, owner, edit, room.Ref, nil, nil); err != nil {
			t.Fatal(err)
		}
		if index == 0 {
			check("PROJECT_CHANGED", project.Ref, project.Ref, "PROJECT")
		} else {
			check("", "", "", "")
		}
	}
	previewAuthorityGrant(t, ctx, service, owner, "room-read-back", ref, []string{"project.view"}, target)
	if _, err := service.GetArtifact(ctx, member, file.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("removed member file: %v", err)
	}
}
