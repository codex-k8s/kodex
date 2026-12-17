package callback

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
)

// completionArtifact binds synthetic bytes to a repeatable, read-only source for the runner encoder.
// completionArtifact связывает тестовые байты с повторно открываемым источником для кодировщика исполнителя.
func completionArtifact(folder, name string, content []byte) runtimecontract.RunnerArtifact {
	digest := sha256.Sum256(content)
	return runtimecontract.RunnerArtifact{
		FolderPath: folder, FileName: name, MediaType: "application/octet-stream",
		SizeBytes: int64(len(content)), SHA256: hex.EncodeToString(digest[:]),
		Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(content)), nil },
	}
}

// invalidCompletionHeader isolates malformed or semantically invalid manifests that the
// runner encoder refuses. No synthetic commit can legitimize them.
// invalidCompletionHeader формирует только заголовок для отказов, которые не позволяет
// закодировать исполнитель. Подтверждение для неверного манифеста отсутствует.
func invalidCompletionHeader(header []byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(header))), header...)
}

// completionWire uses the shared encoder for every admissible request. Invalid metadata
// is framed separately so that the controller still has to reject it before the owner call.
// completionWire использует общий кодировщик для всех допустимых запросов. Неверные метаданные
// передаются отдельно для проверки отказа контроллера до обращения к владельцу.
func completionWire(t *testing.T, payload runtimecontract.RunnerCompletionRequest) []byte {
	t.Helper()
	if payload.Validate() != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return invalidCompletionHeader(raw)
	}
	var body bytes.Buffer
	if err := runtimecontract.WriteCompletionStream(&body, payload); err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}

// completionWithFiles supplies the exact synthetic native checkpoint required on a successful turn.
// completionWithFiles задаёт точную тестовую квитанцию истории, необходимую при успешном ходе.
func completionWithFiles(t *testing.T, input runtimecontract.RunnerInput, files ...runtimecontract.RunnerArtifact) runtimecontract.RunnerCompletionRequest {
	t.Helper()
	path, err := runtimecontract.NativeSessionExportPath("ses_synthetic", 1)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := &runtimecontract.NativeSessionCheckpoint{SessionID: "ses_synthetic", Version: runtimecontract.OpenCodeVersion, Generation: 1, RelativePath: path, SHA256: strings.Repeat("a", 64), SizeBytes: 800}
	if input.WorkspaceStorage != nil {
		checkpoint.WorkspaceRef, checkpoint.WorkspaceGeneration = input.WorkspaceStorage.WorkspaceRef, input.WorkspaceStorage.Generation
	}
	return runtimecontract.RunnerCompletionRequest{
		RuntimeRevisionDigest: input.RuntimeRevisionDigest, Attempt: input.Attempt,
		Success: true, NativeSession: checkpoint, ResultSummary: "PRIVATE_SUMMARY_SENTINEL", Artifacts: files,
	}
}

// TestCompletionStreamsBeyondInlineLimit proves that the owner receives data before
// the HTTP body is drained, with a precise manifest, contiguous offsets and one final commit.
// TestCompletionStreamsBeyondInlineLimit проверяет, что владелец получает данные до конца чтения
// HTTP, с точным манифестом, непрерывными смещениями и единственным подтверждением.
func TestCompletionStreamsBeyondInlineLimit(t *testing.T) {
	manager, _, input, _, ticket := providerCredentialRefreshRouteFixture(t)
	first := bytes.Repeat([]byte{0x5a}, (16<<20)+1)
	first[0], first[len(first)-1] = 0xff, 0x7f
	second := []byte{4, 5, 6}
	body := bytes.NewReader(completionWire(t, completionWithFiles(t, input,
		completionArtifact("Итог/a", "file.bin", first), completionArtifact("Итог/b", "file.bin", second))))
	client := &diagnosticCompletionClient{onSend: func(frame *cp.CompleteExecutionRequest) error {
		if chunk := frame.GetChunk(); chunk != nil && chunk.Index == 0 && chunk.Offset == 0 && body.Len() < 15<<20 {
			t.Fatal("controller buffered the HTTP body before sending the first chunk")
		}
		if frame.GetCommit() && body.Len() != 0 {
			t.Fatal("commit preceded complete HTTP input")
		}
		return nil
	}}
	server := &Server{manager: manager, coordinator: NewCoordinator(), control: &controlplaneclient.Client{Runtime: client}}
	request := httptest.NewRequest(http.MethodPost, "/v1/executions/"+input.LeaseRef+"/complete", body)
	request.Header.Set("Authorization", "Bearer "+ticket)
	request.Header.Set("Content-Type", runtimecontract.CompletionMediaType)
	bindTestExecutionHeaders(request, input, "complete")
	response := httptest.NewRecorder()
	server.route(response, request)
	if response.Code != http.StatusNoContent || len(client.requests) != 1 || len(client.streams) != 1 || server.completions.Load() != 0 {
		t.Fatalf("completion status=%d manifests=%d", response.Code, len(client.requests))
	}
	stream := client.streams[0]
	deadline, ok := stream.ctx.Deadline()
	if !ok || time.Until(deadline) > runtimecontract.CompletionStreamTimeout || time.Until(deadline) < time.Minute || !stream.closed || !stream.committed {
		t.Fatal("stream lost its bounded transfer deadline or receipt")
	}
	files := client.requests[0].GetArtifacts()
	if len(files) != 2 || files[0].GetFolderPath() != "Итог/a" || files[1].GetFolderPath() != "Итог/b" {
		t.Fatal("result order or folder changed")
	}
	chunks := stream.chunks
	for i, content := range [][]byte{first, second} {
		for offset := 0; offset < len(content); {
			size := min(len(content)-offset, runtimecontract.CompletionChunkBytes)
			if len(chunks) == 0 || chunks[0].Index != uint32(i) || chunks[0].Offset != int64(offset) || !bytes.Equal(chunks[0].Data, content[offset:offset+size]) {
				t.Fatalf("wrong chunk at file %d offset %d", i, offset)
			}
			chunks = chunks[1:]
			offset += size
		}
	}
	if len(chunks) != 0 {
		t.Fatal("extra result data")
	}
}

// TestCompletionStopsBeforeCommit checks early transport rejection, malformed framing,
// mid-stream revocation and cancellation. No path may acknowledge or clean up the turn.
// TestCompletionStopsBeforeCommit проверяет ранний отказ транспорта, ошибки кадров,
// отзыв прав во время передачи и отмену. Подтверждение и очистка хода запрещены.
func TestCompletionStopsBeforeCommit(t *testing.T) {
	for _, scenario := range []string{"media", "duplicate media", "encoding", "capacity", "truncated", "trailing", "digest", "offset", "revoked", "cancelled", "early conflict", "early success"} {
		t.Run(scenario, func(t *testing.T) {
			manager, kube, input, _, ticket := providerCredentialRefreshRouteFixture(t)
			payload := completionWithFiles(t, input, completionArtifact("Итог", "file.bin", []byte("PRIVATE_BYTES")))
			body := completionWire(t, payload)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var logs bytes.Buffer
			client := &diagnosticCompletionClient{}
			server := &Server{manager: manager, coordinator: NewCoordinator(), control: &controlplaneclient.Client{Runtime: client}, logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			done := server.coordinator.Register(input)
			want, streams, readStatus := http.StatusBadRequest, 1, false
			occupied := int32(0)
			switch scenario {
			case "media", "duplicate media", "encoding":
				streams = 0
			case "capacity":
				occupied = maximumConcurrentCompletions
				server.completions.Store(occupied)
				want, streams = http.StatusTooManyRequests, 0
			case "truncated":
				body = body[:len(body)-1]
			case "trailing":
				body = append(body, 0)
			case "digest":
				body[len(body)-17] ^= 1
			case "offset":
				body[4+int(binary.BigEndian.Uint32(body[:4]))+11] ^= 1
			case "revoked":
				want = http.StatusNotFound
			case "cancelled":
				want = http.StatusServiceUnavailable
			case "early conflict":
				client.err = status.Error(codes.AlreadyExists, "PRIVATE_CONFLICT")
				want, readStatus = http.StatusConflict, true
			case "early success":
				want, readStatus = http.StatusServiceUnavailable, true
			}
			client.onSend = func(frame *cp.CompleteExecutionRequest) error {
				if frame.GetChunk() == nil {
					return nil
				}
				switch scenario {
				case "revoked":
					kube.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, k8sruntime.Object, error) {
						return true, nil, errors.New("PRIVATE_REVOKED")
					})
				case "cancelled":
					cancel()
				case "early conflict", "early success":
					return io.EOF
				}
				return nil
			}
			request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/executions/"+input.LeaseRef+"/complete", bytes.NewReader(body))
			request.Header.Set("Authorization", "Bearer "+ticket)
			request.Header.Set("Content-Type", runtimecontract.CompletionMediaType)
			bindTestExecutionHeaders(request, input, "complete")
			switch scenario {
			case "media":
				request.Header.Set("Content-Type", "application/json")
			case "duplicate media":
				request.Header.Add("Content-Type", runtimecontract.CompletionMediaType)
			case "encoding":
				request.Header.Set("Content-Encoding", "gzip")
			}
			response := httptest.NewRecorder()
			server.route(response, request)
			if response.Code != want || len(client.streams) != streams || server.completions.Load() != occupied {
				t.Fatalf("status=%d streams=%d slots=%d", response.Code, len(client.streams), server.completions.Load())
			}
			for _, stream := range client.streams {
				if stream.committed || stream.closed != readStatus || stream.ctx.Err() == nil {
					t.Fatal("invalid upload reached commit, lost final status or leaked a stream")
				}
			}
			if strings.Contains(logs.String()+response.Body.String(), "PRIVATE_") {
				t.Fatal("rejection disclosed private input")
			}
			select {
			case <-done:
				t.Fatal("failed transfer acknowledged")
			default:
			}
			for _, action := range kube.Actions() {
				if action.GetVerb() == "delete" {
					t.Fatal("failed transfer cleaned up resources")
				}
			}
		})
	}
}

// stalledCompletion simulates a socket waiting for an HTTP commit during shutdown.
// The channels are local to one request and the read has a bounded test fallback.
// stalledCompletion моделирует ожидание подтверждения HTTP при остановке контроллера.
// Каналы принадлежат одному запросу. Время чтения в тесте ограничено.
type stalledCompletion struct {
	*httptest.ResponseRecorder
	cancel      context.CancelFunc
	interrupted chan struct{}
	deadline    time.Time
}

// SetReadDeadline retains the initial transfer deadline and releases the reader on cancellation.
// SetReadDeadline сохраняет исходный срок передачи и освобождает читателя при отмене.
func (socket *stalledCompletion) SetReadDeadline(deadline time.Time) error {
	if socket.deadline.IsZero() {
		socket.deadline = deadline
	} else if !deadline.After(time.Now()) {
		close(socket.interrupted)
	}
	return nil
}

// Read cancels the parent only after the manifest has reached the owner.
// Read отменяет родительский контекст только после получения манифеста владельцем.
func (socket *stalledCompletion) Read([]byte) (int, error) {
	socket.cancel()
	select {
	case <-socket.interrupted:
		return 0, context.Canceled
	case <-time.After(time.Second):
		return 0, io.ErrUnexpectedEOF
	}
}

// TestCompletionShutdownInterruptsMissingCommit models an absent terminal frame for
// a fileless failure. Cancellation must interrupt the HTTP read and release the owner stream.
// TestCompletionShutdownInterruptsMissingCommit моделирует потерю последнего кадра
// ошибки без файлов. Отмена должна прервать чтение HTTP и освободить поток владельца.
func TestCompletionShutdownInterruptsMissingCommit(t *testing.T) {
	manager, _, input, _, ticket := providerCredentialRefreshRouteFixture(t)
	client := &diagnosticCompletionClient{}
	server := &Server{manager: manager, coordinator: NewCoordinator(), control: &controlplaneclient.Client{Runtime: client}}
	payload := runtimecontract.RunnerCompletionRequest{RuntimeRevisionDigest: input.RuntimeRevisionDigest, Attempt: input.Attempt,
		SafeErrorCode: "PROVIDER_UNAVAILABLE", ResultSummary: "PRIVATE_SUMMARY_SENTINEL"}
	body := completionWire(t, payload)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	socket := &stalledCompletion{ResponseRecorder: httptest.NewRecorder(), cancel: cancel, interrupted: make(chan struct{})}
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/executions/"+input.LeaseRef+"/complete",
		io.MultiReader(bytes.NewReader(body[:len(body)-16]), socket))
	request.Header.Set("Authorization", "Bearer "+ticket)
	request.Header.Set("Content-Type", runtimecontract.CompletionMediaType)
	bindTestExecutionHeaders(request, input, "complete")
	server.route(socket, request)
	if socket.Code != http.StatusServiceUnavailable || len(client.streams) != 1 || client.streams[0].committed || client.streams[0].ctx.Err() == nil || server.completions.Load() != 0 {
		t.Fatal("shutdown acknowledged or retained the incomplete stream")
	}
	if !socket.deadline.After(time.Now().Add(time.Minute)) || time.Until(socket.deadline) > runtimecontract.CompletionStreamTimeout {
		t.Fatal("HTTP deadline missed the completion transfer budget")
	}
	select {
	case <-socket.interrupted:
	default:
		t.Fatal("shutdown did not interrupt the HTTP read")
	}
}
