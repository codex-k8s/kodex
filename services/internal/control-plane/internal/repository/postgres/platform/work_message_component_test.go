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

// testActiveWorkMessageDelivery proves durable admission, frozen recipients, lease-scoped native
// receipts and partial cancellation on a started distributed execution fixture.
// testActiveWorkMessageDelivery проверяет приём, фиксированных адресатов, квитанцию точной
// аренды и частичную отмену в фикстуре распределённого выполнения.
func testActiveWorkMessageDelivery(t *testing.T, ctx context.Context, service *platformservice.Service, owner, worker value.Principal, root, child entity.Run, active map[string]any) {
	t.Helper()
	mutation := value.Mutation{IdempotencyKey: "work-delivery-component-send"}
	input := platformrepo.WorkMessageInput{RunRef: root.Ref, Mode: "QUEUE", Text: "Проверь результат.", SessionRefs: []string{root.SessionRef, child.SessionRef}}
	message, err := service.SendWorkMessage(ctx, owner, mutation, input)
	if err != nil || len(message.Recipients) != 2 || message.Version != 1 || message.Text != input.Text {
		t.Fatalf("durable broadcast acceptance failed: recipients=%d version=%d err=%v", len(message.Recipients), message.Version, err)
	}
	replayed, err := service.SendWorkMessage(ctx, owner, mutation, input)
	if err != nil || replayed.Ref != message.Ref || replayed.Sequence != message.Sequence || len(replayed.Recipients) != 2 {
		t.Fatalf("lost response replay changed the broadcast: err=%v", err)
	}
	changed := input
	changed.Text = "Другая редакция."
	if _, err := service.SendWorkMessage(ctx, owner, mutation, changed); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("conflicting retry was not rejected: %v", err)
	}
	claimWorker := worker
	claimWorker.Permission = "platform.runtime.session-deliveries.claim"
	recordWorker := worker
	recordWorker.Permission = "platform.runtime.session-deliveries.record"
	lease := command.LeaseInput{
		LeaseRef: stringMap(active, "leaseRef"), Fence: stringMap(active, "fence"), Generation: runtimeRevisionMapInt64(active, "generation"),
	}
	invalidLease := lease
	invalidLease.Generation++
	if _, err := service.ClaimSessionDelivery(ctx, claimWorker, invalidLease); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("stale worker acquired a recipient: %v", err)
	}
	intent, err := service.ClaimSessionDelivery(ctx, claimWorker, lease)
	if err != nil || intent == nil || intent.SessionRef != root.SessionRef || intent.Mode != "QUEUE" ||
		intent.NativeMode != "QUEUE" || intent.Text != input.Text || intent.ClaimToken == "" || intent.ReadbackOnly {
		t.Fatalf("worker claim did not bind the exact recipient: err=%v", err)
	}
	receipt := runtimecontract.SessionDeliveryReceipt{Ref: intent.Ref, NativeID: intent.NativeID, ClaimToken: intent.ClaimToken, State: "ADMITTED"}
	wrong := receipt
	wrong.ClaimToken = "dlc_wrong-token"
	if err := service.RecordSessionDelivery(ctx, recordWorker, lease, wrong); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("foreign token acknowledged the delivery: %v", err)
	}
	for range 2 {
		if err := service.RecordSessionDelivery(ctx, recordWorker, lease, receipt); err != nil {
			t.Fatalf("native inbox acknowledgement failed: %v", err)
		}
	}
	read := func() entity.WorkMessage {
		t.Helper()
		items, err := service.ListWorkMessages(ctx, owner, query.Filter{ResourceRef: root.Ref, Limit: 20})
		if err != nil || len(items) != 1 || items[0].Ref != message.Ref {
			t.Fatalf("message history has an ambiguous root or duplicates: count=%d err=%v", len(items), err)
		}
		return items[0]
	}
	assertStates := func(item entity.WorkMessage, rootState, childState string) {
		t.Helper()
		if len(item.Recipients) != 2 {
			t.Fatalf("frozen recipient count changed: count=%d", len(item.Recipients))
		}
		for _, recipient := range item.Recipients {
			switch recipient.SessionRef {
			case root.SessionRef:
				if recipient.State != rootState {
					t.Fatalf("root status=%s, want=%s", recipient.State, rootState)
				}
			case child.SessionRef:
				if recipient.State != childState {
					t.Fatalf("child status=%s, want=%s", recipient.State, childState)
				}
			default:
				t.Fatal("foreign session in frozen message")
			}
		}
	}
	admitted := read()
	assertStates(admitted, "WAIT_TASK", "ACCEPTED")
	if admitted.Version != 2 {
		t.Fatalf("identical ack advanced the version: %d", admitted.Version)
	}
	cancelled, err := service.CancelWorkMessage(ctx, owner, value.Mutation{
		IdempotencyKey: "work-delivery-component-cancel", ExpectedVersion: &admitted.Version,
	}, root.Ref, message.Ref)
	if err != nil {
		t.Fatalf("request partial cancel: %v", err)
	}
	assertStates(cancelled, "CANCEL_PENDING", "CANCELLED")
	cancelIntent, err := service.ClaimSessionDelivery(ctx, claimWorker, lease)
	if err != nil || cancelIntent == nil || cancelIntent.Mode != "CANCEL_PENDING" ||
		cancelIntent.NativeMode != "QUEUE" || cancelIntent.NativeID != intent.NativeID || cancelIntent.ClaimToken != intent.ClaimToken ||
		cancelIntent.Text != "" || len(cancelIntent.Attachments) != 0 {
		t.Fatalf("native cancellation lost immutable revision or lease: %v", err)
	}
	receipt.State = "DELIVERED"
	if err := service.RecordSessionDelivery(ctx, recordWorker, lease, receipt); err != nil {
		t.Fatalf("racing native delivery could not settle the cancellation: %v", err)
	}
	assertStates(read(), "DELIVERED", "CANCELLED")
}

// testWorkMessageLeaseReadback proves that an unresolved user send becomes readback-only after
// a new lease and that consecutive polls on this lease cannot make it eligible for another admit.
// testWorkMessageLeaseReadback проверяет, что после смены аренды неопределённую отправку можно
// только сверять. Повторный опрос новой аренды не разрешает повторное принятие.
func testWorkMessageLeaseReadback(t *testing.T, ctx context.Context, service *platformservice.Service, owner, worker value.Principal,
	run entity.Run, firstLease map[string]any, replace func() map[string]any,
) {
	t.Helper()
	_, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "work-delivery-replacement-send"},
		platformrepo.WorkMessageInput{RunRef: run.Ref, Mode: "STEER", Text: "Проверка смены исполнителя.", SessionRefs: []string{run.SessionRef}})
	if err != nil {
		t.Fatal(err)
	}
	claimWorker := worker
	claimWorker.Permission = "platform.runtime.session-deliveries.claim"
	poll := func(row map[string]any) *runtimecontract.SessionDeliveryIntent {
		t.Helper()
		deadline, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		interval := time.NewTicker(100 * time.Millisecond)
		defer interval.Stop()
		for {
			intent, err := service.ClaimSessionDelivery(deadline, claimWorker, command.LeaseInput{
				LeaseRef: stringMap(row, "leaseRef"), Fence: stringMap(row, "fence"), Generation: runtimeRevisionMapInt64(row, "generation"),
			})
			if err != nil {
				t.Fatal(err)
			}
			if intent != nil {
				return intent
			}
			select {
			case <-deadline.Done():
				t.Fatal("expected a pending readback after replacing the owner lease")
			case <-interval.C:
			}
		}
	}
	first := poll(firstLease)
	if first.ReadbackOnly {
		t.Fatal("initial exclusive owner received a readback-only request")
	}
	nextLease := replace()
	next := poll(nextLease)
	if !next.ReadbackOnly || next.NativeID != first.NativeID || next.ClaimToken == first.ClaimToken {
		t.Fatal("replacement lease did not retain the native ID and fence admission")
	}
	replayed := poll(nextLease)
	if !replayed.ReadbackOnly || replayed.ClaimToken != next.ClaimToken || replayed.NativeID != next.NativeID {
		t.Fatal("repeated replacement poll became eligible for native admission")
	}
	completeClaimedExecution(t, ctx, service, worker, nextLease, "root-cursor-complete-replacement", false)
}

// workMessageReadCount counts committed successful delivery reads for one immutable artifact.
// workMessageReadCount считает подтверждённые успешные чтения одного вложения досылки.
//
//go:embed testdata/sql/work_message_read_count.sql
var workMessageReadCount string

// testWorkMessageAttachments verifies authoritative file preflight, real object bytes, per-agent
// exclusion and capability revocation after admission. The worker claims are actual owner leases.
// testWorkMessageAttachments проверяет допуск, реальные байты, частичный отказ и отзыв
// возможности после приёма. Claim исполнителей использует реальные аренды владельца.
func testWorkMessageAttachments(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner, worker value.Principal,
	root, child entity.Run, active, activeChild map[string]any, revoke func(),
) {
	t.Helper()
	activeLease := func(row map[string]any) command.LeaseInput {
		return command.LeaseInput{LeaseRef: stringMap(row, "leaseRef"), Fence: stringMap(row, "fence"), Generation: runtimeRevisionMapInt64(row, "generation")}
	}
	makeSet := func(key, name, mimeType, content string) string {
		t.Helper()
		file, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: key}, platformrepo.ArtifactUpload{
			ProjectRef: root.ProjectRef, FileName: name, MediaType: mimeType, SizeBytes: int64(len(content)), Reader: strings.NewReader(content),
		})
		if err != nil {
			t.Fatalf("upload fixture: %v", err)
		}
		return finalizedAttachmentSetRef(t, ctx, service, owner, root.ProjectRef, "SESSION_TURN", key+"-set", file.Ref)
	}
	input := platformrepo.WorkMessageInput{RunRef: root.Ref, Mode: "QUEUE", SessionRefs: []string{root.SessionRef, child.SessionRef}}
	preflight := func(expectedRoot, expectedChild string) {
		t.Helper()
		result, err := service.PreflightWorkMessageAttachments(ctx, owner, value.Mutation{IdempotencyKey: "work-delivery-file-preflight"}, input)
		if err != nil || len(result.Recipients) != 2 || result.Reason != "" {
			t.Fatalf("unexpected file preflight: count=%d reason=%q err=%v", len(result.Recipients), result.Reason, err)
		}
		for _, recipient := range result.Recipients {
			expected := expectedRoot
			if recipient.SessionRef == child.SessionRef {
				expected = expectedChild
			}
			if recipient.Reason != expected || (expected == "") != (recipient.State == "ACCEPTED") {
				t.Fatalf("unexpected recipient preflight %q: state=%s reason=%s expected=%s", recipient.Title, recipient.State, recipient.Reason, expected)
			}
		}
	}
	preflight("", "ATTACHMENT_ACCESS_DENIED")
	input.AttachmentSetRef = makeSet("work-delivery-unsupported-file", "unsupported.json", "application/json", "{}")
	preflight("ATTACHMENT_FORMAT_UNSUPPORTED", "ATTACHMENT_ACCESS_DENIED")
	if _, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "work-delivery-unsupported-message"}, input); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("unsupported files reached admission: %v", err)
	}
	content := strings.Repeat("x", 8<<20) + "Проверка точного UTF-8 файла.\n"
	input.AttachmentSetRef = makeSet("work-delivery-generation-file", "ready.md", "text/markdown", content)
	preflight("", "ATTACHMENT_ACCESS_DENIED")
	message, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "work-delivery-file-message"}, input)
	if err != nil || len(message.Recipients) != 2 || message.AttachmentSetRef != input.AttachmentSetRef {
		t.Fatalf("file-only request not committed: err=%v", err)
	}
	claimWorker := worker
	claimWorker.Permission = "platform.runtime.session-deliveries.claim"
	recordWorker := worker
	recordWorker.Permission = "platform.runtime.session-deliveries.record"
	intent, err := service.ClaimSessionDelivery(ctx, claimWorker, activeLease(activeChild))
	if err != nil || intent != nil {
		t.Fatalf("denied child received an attachment-bearing message: err=%v present=%t", err, intent != nil)
	}
	intent, err = service.ClaimSessionDelivery(ctx, claimWorker, activeLease(active))
	if err != nil || intent == nil || len(intent.Attachments) != 1 {
		t.Fatalf("eligible lease did not receive attachments: err=%v", err)
	}
	file := intent.Attachments[0]
	expectedDigest := sha256.Sum256([]byte(content))
	if !file.Valid() || file.Name != "ready.md" || file.MediaType != "text/markdown" ||
		file.SHA256 != hex.EncodeToString(expectedDigest[:]) || file.SizeBytes != int64(len(content)) {
		t.Fatal("delivery body does not match the author-selected immutable revision")
	}
	streamWorker := worker
	streamWorker.Permission = "platform.runtime.execution.artifact.stream"
	assertReads := func(want int) {
		t.Helper()
		var count int
		if err := repository.pool.QueryRow(ctx, workMessageReadCount, file.Ref).Scan(&count); err != nil || count != want {
			t.Fatalf("delivery read audits: got %d, want %d, err=%v", count, want, err)
		}
	}
	assertReads(0)
	abandoned, err := service.OpenSessionDeliveryArtifact(ctx, streamWorker, activeLease(active), runtimecontract.SessionDeliveryArtifactBinding{
		DeliveryRef: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, Attachment: file,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := abandoned.Reader.Close(); err != nil {
		t.Fatal(err)
	}
	assertReads(0)
	binding := checkDeliveryStream(t, ctx, repository, streamWorker, activeLease(active), intent, content)
	assertReads(1)
	deny := func(lease command.LeaseInput, b runtimecontract.SessionDeliveryArtifactBinding) {
		t.Helper()
		if opened, err := service.OpenSessionDeliveryArtifact(ctx, streamWorker, lease, b); err == nil || opened.Reader != nil {
			t.Fatal("foreign or stale claim opened a delivery stream")
		}
	}
	deny(activeLease(activeChild), binding)
	stale := activeLease(active)
	stale.Generation++
	deny(stale, binding)
	for _, mutate := range []func(*runtimecontract.SessionDeliveryArtifactBinding){
		func(b *runtimecontract.SessionDeliveryArtifactBinding) { b.Attachment.Revision++ },
		func(b *runtimecontract.SessionDeliveryArtifactBinding) { b.Attachment.SizeBytes++ },
		func(b *runtimecontract.SessionDeliveryArtifactBinding) { b.Attachment.SHA256 = strings.Repeat("a", 64) },
		func(b *runtimecontract.SessionDeliveryArtifactBinding) { b.Attachment.Name = "replacement.md" },
		func(b *runtimecontract.SessionDeliveryArtifactBinding) {
			b.ClaimToken = "dlc_" + strings.Repeat("a", 24)
		},
		func(b *runtimecontract.SessionDeliveryArtifactBinding) {
			b.DeliveryRef = "dlv_" + strings.Repeat("a", 24)
		},
		func(b *runtimecontract.SessionDeliveryArtifactBinding) { b.NativeID = "msg_" + strings.Repeat("a", 64) },
	} {
		bad := binding
		mutate(&bad)
		deny(activeLease(active), bad)
	}
	authorize := worker
	authorize.Permission = "platform.runtime.session-deliveries.authorize"
	modelIDs := []string{intent.NativeID}
	if err := service.RecordSessionDelivery(ctx, recordWorker, activeLease(active), runtimecontract.SessionDeliveryReceipt{
		Ref: intent.Ref, NativeID: intent.NativeID, ClaimToken: intent.ClaimToken, State: "ADMITTED",
	}); err != nil {
		t.Fatal("queue did not enter WAIT_TASK", err)
	}
	readService, trace := tracedLeaseReader(t, ctx, repository, queryRuntimeLeaseForUpdateSelectRuntimeLeasesOrganizationIdRef)
	model := func(ctx context.Context) error {
		return readService.AuthorizeSessionDeliveries(ctx, authorize, activeLease(active), "MODEL", modelIDs)
	}
	checkRuntimeLeaseUpdate(t, ctx, repository, trace, activeLease(active), 30*time.Second, nil, model)
	checkRuntimeLeaseUpdate(t, ctx, repository, trace, activeLease(active), -time.Second, errs.ErrForbidden, model)
	assertReads(1)
	if err := service.AuthorizeSessionDeliveries(ctx, authorize, activeLease(active), "RESUME", modelIDs); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("ordinary execution authorized a reopened inbox: %v", err)
	}
	receipt := runtimecontract.SessionDeliveryReceipt{Ref: intent.Ref, NativeID: intent.NativeID, ClaimToken: intent.ClaimToken, State: "DELIVERED"}
	if err := service.RecordSessionDelivery(ctx, recordWorker, activeLease(active), receipt); err != nil {
		t.Fatalf("record exact attachment receipt: %v", err)
	}
	deny(activeLease(active), binding)
	admittedFile, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "work-delivery-revoked-admitted-file"}, input)
	if err != nil || len(admittedFile.Recipients) != 2 {
		t.Fatalf("setup for an already admitted attachment: %v", err)
	}
	pendingFile, err := service.ClaimSessionDelivery(ctx, claimWorker, activeLease(active))
	if err != nil || pendingFile == nil || len(pendingFile.Attachments) != 1 {
		t.Fatalf("fixture could not claim the file before revocation: %v", err)
	}
	inflight, err := service.OpenSessionDeliveryArtifact(ctx, streamWorker, activeLease(active), runtimecontract.SessionDeliveryArtifactBinding{
		DeliveryRef: pendingFile.Ref, ClaimToken: pendingFile.ClaimToken, NativeID: pendingFile.NativeID, Attachment: pendingFile.Attachments[0],
	})
	if err != nil {
		t.Fatal("failed to start transfer before revocation", err)
	}
	n, err := io.Copy(io.Discard, inflight.Reader)
	if closeErr := inflight.Reader.Close(); err != nil || closeErr != nil || n != file.SizeBytes {
		t.Fatal("incomplete delivery before revocation")
	}
	assertReads(1)
	pendingReceipt := runtimecontract.SessionDeliveryReceipt{Ref: pendingFile.Ref, ClaimToken: pendingFile.ClaimToken, NativeID: pendingFile.NativeID, State: "ADMITTED"}
	if err := service.RecordSessionDelivery(ctx, recordWorker, activeLease(active), pendingReceipt); err != nil {
		t.Fatalf("fixture could not record admission before revocation: %v", err)
	}
	if revoked, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "work-delivery-revoked-file-message"}, input); err != nil || len(revoked.Recipients) != 2 {
		t.Fatalf("setup for revoked capability: %v", err)
	}
	revoke()
	if err := inflight.Confirm(ctx); err == nil {
		t.Fatal("stale claim confirmed a transfer after revocation")
	}
	assertReads(1)
	if err := service.AuthorizeSessionDeliveries(ctx, authorize, activeLease(active), "MODEL", modelIDs); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("retained native file pins bypassed current capability: %v", err)
	}
	intent, err = service.ClaimSessionDelivery(ctx, claimWorker, activeLease(active))
	if err != nil || intent != nil {
		t.Fatalf("file bytes leaked after capability revocation: err=%v present=%t", err, intent != nil)
	}
	cancel, err := service.ClaimSessionDelivery(ctx, claimWorker, activeLease(active))
	if err != nil || cancel == nil || cancel.Mode != "CANCEL_PENDING" || cancel.NativeID != pendingFile.NativeID ||
		cancel.ClaimToken != pendingFile.ClaimToken || cancel.Text != "" || len(cancel.Attachments) != 0 {
		t.Fatalf("file revocation did not return metadata-only cancellation for admitted item: %v", err)
	}
	pendingReceipt.State = "CANCELLED"
	if err := service.RecordSessionDelivery(ctx, recordWorker, activeLease(active), pendingReceipt); err != nil {
		t.Fatalf("record observed cancellation of native file delivery: %v", err)
	}
	items, err := service.ListWorkMessages(ctx, owner, query.Filter{ResourceRef: root.Ref, AfterSequence: message.Sequence, Limit: 2})
	if err != nil || len(items) != 2 || items[0].Ref != admittedFile.Ref {
		t.Fatalf("revoked files do not have durable outcomes: %v", err)
	}
	for _, recipient := range items[0].Recipients {
		if recipient.SessionRef == root.SessionRef && recipient.State != "CANCELLED" {
			t.Fatal("the already admitted attachment was not settled by native cancellation")
		}
	}
	for _, recipient := range items[1].Recipients {
		if recipient.State != "FAILED" || recipient.Reason != "ATTACHMENT_ACCESS_DENIED" {
			t.Fatal("capability revocation did not block the complete message before claim")
		}
	}
}

// testWorkMessageRevocation checks both an unissued delivery and an already admitted delivery
// after launch permission is revoked, while the sender retains the right to read the work.
// testWorkMessageRevocation проверяет отказ до выдачи и отмену принятого сообщения после
// отзыва права запуска при сохранённом чтении работы.
func testWorkMessageRevocation(t *testing.T, ctx context.Context, service *platformservice.Service, sender, worker value.Principal, root entity.Run, active map[string]any, revoke func()) {
	t.Helper()
	send := func(key, mode string) entity.WorkMessage {
		t.Helper()
		message, err := service.SendWorkMessage(ctx, sender, value.Mutation{IdempotencyKey: key},
			platformrepo.WorkMessageInput{RunRef: root.Ref, Mode: mode, Text: "Сообщение для проверки отзыва.", SessionRefs: []string{root.SessionRef}})
		if err != nil || len(message.Recipients) != 1 || message.Recipients[0].State != "ACCEPTED" {
			t.Fatalf("message was not accepted before the authorization change: %v", err)
		}
		return message
	}
	admittedMessage := send("work-delivery-component-revoke-admitted", "QUEUE")
	lease := command.LeaseInput{
		LeaseRef: stringMap(active, "leaseRef"), Fence: stringMap(active, "fence"), Generation: runtimeRevisionMapInt64(active, "generation"),
	}
	claimWorker := worker
	claimWorker.Permission = "platform.runtime.session-deliveries.claim"
	recordWorker := worker
	recordWorker.Permission = "platform.runtime.session-deliveries.record"
	authorizeWorker := worker
	authorizeWorker.Permission = "platform.runtime.session-deliveries.authorize"
	admitted, err := service.ClaimSessionDelivery(ctx, claimWorker, lease)
	if err != nil || admitted == nil || admitted.Text == "" {
		t.Fatalf("initial valid delivery did not reach the lease: %v", err)
	}
	receipt := runtimecontract.SessionDeliveryReceipt{Ref: admitted.Ref, NativeID: admitted.NativeID, ClaimToken: admitted.ClaimToken, State: "ADMITTED"}
	if err := service.RecordSessionDelivery(ctx, recordWorker, lease, receipt); err != nil {
		t.Fatalf("record admission before revocation: %v", err)
	}
	if err := service.AuthorizeSessionDeliveries(ctx, authorizeWorker, lease, "MODEL", []string{admitted.NativeID}); err != nil {
		t.Fatalf("model request rejected before revocation: %v", err)
	}
	unissued := send("work-delivery-component-revoke-unissued", "STEER")
	revoke()
	for _, purpose := range []string{"MODEL", "RESUME"} {
		if err := service.AuthorizeSessionDeliveries(ctx, authorizeWorker, lease, purpose, []string{admitted.NativeID}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("%s authorization survived revocation: %v", purpose, err)
		}
	}
	intent, err := service.ClaimSessionDelivery(ctx, claimWorker, lease)
	if err != nil || intent != nil {
		t.Fatalf("lease claim received the unissued revoked payload: err=%v present=%t", err, intent != nil)
	}
	cancel, err := service.ClaimSessionDelivery(ctx, claimWorker, lease)
	if err != nil || cancel == nil || cancel.Mode != "CANCEL_PENDING" || cancel.NativeMode != "QUEUE" ||
		cancel.NativeID != admitted.NativeID || cancel.ClaimToken != admitted.ClaimToken || cancel.Text != "" || len(cancel.Attachments) != 0 {
		t.Fatalf("revoked admitted item did not produce bounded cancellation metadata: %v", err)
	}
	receipt.State, receipt.Reason = "FAILED", runtimecontract.SessionDeliveryCancelOutcomeUnknown
	if err := service.RecordSessionDelivery(ctx, recordWorker, lease, receipt); err != nil {
		t.Fatalf("record exact cancellation uncertainty: %v", err)
	}
	items, err := service.ListWorkMessages(ctx, sender, query.Filter{ResourceRef: root.Ref, AfterSequence: admittedMessage.Sequence - 1, Limit: 2})
	if err != nil || len(items) != 2 || items[0].Ref != admittedMessage.Ref || items[1].Ref != unissued.Ref ||
		len(items[0].Recipients) != 1 || len(items[1].Recipients) != 1 ||
		items[0].Recipients[0].State != "FAILED" || items[0].Recipients[0].Reason != runtimecontract.SessionDeliveryCancelOutcomeUnknown ||
		items[1].Recipients[0].State != "FAILED" || items[1].Recipients[0].Reason != "ACCESS_REVOKED" {
		t.Fatalf("revocation outcomes are not distinguishable: %v", err)
	}
}

// checkDeliveryStream proves the metadata-only claim resolves to the exact original bytes through the stream boundary.
// checkDeliveryStream проверяет, что по метаданным квитанции поток возвращает байты исходной закреплённой ревизии.
func checkDeliveryStream(t *testing.T, ctx context.Context, repository *Repository, worker value.Principal, lease command.LeaseInput, intent *runtimecontract.SessionDeliveryIntent, content string) runtimecontract.SessionDeliveryArtifactBinding {
	t.Helper()
	binding := runtimecontract.SessionDeliveryArtifactBinding{DeliveryRef: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, Attachment: intent.Attachments[0]}
	service, trace := tracedLeaseReader(t, ctx, repository, queryRuntimeLeaseForUpdateSelectRuntimeLeasesOrganizationIdRef)
	var transfer platformrepo.DeliveryArtifactTransfer
	checkRuntimeLeaseUpdate(t, ctx, repository, trace, lease, 30*time.Second, nil, func(ctx context.Context) error {
		var err error
		transfer, err = service.OpenSessionDeliveryArtifact(ctx, worker, lease, binding)
		return err
	})
	h := sha256.New()
	size, err := io.Copy(h, transfer.Reader)
	closeErr := transfer.Reader.Close()
	if err != nil || closeErr != nil || size != int64(len(content)) || hex.EncodeToString(h.Sum(nil)) != binding.Attachment.SHA256 ||
		transfer.Artifact.Ref != binding.Attachment.Ref || transfer.Artifact.Revision != binding.Attachment.Revision ||
		transfer.Artifact.ProjectRef == "" || transfer.Artifact.Digest != "sha256:"+binding.Attachment.SHA256 {
		t.Fatal("wrong streamed revision or digest")
	}
	checkRuntimeLeaseUpdate(t, ctx, repository, trace, lease, 30*time.Second, nil, transfer.Confirm)
	return binding
}
