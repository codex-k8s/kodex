package grpc

import (
	"bytes"
	"context"
	"io"
	"slices"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repository "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/observability/artifactread"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// downloadProbeReader simulates revocation and elapsed time inside a storage read, independently
// of the authenticated stream and without sleeps. Close records resource release on every outcome.
// downloadProbeReader имитирует отзыв и затраченное время во время чтения хранилища независимо
// от проверенного потока и без ожиданий. Close отмечает освобождение ресурса при каждом исходе.
type downloadProbeReader struct {
	io.Reader
	afterRead func()
	closed    bool
}

// Read advances the synthetic policy boundary only after the underlying reader returns data.
// Read меняет условия допуска только после получения очередной части от исходного потока.
func (r *downloadProbeReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.afterRead()
	}
	return n, err
}

// Close marks that the sender stopped consuming the source even on early rejection.
// Close отмечает завершение чтения источника и при досрочном отказе.
func (r *downloadProbeReader) Close() error {
	r.closed = true
	return nil
}

// TestArtifactDownloadChecksBeforeDisclosure exercises both byte and time limits and distinguishes
// a rejected final chunk from an error reported after the declared body was already transferred.
// TestArtifactDownloadChecksBeforeDisclosure проверяет границы по байтам и времени и отличает
// отказ перед последней частью от ошибки после передачи всего объявленного содержимого.
func TestArtifactDownloadChecksBeforeDisclosure(t *testing.T) {
	const chunk = 64 << 10
	for _, tc := range []struct {
		name           string
		size           int
		revokeAt       int
		pauseAt        int
		expectedChecks []int
		sent           int
		code           codes.Code
	}{
		{"metadata", chunk, 0, -1, []int{0}, 0, codes.NotFound},
		{"first read", 2 * chunk, 1, -1, []int{0, 1}, 0, codes.NotFound},
		{"last read", 2*chunk + 1, 3, -1, []int{0, 1, 3}, 2 * chunk, codes.NotFound},
		{"one second", 3 * chunk, 2, 2, []int{0, 1, 2}, chunk, codes.NotFound},
		{"four MiB", 67 * chunk, 2, -1, []int{0, 1, 65}, 4 << 20, codes.NotFound},
		{"fast transfer", 67 * chunk, -1, -1, []int{0, 1, 65, 67}, 67 * chunk, codes.OK},
		{"slow transfer", 4 * chunk, -1, 2, []int{0, 1, 2, 4}, 4 * chunk, codes.OK},
		{"single chunk", 1, -1, -1, []int{0, 1}, 1, codes.OK},
		{"empty", 0, -1, -1, []int{0}, 0, codes.OK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads, metadata, sent := 0, 0, 0
			var checks []int
			now := time.Unix(1, 0)
			reader := &downloadProbeReader{Reader: bytes.NewReader(make([]byte, tc.size)), afterRead: func() {
				reads++
				if reads == tc.pauseAt {
					now = now.Add(time.Second)
				}
			}}
			download := repository.ArtifactDownload{
				Artifact: entity.Artifact{FileName: "fixture.txt", SizeBytes: int64(tc.size)},
				Reader:   reader,
				CheckAccess: func(context.Context) error {
					checks = append(checks, reads)
					if tc.revokeAt >= 0 && reads >= tc.revokeAt {
						return errs.ErrNotFound
					}
					return nil
				},
			}
			err := sendArtifactDownload(t.Context(), download, func(frame *cp.DownloadArtifactResponse) error {
				if frame.GetFileName() != "" {
					metadata++
				}
				sent += len(frame.GetData())
				return nil
			}, func() time.Time { return now })
			if !reader.closed || status.Code(err) != tc.code || !slices.Equal(checks, tc.expectedChecks) || sent != tc.sent ||
				metadata > 1 || (metadata == 0) != (tc.revokeAt == 0) {
				t.Fatalf("closed=%t code=%v checks=%v metadata=%d bytes=%d", reader.closed, status.Code(err), checks, metadata, sent)
			}
		})
	}
}

// TestArtifactDownloadRequiresAdmission refuses even metadata when a caller passed a raw grant
// without the server-side predicate, as used by distinct execution-materialization paths.
// TestArtifactDownloadRequiresAdmission запрещает даже метаданные при отсутствии серверной
// проверки, например если передан дескриптор из отдельного пути материализации исполнения.
func TestArtifactDownloadRequiresAdmission(t *testing.T) {
	reader := &downloadProbeReader{}
	err := sendArtifactDownload(t.Context(), repository.ArtifactDownload{Reader: reader}, func(*cp.DownloadArtifactResponse) error {
		t.Fatal("metadata disclosed without admission")
		return nil
	}, time.Now)
	if !reader.closed || status.Code(err) != codes.PermissionDenied {
		t.Fatalf("closed=%t code=%v", reader.closed, status.Code(err))
	}
}

// TestArtifactDownloadAccessRecheckStage distinguishes a failure before metadata from a truncated
// response after metadata, without changing the public status or sending any denied bytes.
// TestArtifactDownloadAccessRecheckStage различает ошибку до отправки метаданных и обрыв после них.
// Публичный статус сохраняется, запрещённые байты не передаются.
func TestArtifactDownloadAccessRecheckStage(t *testing.T) {
	for failAt, expected := range []string{artifactread.StageRecheckMetadata, artifactread.StageRecheckContent} {
		checks, sent := 0, 0
		reader := &downloadProbeReader{Reader: bytes.NewReader([]byte{1}), afterRead: func() {}}
		download := repository.ArtifactDownload{
			Artifact: entity.Artifact{FileName: "fixture.txt", SizeBytes: 1}, Reader: reader,
			CheckAccess: func(context.Context) error {
				checks++
				if checks <= failAt {
					return nil
				}
				diagnostic := artifactread.NewDiagnostic(artifactread.StageRecheckContent, artifactread.ClassPostgres, "53300")
				return artifactread.WithAttempt(artifactread.WithFailure(errs.ErrUnavailable, diagnostic), 1, false)
			},
		}
		err := sendArtifactDownload(t.Context(), download, func(frame *cp.DownloadArtifactResponse) error {
			sent++
			if len(frame.GetData()) != 0 {
				t.Fatal("bytes sent after recheck failure")
			}
			return nil
		}, time.Now)
		d, ok := artifactread.From(err)
		if !ok || d.Stage != expected || d.Class != artifactread.ClassPostgres || d.SQLState != "53300" || d.Attempt != 1 || d.RetryExhausted ||
			!reader.closed || checks != failAt+1 || sent != failAt || status.Convert(err).String() != status.Convert(transportError(errs.ErrUnavailable)).String() {
			t.Fatal("stream recheck changed public status, retry count, disclosure or diagnostic")
		}
	}
}
