package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
	httptransport "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http"
)

// servingContext preserves lifecycle values while detaching its cancellation/deadline, then adds an explicit serving cancel function. Process cancellation therefore does not abort accepted HTTP requests before drain; net/http still supplies connection/client cancellation.
// servingContext сохраняет lifecycle values, отделяя cancellation и deadline, затем добавляет явную serving cancel function. Отмена процесса не прерывает принятые HTTP requests до drain; connection и client cancellation по-прежнему предоставляет net/http.
func servingContext(lifecycle context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(context.WithoutCancel(lifecycle))
}

// shutdownHTTPServer creates an independent timeout from the uncancelled lifecycle view, attempts graceful Shutdown and joins a forced Close error if drain fails. The WebSocket transport owns upgraded connections.
// shutdownHTTPServer создаёт независимый timeout из неотменяемого представления lifecycle, пытается выполнить graceful Shutdown и добавляет ошибку принудительного Close при отказе drain. После смены протокола соединением владеет транспорт WebSocket.
func shutdownHTTPServer(lifecycle context.Context, server *http.Server, budget time.Duration) error {
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(lifecycle), budget)
	defer cancel()
	err := server.Shutdown(shutdown)
	if err != nil {
		// Shutdown не закрывает активные соединения после timeout самостоятельно.
		// Close отменяет их request contexts до закрытия downstream клиентов.
		err = errors.Join(err, server.Close())
	}
	return err
}

// publicHandlers tracks the full middleware stack, including cleanup after Hijack or a forced HTTP close.
// The boundary owns concurrency limits, which can exceed the 128 slots of serviceruntime.ActivityGate.
// publicHandlers учитывает всю цепочку обработки до выхода, включая очистку после Hijack или принудительного закрытия HTTP.
// Пределы задаёт граница доступа, они могут превышать 128 мест serviceruntime.ActivityGate.
type publicHandlers struct {
	next    http.Handler
	mu      sync.Mutex
	stopped bool
	active  sync.WaitGroup
}

// ServeHTTP admits work under the same lock as shutdown, so a new Add can never race the final Wait.
// ServeHTTP допускает запрос под общей с остановкой блокировкой, исключая добавление после начала ожидания.
func (handlers *publicHandlers) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	handlers.mu.Lock()
	if handlers.stopped {
		handlers.mu.Unlock()
		writer.Header().Set("Retry-After", "1")
		httptransport.WriteLocalProblem(writer, http.StatusServiceUnavailable, "UNAVAILABLE", true)
		return
	}
	handlers.active.Add(1)
	handlers.mu.Unlock()
	defer handlers.active.Done()
	handlers.next.ServeHTTP(writer, request)
}

// realtimeShutdown separates bounded close from positive join of every upgraded session and its owned work.
// realtimeShutdown отделяет ограниченное сроком закрытие от подтверждённого завершения всех сеансов и их работы.
type realtimeShutdown interface {
	Shutdown(context.Context) error
	Joined() bool
}

// runGatewayWorkers begins concurrent HTTP and WebSocket shutdown on either a process signal or a fatal worker error.
// The outer wait bounds even an uncooperative handler. Only actual completion allows the caller to close shared clients.
// runGatewayWorkers параллельно останавливает HTTP и WebSocket по сигналу процесса или по ошибке рабочего цикла.
// Внешний срок ограничивает ожидание даже зависшего обработчика. Общие клиенты можно закрыть лишь при подтверждённом выходе.
func runGatewayWorkers(lifecycle, shutdownBase context.Context, budget time.Duration, handlers *publicHandlers, stopAdmission func(), sockets realtimeShutdown, workers ...serviceruntime.Worker) (bool, error) {
	draining := make(chan struct{})
	drain := func(ctx context.Context) error {
		<-ctx.Done()
		handlers.mu.Lock()
		handlers.stopped = true
		handlers.mu.Unlock()
		stopAdmission()
		close(draining)
		err := serviceruntime.RunShutdown(shutdownBase,
			serviceruntime.ShutdownOperation{Name: "WebSocket sessions", Timeout: budget, Run: sockets.Shutdown},
		)
		handlers.active.Wait()
		return err
	}
	group := serviceruntime.StartWorkers(lifecycle, append(workers, drain)...)
	<-draining
	group.Stop()
	err := serviceruntime.RunShutdown(shutdownBase,
		serviceruntime.ShutdownOperation{Name: "gateway workers", Timeout: budget, Run: group.Wait},
	)
	if !group.Joined() || !sockets.Joined() {
		return false, errors.Join(err, errors.New("gateway handlers or workers did not finish"))
	}
	return true, err
}

// httpWorker serves an already bound listener. An unexpected listener exit triggers shutdown of all other workers.
// httpWorker обслуживает уже открытый порт. Неожиданный выход инициирует остановку всех остальных рабочих циклов.
func httpWorker(server *http.Server, listener net.Listener) serviceruntime.Worker {
	return func(ctx context.Context) error {
		var err error
		if server.TLSConfig != nil {
			err = server.ServeTLS(listener, "", "")
		} else {
			err = server.Serve(listener)
		}
		if errors.Is(err, http.ErrServerClosed) && ctx.Err() != nil {
			return nil
		}
		return err
	}
}

// httpDrainWorker owns bounded transport shutdown even when Serve itself caused the group to stop.
// httpDrainWorker отвечает за остановку транспорта в заданный срок и при ошибке самого Serve.
func httpDrainWorker(server *http.Server, budget time.Duration) serviceruntime.Worker {
	return func(ctx context.Context) error {
		<-ctx.Done()
		return shutdownHTTPServer(ctx, server, budget)
	}
}
