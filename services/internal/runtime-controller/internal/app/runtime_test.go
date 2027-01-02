package app

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/callback"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/workload"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// runtimeWorkClientStub records deep-copied completion attempts under a mutex and allows synthetic renewal/completion failures.
// Its successful responses do not represent network delivery or durable owner commits.
// runtimeWorkClientStub сохраняет глубокие копии попыток завершения под мьютексом и позволяет задавать синтетические ошибки продления/завершения.
// Успешные ответы не означают сетевую доставку или устойчивую фиксацию владельцем.
type runtimeWorkClientStub struct {
	controlplanev1.RuntimeWorkServiceClient
	mu        sync.Mutex
	requests  []*controlplanev1.CompleteExecutionManifest
	progress  []string
	deadlines []time.Time
	complete  func(int) error
	renew     func() error
}

// claimBatchClient records the requested batch limit and returns no executions, isolating claim-size tests from materialization.
// claimBatchClient сохраняет запрошенный размер пакета и возвращает пустой список выполнений, отделяя проверку размера заявки от размещения.
type claimBatchClient struct {
	controlplanev1.RuntimeWorkServiceClient
	limit            int32
	deadline         time.Time
	observedCapacity *controlplanev1.RuntimeSchedulingCapacity
}

// ClaimExecution captures the deadline and limit and returns an empty synthetic response without changing capacity or issuing authority.
// ClaimExecution сохраняет срок и лимит и возвращает пустой синтетический ответ без изменения ёмкости или выдачи полномочий.
func (client *claimBatchClient) ClaimExecution(ctx context.Context, request *controlplanev1.ClaimExecutionRequest, _ ...grpc.CallOption) (*controlplanev1.ClaimExecutionResponse, error) {
	client.deadline, _ = ctx.Deadline()
	client.limit = request.Limit
	client.observedCapacity = request.GetSchedulingCapacity()
	return &controlplanev1.ClaimExecutionResponse{}, nil
}

// TestClaimSeparatesCatalogTransactionsWithoutSerializingTrackers checks the observed request limit across five capacity occupancies.
// Each nonfull case requests one execution while the existing 16-slot capacity and occupied entries remain unchanged; no trackers are launched.
// TestClaimSeparatesCatalogTransactionsWithoutSerializingTrackers проверяет наблюдаемый лимит запроса при пяти вариантах занятой ёмкости.
// При неполной ёмкости запрашивается одно выполнение, а имеющиеся 16 мест и занятые элементы сохраняются; отслеживающие работники не запускаются.
func TestClaimSeparatesCatalogTransactionsWithoutSerializingTrackers(t *testing.T) {
	for _, occupied := range []int{0, 1, 9, 15, 16} {
		client := &claimBatchClient{}
		runtime := &runtime{control: client, capacity: make(chan struct{}, 16), config: Config{RequestTimeout: time.Second}}
		for range occupied {
			runtime.capacity <- struct{}{}
		}
		if _, err := runtime.claim(t.Context()); err != nil {
			t.Fatal(err)
		}
		want := int32(1)
		if occupied == 16 {
			want = 0
		}
		if client.limit != want || len(runtime.capacity) != occupied || cap(runtime.capacity) != 16 {
			t.Fatal("claim batch must be bounded independently of parallel tracker capacity")
		}
	}
}

// RenewExecution applies an optional synthetic failure before returning a lease with the exact request pins and an expiry one minute ahead.
// It neither records a real owner lease nor performs a gRPC call.
// RenewExecution применяет необязательную синтетическую ошибку перед возвратом аренды с точными привязками запроса и сроком на минуту вперёд.
// Настоящая аренда владельца не сохраняется, вызов gRPC не выполняется.
func (client *runtimeWorkClientStub) RenewExecution(_ context.Context, request *controlplanev1.RenewExecutionRequest, _ ...grpc.CallOption) (*controlplanev1.RenewExecutionResponse, error) {
	if client.renew != nil {
		if err := client.renew(); err != nil {
			return nil, err
		}
	}
	return renewalTestResponse(request, time.Now().Add(time.Minute)), nil
}

// renewalTestResponse copies lease reference, fence and generation into a synthetic response with the supplied protobuf expiry.
// It is a mapping fixture, not a signed authorization receipt.
// renewalTestResponse копирует ссылку аренды, ограждение и поколение в синтетический ответ с переданным сроком protobuf.
// Это образец преобразования, а не подписанная квитанция полномочий.
func renewalTestResponse(request *controlplanev1.RenewExecutionRequest, expiry time.Time) *controlplanev1.RenewExecutionResponse {
	return &controlplanev1.RenewExecutionResponse{Lease: &controlplanev1.WorkLease{Ref: request.LeaseRef, Fence: request.Fence,
		Generation: request.Generation, ExpiresAt: timestamppb.New(expiry)}}
}

// ReportExecutionProgress records synthetic progress under the client mutex for phase transition assertions.
// ReportExecutionProgress сохраняет коды под блокировкой клиента для проверки переходов между этапами.
func (client *runtimeWorkClientStub) ReportExecutionProgress(_ context.Context, request *controlplanev1.ReportExecutionProgressRequest, _ ...grpc.CallOption) (*controlplanev1.ReportExecutionProgressResponse, error) {
	client.mu.Lock()
	defer client.mu.Unlock()
	client.progress = append(client.progress, request.GetProgress())
	client.deadlines = append(client.deadlines, request.GetStageDeadlineAt().AsTime())
	return &controlplanev1.ReportExecutionProgressResponse{}, nil
}

// CompleteExecution opens an independent fake stream for each controller failure attempt.
// CompleteExecution открывает отдельный тестовый поток для каждой доставки ошибки контроллера.
func (client *runtimeWorkClientStub) CompleteExecution(_ context.Context, _ ...grpc.CallOption) (controlplanev1.RuntimeWorkService_CompleteExecutionClient, error) {
	return &failureCompletionStream{client: client}, nil
}

// failureCompletionStream admits only one fileless failure manifest followed by a true commit.
// failureCompletionStream допускает только один манифест ошибки без файлов и явную фиксацию.
type failureCompletionStream struct {
	grpc.ClientStream
	client    *runtimeWorkClientStub
	manifest  *controlplanev1.CompleteExecutionManifest
	committed bool
}

// Send snapshots the manifest and rejects unexpected chunks and repeated frames.
// Send сохраняет манифест и отвергает неожиданные части файлов и повторные кадры.
func (stream *failureCompletionStream) Send(frame *controlplanev1.CompleteExecutionRequest) error {
	if manifest := frame.GetManifest(); stream.manifest == nil && manifest != nil && !manifest.Success && len(manifest.Artifacts) == 0 {
		stream.manifest = proto.Clone(manifest).(*controlplanev1.CompleteExecutionManifest)
		return nil
	}
	if stream.manifest == nil || stream.committed || !frame.GetCommit() {
		return status.Error(codes.InvalidArgument, "unexpected failure completion frame")
	}
	stream.committed = true
	return nil
}

// CloseAndRecv records only a complete stream and applies the synthetic owner outcome once.
// CloseAndRecv учитывает только полный поток и однократно применяет тестовый ответ владельца.
func (stream *failureCompletionStream) CloseAndRecv() (*controlplanev1.CompleteExecutionResponse, error) {
	if !stream.committed {
		return nil, status.Error(codes.InvalidArgument, "failure completion commit required")
	}
	stream.committed = false
	client := stream.client
	client.mu.Lock()
	client.requests = append(client.requests, stream.manifest)
	attempt := len(client.requests)
	client.mu.Unlock()
	if client.complete != nil {
		if err := client.complete(attempt); err != nil {
			return nil, err
		}
	}
	return &controlplanev1.CompleteExecutionResponse{Run: &controlplanev1.Run{}, Graph: &controlplanev1.RunGraph{}}, nil
}

// count returns the number of recorded completion attempts while holding the request mutex, including failed deliveries.
// count возвращает число записанных попыток завершения под мьютексом запросов, включая неуспешные доставки.
func (client *runtimeWorkClientStub) count() int {
	client.mu.Lock()
	defer client.mu.Unlock()
	return len(client.requests)
}

// turnLifecycleStub supplies one configured Pod observation and atomic stop/delete counters for local tracker tests.
// Optional channels signal observation or stop; no Kubernetes object is read or changed.
// turnLifecycleStub задаёт одно настроенное наблюдение Pod и атомарные счётчики остановки/удаления для локальных тестов отслеживания.
// Необязательные каналы сигнализируют наблюдение или остановку; объекты Kubernetes не читаются и не меняются.
type turnLifecycleStub struct {
	observation workload.TurnPodObservation
	observed    chan struct{}
	once        sync.Once
	deletions   atomic.Int32
	stops       atomic.Int32
	stopped     chan struct{}
}

// StopTurn increments the synthetic stop count and closes the optional stopped channel before succeeding.
// A configured channel assumes one stop call; this stub does not implement an idempotent real workload stop.
// StopTurn увеличивает синтетический счётчик остановок и перед успехом закрывает необязательный канал stopped.
// Настроенный канал предполагает один вызов остановки; идемпотентная остановка настоящей нагрузки не реализована.
func (turns *turnLifecycleStub) StopTurn(context.Context, string) error {
	turns.stops.Add(1)
	if turns.stopped != nil {
		close(turns.stopped)
	}
	return nil
}

// TestTrackShutdownWaitsForReceiptWithoutDeletingCallbackMaterial cancels tracking, waits for the stop signal and then completes the local callback.
// Before and after that callback, no fallback completion or deletion may replace the successful result, and the tracker must join.
// TestTrackShutdownWaitsForReceiptWithoutDeletingCallbackMaterial отменяет отслеживание, ждёт сигнал остановки и затем завершает локальный обратный вызов.
// До и после него запасное завершение или удаление не должны подменять успешный результат, а отслеживающий работник должен завершиться.
func TestTrackShutdownWaitsForReceiptWithoutDeletingCallbackMaterial(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{}
	turns := &turnLifecycleStub{stopped: make(chan struct{})}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.terminalGrace = time.Second
	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan struct{})
	go func() { runtime.track(ctx, input, done, false, time.Time{}, time.Time{}); close(finished) }()
	cancel()
	<-turns.stopped
	if turns.deletions.Load() != 0 || client.count() != 0 {
		t.Fatal("shutdown revoked execution before receipt")
	}
	coordinator.Complete(input.LeaseRef)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("tracker did not join after receipt")
	}
	if turns.deletions.Load() != 0 || client.count() != 0 {
		t.Fatal("successful receipt was replaced with fallback")
	}
}

// TestTrackDrainHonorsOwnerRenewalDenial injects PermissionDenied during the canceled tracker's drain renewal.
// The local cleanup counter must advance without creating a synthetic owner completion.
// TestTrackDrainHonorsOwnerRenewalDenial задаёт PermissionDenied при продлении во время завершения отменённого отслеживания.
// Локальный счётчик очистки должен увеличиться без создания синтетического завершения владельца.
func TestTrackDrainHonorsOwnerRenewalDenial(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{renew: func() error { return status.Error(codes.PermissionDenied, "execution revoked") }}
	turns := &turnLifecycleStub{}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.terminalGrace = time.Second
	runtime.config.LeaseRenewInterval = time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	runtime.track(ctx, input, done, false, time.Time{}, time.Time{})
	if turns.deletions.Load() != 1 || client.count() != 0 {
		t.Fatal("revoked lease was extended or completed with fabricated result")
	}
}

// TestDrainDoesNotStopAlreadyCompletedWarmTurn closes the local callback before drain begins.
// No stop, delete or failure-completion attempt may be introduced for that already completed turn.
// TestDrainDoesNotStopAlreadyCompletedWarmTurn закрывает локальный обратный вызов до начала завершения работы.
// Для уже завершённого хода не должны добавляться остановка, удаление или попытка завершения с ошибкой.
func TestDrainDoesNotStopAlreadyCompletedWarmTurn(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	coordinator.Complete(input.LeaseRef)
	turns := &turnLifecycleStub{}
	client := &runtimeWorkClientStub{}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.drainTurn(t.Context(), input, done, time.Time{})
	if turns.stops.Load() != 0 || turns.deletions.Load() != 0 || client.count() != 0 {
		t.Fatal("completed warm turn was stopped by shutdown fallback")
	}
}

// ObserveTurnPod closes the optional first-observation signal once and returns the fixed observation unchanged.
// It does not validate execution identity or call a Kubernetes API.
// ObserveTurnPod один раз закрывает необязательный сигнал первого наблюдения и возвращает заданное наблюдение без изменения.
// Идентичность выполнения не проверяется, API Kubernetes не вызывается.
func (turns *turnLifecycleStub) ObserveTurnPod(context.Context, runtimecontract.RunnerInput, bool) (workload.TurnPodObservation, error) {
	if turns.observed != nil {
		turns.once.Do(func() { close(turns.observed) })
	}
	return turns.observation, nil
}

// DeleteTurn increments the local deletion counter and succeeds without deleting files, Pods, Secrets or volumes.
// DeleteTurn увеличивает локальный счётчик удалений и сообщает успех без удаления файлов, Pod, Secret или томов.
func (turns *turnLifecycleStub) DeleteTurn(context.Context, string) error {
	turns.deletions.Add(1)
	return nil
}

// TestTrackAcceptsCallbackDuringTerminalGrace supplies a terminal Pod observation, then completes the callback on its first inspection signal.
// The tracker must release capacity without fallback completion or cleanup during the configured grace period.
// TestTrackAcceptsCallbackDuringTerminalGrace задаёт завершающее наблюдение Pod и завершает обратный вызов по сигналу первой проверки.
// Отслеживание должно освободить ёмкость без запасного завершения или очистки в настроенном периоде ожидания.
func TestTrackAcceptsCallbackDuringTerminalGrace(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{}
	turns := &turnLifecycleStub{
		observation: workload.TurnPodObservation{State: "SUCCEEDED", DiagnosticCode: "POD_SUCCEEDED_WITHOUT_CALLBACK"},
		observed:    make(chan struct{}),
	}
	runtime := trackingRuntime(client, turns, coordinator)

	go func() {
		<-turns.observed
		coordinator.Complete(input.LeaseRef)
	}()
	runtime.track(t.Context(), input, done, false, time.Time{}, time.Time{})

	if client.count() != 0 {
		t.Fatalf("failure completion count = %d, want 0", client.count())
	}
	if turns.deletions.Load() != 0 {
		t.Fatalf("runtime deletions = %d, want 0", turns.deletions.Load())
	}
	if len(runtime.capacity) != 0 {
		t.Fatalf("runtime capacity usage = %d, want 0", len(runtime.capacity))
	}
}

// TestTrackRetriesFailureCompletionBeforeCleanup makes the first two completion deliveries unavailable and accepts the third.
// It checks three attempts, one cleanup and the unchanged idempotency key and lease/fence/generation tuple across retries.
// TestTrackRetriesFailureCompletionBeforeCleanup задаёт недоступность первых двух доставок завершения и принимает третью.
// Проверяются три попытки, одна очистка и неизменные ключ идемпотентности и набор аренды/ограждения/поколения при повторах.
func TestTrackRetriesFailureCompletionBeforeCleanup(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{complete: func(attempt int) error {
		if attempt < 3 {
			return status.Error(codes.Unavailable, "control plane restarting")
		}
		return nil
	}}
	turns := &turnLifecycleStub{observation: workload.TurnPodObservation{State: "FAILED", DiagnosticCode: "ROLE_RUNTIME_EXITED_NONZERO"}}
	runtime := trackingRuntime(client, turns, coordinator)

	runtime.track(t.Context(), input, done, false, time.Time{}, time.Time{})

	if client.count() != 3 {
		t.Fatalf("failure completion count = %d, want 3", client.count())
	}
	if turns.deletions.Load() != 1 {
		t.Fatalf("runtime deletions = %d, want 1", turns.deletions.Load())
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	first := client.requests[0]
	for _, request := range client.requests[1:] {
		if request.GetMutation().GetIdempotencyKey() != first.GetMutation().GetIdempotencyKey() ||
			request.GetLeaseRef() != first.GetLeaseRef() || request.GetFence() != first.GetFence() ||
			request.GetGeneration() != first.GetGeneration() {
			t.Fatalf("failure retry changed the immutable request: first=%#v retry=%#v", first, request)
		}
	}
}

// TestFailureOwnerDenialWithoutDeadlineClosesRevokedPod removes the execution deadline and rejects completion with PermissionDenied.
// One synthetic request must lead to one stop/delete pair and local callback completion without retrying the denied operation.
// TestFailureOwnerDenialWithoutDeadlineClosesRevokedPod убирает срок выполнения и отклоняет завершение с PermissionDenied.
// Один синтетический запрос должен привести к одной паре остановки/удаления и завершению локального обратного вызова без повтора запрещённой операции.
func TestFailureOwnerDenialWithoutDeadlineClosesRevokedPod(t *testing.T) {
	input := runtimeTrackingInput()
	input.ExecutionDeadline = nil
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{complete: func(int) error { return status.Error(codes.PermissionDenied, "lease revoked") }}
	turns := &turnLifecycleStub{}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.completeFailure(t.Context(), input, "RUNTIME_WORKLOAD_EXITED", "ROLE_RUNTIME_EXITED_NONZERO")
	if client.count() != 1 || turns.deletions.Load() != 1 || turns.stops.Load() != 1 {
		t.Fatal("revoked non-deadline execution retained runtime or retried authority")
	}
	select {
	case <-done:
	default:
		t.Fatal("revoked execution tracker remained active")
	}
}

// TestTrackMemoryFailurePreservesOwnerCompletionAndCleanup injects a memory-failure observation rather than causing a real OOM.
// It checks one completion/deletion, the exact lease tuple and the existing public safe code versus memory-specific summary.
// TestTrackMemoryFailurePreservesOwnerCompletionAndCleanup задаёт наблюдение ошибки памяти, а не вызывает настоящий OOM.
// Проверяются одно завершение/удаление, точный набор аренды и существующий публичный безопасный код отдельно от специального сообщения о памяти.
func TestTrackMemoryFailurePreservesOwnerCompletionAndCleanup(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{}
	turns := &turnLifecycleStub{observation: workload.TurnPodObservation{State: "FAILED", DiagnosticCode: workload.TurnPodMemoryDiagnostic}}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.track(t.Context(), input, done, false, time.Time{}, time.Time{})
	if client.count() != 1 || turns.deletions.Load() != 1 {
		t.Fatal("memory failure changed completion cardinality or cleanup")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	request := client.requests[0]
	if request.GetSuccess() || request.GetSafeErrorCode() != "RUNTIME_UNAVAILABLE" || request.GetResultSummary() != "i18n:RUNTIME_MEMORY_EXHAUSTED" || request.GetLeaseRef() != input.LeaseRef || request.GetFence() != input.LeaseFence || request.GetGeneration() != input.LeaseGeneration {
		t.Fatal("memory failure lost its exact owner tuple or safe summary")
	}
}

// TestTrackEvictedFailurePreservesOwnerCompletionAndCleanup verifies typed eviction
// keeps the existing owner safe code, lease pins, completion cardinality and cleanup.
// TestTrackEvictedFailurePreservesOwnerCompletionAndCleanup проверяет сохранение
// прежнего safe code, привязок аренды, числа завершений и очистки при выселении.
func TestTrackEvictedFailurePreservesOwnerCompletionAndCleanup(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{}
	turns := &turnLifecycleStub{observation: workload.TurnPodObservation{State: "FAILED", DiagnosticCode: workload.TurnPodEvictedDiagnostic, ObservedPodUID: "current-observed-pod-uid"}}
	runtime := trackingRuntime(client, turns, coordinator)
	var logs bytes.Buffer
	runtime.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	runtime.track(t.Context(), input, done, false, time.Time{}, time.Time{})
	if client.count() != 1 || turns.deletions.Load() != 1 {
		t.Fatal("eviction changed completion cardinality or cleanup")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	request := client.requests[0]
	if request.GetSuccess() || request.GetSafeErrorCode() != "RUNTIME_UNAVAILABLE" || request.GetResultSummary() != "i18n:RUNTIME_ENVIRONMENT_EVICTED" || request.GetLeaseRef() != input.LeaseRef || request.GetFence() != input.LeaseFence || request.GetGeneration() != input.LeaseGeneration {
		t.Fatal("eviction lost its exact owner tuple or safe summary")
	}
	for _, pin := range []string{`"observed_pod_uid":"current-observed-pod-uid"`, `"diagnostic_code":"ENVIRONMENT_EVICTED"`, `"run_ref":"` + input.RunRef + `"`, `"runtime_revision_digest":"` + input.RuntimeRevisionDigest + `"`} {
		if !strings.Contains(logs.String(), pin) {
			t.Fatal("tracker diagnostic lost its observed execution pins")
		}
	}

}

// TestCompleteFailureDistinguishesInvalidInputFromUnsupportedProfile checks safe-code and summary mapping for invalid input, stale profile and a synthetic unknown diagnostic.
// Every case preserves the exact failure key and lease pins and reaches local cleanup; it does not claim that arbitrary summary text is redacted.
// TestCompleteFailureDistinguishesInvalidInputFromUnsupportedProfile проверяет безопасные коды и сообщения для неверного входа, устаревшего профиля и синтетической неизвестной диагностики.
// Каждый случай сохраняет точный ключ ошибки и привязки аренды и доходит до локальной очистки; очистка произвольного текста сообщения этим не заявляется.
func TestCompleteFailureDistinguishesInvalidInputFromUnsupportedProfile(t *testing.T) {
	tests := []struct {
		code, safeCode, summary string
	}{
		{"RUNTIME_REVISION_INVALID", "RUNTIME_INPUT_INVALID", "i18n:RUNTIME_INPUT_INVALID"},
		{"RUNTIME_CONFIGURATION_STALE", "RUNTIME_PROFILE_UNSUPPORTED", "i18n:RUNTIME_CONFIGURATION_STALE"},
		{"UNKNOWN_PRIVATE_DIAGNOSTIC", "RUNTIME_UNAVAILABLE", "i18n:UNKNOWN_PRIVATE_DIAGNOSTIC"},
	}
	for _, test := range tests {
		t.Run(test.code, func(t *testing.T) {
			input := runtimeTrackingInput()
			coordinator := callback.NewCoordinator()
			done := coordinator.Register(input)
			client := &runtimeWorkClientStub{}
			turns := &turnLifecycleStub{}
			runtime := trackingRuntime(client, turns, coordinator)
			runtime.completeFailure(t.Context(), input, test.code, "")
			if len(client.requests) != 1 {
				t.Fatal("failure completion cardinality changed")
			}
			request := client.requests[0]
			if request.SafeErrorCode != test.safeCode || request.ResultSummary != test.summary || request.Success {
				t.Fatal("failure completion has an incorrect public classification")
			}
			if request.GetLeaseRef() != input.LeaseRef || request.GetFence() != input.LeaseFence || request.GetGeneration() != input.LeaseGeneration || request.GetMutation().GetIdempotencyKey() != stableIdempotency(input.LeaseRef, "failure:"+test.code) {
				t.Fatal("failure completion changed its immutable binding")
			}
			if turns.deletions.Load() != 1 {
				t.Fatal("failure cleanup cardinality changed")
			}
			select {
			case <-done:
			default:
				t.Fatal("coordinator remains active after durable failure completion")
			}
		})
	}
}

// TestCompleteFailureKeepsRuntimeUntilDurableCommit returns an unresolved unavailable response with retry delays disabled.
// The test requires one attempted delivery, no deletion and an open coordinator channel; no real database commit is exercised.
// TestCompleteFailureKeepsRuntimeUntilDurableCommit возвращает неразрешённую ошибку недоступности при отключённых задержках повторов.
// Требуются одна попытка доставки, отсутствие удаления и открытый канал координатора; настоящая фиксация БД не проверяется.
func TestCompleteFailureKeepsRuntimeUntilDurableCommit(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{complete: func(int) error {
		return status.Error(codes.Unavailable, "control plane unavailable")
	}}
	turns := &turnLifecycleStub{}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.completionRetries = nil

	runtime.completeFailure(t.Context(), input, "RUNTIME_WORKLOAD_EXITED", "ROLE_RUNTIME_EXITED_NONZERO")

	if client.count() != 1 {
		t.Fatalf("failure completion count = %d, want 1", client.count())
	}
	if turns.deletions.Load() != 0 {
		t.Fatalf("runtime deletions = %d, want 0", turns.deletions.Load())
	}
	select {
	case <-done:
		t.Fatal("coordinator completed before durable control-plane commit")
	default:
	}
}

// TestWarmFileProjectionEligibilityFailsClosed accepts absent turn files but rejects either an attachment set or an input artifact.
// This exercises only the local file-projection eligibility predicate, not full runner-input validation or authority.
// TestWarmFileProjectionEligibilityFailsClosed принимает отсутствие файлов хода, но отклоняет наличие набора вложений или входного артефакта.
// Проверяется только локальная допустимость проекции файлов, а не полная проверка входа исполнителя или полномочий.
func TestWarmFileProjectionEligibilityFailsClosed(t *testing.T) {
	if !warmFileProjectionEligible(runtimecontract.RunnerInput{}) {
		t.Fatal("empty immutable file projection was rejected")
	}
	for name, input := range map[string]runtimecontract.RunnerInput{
		"attachment set": {AttachmentSets: []runtimecontract.RunnerAttachmentSet{{Ref: "aset_abcdefgh"}}},
		"artifact":       {InputArtifacts: []runtimecontract.RunnerInputArtifact{{Ref: "artifact_abcdefgh"}}},
	} {
		t.Run(name, func(t *testing.T) {
			if warmFileProjectionEligible(input) {
				t.Fatal("warm runtime accepted a turn-specific file projection")
			}
		})
	}
}

// trackingRuntime creates a synthetic tracker with one already occupied capacity slot, discard logging and short inspection/grace/retry delays.
// Owner and workload behavior come from the supplied stubs; no service or runner is started by construction.
// trackingRuntime создаёт синтетическое отслеживание с одним уже занятым местом ёмкости, отбрасываемым журналом и короткими задержками наблюдения/ожидания/повторов.
// Поведение владельца и нагрузки задаётся переданными заглушками; создание не запускает сервис или исполнителя.
func trackingRuntime(client controlplanev1.RuntimeWorkServiceClient, turns turnLifecycle, coordinator *callback.Coordinator) *runtime {
	capacity := make(chan struct{}, 1)
	capacity <- struct{}{}
	return &runtime{
		control:     client,
		turns:       turns,
		coordinator: coordinator,
		config: Config{
			RequestTimeout:     100 * time.Millisecond,
			ExecutionTimeout:   time.Second,
			LeaseRenewInterval: time.Hour,
		},
		logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		capacity:          capacity,
		inspectInterval:   time.Millisecond,
		terminalGrace:     3 * time.Millisecond,
		completionRetries: []time.Duration{time.Millisecond, time.Millisecond},
	}
}

// runtimeTrackingInput supplies only synthetic lease reference, fence and generation for local lifecycle tests.
// It is not a complete validated runner input or an issued owner grant.
// runtimeTrackingInput задаёт только синтетические ссылку аренды, ограждение и поколение для локальных тестов жизненного цикла.
// Это не полный проверенный вход исполнителя и не выданное владельцем разрешение.
func runtimeTrackingInput() runtimecontract.RunnerInput {
	return runtimecontract.RunnerInput{
		LeaseRef:        "lease_runtime_tracking_abcdefgh",
		LeaseFence:      "fence_runtime_tracking_abcdefgh",
		LeaseGeneration: 3,
	}
}

// TestTrackPinnedWorkflowDeadlineDoesNotUseShorterFallback gives the fixture a far pinned deadline and a much shorter configured fallback.
// After a short wait, local callback completion must join the tracker without a stop or synthetic failure request.
// TestTrackPinnedWorkflowDeadlineDoesNotUseShorterFallback задаёт образцу далёкий закреплённый срок и гораздо более короткий настроенный запасной срок.
// После короткого ожидания локальный обратный вызов должен завершить отслеживание без остановки или синтетического запроса ошибки.
func TestTrackPinnedWorkflowDeadlineDoesNotUseShorterFallback(t *testing.T) {
	input := runtimeTrackingInput()
	input.ExecutionDeadline = &runtimecontract.RuntimeExecutionDeadline{EffectiveDeadlineAt: time.Now().Add(time.Hour)}
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{}
	turns := &turnLifecycleStub{}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.config.ExecutionTimeout = time.Millisecond
	finished := make(chan struct{})
	go func() { runtime.track(t.Context(), input, done, false, time.Time{}, time.Time{}); close(finished) }()
	time.Sleep(20 * time.Millisecond)
	coordinator.Complete(input.LeaseRef)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("tracker did not join")
	}
	if turns.stops.Load() != 0 || client.count() != 0 {
		t.Fatal("fallback truncated pinned workflow deadline")
	}
}

// TestTrackExpiredWorkflowDeadlineClosesWithTimeoutAndJoins supplies an already elapsed execution deadline.
// The local path must stop/delete once and send one failure request preserving the explicit runtime-timeout safe code.
// TestTrackExpiredWorkflowDeadlineClosesWithTimeoutAndJoins задаёт уже истёкший срок выполнения.
// Локальный путь должен один раз остановить/удалить нагрузку и отправить один запрос ошибки с сохранением явного безопасного кода таймаута выполнения.
func TestTrackExpiredWorkflowDeadlineClosesWithTimeoutAndJoins(t *testing.T) {
	input := runtimeTrackingInput()
	input.ExecutionDeadline = &runtimecontract.RuntimeExecutionDeadline{EffectiveDeadlineAt: time.Now().Add(-time.Second)}
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{}
	turns := &turnLifecycleStub{}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.track(t.Context(), input, done, false, time.Time{}, time.Time{})
	client.mu.Lock()
	defer client.mu.Unlock()
	if turns.stops.Load() != 1 || turns.deletions.Load() != 1 || len(client.requests) != 1 || client.requests[0].SafeErrorCode != "RUNTIME_TIMEOUT" {
		t.Fatal("expired workflow did not cancel/join through durable timeout completion")
	}
}

// TestWorkflowDeadlineOwnerDenialClosesRevokedPodWithoutRetry combines an expired deadline with a denied completion response.
// It checks one request, the existing two-stop/one-delete cleanup and local callback closure without retrying authority.
// TestWorkflowDeadlineOwnerDenialClosesRevokedPodWithoutRetry сочетает истёкший срок с отказом в ответе завершения.
// Проверяются один запрос, существующая очистка с двумя остановками и одним удалением и закрытие локального обратного вызова без повтора полномочий.
func TestWorkflowDeadlineOwnerDenialClosesRevokedPodWithoutRetry(t *testing.T) {
	input := runtimeTrackingInput()
	input.ExecutionDeadline = &runtimecontract.RuntimeExecutionDeadline{EffectiveDeadlineAt: time.Now().UTC().Add(-time.Second)}
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{complete: func(int) error { return status.Error(codes.PermissionDenied, "lease revoked") }}
	turns := &turnLifecycleStub{}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.track(t.Context(), input, done, false, time.Time{}, time.Time{})
	if client.count() != 1 || turns.deletions.Load() != 1 || turns.stops.Load() != 2 {
		t.Fatal("owner expiry denial retained old Pod or retried authority")
	}
	select {
	case <-done:
	default:
		t.Fatal("revoked tracker not joined")
	}
}

// TestRuntimeStartupDeadlineStopsPendingWithoutRequeue bounds a created Pod by its original credential expiry.
// It sends one fenced failure after stopping, releases local capacity, and never claims a replacement execution.
// TestRuntimeStartupDeadlineStopsPendingWithoutRequeue ограничивает созданный Pod исходным сроком credentials.
// После остановки отправляется один fenced failure, локальная ёмкость освобождается без claim замены.
func TestRuntimeStartupDeadlineStopsPendingWithoutRequeue(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{}
	turns := &turnLifecycleStub{observation: workload.TurnPodObservation{State: "STARTING"}}
	runtime := trackingRuntime(client, turns, coordinator)
	runtime.track(t.Context(), input, done, false, time.Now().Add(time.Second), time.Now().Add(5*time.Millisecond))
	if turns.stops.Load() != 1 || client.count() != 1 || len(runtime.capacity) != 0 {
		t.Fatal("startup deadline failed to stop and finalize once")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.requests[0].ResultSummary != "i18n:RUNTIME_STARTUP_TIMEOUT" || client.requests[0].Success {
		t.Fatal("startup failure was misreported")
	}
}

// schedulingObserverStub supplies a bounded synthetic observation or error without Kubernetes access.
// schedulingObserverStub выдаёт ограниченный синтетический снимок либо ошибку без доступа к Kubernetes.
type schedulingObserverStub struct{ err error }

// SchedulingCapacity returns explicit zero capacity; an injected failure must prevent the claim RPC entirely.
// SchedulingCapacity возвращает явно нулевую ёмкость; подставленная ошибка запрещает сам claim RPC.
func (observer schedulingObserverStub) SchedulingCapacity(context.Context) (*controlplanev1.RuntimeSchedulingCapacity, error) {
	if observer.err != nil {
		return nil, observer.err
	}
	return &controlplanev1.RuntimeSchedulingCapacity{ObservedAt: timestamppb.Now(), Overhead: &controlplanev1.RuntimeNodeCapacity{CpuMilli: 50, MemoryBytes: 128 << 20, PodSlots: 1}}, nil
}

// TestResourceQueueObservationFailureHasNoLegacyFallback checks the controller's actual claim boundary.
// An error issues no RPC; successful zero capacity stays present instead of silently becoming legacy admission.
// TestResourceQueueObservationFailureHasNoLegacyFallback проверяет настоящую границу claim контроллера.
// Ошибка не выпускает RPC; нулевая ёмкость передаётся явно вместо незаметного legacy допуска.
func TestResourceQueueObservationFailureHasNoLegacyFallback(t *testing.T) {
	for _, failed := range []bool{true, false} {
		client := &claimBatchClient{}
		observer := schedulingObserverStub{}
		if failed {
			observer.err = context.DeadlineExceeded
		}
		runtime := &runtime{control: client, scheduling: observer, capacity: make(chan struct{}, 16), config: Config{ResourceAwareQueue: true, RequestTimeout: time.Second}}
		_, err := runtime.claim(t.Context())
		if failed {
			if err == nil || client.limit != 0 {
				t.Fatal("observation failure fell back to claim")
			}
		} else if err != nil || client.observedCapacity == nil || len(client.observedCapacity.Nodes) != 0 {
			t.Fatal("empty observation lost its closed meaning")
		}
	}
}

// TestRuntimeStartupProgressReportsOnce keeps the expiry of a previously authorized projection despite a scheduler delay.
// TestRuntimeStartupProgressReportsOnce сохраняет срок выданной проекции при задержке планировщика и однократно сообщает этап.
func TestRuntimeStartupProgressReportsOnce(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{}
	turns := &turnLifecycleStub{observation: workload.TurnPodObservation{State: "STARTING", DiagnosticCode: "WORKLOAD_WAITING_SCHEDULER"}}
	tracker := trackingRuntime(client, turns, coordinator)
	deadline := time.Now().Add(150 * time.Millisecond)
	tracker.track(t.Context(), input, done, false, time.Now().Add(time.Second), deadline)
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.deadlines) != 2 || !client.deadlines[0].Equal(deadline) || !client.deadlines[1].Equal(deadline) {
		t.Fatal("startup progress reset the projection deadline")
	}
	if len(client.progress) != 2 || client.progress[0] != "i18n:WORKLOAD_STARTING" || client.progress[1] != "i18n:WORKLOAD_WAITING_SCHEDULER" || len(client.requests) != 1 || client.requests[0].ResultSummary != "i18n:RUNTIME_STARTUP_TIMEOUT" {
		t.Fatal("scheduler delay changed authority or duplicated progress")
	}
}

// TestTrackStopsDeliveryOnReceiptConflict returns a transient failure followed by a
// definitive intent conflict. Tracking must release its slot without retrying again,
// disclosing the upstream error or treating the other receipt as this turn's acknowledgment.
// TestTrackStopsDeliveryOnReceiptConflict возвращает временную ошибку, затем конфликт
// намерений. Наблюдатель должен освободить место без дальнейшего повтора, раскрытия
// исходной ошибки и принятия чужой квитанции за подтверждение этого хода.
func TestTrackStopsDeliveryOnReceiptConflict(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	client := &runtimeWorkClientStub{complete: func(attempt int) error {
		if attempt == 1 {
			return status.Error(codes.Unavailable, "PRIVATE_TRANSIENT_SENTINEL")
		}
		return status.Error(codes.AlreadyExists, "PRIVATE_CONFLICT_SENTINEL")
	}}
	turns := &turnLifecycleStub{observation: workload.TurnPodObservation{State: "FAILED", DiagnosticCode: "ROLE_RUNTIME_EXITED_NONZERO"}}
	runtime := trackingRuntime(client, turns, coordinator)
	var logs bytes.Buffer
	runtime.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	runtime.track(t.Context(), input, done, false, time.Time{}, time.Time{})
	if client.count() != 2 || !proto.Equal(client.requests[0], client.requests[1]) || len(runtime.capacity) != 0 {
		t.Fatal("tracker changed intent, retried a conflict or retained capacity")
	}
	if turns.deletions.Load() != 0 || turns.stops.Load() != 0 {
		t.Fatal("conflicting receipt triggered workload cleanup")
	}
	select {
	case <-done:
		t.Fatal("conflicting receipt signaled local completion")
	default:
	}
	if strings.Count(logs.String(), failureCompletionConflict) != 1 || strings.Contains(logs.String(), "PRIVATE_") || strings.Contains(logs.String(), input.LeaseFence) {
		t.Fatal("conflict diagnostic missing, repeated or unsafe")
	}
}

// TestStandaloneTurnLimit checks explicit multi-day turns, short overrides and an omitted setting.
// TestStandaloneTurnLimit проверяет многодневные ходы, короткие сроки и отсутствие настройки.
func TestStandaloneTurnLimit(t *testing.T) {
	if standaloneTurnLimit(time.Hour, nil) != time.Hour {
		t.Fatal("lost installation default")
	}
	for _, seconds := range []int64{60, 3 * 86400, 7 * 86400} {
		if standaloneTurnLimit(time.Hour, &seconds) != time.Duration(seconds)*time.Second {
			t.Fatalf("environment timeout ignored: %d", seconds)
		}
	}
}

// TestImagePreparationPolling checks the strict lease boundary and separates a new task
// from renewal so repeated offers cannot permanently suppress the idle delay.
// TestImagePreparationPolling проверяет строгую границу аренды и отличает смену задачи
// от продления, чтобы повторные предложения не отключали задержку простоя навсегда.
func TestImagePreparationPolling(t *testing.T) {
	now := time.Unix(100, 0)
	first := &runtimeImagePreparationOffer{
		work:      runtimecontract.RuntimeImagePreparationWork{TaskRef: "task-1", DeadlineUnix: 130},
		expiresAt: now.Add(15 * time.Second), fence: "initial",
	}
	renewed := *first
	renewed.fence, renewed.expiresAt = "renewed", now.Add(20*time.Second)
	next := renewed
	next.work.TaskRef = "task-2"
	expired := next
	expired.work.DeadlineUnix = now.Unix()
	var idle *runtimeImagePreparationOffer
	if idle.reportable(now) || idle.newTaskAfter(first, now) || expired.reportable(now) ||
		first.reportable(first.expiresAt) || first.newTaskAfter(nil, first.expiresAt) {
		t.Fatal("an expired or missing offer must not take priority")
	}
	if !first.newTaskAfter(nil, now) || !next.newTaskAfter(first, now) || !renewed.reportable(first.expiresAt) ||
		renewed.newTaskAfter(first, now) || first.newTaskAfter(first, now) {
		t.Fatal("only a fresh physical preparation should reset polling")
	}
}

// TestClaimBudget covers the two-stage request, its cap and earlier leadership cancellation.
// TestClaimBudget проверяет бюджет двух этапов, его предел и более раннюю отмену при смене лидера.
func TestClaimBudget(t *testing.T) {
	for _, test := range []struct{ request, parent, want time.Duration }{
		{2 * time.Second, time.Minute, 4 * time.Second},
		{8 * time.Second, time.Minute, 10 * time.Second},
		{5 * time.Second, time.Second, time.Second},
	} {
		client := &claimBatchClient{}
		controller := &runtime{control: client, capacity: make(chan struct{}, 1), config: Config{RequestTimeout: test.request}}
		start := time.Now()
		ctx, cancel := context.WithDeadline(t.Context(), start.Add(test.parent))
		_, err := controller.claim(ctx)
		cancel()
		if err != nil || client.deadline.Before(start.Add(test.want)) || client.deadline.After(time.Now().Add(test.want)) || client.deadline.After(start.Add(test.parent)) {
			t.Fatalf("unexpected claim deadline for request %v and parent %v: %v, %v", test.request, test.parent, client.deadline.Sub(start), err)
		}
	}
}

// storageTurnStub replaces a first storage observation with the final observation before grace expires.
// storageTurnStub заменяет первую причину нехватки диска последним наблюдением до окончания ожидания.
type storageTurnStub struct {
	turnLifecycleStub
	reads int
}

// ObserveTurnPod reports an earlier UID once, without changing the owner lease.
// ObserveTurnPod один раз сообщает предыдущий UID, сохраняя аренду владельца.
func (turns *storageTurnStub) ObserveTurnPod(context.Context, runtimecontract.RunnerInput, bool) (workload.TurnPodObservation, error) {
	turns.reads++
	if turns.reads == 1 {
		return workload.TurnPodObservation{State: "FAILED", DiagnosticCode: workload.TurnPodTempStorageDiagnostic, ObservedPodUID: "first"}, nil
	}
	return turns.observation, nil
}

// TestTrackKeepsStorageReasonOnlyForSamePod binds the most specific resource cause to a single observed UID.
// TestTrackKeepsStorageReasonOnlyForSamePod привязывает наиболее точную причину к единственному наблюдаемому UID.
func TestTrackKeepsStorageReasonOnlyForSamePod(t *testing.T) {
	for _, tc := range []struct{ uid, reason, summary string }{
		{"first", workload.TurnPodEvictedDiagnostic, "i18n:RUNTIME_TEMP_STORAGE_EXHAUSTED"},
		{"first", workload.TurnPodMemoryDiagnostic, "i18n:RUNTIME_MEMORY_EXHAUSTED"},
		{"replacement", workload.TurnPodEvictedDiagnostic, "i18n:RUNTIME_ENVIRONMENT_EVICTED"},
	} {
		t.Run(tc.uid+"/"+tc.reason, func(t *testing.T) {
			input := runtimeTrackingInput()
			coordinator := callback.NewCoordinator()
			done := coordinator.Register(input)
			client := &runtimeWorkClientStub{}
			turns := &storageTurnStub{}
			turns.observation = workload.TurnPodObservation{State: "FAILED", DiagnosticCode: tc.reason, ObservedPodUID: tc.uid}
			trackingRuntime(client, turns, coordinator).track(t.Context(), input, done, false, time.Time{}, time.Time{})
			if client.count() != 1 || turns.deletions.Load() != 1 || turns.reads < 2 {
				t.Fatal("terminal observation changed completion or cleanup cardinality")
			}
			client.mu.Lock()
			defer client.mu.Unlock()
			request := client.requests[0]
			if request.GetSuccess() || request.GetSafeErrorCode() != "RUNTIME_UNAVAILABLE" || request.GetResultSummary() != tc.summary || request.GetLeaseRef() != input.LeaseRef || request.GetFence() != input.LeaseFence || request.GetGeneration() != input.LeaseGeneration {
				t.Fatal("terminal observation lost its resource cause or execution pins")
			}
		})
	}
}

// TestProjectionFailureEvidence keeps ambiguous Pod publication, provider and later lease failures out of automatic retry.
// TestProjectionFailureEvidence исключает автоповтор при неясной публикации Pod, сбое провайдера и повторной выдаче аренды.
func TestProjectionFailureEvidence(t *testing.T) {
	for _, test := range []struct {
		name, code string
		generation int64
		projection error
		automatic  bool
	}{
		{"before-pod", materializationFailureCode, 1, status.Error(codes.Unavailable, "unavailable"), true},
		{"before-pod-deadline", materializationFailureCode, 1, status.Error(codes.DeadlineExceeded, "timeout"), true},
		{"permission", materializationFailureCode, 1, status.Error(codes.PermissionDenied, "denied"), false},
		{"prior-lease", materializationFailureCode, 2, status.Error(codes.Unavailable, "unavailable"), false},
		{"publication", materializationFailureCode, 1, nil, false},
		{"provider", "PROVIDER_UNAVAILABLE", 1, nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := runtimeTrackingInput()
			input.Mode, input.LeaseGeneration = runtimecontract.RunnerModeTurn, test.generation
			client := &runtimeWorkClientStub{}
			coordinator := callback.NewCoordinator()
			coordinator.Register(input)
			runtime := trackingRuntime(client, &turnLifecycleStub{}, coordinator)
			runtime.deliverTurnFailure(t.Context(), input, test.code, "", nil, test.projection)
			if client.count() != 1 {
				t.Fatal("missing failure")
			}
			request := client.requests[0]
			if test.automatic {
				if request.FailurePhase != "BEFORE_TURN_SUBMISSION" || request.EffectState != "NONE" || request.RetryDisposition != "AUTO_SAFE" {
					t.Fatal("missing evidence")
				}
			} else if request.FailurePhase != "UNKNOWN" || request.EffectState != "UNKNOWN" || request.RetryDisposition != "REVIEW_REQUIRED" {
				t.Fatal("ambiguous retry")
			}
		})
	}
}
