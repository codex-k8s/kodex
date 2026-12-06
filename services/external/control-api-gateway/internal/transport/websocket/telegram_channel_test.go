package websockettransport

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// telegramWatchQueries captures the selector seen by each bounded owner read and can revoke the current browser's eligibility.
// telegramWatchQueries сохраняет селектор каждого ограниченного чтения владельца и может отозвать доступ текущего браузера.
type telegramWatchQueries struct {
	queryClient
	subscription     cp.GetTelegramSubscriptionRequest
	delivery         cp.ListInteractionDeliveriesRequest
	subscriptionRead int
	deliveryRead     int
	version          int64
	deny             bool
}

// GetTelegramSubscription supplies the fixture subscription version and checks that the owner query uses a deadline.
// GetTelegramSubscription возвращает версию тестовой подписки и проверяет, что запрос владельцу ограничен сроком.
func (queries *telegramWatchQueries) GetTelegramSubscription(ctx context.Context, req *cp.GetTelegramSubscriptionRequest, _ ...grpc.CallOption) (*cp.GetTelegramSubscriptionResponse, error) {
	queries.subscriptionRead++
	queries.subscription = cp.GetTelegramSubscriptionRequest{ProjectRef: req.GetProjectRef(), Personal: req.GetPersonal()}
	if _, ok := ctx.Deadline(); !ok {
		return nil, status.Error(codes.Internal, "fixture deadline absent")
	}
	if queries.deny {
		return nil, status.Error(codes.PermissionDenied, "fixture eligibility revoked")
	}
	return &cp.GetTelegramSubscriptionResponse{Personal: req.GetPersonal(), CanManage: true,
		Subscription: &cp.TelegramSubscription{Ref: "tgs_private_fixture", Personal: req.GetPersonal(), ProjectRef: req.GetProjectRef(), Version: queries.version, ChatDisplay: "private_fixture_chat"}}, nil
}

// ListInteractionDeliveries preserves the received audience and returns an addressed first page with no production transport.
// ListInteractionDeliveries сохраняет полученную область и возвращает первую адресную страницу без рабочего транспорта.
func (queries *telegramWatchQueries) ListInteractionDeliveries(_ context.Context, req *cp.ListInteractionDeliveriesRequest, _ ...grpc.CallOption) (*cp.ListInteractionDeliveriesResponse, error) {
	queries.deliveryRead++
	queries.delivery = cp.ListInteractionDeliveriesRequest{ProjectRef: req.GetProjectRef(), Personal: req.GetPersonal(), Page: req.GetPage()}
	return &cp.ListInteractionDeliveriesResponse{Personal: req.GetPersonal()}, nil
}

// TestTelegramChannelWatchScopesReadsAndSuppressesDuplicates verifies bounded reads, changing revisions, safe wire fields and exact stop semantics.
// TestTelegramChannelWatchScopesReadsAndSuppressesDuplicates проверяет ограничение чтений, изменение версии, безопасные поля кадра и адресную остановку.
func TestTelegramChannelWatchScopesReadsAndSuppressesDuplicates(t *testing.T) {
	queries := &telegramWatchQueries{version: 1}
	frames := make(chan outboundFrame, 8)
	multiplexer := &sessionMultiplexer{server: &Server{query: queries}, ctx: t.Context(), outbound: frames}
	selector := generated.WatchTelegramChannelEnvelope{RequestRef: "request_telegram_one", ProjectRef: "prj_fixture01", Audience: generated.TelegramChannelAudiencePersonal}
	requireStatus := func(want generated.TelegramChannelWatchStatus) {
		t.Helper()
		select {
		case frame := <-frames:
			value, ok := frame.value.(generated.TelegramChannelStatusEnvelope)
			wire, err := json.Marshal(value)
			if !ok || err != nil || value.Status != want || value.RequestRef != selector.RequestRef || value.ProjectRef != selector.ProjectRef || value.Audience != selector.Audience || strings.Contains(string(wire), "private_fixture") {
				t.Fatalf("unexpected scoped status frame: %s", value.Status)
			}
		default:
			t.Fatalf("missing status %s", want)
		}
	}
	if !multiplexer.applyCommand(watchTelegramChannelCommand{selector}) {
		t.Fatal("watch failed")
	}
	requireStatus("READY")
	if !queries.subscription.GetPersonal() || !queries.delivery.GetPersonal() || queries.subscription.GetProjectRef() != selector.ProjectRef ||
		queries.delivery.GetProjectRef() != selector.ProjectRef || queries.delivery.GetPage().GetPageSize() != telegramChannelPageSize {
		t.Fatal("owner query scope does not match watch")
	}
	start := multiplexer.lastTelegramChannelRead
	if !multiplexer.refreshTelegramChannel(start.Add(telegramChannelReadInterval/2)) || queries.subscriptionRead != 1 {
		t.Fatal("immediate repeat was not coalesced")
	}
	if !multiplexer.refreshTelegramChannel(start.Add(telegramChannelReadInterval)) || len(frames) != 0 {
		t.Fatal("unchanged owner view emitted a frame")
	}
	queries.version++
	if !multiplexer.refreshTelegramChannel(start.Add(2 * telegramChannelReadInterval)) {
		t.Fatal("changed revision failed")
	}
	requireStatus("CHANGED")
	queries.deny = true
	if !multiplexer.refreshTelegramChannel(start.Add(3 * telegramChannelReadInterval)) {
		t.Fatal("revoked watch closed unrelated connection")
	}
	requireStatus("FORBIDDEN")
	if !multiplexer.applyCommand(unwatchTelegramChannelCommand{generated.UnwatchTelegramChannelEnvelope{RequestRef: "request_telegram_obsolete"}}) || multiplexer.telegramChannel == nil {
		t.Fatal("obsolete cancellation stopped the active watch")
	}
	if !multiplexer.applyCommand(unwatchTelegramChannelCommand{generated.UnwatchTelegramChannelEnvelope{RequestRef: selector.RequestRef}}) ||
		!multiplexer.refreshTelegramChannel(start.Add(4*telegramChannelReadInterval)) || queries.subscriptionRead != 4 || queries.deliveryRead != 3 || len(frames) != 0 {
		t.Fatal("closed watch read or produced frames")
	}
}

// TestTelegramChannelCommandRejectsCallerAuthority verifies that watch commands carry only the supported locator and audience fields.
// TestTelegramChannelCommandRejectsCallerAuthority проверяет, что команда наблюдения принимает лишь поддерживаемый селектор и область.
func TestTelegramChannelCommandRejectsCallerAuthority(t *testing.T) {
	for _, input := range []string{
		`{"type":"WATCH_TELEGRAM_CHANNEL","requestRef":"request_fixture","projectRef":"prj_fixture","audience":"PERSONAL","actorRef":"usr_other_fixture"}`,
		`{"type":"WATCH_TELEGRAM_CHANNEL","requestRef":"request_fixture","projectRef":"prj_fixture","audience":"ALL"}`,
		`{"type":"UNWATCH_TELEGRAM_CHANNEL","requestRef":""}`,
	} {
		if command, err := decodeSessionCommand([]byte(input)); err == nil || command != nil {
			t.Fatal("invalid watch command was admitted")
		}
	}
}
