package callback

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// completionExchange intercepts a single callback without opening a network connection.
// completionExchange перехватывает вызов без сетевого соединения.
type completionExchange func(*http.Request) (*http.Response, error)

// RoundTrip delegates request handling to an isolated in-process fixture.
// RoundTrip передаёт запрос локальной тестовой функции.
func (exchange completionExchange) RoundTrip(req *http.Request) (*http.Response, error) {
	return exchange(req)
}

// TestCompletionStreamRetriesLargeFile checks framing, exact identity and a fresh reader on replay.
// An early success response cannot turn an incomplete body into a receipt.
// TestCompletionStreamRetriesLargeFile проверяет кадры, привязку и новое открытие при повторе.
// Ранний успешный ответ не подтверждает неполный поток.
func TestCompletionStreamRetriesLargeFile(t *testing.T) {
	const size = 17<<20 + 7
	file, err := os.CreateTemp(t.TempDir(), "large")
	if err != nil {
		t.Fatal(err)
	}
	if file.Truncate(size) != nil {
		t.Fatal("truncate fixture")
	}
	digest := sha256.New()
	if n, err := io.Copy(digest, file); err != nil || n != size || file.Close() != nil {
		t.Fatal("fixture hash")
	}
	for _, mode := range []string{"retry", "early", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			input := validWarmTurnFixture()
			seconds := int64(7)
			if mode == "retry" {
				input.EnvironmentPolicy.Resources.ResultTransferSeconds = &seconds
			}
			var firstDeadline time.Time
			var opened, closed atomic.Int32
			payload := runtimecontract.RunnerCompletionRequest{RuntimeRevisionDigest: input.RuntimeRevisionDigest, Attempt: input.Attempt, Success: true, ResultSummary: "done", Artifacts: []runtimecontract.RunnerArtifact{{
				FileName: "out.bin", MediaType: "application/octet-stream", SizeBytes: size, SHA256: hex.EncodeToString(digest.Sum(nil)), Open: func() (io.ReadCloser, error) {
					source, err := os.Open(file.Name())
					if err != nil {
						return nil, err
					}
					opened.Add(1)
					return &trackedCompletionFile{source, &closed}, nil
				},
			}}}
			var attempts int
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			transport := completionExchange(func(req *http.Request) (*http.Response, error) {
				attempts++
				deadline, ok := req.Context().Deadline()
				if !ok {
					t.Fatal("transfer has no deadline")
				}
				if mode == "retry" {
					if attempts == 1 {
						firstDeadline = deadline
					}
					if !firstDeadline.Equal(deadline) || time.Until(deadline) > 7*time.Second || time.Until(deadline) <= 0 {
						t.Fatal("retry renewed the transfer budget")
					}
				} else if time.Until(deadline) > runtimecontract.CompletionStreamTimeout || time.Until(deadline) < time.Minute {
					t.Fatal("default attempt budget changed")
				}
				defer req.Body.Close()
				if req.Header.Get("Content-Type") != runtimecontract.CompletionMediaType || req.Header.Get("Authorization") != "Bearer ticket" || req.Header.Get("X-Kodex-Callback-Method") != "complete" || req.Header.Get("X-Kodex-Runtime-Revision-Digest") != input.RuntimeRevisionDigest {
					t.Error("wrong callback binding")
				}
				manifest, err := runtimecontract.ReadCompletionManifest(req.Body)
				if err != nil || manifest.Validate() != nil || len(manifest.Artifacts) != 1 || manifest.Artifacts[0].FileName != "out.bin" {
					t.Fatal("missing manifest")
				}
				status := http.StatusNoContent
				if mode == "retry" {
					var total int64
					err = runtimecontract.ForwardCompletionStream(req.Body, manifest.Artifacts, func(index int, offset int64, data []byte) error {
						if index != 0 || offset != total || len(data) > 64<<10 {
							return io.ErrUnexpectedEOF
						}
						total += int64(len(data))
						return nil
					})
					if err != nil || total != size {
						t.Fatal("incomplete body", err)
					}
					if attempts == 1 {
						payload.Artifacts[0].FileName = "new.bin"
						status = http.StatusServiceUnavailable
					}
				} else {
					if _, err = io.CopyN(io.Discard, req.Body, 128); err != nil {
						t.Fatal(err)
					}
					if mode == "cancel" {
						cancel()
						return nil, context.Canceled
					}
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			client := &Client{base: &url.URL{Scheme: "https", Host: "fixture.invalid"}, token: "ticket", http: &http.Client{Transport: transport}, retryDelays: []time.Duration{time.Millisecond}}
			err := client.Complete(ctx, input, payload)
			if mode == "retry" && (err != nil || attempts != 2) || mode != "retry" && (err == nil || attempts != 1) || int(opened.Load()) != attempts || closed.Load() != opened.Load() {
				t.Fatal("incorrect completion or producer not joined", attempts, opened.Load(), closed.Load(), err)
			}
		})
	}
}

// trackedCompletionFile counts completed closes so the test observes any producer left running.
// trackedCompletionFile считает закрытия для проверки завершения отправителя.
type trackedCompletionFile struct {
	*os.File
	closed *atomic.Int32
}

// Close records the result only after closing the underlying descriptor.
// Close отмечает завершение после закрытия исходного дескриптора.
func (file *trackedCompletionFile) Close() error {
	err := file.File.Close()
	file.closed.Add(1)
	return err
}
