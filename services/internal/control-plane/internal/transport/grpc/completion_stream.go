package grpc

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// CompleteExecution resolves the service principal after the initial frame. Only the owner can
// consume files and authorize publication. A successful response requires a verified half-close.
// CompleteExecution получает проверенного субъекта после первого кадра. Только владелец принимает
// файлы и разрешает публикацию. Успешный ответ требует проверенного конца потока клиента.
func (server *Server) CompleteExecution(stream cp.RuntimeWorkService_CompleteExecutionServer) error {
	deadline, ok := stream.Context().Deadline()
	if remaining := time.Until(deadline); !ok || remaining <= 0 || remaining > runtimecontract.CompletionStreamTimeout {
		return status.Error(codes.InvalidArgument, "bounded completion deadline required")
	}
	select {
	case server.completionSlots <- struct{}{}:
		defer func() { <-server.completionSlots }()
	default:
		return status.Error(codes.ResourceExhausted, "completion capacity exhausted")
	}
	first, err := stream.Recv()
	if err != nil {
		if err == io.EOF {
			return transportError(errs.ErrInvalid)
		}
		return err
	}
	request := first.GetManifest()
	if request == nil || strings.TrimSpace(request.GetMutation().GetIdempotencyKey()) == "" || len(request.GetArtifacts()) > runtimecontract.MaximumCompletionFiles {
		return transportError(errs.ErrInvalid)
	}
	native, err := nativeCompletionFromProto(request.GetNativeSession())
	if err != nil {
		return transportError(errs.ErrInvalid)
	}
	files := make([]runtimecontract.RunnerArtifact, len(request.GetArtifacts()))
	payload := command.CompleteExecutionInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(), Success: request.GetSuccess(), ResultSummary: request.GetResultSummary(), SafeErrorCode: request.GetSafeErrorCode(), Usage: usageFromProto(request.GetUsage()), NativeSession: native, FailurePhase: request.GetFailurePhase(), EffectState: request.GetEffectState(), RetryDisposition: request.GetRetryDisposition()}
	for i, item := range request.GetArtifacts() {
		files[i] = runtimecontract.RunnerArtifact{FolderPath: item.GetFolderPath(), FileName: item.GetFileName(), MediaType: item.GetMediaType(), SizeBytes: item.GetSizeBytes(), SHA256: item.GetSha256()}
		payload.Artifacts = append(payload.Artifacts, command.CompletedArtifact{FolderPath: item.GetFolderPath(), FileName: item.GetFileName(), MediaType: item.GetMediaType(), SizeBytes: item.GetSizeBytes(), SHA256: item.GetSha256()})
	}
	if runtimecontract.ValidateCompletionFiles(files) != nil || runtimecontract.ValidateResultTree(files, payload.Success, payload.ResultSummary) != nil {
		return transportError(errs.ErrInvalid)
	}
	body := &completionReader{files: files, recv: stream.Recv}
	payload.Stream = body
	result, err := execute(stream.Context(), server.service, cp.RuntimeWorkService_CompleteExecution_FullMethodName, command.CompleteExecution, request.GetMutation(), payload)
	if body.failure != nil {
		return body.failure
	}
	if err != nil {
		return err
	}
	if !body.finished || result.Run == nil || result.Graph == nil {
		return transportError(errs.ErrUnavailable)
	}
	return stream.SendAndClose(&cp.CompleteExecutionResponse{Run: castRun(*result.Run), Graph: castGraph(*result.Graph)})
}

// completionReader advances only after the owner has received and verified one entire file.
// completionReader переходит к следующему файлу лишь после приёма и сверки предыдущего.
type completionReader struct {
	files    []runtimecontract.RunnerArtifact
	recv     func() (*cp.CompleteExecutionRequest, error)
	next     int
	finished bool
	failure  error
}

// receive preserves admission and network failures for transport mapping after owner cleanup.
// receive сохраняет ошибки авторизации и сети до завершения очистки у владельца.
func (r *completionReader) receive() (*cp.CompleteExecutionRequest, error) {
	frame, err := r.recv()
	if err == io.EOF {
		return nil, errs.ErrInvalid
	}
	if err != nil {
		r.failure = err
		return nil, errs.ErrUnavailable
	}
	return frame, nil
}

// WriteArtifact checks position, length and SHA-256 without retaining the file in memory.
// WriteArtifact сверяет позицию, длину и SHA-256 без накопления файла в памяти.
func (r *completionReader) WriteArtifact(index int, dst io.Writer) error {
	if index != r.next || index >= len(r.files) || r.finished || r.failure != nil {
		return errs.ErrInvalid
	}
	file := r.files[index]
	sum := sha256.New()
	for offset := int64(0); offset < file.SizeBytes; {
		frame, err := r.receive()
		if err != nil {
			return err
		}
		chunk := frame.GetChunk()
		data := chunk.GetData()
		if chunk == nil || chunk.GetIndex() != uint32(index) || chunk.GetOffset() != offset || int64(len(data)) != min(file.SizeBytes-offset, runtimecontract.CompletionChunkBytes) {
			return errs.ErrInvalid
		}
		if n, err := dst.Write(data); err != nil || n != len(data) {
			return errs.ErrUnavailable
		}
		sum.Write(data)
		offset += int64(len(data))
	}
	if hex.EncodeToString(sum.Sum(nil)) != file.SHA256 {
		return errs.ErrInvalid
	}
	r.next++
	return nil
}

// Finish refuses a missing or duplicate commit, trailing data and non-EOF termination.
// Finish отклоняет пропуск или повтор подтверждения, лишние части и ошибку вместо EOF.
func (r *completionReader) Finish() error {
	if r.finished || r.failure != nil || r.next != len(r.files) {
		return errs.ErrInvalid
	}
	frame, err := r.receive()
	if err != nil {
		return err
	}
	if !frame.GetCommit() {
		return errs.ErrInvalid
	}
	if _, err = r.recv(); err != io.EOF {
		if err != nil {
			r.failure = err
			return errs.ErrUnavailable
		}
		return errs.ErrInvalid
	}
	r.finished = true
	return nil
}
