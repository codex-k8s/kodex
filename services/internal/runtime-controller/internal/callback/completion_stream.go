package callback

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/workload"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// maximumConcurrentCompletions bounds manifest allocations and active runner uploads per controller.
// maximumConcurrentCompletions ограничивает число манифестов и передач от исполнителей на контроллер.
const maximumConcurrentCompletions = 2

// errCompletionBody distinguishes invalid runner framing or bytes from a rejected owner RPC.
// errCompletionBody отличает ошибку формата или данных исполнителя от отказа владельца по RPC.
var errCompletionBody = errors.New("invalid runtime completion")

// errCompletionTicket hides a revoked runner ticket like an initial authorization failure.
// errCompletionTicket скрывает отзыв билета так же, как отказ при начальной проверке.
var errCompletionTicket = errors.New("runtime completion ticket changed")

// complete holds one slot from manifest admission through owner acknowledgment and cleanup.
// The request lifetime covers the whole transfer without extending the execution lease.
// Only a successful owner response, including an exact replay, permits 204 and local cleanup.
// complete занимает одно место с начала чтения манифеста до подтверждения владельца и очистки.
// Срок запроса ограничивает всю передачу без продления аренды исполнения.
// Только успешный ответ владельца, включая точный повтор, разрешает 204 и локальную очистку.
func (server *Server) complete(writer http.ResponseWriter, request *http.Request, leaseRef string) {
	ctx, cancel := context.WithTimeout(request.Context(), runtimecontract.CompletionStreamTimeout)
	defer cancel()
	request = request.WithContext(ctx)
	input, ok := server.authorize(request, leaseRef)
	if !ok {
		http.NotFound(writer, request)
		return
	}
	if server.completions.Add(1) > maximumConcurrentCompletions {
		server.completions.Add(-1)
		http.Error(writer, "runtime completion capacity exhausted", http.StatusTooManyRequests)
		return
	}
	defer server.completions.Add(-1)

	// A stalled HTTP read must stop on shutdown even when the owner is waiting for the next chunk.
	// При остановке прерываем чтение HTTP, даже когда владелец ждёт следующей части.
	controller := http.NewResponseController(writer)
	deadline, _ := ctx.Deadline()
	if err := controller.SetReadDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		http.Error(writer, "runtime completion deadline unavailable", http.StatusServiceUnavailable)
		return
	}
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(interrupted)
		_ = controller.SetReadDeadline(time.Now())
	})
	defer func() {
		if !stop() {
			<-interrupted
		}
	}()

	payload, reason := readCompletion(request, input)
	if ctx.Err() != nil {
		writeControlError(writer, status.FromContextError(ctx.Err()).Err())
		return
	}
	if reason != "" {
		server.logCompletionRejection(ctx, input, completionPayloadStage, reason, codes.InvalidArgument)
		http.Error(writer, errCompletionBody.Error(), http.StatusBadRequest)
		return
	}
	err := sendCompletion(ctx, server.control.Runtime, completionManifest(input, payload), func(stream cp.RuntimeWorkService_CompleteExecutionClient) error {
		transferErr := forwardCompletion(request.Body, payload.Artifacts, stream)
		if ctx.Err() != nil {
			return status.FromContextError(ctx.Err()).Err()
		}
		if transferErr != nil {
			return transferErr
		}
		current, allowed := server.authorize(request, leaseRef)
		if ctx.Err() != nil {
			return status.FromContextError(ctx.Err()).Err()
		}
		if !allowed || current.LeaseFence != input.LeaseFence || current.LeaseGeneration != input.LeaseGeneration {
			return errCompletionTicket
		}
		return nil
	})
	if errors.Is(err, errCompletionTicket) {
		http.NotFound(writer, request)
		return
	}
	if errors.Is(err, errCompletionBody) {
		server.logCompletionRejection(ctx, input, completionPayloadStage, completionValidateReason, codes.InvalidArgument)
		http.Error(writer, errCompletionBody.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		server.logCompletionRejection(ctx, input, completionOwnerRPCStage, completionRPCRejectedReason, status.Code(err))
		writeControlError(writer, err)
		return
	}
	server.logCommittedProviderDiagnostic(ctx, input, payload, err)
	server.coordinator.Complete(input.LeaseRef)
	writer.WriteHeader(http.StatusNoContent)
	_ = controller.Flush()
	cleanup, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cleanupCancel()
	if cleanupErr := server.manager.DeleteTurn(cleanup, input.LeaseRef); cleanupErr != nil && !errors.Is(cleanupErr, workload.ErrWorkspaceCleanupPending) {
		server.logger.With(errorclass.Cause(cleanupErr)).ErrorContext(cleanup, "runtime resource cleanup failed", "error_class", "kubernetes")
	}
}

// readCompletion accepts the exact runner media type and verifies the bounded manifest
// against the authorized input before any owner stream is opened. File bytes follow separately.
// readCompletion проверяет точный тип передачи и ограниченный манифест по разрешённому входу
// до открытия потока владельца. Байты файлов поступают отдельно.
func readCompletion(request *http.Request, input runtimecontract.RunnerInput) (runtimecontract.RunnerCompletionRequest, string) {
	if values := request.Header.Values("Content-Type"); len(values) != 1 || values[0] != runtimecontract.CompletionMediaType || len(request.Header.Values("Content-Encoding")) != 0 {
		return runtimecontract.RunnerCompletionRequest{}, completionDecodeReason
	}
	payload, err := runtimecontract.ReadCompletionManifest(request.Body)
	switch {
	case err != nil:
		return payload, completionDecodeReason
	case payload.Validate() != nil || input.EnvironmentPolicy.Resources.ValidateWorkspaceResults(payload.Artifacts) != nil:
		return payload, completionValidateReason
	case payload.RuntimeRevisionDigest != input.RuntimeRevisionDigest || payload.Attempt != input.Attempt:
		return payload, completionProvenanceReason
	case payload.ProviderDiagnostic != nil && !payload.ProviderDiagnostic.Matches(input):
		return payload, completionProviderDiagnosticReason
	case input.Provider == "opencode" && payload.Success && payload.NativeSession == nil || payload.NativeSession != nil && payload.NativeSession.ValidateCompletion(input) != nil:
		return payload, completionProvenanceReason
	}
	// Preserve a settled native interruption before the owner projection drops diagnostic metadata.
	// Only the owner can attribute it to a particular stop receipt. Never infer it from error text.
	// Сохраняем подтверждённое прерывание до удаления диагностики из команды владельцу.
	// Только владелец может связать его с квитанцией остановки. Текст ошибки не анализируем.
	if d := payload.ProviderDiagnostic; d != nil && !payload.Success && payload.SafeErrorCode == "PROVIDER_UNAVAILABLE" &&
		d.Kind == "REQUEST_FAILURE" && d.Stage == "TERMINAL_WAIT" && d.Class == "PROVIDER" && d.Detail == "INTERRUPTED" {
		payload.SafeErrorCode, payload.ResultSummary = "RUNTIME_UNAVAILABLE", "i18n:RUNTIME_INTERRUPTED"
	}
	return payload, ""
}

// completionManifest pins ordered file metadata and usage to the controller's trusted
// lease, fence, generation and stable key. The runner cannot set these authority fields.
// completionManifest закрепляет порядок файлов, их метаданные и расход за проверенной
// арендой, ограждением, поколением и ключом контроллера. Исполнитель их не назначает.
func completionManifest(input runtimecontract.RunnerInput, payload runtimecontract.RunnerCompletionRequest) *cp.CompleteExecutionManifest {
	files := make([]*cp.CompletedArtifactInput, 0, len(payload.Artifacts))
	for _, artifact := range payload.Artifacts {
		files = append(files, &cp.CompletedArtifactInput{
			FolderPath: artifact.FolderPath, FileName: artifact.FileName, MediaType: artifact.MediaType,
			SizeBytes: artifact.SizeBytes, Sha256: artifact.SHA256,
		})
	}
	usage := payload.Usage
	manifest := &cp.CompleteExecutionManifest{
		Mutation: &cp.MutationContext{IdempotencyKey: stableKey(input.LeaseRef, "complete")},
		LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration,
		Success: payload.Success, ResultSummary: payload.ResultSummary, SafeErrorCode: payload.SafeErrorCode,
		Artifacts: files, NativeSession: nativeCompletionProto(payload.NativeSession),
		Usage: &cp.TokenUsage{
			Completeness: cp.UsageCompleteness(usage.Completeness), TotalTokens: usage.TotalTokens,
			InputTokens: usage.InputTokens, CachedInputTokens: usage.CachedInputTokens,
			CacheWriteInputTokens: usage.CacheWriteInputTokens, OutputTokens: usage.OutputTokens,
			ReasoningOutputTokens: usage.ReasoningOutputTokens, ModelContextWindow: usage.ModelContextWindow,
		},
	}
	if !manifest.Success {
		manifest.FailurePhase, manifest.EffectState, manifest.RetryDisposition = "UNKNOWN", "UNKNOWN", "REVIEW_REQUIRED"
	}
	return manifest
}

// forwardCompletion keeps at most one outgoing chunk at a time and preserves owner send
// errors separately from local length, digest, commit and EOF validation failures.
// forwardCompletion отправляет по одной части и отделяет ошибку передачи владельцу
// от отказа при локальной проверке длины, хеша, признака завершения и конца запроса.
func forwardCompletion(body io.Reader, files []runtimecontract.RunnerArtifact, stream cp.RuntimeWorkService_CompleteExecutionClient) error {
	var sendErr error
	err := runtimecontract.ForwardCompletionStream(body, files, func(index int, offset int64, data []byte) error {
		chunk := &cp.CompletionChunk{Index: uint32(index), Offset: offset, Data: data}
		sendErr = stream.Send(&cp.CompleteExecutionRequest{Part: &cp.CompleteExecutionRequest_Chunk{Chunk: chunk}})
		return sendErr
	})
	if sendErr != nil {
		return sendErr
	}
	if err != nil {
		return errCompletionBody
	}
	return nil
}

// SendFailureCompletion delivers one controller failure with no artifact body.
// The caller owns retry and deadline policy. Each attempt opens a new authorized stream.
// SendFailureCompletion доставляет одну ошибку контроллера без файлов. Срок и повторы
// назначает вызывающий код. Каждая попытка открывает новый авторизованный поток.
func SendFailureCompletion(ctx context.Context, client cp.RuntimeWorkServiceClient, manifest *cp.CompleteExecutionManifest) error {
	if manifest == nil || manifest.Success || len(manifest.Artifacts) != 0 {
		return status.Error(codes.InvalidArgument, "invalid runtime failure completion")
	}
	return sendCompletion(ctx, client, manifest, nil)
}

// sendCompletion sends a single manifest and commits only after the entire optional
// body has been verified. A premature Send EOF requires reading the owner status,
// but even a successful early response cannot acknowledge an incomplete transmission.
// sendCompletion передаёт один манифест и запрашивает фиксацию после полной проверки
// тела при его наличии. При раннем EOF отправки считывает статус владельца. Даже
// успешный ранний ответ не подтверждает незавершённую передачу.
func sendCompletion(ctx context.Context, client cp.RuntimeWorkServiceClient, manifest *cp.CompleteExecutionManifest, forward func(cp.RuntimeWorkService_CompleteExecutionClient) error) error {
	attempt, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := client.CompleteExecution(attempt)
	if err != nil {
		return err
	}
	err = stream.Send(&cp.CompleteExecutionRequest{Part: &cp.CompleteExecutionRequest_Manifest{Manifest: manifest}})
	if err == nil && forward != nil {
		err = forward(stream)
	}
	if err == nil {
		if attempt.Err() != nil {
			return status.FromContextError(attempt.Err()).Err()
		}
		err = stream.Send(&cp.CompleteExecutionRequest{Part: &cp.CompleteExecutionRequest_Commit{Commit: true}})
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	response, receiveErr := stream.CloseAndRecv()
	if receiveErr != nil {
		return receiveErr
	}
	if err != nil || response.GetRun() == nil || response.GetGraph() == nil {
		return status.Error(codes.Unavailable, "runtime completion acknowledgment missing")
	}
	return nil
}
