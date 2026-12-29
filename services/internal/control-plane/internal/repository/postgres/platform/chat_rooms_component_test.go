package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestChatRoomsComponent verifies explicit dispatch, scoped retries, reply identity and revocation against real PostgreSQL.
// TestChatRoomsComponent проверяет адресную доставку, повтор, автора ответа и отзыв доступа на PostgreSQL.
func TestChatRoomsComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	configureComponentArtifactScanner(t, repository)
	seedObservedCatalogFixture(t, ctx, repository)
	service, owner := newProjectOwnerComponentService(t, ctx, repository)
	execute := newComponentCommandExecutor(t, ctx, service, "room-test-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Project room", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "test-room-agent", "Analyst")
	execute(command.ChangeAgentCapability, owner, "room-artifacts", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true})
	second := createLifecycleAgent(t, ctx, service, owner, project.Ref, "test-room-second", "Buyer")
	perms := []string{"project.view", "agent.view", "agent.launch", "run.view", "workflow.view", "artifact.upload", "artifact.view", "artifact.download", "artifact.bind"}
	target := entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref}
	member, memberRef := previewAuthorityActor(t, ctx, repository, service, owner, "room-invitee", perms, target)
	peer, _ := previewAuthorityActor(t, ctx, repository, service, owner, "room-other", perms, target)
	staff := []string{agent.Ref, second.Ref}
	create := value.Mutation{IdempotencyKey: "room-test-create"}
	room, err := service.CreateChatRoom(ctx, owner, create, project.Ref, "Office", []string{memberRef}, staff)
	if err != nil || len(room.Users) != 2 || len(room.Agents) != 2 || room.Version != 1 || !room.CanManage {
		t.Fatalf("create room: %v", err)
	}
	replay, err := service.CreateChatRoom(ctx, owner, create, project.Ref, "Office", []string{memberRef}, staff)
	if err != nil || room.Ref != replay.Ref {
		t.Fatalf("retry room: %v", err)
	}
	if _, err := service.CreateChatRoom(ctx, owner, create, project.Ref, "Different", []string{memberRef}, staff); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("key reused: %v", err)
	}
	page, err := service.ListChatRooms(ctx, member, project.Ref, "")
	if err != nil || len(page.Items) != 1 || page.Items[0].CanManage {
		t.Fatalf("member list: %v", err)
	}
	page, err = service.ListChatRooms(ctx, peer, "", "")
	if err != nil || len(page.Items) > 0 {
		t.Fatalf("outsider list: %v", err)
	}
	if _, err := service.ReadChatRoom(ctx, peer, room.Ref, ""); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("outside room: %v", err)
	}
	version := int64(1)
	mutation := func(key string) value.Mutation {
		return value.Mutation{ExpectedVersion: &version, IdempotencyKey: "room-write-" + key}
	}
	if _, err := service.ReplaceChatRoomMembers(ctx, member, mutation("remove"), room.Ref, nil, nil); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("non-owner edit: %v", err)
	}
	if len(room.LaunchableAgentRefs) != 2 || !slices.Contains(room.LaunchableAgentRefs, second.Ref) {
		t.Fatal("missing authorized employees in the room")
	}
	disabled := execute(command.SetAgentEnabled, owner, "disable", &second.Version, command.AgentInput{Ref: second.Ref, Enabled: false}).Agent
	paused, err := service.ReadChatRoom(ctx, member, room.Ref, "")
	if err != nil || len(paused.Room.Agents) != 2 || !slices.Equal(paused.Room.LaunchableAgentRefs, []string{agent.Ref}) {
		t.Fatalf("disabled member must remain visible but not callable: %v", err)
	}
	if _, err := service.SendChatRoomMessage(ctx, member, mutation("disabled"), room.Ref, "No partial run", "", staff, ""); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("disabled room recipient: %v", err)
	}
	if _, err := service.CreateChatRoom(ctx, owner, value.Mutation{IdempotencyKey: "room-disabled-create"}, project.Ref, "Unavailable", nil, staff); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("new invitation of disabled employee: %v", err)
	}
	execute(command.SetAgentEnabled, owner, "enable", &disabled.Version, command.AgentInput{Ref: second.Ref, Enabled: true})
	restored, err := service.ReadChatRoom(ctx, member, room.Ref, "")
	if err != nil || len(restored.Room.LaunchableAgentRefs) != 2 || len(restored.Items) != 0 || restored.Room.Version != room.Version {
		t.Fatalf("restored eligibility without membership change: %v", err)
	}
	file, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "room-image-upload"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Ref, FileName: "input.txt", MediaType: "text/plain", SizeBytes: 4, Reader: strings.NewReader("data")})
	if err != nil {
		t.Fatal(err)
	}
	set := finalizedAttachmentSetRef(t, ctx, service, owner, project.Ref, "RUN_INPUT", "room-input", file.Ref)
	if _, err := service.GetArtifact(ctx, member, file.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("draft exposed: %v", err)
	}
	ordinary, err := service.SendChatRoomMessage(ctx, owner, mutation("ordinary"), room.Ref, "@Analyst", "", nil, set)
	if err != nil {
		t.Fatalf("ordinary: %v", err)
	}
	t.Run("original_attachment_revision", testChatRoomAttachmentRevision)
	history, err := service.ReadChatRoom(ctx, member, room.Ref, "")
	if err != nil || len(history.Items) != 1 || len(history.Items[0].Artifacts) != 1 || history.Items[0].Artifacts[0] != file.Ref {
		t.Fatalf("gallery: %d %v", len(history.Items), err)
	}
	if _, err := service.GetArtifact(ctx, member, file.Ref); err != nil {
		t.Fatalf("room file: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.LaunchRun, Principal: member, Mutation: value.Mutation{IdempotencyKey: "room-rebind"},
		Payload: command.LaunchRunInput{ProjectRef: project.Ref, Title: "Personal", Task: "Use file",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, AttachmentSetRef: set},
	}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("received room set was bound to a private run: %v", err)
	}
	if _, err := service.GetArtifact(ctx, peer, file.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("file escaped room: %v", err)
	}
	if _, err := service.SendChatRoomMessage(ctx, member, mutation("reply"), room.Ref, "Reply", ordinary.Ref, nil, ""); err != nil {
		t.Fatalf("reply to person: %v", err)
	}
	if _, err := service.SendChatRoomMessage(ctx, member, mutation("invalid"), room.Ref, "Unknown", "", []string{"agt_unknown"}, ""); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("unknown target: %v", err)
	}
	history, err = service.ReadChatRoom(ctx, owner, room.Ref, "")
	if err != nil || len(history.Items) != 2 || history.Items[0].ReplyRef != ordinary.Ref {
		t.Fatalf("unexpected dispatch: %v %d", err, len(history.Items))
	}
	send := func(key, reply string) (entity.ChatRoomReceipt, error) {
		return service.SendChatRoomMessage(ctx, owner, mutation(key), room.Ref, "Please check", reply, []string{agent.Ref}, "")
	}
	// One lost acknowledgement races a retry and a different participant using the same client key.
	// Потерянное подтверждение приводит к повтору одновременно с отправкой другим участником с тем же ключом клиента.
	var receipts [3]entity.ChatRoomReceipt
	var failures [3]error
	var writers sync.WaitGroup
	start := make(chan struct{})
	for i := range receipts {
		writers.Go(func() {
			<-start
			if i == 2 {
				receipts[i], failures[i] = service.SendChatRoomMessage(ctx, member, mutation("direct"), room.Ref, "Another sender", "", nil, "")
				return
			}
			receipts[i], failures[i] = send("direct", "")
		})
	}
	close(start)
	writers.Wait()
	for i, failure := range failures {
		if failure != nil || receipts[i].Ref == "" {
			t.Fatalf("concurrent send %d: %v", i, failure)
		}
	}
	receipt := receipts[0]
	if receipt.Ref != receipts[1].Ref || receipt.Ref == receipts[2].Ref {
		t.Fatal("concurrent delivery did not isolate the sender or deduplicate the retry")
	}
	again, err := send("direct", "")
	if err != nil || again.Ref != receipt.Ref {
		t.Fatalf("duplicate dispatch: %v", err)
	}
	history, err = service.ReadChatRoom(ctx, member, room.Ref, "")
	if err != nil || len(history.Items) != 5 || !slices.ContainsFunc(history.Items, func(item entity.ChatRoomMessage) bool {
		return item.Ref == receipts[2].Ref && item.AuthorRef == memberRef && item.Text == "Another sender"
	}) {
		t.Fatalf("concurrent messages: %d %v", len(history.Items), err)
	}
	answer := func(items []entity.ChatRoomMessage) entity.ChatRoomMessage {
		t.Helper()
		index := slices.IndexFunc(items, func(item entity.ChatRoomMessage) bool {
			return item.FromAgent && item.AuthorRef == agent.Ref
		})
		if index < 0 {
			t.Fatal("employee answer not found")
		}
		return items[index]
	}
	original := answer(history.Items).Ref
	runs, total, _, err := service.ListRuns(ctx, owner, query.Filter{ProjectRef: project.Ref, Page: query.Page{Size: 10}})
	if err != nil || len(runs) != 1 || total != 1 {
		t.Fatalf("expected one launch: %v %d", err, total)
	}
	if _, err := service.ReplaceChatShare(ctx, owner, runs[0].SessionRef, mutation("reshare"), "PROJECT", nil); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("shared dispatch accepted a project-wide share: %v", err)
	}
	worker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim",
	}, "runtime-controller")
	lease := claimComponentExecution(t, ctx, service, worker, runs[0].Ref, "room-complete")
	if _, count, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref, Page: query.Page{Size: 10}}); err != nil || count != 0 {
		t.Fatalf("shared turn leaked into private work catalog: %d %v", count, err)
	}
	for _, mode := range []string{"STEER", "QUEUE"} {
		_, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "room-private-" + mode}, platformrepo.WorkMessageInput{
			RunRef: runs[0].Ref, Mode: mode, Text: "Private follow-up.", SessionRefs: []string{runs[0].SessionRef},
		})
		if !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("private %s entered shared turn: %v", mode, err)
		}
	}
	publicAnswer := "Reviewed the file."
	progress := worker
	progress.Permission = "platform.runtime.execution.progress"
	execute(command.ReportExecutionProgress, progress, "previous-final", nil, command.LeaseInput{
		LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
		Message: &entity.RunMessage{Ref: "msg_room_previous", Phase: "FINAL", Revision: 1, Text: "Previous attempt."},
	})
	if pending, err := service.ReadChatRoom(ctx, member, room.Ref, ""); err != nil || len(pending.Items) == 0 || answer(pending.Items).Text != "" {
		t.Fatalf("uncommitted final was visible: %v", err)
	}
	execute(command.ReportExecutionProgress, progress, "final", nil, command.LeaseInput{
		LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
		Message: &entity.RunMessage{Ref: "msg_room_public", Phase: "FINAL", Revision: 1, Text: publicAnswer},
	})
	completeClaimedExecution(t, ctx, service, worker, lease, "room-complete", true)
	history, err = service.ReadChatRoom(ctx, member, room.Ref, "")
	if err != nil || len(history.Items) != 5 || answer(history.Items).Text != publicAnswer {
		t.Fatalf("agent answer: %d %v", len(history.Items), err)
	}
	sent, err := service.ReadChatRoom(ctx, owner, room.Ref, "")
	if err != nil || len(sent.Items) != 5 || len(answer(sent.Items).Artifacts) != 1 {
		t.Fatalf("missing published result: %v", err)
	}
	output, err := service.GetArtifact(ctx, owner, answer(sent.Items).Artifacts[0])
	if err != nil || output.FileName != "customer-response.txt" {
		t.Fatalf("unexpected published result: %v", err)
	}
	if len(answer(history.Items).Artifacts) != 1 || answer(history.Items).Artifacts[0] != output.Ref {
		t.Fatalf("member did not receive published result: %d", len(answer(history.Items).Artifacts))
	}
	shared, err := service.GetArtifact(ctx, member, output.Ref)
	if err != nil {
		t.Fatalf("member cannot open shared answer file: %v", err)
	}
	if shared.RunRef != "" || shared.SessionRef != "" || shared.NodeRef != "" || shared.FolderPath != "" || len(shared.NextActions) != 1 || shared.NextActions[0] != "DOWNLOAD" {
		t.Fatal("room attachment revealed execution context or mutation rights")
	}
	if _, err := service.GetArtifact(ctx, peer, output.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("non-member sees shared answer file: %v", err)
	}
	if _, _, _, err := service.ListRunEvents(ctx, member, query.Filter{ResourceRef: runs[0].Ref, Page: query.Page{Size: 10}}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("shared answer exposed private run: %v", err)
	}
	if _, err := send("combined", original); err != nil {
		t.Fatalf("reply and mention: %v", err)
	}
	next := execute(command.ClaimExecution, worker, "lost-writer", nil, command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1})
	if len(next.RuntimeItems) != 1 {
		t.Fatal("expected one reply execution")
	}
	lost := next.RuntimeItems[0]
	execute(command.ReportExecutionProgress, progress, "lost-answer", nil, command.LeaseInput{
		LeaseRef: stringMap(lost, "leaseRef"), Fence: stringMap(lost, "fence"), Generation: lost["generation"].(int64),
		Message: &entity.RunMessage{Ref: "msg_room_lost", Phase: "FINAL", Revision: 1, Text: "Abandoned answer."},
	})
	if tag, err := pool.Exec(ctx, queryAssistantParallelLifecycleExpire, stringMap(lost, "leaseRef")); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("expire writer: %v", err)
	}
	if expired := execute(command.ClaimExecution, worker, "expire-writer", nil, command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}); len(expired.RuntimeItems) != 0 {
		t.Fatal("unexpected claim before the expired writer stopped")
	}
	execute(command.CompleteExecution, worker, "stop-writer", nil, command.CompleteExecutionInput{
		NativeSession: nativeCheckpointForClaimFixture(lost), LeaseRef: stringMap(lost, "leaseRef"),
		Fence: stringMap(lost, "fence"), Generation: lost["generation"].(int64), Success: true,
		ResultSummary: "Stopped writer checkpoint", Usage: turnUsageFixture(),
	})
	replacement := claimComponentExecution(t, ctx, service, worker, stringMap(lost, "runRef"), "replacement")
	completeClaimedExecution(t, ctx, service, worker, replacement, "replacement", false)
	recovered, err := service.ReadChatRoom(ctx, member, room.Ref, "")
	if err != nil || len(recovered.Items) != 7 || !recovered.Items[0].FromAgent || recovered.Items[0].Text != "" {
		t.Fatalf("response leaked across writer replacement: %v", err)
	}
	if _, err := service.SendChatRoomMessage(ctx, member, mutation("quote"), room.Ref, "Next", original, nil, ""); err != nil {
		t.Fatalf("reply only: %v", err)
	}
	history, err = service.ReadChatRoom(ctx, owner, room.Ref, "")
	if err != nil || len(history.Items) != 9 {
		t.Fatalf("reply dispatches: %d %v", len(history.Items), err)
	}
	image := avatarPNG(t)
	var photos []string
	for i := range 11 {
		key := fmt.Sprintf("photo-%02d", i)
		photo, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "room-file-" + key}, platformrepo.ArtifactUpload{
			ProjectRef: project.Ref, FileName: key + ".png", MediaType: "image/png", SizeBytes: int64(len(image)), Reader: bytes.NewReader(image)})
		if err != nil {
			t.Fatalf("image %d: %v", i, err)
		}
		photos = append(photos, photo.Ref)
	}
	oversized := finalizedAttachmentSetRef(t, ctx, service, owner, project.Ref, "RUN_INPUT", "room-too-many", photos...)
	if _, err := service.SendChatRoomMessage(ctx, owner, mutation("too-many"), room.Ref, "Photos", "", nil, oversized); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("eleven images: %v", err)
	}
	batch := finalizedAttachmentSetRef(t, ctx, service, owner, project.Ref, "RUN_INPUT", "room-gallery", photos[:10]...)
	if _, err := service.SendChatRoomMessage(ctx, member, mutation("borrow"), room.Ref, "Repost", "", nil, batch); err == nil {
		t.Fatal("another user forwarded an unshared set")
	}
	if _, err := service.SendChatRoomMessage(ctx, owner, mutation("ten"), room.Ref, "", "", nil, batch); err != nil {
		t.Fatalf("ten images: %v", err)
	}
	history, err = service.ReadChatRoom(ctx, member, room.Ref, "")
	if err != nil || len(history.Items) != 10 || len(history.Items[0].Artifacts) != 10 {
		t.Fatalf("image-only message: %v", err)
	}
	if _, err := service.SendChatRoomMessage(ctx, owner, mutation("two-agents"), room.Ref, "Review", "", staff, ""); err != nil {
		t.Fatalf("two employees: %v", err)
	}
	history, err = service.ReadChatRoom(ctx, member, room.Ref, "")
	if err != nil || len(history.Items) != 13 || !history.Items[0].FromAgent || !history.Items[1].FromAgent || history.Items[0].AuthorRef == history.Items[1].AuthorRef {
		t.Fatalf("expected two employees: %v", err)
	}
	ownRuns, _, _, err := service.ListRuns(ctx, member, query.Filter{ProjectRef: project.Ref, Page: query.Page{Size: 10}})
	if err != nil || len(ownRuns) != 1 {
		t.Fatalf("member's dispatch before removal: %v %d", err, len(ownRuns))
	}
	updated, err := service.ReplaceChatRoomMembers(ctx, owner, mutation("remove"), room.Ref, nil, staff)
	if err != nil || updated.Version != 2 {
		t.Fatalf("remove: %v", err)
	}
	if _, _, _, err := service.ListRunEvents(ctx, member, query.Filter{ResourceRef: ownRuns[0].Ref, Page: query.Page{Size: 10}}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("revoked initiator still sees room events: %v", err)
	}
	if _, err := service.ReadChatRoom(ctx, member, room.Ref, ""); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("revoked room: %v", err)
	}
	if _, err := service.GetArtifact(ctx, member, output.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("revoked answer file: %v", err)
	}
	if _, err := service.GetArtifact(ctx, member, file.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("revoked file: %v", err)
	}
	if _, err := service.SendChatRoomMessage(ctx, member, mutation("reply"), room.Ref, "Reply", ordinary.Ref, nil, ""); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("revoked retry: %v", err)
	}
	if _, err := send("stale", ""); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale audience: %v", err)
	}
	viewer, viewerRef := previewAuthorityActor(t, ctx, repository, service, owner, "room-reader", []string{"project.view"}, target)
	version = int64(updated.Version)
	if _, err := service.ReplaceChatRoomMembers(ctx, owner, mutation("viewer"), room.Ref, []string{viewerRef}, staff); err != nil {
		t.Fatalf("add viewer: %v", err)
	}
	limited, err := service.ReadChatRoom(ctx, viewer, room.Ref, "")
	if err != nil || len(limited.Room.Agents) != 0 || len(limited.Room.LaunchableAgentRefs) != 0 || len(limited.Items) != len(history.Items) {
		t.Fatalf("project-only membership: %v, %d agents, %d messages", err, len(limited.Room.Agents), len(limited.Items))
	}
	for i, item := range limited.Items {
		if len(item.Mentions) != 0 || item.FromAgent && (item.AuthorName != "" || item.AuthorRef != "") {
			t.Fatal("history reveals an employee outside the viewer's catalog")
		}
		if item.Ref != history.Items[i].Ref || item.Text != history.Items[i].Text {
			t.Fatal("catalog filtering changed the shared conversation")
		}
	}
	reader, readerRef := previewAuthorityActor(t, ctx, repository, service, owner, "room-staff-reader", []string{"project.view", "agent.view"}, target)
	version = int64(limited.Room.Version)
	edited, err := service.ReplaceChatRoomMembers(ctx, owner, mutation("staff-reader"), room.Ref, []string{readerRef}, staff)
	if err != nil {
		t.Fatal(err)
	}
	version = int64(edited.Version)
	observed, err := service.ReadChatRoom(ctx, reader, room.Ref, "")
	if err != nil || len(observed.Room.Agents) != 2 || len(observed.Room.LaunchableAgentRefs) != 0 || len(observed.Items) != len(history.Items) {
		t.Fatalf("read-only agent catalog must not imply launch: %v", err)
	}
	if _, err := service.SendChatRoomMessage(ctx, reader, mutation("no-launch"), room.Ref, "No launch", original, nil, ""); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("reply requires launch authority: %v", err)
	}
	if _, err := service.SendChatRoomMessage(ctx, reader, mutation("human-only"), room.Ref, "For everyone", "", nil, ""); err != nil {
		t.Fatalf("human message requires no agent authority: %v", err)
	}
	execute(command.AddPlatformMembership, owner, "reader-platform", nil, command.PlatformMembershipInput{UserRef: readerRef, Role: "MEMBER", Active: true})
	membership := execute(command.AddMembership, owner, "reader-launch", nil, command.MembershipInput{
		ProjectRef: project.Ref, UserRef: readerRef, Permissions: []string{"VIEW", "LAUNCH_RUNS"}, Active: true,
	}).Membership
	granted, err := service.ReadChatRoom(ctx, reader, room.Ref, "")
	if err != nil || len(granted.Room.LaunchableAgentRefs) != 2 || !slices.Contains(granted.Room.LaunchableAgentRefs, agent.Ref) {
		t.Fatalf("project launch permission missing in chat: %v, %d recipients", err, len(granted.Room.LaunchableAgentRefs))
	}
	version = int64(granted.Room.Version)
	if _, err := service.SendChatRoomMessage(ctx, reader, mutation("granted-launch"), room.Ref, "Check order", "", []string{agent.Ref}, ""); err != nil {
		t.Fatalf("project launch permission rejected: %v", err)
	}
	execute(command.RemoveMembership, owner, "reader-revoke", &membership.Version, command.MembershipInput{
		ProjectRef: project.Ref, MembershipRef: membership.Ref,
	})
	revoked, err := service.ReadChatRoom(ctx, reader, room.Ref, "")
	if err != nil || len(revoked.Room.LaunchableAgentRefs) != 0 || len(revoked.Room.Agents) != 2 {
		t.Fatalf("revoked project launch permission still applies: %v", err)
	}
	version = int64(revoked.Room.Version)
	if _, err := service.SendChatRoomMessage(ctx, reader, mutation("revoked-launch"), room.Ref, "Check again", "", []string{agent.Ref}, ""); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("mention must recheck revoked launch authority: %v", err)
	}
}

// TestRoomTask preserves a complete user request even when quoting a long multiline answer.
// TestRoomTask проверяет сохранность запроса при цитировании длинного многострочного ответа.
func TestRoomTask(t *testing.T) {
	text := strings.Repeat("ж", 32000)
	result := roomTask(text, strings.Repeat("🙂\n", 31000))
	if len([]rune(result)) != 32768 || !strings.HasSuffix(result, "…\n\n"+text) {
		t.Fatal("quoted context must not truncate the user task or exceed the runtime limit")
	}
}
