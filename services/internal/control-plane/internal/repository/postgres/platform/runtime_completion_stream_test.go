package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
)

// completionFileFixture pairs synthetic file bytes with the manifest fields used by component tests.
// completionFileFixture связывает тестовые байты с полями манифеста компонентных проверок.
type completionFileFixture struct {
	FolderPath, FileName, MediaType, SHA256 string
	SizeBytes                               int64
	Content                                 []byte
}

// withCompletionFiles keeps the synthetic stream outside the immutable command intent.
// withCompletionFiles отделяет тестовый поток от неизменяемого намерения команды.
func withCompletionFiles(payload command.CompleteExecutionInput, files []completionFileFixture) command.CompleteExecutionInput {
	stream := &completionFixtureStream{}
	for _, f := range files {
		payload.Artifacts = append(payload.Artifacts, command.CompletedArtifact{FolderPath: f.FolderPath, FileName: f.FileName, MediaType: f.MediaType, SHA256: f.SHA256, SizeBytes: f.SizeBytes})
		stream.bodies = append(stream.bodies, f.Content)
	}
	payload.Stream = stream
	return payload
}

// completionFixtureStream keeps immutable synthetic content reusable across independent replay calls.
// completionFixtureStream сохраняет неизменные тестовые данные для независимых повторов запроса.
type completionFixtureStream struct {
	bodies    [][]byte
	finishErr error
}

// WriteArtifact sends at most one frame per write and preserves failures returned by the receiver.
// WriteArtifact передаёт за запись не более одного кадра и возвращает ошибку приёмника.
func (stream *completionFixtureStream) WriteArtifact(index int, dst io.Writer) error {
	if index < 0 || index >= len(stream.bodies) {
		return errs.ErrInvalid
	}
	for data := stream.bodies[index]; len(data) > 0; {
		end := min(len(data), 64<<10)
		if _, err := dst.Write(data[:end]); err != nil {
			return err
		}
		data = data[end:]
	}
	return nil
}

// Finish simulates either a complete stream or a missing commit and EOF.
// Finish имитирует подтверждение потока либо потерю завершающего кадра и EOF.
func (stream *completionFixtureStream) Finish() error { return stream.finishErr }

// completionProbeStore verifies a streamed S3 body without retaining any bytes.
// completionProbeStore проверяет поток в хранилище без накопления байтов.
type completionProbeStore struct {
	objectstorage.Store
	puts, deletes int
	latest        objectstorage.Receipt
}

// Put verifies the full body and returns the synthetic version that cleanup must target.
// Put сверяет все байты и возвращает тестовую версию, которую должна выбрать очистка.
func (store *completionProbeStore) Put(_ context.Context, in objectstorage.PutInput) (objectstorage.Receipt, error) {
	h := sha256.New()
	size, err := io.Copy(h, in.Body)
	if err != nil || size != in.SizeBytes || "sha256:"+hex.EncodeToString(h.Sum(nil)) != in.Digest {
		return objectstorage.Receipt{}, errs.ErrInvalid
	}
	store.puts++
	store.latest = objectstorage.Receipt{Key: in.Key, Digest: in.Digest, SizeBytes: size, VersionID: "fixture-version", ETag: "fixture-etag"}
	return store.latest, nil
}

// Delete records only the exact synthetic version staged by this invocation.
// Delete учитывает только точную тестовую версию, подготовленную этим вызовом.
func (store *completionProbeStore) Delete(ctx context.Context, key, version string) error {
	if key != store.latest.Key || version != store.latest.VersionID || ctx.Err() != nil {
		return errs.ErrInvalid
	}
	store.deletes++
	return nil
}

// TestCompletionStreamStaging verifies full-file hashing over 16 MiB and late failure cleanup.
// TestCompletionStreamStaging проверяет хеш всех байтов сверх 16 МиБ и очистку после поздних ошибок.
func TestCompletionStreamStaging(t *testing.T) {
	store := &completionProbeStore{}
	repo := &Repository{objects: store, artifactScanner: componentArtifactScanner{}}
	ctx := context.Background()
	current := scope{organizationRef: "org_example"}
	lease := map[string]any{"projectRef": "prj_example"}
	content := make([]byte, 16<<20+1)
	for i := range content {
		content[i] = 'a'
	}
	content[len(content)-1] = 'b'
	payload := withCompletionFiles(command.CompleteExecutionInput{Success: true, ResultSummary: "report"}, []completionFileFixture{workflowCaptureProgressArtifact("report.md", content)})
	if _, err := completionManifest(payload); err != nil {
		t.Fatal(err)
	}
	receipts, err := repo.receiveCompletion(ctx, current, lease, &payload)
	if err != nil || len(receipts) != 1 || receipts[0].SizeBytes != int64(len(content)) || payload.Artifacts[0].Prepared == nil || payload.Stream != nil {
		t.Fatalf("streamed completion not prepared: %v", err)
	}
	for _, mode := range []string{"changed", "truncated", "excess", "second", "offline", "finish", "replay", "replay-finish", "replay-changed", "empty-finish", "blocked-tail", "blocked-finish"} {
		t.Run(mode, func(t *testing.T) {
			store.puts, store.deletes = 0, 0
			file := workflowCaptureProgressArtifact("first.md", []byte("one"))
			input := withCompletionFiles(command.CompleteExecutionInput{}, []completionFileFixture{file})
			stream := input.Stream.(*completionFixtureStream)
			var expected error = errs.ErrInvalid
			want := 0
			admitted := lease
			switch mode {
			case "blocked-tail", "blocked-finish":
				want = 1
				repo.artifactScanner = &resultFolderFault{mode: "infected"}
				defer func() { repo.artifactScanner = componentArtifactScanner{} }()
				for _, name := range []string{"second.md", "last.md"} {
					input.Artifacts = append(input.Artifacts, input.Artifacts[0])
					input.Artifacts[len(input.Artifacts)-1].FileName = name
					stream.bodies = append(stream.bodies, []byte("one"))
				}
				input.Success = true
				if mode == "blocked-tail" {
					stream.bodies[2] = []byte("on")
				} else {
					stream.finishErr = io.ErrUnexpectedEOF
					expected = io.ErrUnexpectedEOF
				}
			case "changed":
				stream.bodies[0] = []byte("two")
			case "truncated":
				stream.bodies[0] = []byte("on")
			case "excess":
				stream.bodies[0] = []byte("ones")
			case "second", "offline":
				if mode == "offline" {
					repo.artifactScanner = &resultFolderFault{mode: mode}
					defer func() { repo.artifactScanner = componentArtifactScanner{} }()
					expected = errs.ErrArtifactScannerUnavailable
				}
				want = 1
				input.Artifacts = append(input.Artifacts, input.Artifacts[0])
				input.Artifacts[1].FileName = "second.md"
				stream.bodies = append(stream.bodies, []byte("two"))
			case "finish":
				want = 1
				stream.finishErr = io.ErrUnexpectedEOF
				expected = io.ErrUnexpectedEOF
			case "replay":
				admitted = nil
				expected = nil
			case "replay-finish":
				admitted = nil
				stream.finishErr = io.ErrUnexpectedEOF
				expected = io.ErrUnexpectedEOF
			case "replay-changed":
				admitted = nil
				stream.bodies[0] = []byte("two")
			case "empty-finish":
				input.Artifacts = nil
				stream.finishErr = io.ErrUnexpectedEOF
				_, err := repo.prepareCommandObjects(ctx, current, &command.Command{Kind: command.CompleteExecution, Payload: input})
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("accepted unfinished empty stream: %v", err)
				}
				return
			}
			got, err := repo.receiveCompletion(ctx, current, admitted, &input)
			if !errors.Is(err, expected) || len(got) != 0 || store.puts != want || store.deletes != want {
				t.Fatalf("unexpected stream result: err=%v objects=%d writes=%d deletes=%d", err, len(got), store.puts, store.deletes)
			}
		})
	}
}

// TestCompletionManifestLimits applies infrastructure limits independently of the workspace quota.
// TestCompletionManifestLimits проверяет границы транспорта независимо от квот рабочей области.
func TestCompletionManifestLimits(t *testing.T) {
	file := workflowCaptureProgressArtifact("first.md", []byte("one"))
	file.SizeBytes = runtimecontract.MaximumCompletionFileBytes
	second := file
	second.FileName = "second.md"
	payload := withCompletionFiles(command.CompleteExecutionInput{}, []completionFileFixture{file, second})
	if _, err := completionManifest(payload); err != nil {
		t.Fatal(err)
	}
	third := file
	third.FileName = "third.md"
	third.SizeBytes = 1
	if _, err := completionManifest(withCompletionFiles(command.CompleteExecutionInput{}, []completionFileFixture{file, second, third})); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("oversized aggregate admitted")
	}
	payload.Artifacts[0].SizeBytes++
	if _, err := completionManifest(payload); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("oversized file admitted")
	}
}
