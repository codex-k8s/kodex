package websockettransport

import (
	"context"
	"crypto/sha256"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const (
	// telegramChannelPageSize matches the editor's visible first page. Paging remains an addressed HTTP operation.
	// telegramChannelPageSize совпадает с видимой первой страницей редактора. Дальнейшие страницы читаются адресным HTTP запросом.
	telegramChannelPageSize = 20
	// telegramChannelReadTimeout limits both owner reads without consuming the socket's normal recovery budget.
	// telegramChannelReadTimeout ограничивает оба чтения владельца отдельно от обычного бюджета восстановления сокета.
	telegramChannelReadTimeout = 2 * time.Second
	// telegramChannelReadInterval also applies across watch replacements to bound repeated commands from one session.
	// telegramChannelReadInterval действует и при смене наблюдателя, ограничивая повторные команды одной сессии.
	telegramChannelReadInterval = time.Second
)

// watchTelegramChannelCommand carries one validated locator and never receives an actor identifier from the client.
// watchTelegramChannelCommand несёт один проверенный селектор. Идентификатор пользователя клиент не передаёт.
type watchTelegramChannelCommand struct {
	generated.WatchTelegramChannelEnvelope
}

// unwatchTelegramChannelCommand identifies the exact watch to stop on the current socket.
// unwatchTelegramChannelCommand указывает точное наблюдение для остановки в текущем сокете.
type unwatchTelegramChannelCommand struct {
	generated.UnwatchTelegramChannelEnvelope
}

// isSessionCommand marks the decoded watch command for the socket owner loop.
// isSessionCommand помечает разобранную команду начала наблюдения для цикла сокета.
func (watchTelegramChannelCommand) isSessionCommand() {}

// isSessionCommand marks the decoded cancellation command for the socket owner loop.
// isSessionCommand помечает разобранную команду остановки наблюдения для цикла сокета.
func (unwatchTelegramChannelCommand) isSessionCommand() {}

// telegramChannelWatch stores the last authorized view signature exclusively in its browser connection.
// telegramChannelWatch хранит отпечаток последнего разрешённого снимка только в своём браузерном соединении.
type telegramChannelWatch struct {
	selector generated.WatchTelegramChannelEnvelope
	last     generated.TelegramChannelWatchStatus
	digest   [sha256.Size]byte
}

// telegramChannelReadStatus classifies owner denial separately so the editor can clear a previously visible view.
// telegramChannelReadStatus отдельно классифицирует отказ владельца, чтобы редактор очистил ранее видимую проекцию.
func telegramChannelReadStatus(err error) generated.TelegramChannelWatchStatus {
	switch status.Code(err) {
	case codes.Unauthenticated, codes.PermissionDenied, codes.NotFound:
		return generated.TelegramChannelWatchStatusForbidden
	default:
		return generated.TelegramChannelWatchStatusUnavailable
	}
}

// readTelegramChannelSignature uses the same addressed queries and authority as the HTTP editor and hashes only its eligible view.
// readTelegramChannelSignature использует те же адресные запросы и полномочия, что HTTP-редактор, и хеширует только доступную ему проекцию.
func (multiplexer *sessionMultiplexer) readTelegramChannelSignature(selector generated.WatchTelegramChannelEnvelope) ([sha256.Size]byte, generated.TelegramChannelWatchStatus) {
	var digest [sha256.Size]byte
	ctx, cancel := context.WithTimeout(multiplexer.ctx, telegramChannelReadTimeout)
	defer cancel()
	ctx, err := scopedProjectContext(ctx, selector.ProjectRef)
	if err != nil {
		return digest, generated.TelegramChannelWatchStatusUnavailable
	}
	personal := selector.Audience == generated.TelegramChannelAudiencePersonal
	subscription, err := multiplexer.server.query.GetTelegramSubscription(ctx, &controlplanev1.GetTelegramSubscriptionRequest{
		ProjectRef: selector.ProjectRef,
		Personal:   personal,
	})
	if err != nil {
		return digest, telegramChannelReadStatus(err)
	}
	if subscription == nil || subscription.GetPersonal() != personal || (subscription.GetSubscription() != nil &&
		(subscription.GetSubscription().GetProjectRef() != selector.ProjectRef || subscription.GetSubscription().GetPersonal() != personal)) {
		return digest, generated.TelegramChannelWatchStatusUnavailable
	}
	deliveries, err := multiplexer.server.query.ListInteractionDeliveries(ctx, &controlplanev1.ListInteractionDeliveriesRequest{
		ProjectRef: selector.ProjectRef,
		Personal:   personal,
		Page:       &controlplanev1.PageRequest{PageSize: telegramChannelPageSize},
	})
	if err != nil {
		return digest, telegramChannelReadStatus(err)
	}
	if deliveries == nil || deliveries.GetPersonal() != personal || len(deliveries.GetItems()) > telegramChannelPageSize {
		return digest, generated.TelegramChannelWatchStatusUnavailable
	}
	encoder := proto.MarshalOptions{Deterministic: true}
	a, err := encoder.Marshal(&controlplanev1.GetTelegramSubscriptionResponse{
		Subscription: subscription.GetSubscription(),
		CanManage:    subscription.GetCanManage(),
	})
	if err != nil {
		return digest, generated.TelegramChannelWatchStatusUnavailable
	}
	b, err := encoder.Marshal(&controlplanev1.ListInteractionDeliveriesResponse{Items: deliveries.GetItems()})
	if err != nil {
		return digest, generated.TelegramChannelWatchStatusUnavailable
	}
	// Два хеша фиксированной длины отделяют снимок подписки от истории. Курсоры выдачи не участвуют.
	first := sha256.Sum256(a)
	second := sha256.Sum256(b)
	return sha256.Sum256(append(first[:], second[:]...)), generated.TelegramChannelWatchStatusReady
}

// refreshTelegramChannel sends a bounded status only to the requesting socket, retaining no body and closing no unrelated stream.
// refreshTelegramChannel выдаёт ограниченный статус только запрашивающему сокету, не удерживает тело и не закрывает соседние потоки.
func (multiplexer *sessionMultiplexer) refreshTelegramChannel(now time.Time) bool {
	watch := multiplexer.telegramChannel
	if watch == nil || now.Before(multiplexer.lastTelegramChannelRead.Add(telegramChannelReadInterval)) {
		return true
	}
	multiplexer.lastTelegramChannelRead = now
	digest, outcome := multiplexer.readTelegramChannelSignature(watch.selector)
	if multiplexer.ctx.Err() != nil {
		return false
	}
	message := outcome
	if outcome == watch.last {
		if outcome != generated.TelegramChannelWatchStatusReady || digest == watch.digest {
			return true
		}
		message = generated.TelegramChannelWatchStatusChanged
	}
	if !multiplexer.send(generated.TelegramChannelStatusEnvelope{
		Type:       "TELEGRAM_CHANNEL_STATUS",
		RequestRef: watch.selector.RequestRef,
		ProjectRef: watch.selector.ProjectRef,
		Audience:   watch.selector.Audience,
		Status:     message,
	}) {
		return false
	}
	watch.last, watch.digest = outcome, digest
	return true
}
