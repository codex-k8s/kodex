package websockettransport

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// restartGrace caps the peer acknowledgement window. The rest of the shutdown budget belongs to owner and worker cleanup.
// restartGrace ограничивает ожидание ответа клиента. Остаток срока остановки отводится на завершение обработчика и его рабочих циклов.
const restartGrace = time.Second

// socketOwners tracks the handoff from ticket consumption to hijacked transport. The security boundary already enforces
// configured global and subject limits. This registry owns restart frames and cleanup only, without imposing another limit.
// socketOwners отслеживает переход от расходования билета к захваченному соединению. Общий и персональный пределы
// уже проверены на границе доступа. Реестр отвечает за кадры перезапуска и завершение без дополнительного ограничения.
type socketOwners struct {
	mu       sync.Mutex
	active   map[*socketOwner]struct{}
	drained  chan struct{}
	deadline time.Time
}

// socketOwner initially cancels the HTTP admission. After handoff it holds the exact transport and a separate stream cancel.
// socketOwner сначала отменяет допуск HTTP. После передачи владения хранит конкретное соединение и отдельную отмену потока.
type socketOwner struct {
	cancel     context.CancelFunc
	connection *websocket.Conn
	network    net.Conn
	closing    chan struct{}
}

// begin registers the handler before any ticket or upgrade work. A closed registry never consumes a new ticket.
// begin регистрирует обработчик до работы с билетом и смены протокола. Закрытый реестр не расходует новый билет.
func (owners *socketOwners) begin(cancel context.CancelFunc) *socketOwner {
	owners.mu.Lock()
	defer owners.mu.Unlock()
	if owners.drained != nil {
		return nil
	}
	if owners.active == nil {
		owners.active = make(map[*socketOwner]struct{})
	}
	owner := &socketOwner{cancel: cancel}
	owners.active[owner] = struct{}{}
	return owner
}

// handoff transfers cancellation to the accepted stream. A concurrent restart either sees this socket or is observed here.
// handoff передаёт отмену принятому потоку. При одновременной остановке соединение увидит либо остановка, либо этот метод.
func (owners *socketOwners) handoff(owner *socketOwner, connection *websocket.Conn, network net.Conn, cancel context.CancelFunc) {
	owners.mu.Lock()
	defer owners.mu.Unlock()
	owner.connection, owner.network, owner.cancel = connection, network, cancel
	if owners.drained != nil {
		owner.restart(owners.deadline)
	}
}

// restart runs under the registry lock and starts at most one close handshake per accepted socket. Cancelling an active
// coder/websocket read first would close TCP without sending 1012. A transport deadline also bounds a silent peer or blocked write.
// restart вызывается под блокировкой реестра и запускает одно закрытие на принятый сокет. Отмена чтения coder/websocket
// до отправки 1012 оборвала бы TCP. Срок на соединении ограничивает и ожидание молчащего клиента, и зависшую запись.
func (owner *socketOwner) restart(deadline time.Time) {
	if owner.connection == nil {
		owner.cancel()
		return
	}
	owner.closing = make(chan struct{})
	go func() {
		defer close(owner.closing)
		defer owner.cancel()
		// Reserve cleanup time even for a handoff that finished after the first peers have left.
		// Оставляем время на очистку и при смене протокола после выхода первых клиентов.
		grace := restartGrace
		if !deadline.IsZero() {
			grace = min(grace, time.Until(deadline)/2)
		}
		if err := owner.network.SetDeadline(time.Now().Add(grace)); err != nil {
			_ = owner.network.Close()
			return
		}
		_ = owner.connection.Close(websocket.StatusServiceRestart, "SERVICE_RESTART")
	}()
}

// release follows stream cancellation, subscription cleanup and both I/O joins. Wait outside the lock so other
// owners can finish independently. No later restart can race removal after the lock is reacquired.
// release выполняется после отмены потока, удаления подписок и завершения обоих циклов ввода-вывода. Ожидание вне
// блокировки позволяет остальным обработчикам завершаться независимо. Повторный запуск закрытия исключён.
func (owners *socketOwners) release(owner *socketOwner) {
	owners.mu.Lock()
	if closing := owner.closing; closing != nil {
		owners.mu.Unlock()
		<-closing
		owners.mu.Lock()
	}
	defer owners.mu.Unlock()
	delete(owners.active, owner)
	if owners.drained != nil && len(owners.active) == 0 {
		close(owners.drained)
	}
}

// Shutdown seals admission and restarts all sockets concurrently, including upgrades completing after the seal.
// Only handler release counts as completion. Repeated calls wait for the same drain with their own deadline.
// Shutdown закрывает допуск и параллельно завершает соединения, включая позднюю смену протокола.
// Завершение подтверждает только выход обработчика. Повторный вызов ждёт те же соединения со своим сроком.
func (server *Server) Shutdown(ctx context.Context) error {
	owners := &server.sockets
	owners.mu.Lock()
	if owners.drained == nil {
		owners.drained = make(chan struct{})
		owners.deadline, _ = ctx.Deadline()
		for owner := range owners.active {
			owner.restart(owners.deadline)
		}
		if len(owners.active) == 0 {
			close(owners.drained)
		}
	}
	drained := owners.drained
	owners.mu.Unlock()
	select {
	case <-drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// OpenConnections counts upgraded transports still owned by the server, excluding pending tickets and shutdown handshakes.
// OpenConnections считает переданные серверу соединения, исключая ожидание билета и начатые сервером закрытия.
func (server *Server) OpenConnections() int {
	owners := &server.sockets
	owners.mu.Lock()
	defer owners.mu.Unlock()
	count := 0
	for owner := range owners.active {
		if owner.connection != nil && owner.closing == nil {
			count++
		}
	}
	return count
}

// Joined proves that admission is closed and every socket owner has finished, even after a timed-out wait.
// Joined подтверждает закрытый допуск и завершение всех владельцев сокетов, в том числе после истечения срока ожидания.
func (server *Server) Joined() bool {
	owners := &server.sockets
	owners.mu.Lock()
	defer owners.mu.Unlock()
	return owners.drained != nil && len(owners.active) == 0
}

// upgradeWriter preserves the original response stack while retaining only the connection handed to coder/websocket.
// upgradeWriter сохраняет исходные обёртки ответа и запоминает только переданное coder/websocket соединение.
type upgradeWriter struct {
	http.ResponseWriter
	network net.Conn
}

// Hijack delegates the HTTP upgrade and keeps the transport for bounded shutdown, without reading any buffered bytes.
// Hijack передаёт смену протокола HTTP и сохраняет соединение для ограниченной остановки, не читая данные буфера.
func (writer *upgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buffer, err := http.NewResponseController(writer.ResponseWriter).Hijack()
	writer.network = conn
	return conn, buffer, err
}
