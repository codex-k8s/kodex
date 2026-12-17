package runtimecontract

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"testing"
)

// streamFixture opens the same immutable bytes independently on each delivery attempt.
// streamFixture открывает те же неизменяемые байты при каждой попытке доставки.
func streamFixture(data []byte) RunnerCompletionRequest {
	return RunnerCompletionRequest{Success: true, ResultSummary: "done", Attempt: 1, RuntimeRevisionDigest: sha256Sum(nil), Artifacts: []RunnerArtifact{{FolderPath: "папка/данные", FileName: "file.bin", MediaType: "application/octet-stream", SizeBytes: int64(len(data)), SHA256: sha256Sum(data), Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }}}}
}

// TestCompletionStreamRoundTrip proves bounded frames, hash equality and reopening after lost delivery.
// TestCompletionStreamRoundTrip проверяет ограниченные кадры, равенство хешей и повтор после потери доставки.
func TestCompletionStreamRoundTrip(t *testing.T) {
	data := bytes.Repeat([]byte{74}, (17<<20)+7)
	request := streamFixture(data)
	for attempt := 0; attempt < 2; attempt++ {
		r, w := io.Pipe()
		done := make(chan error, 1)
		go func() { err := WriteCompletionStream(w, request); w.CloseWithError(err); done <- err }()
		defer r.Close()
		meta, err := ReadCompletionManifest(r)
		if err != nil || meta.Validate() != nil || meta.Artifacts[0].Open != nil {
			t.Fatal("invalid header", err)
		}
		sum := sha256.New()
		var total int64
		err = ForwardCompletionStream(r, meta.Artifacts, func(i int, offset int64, chunk []byte) error {
			if i != 0 || offset != total || len(chunk) > CompletionChunkBytes {
				return errCompletionStream
			}
			if attempt == 0 && offset > 16<<20 {
				return io.ErrClosedPipe
			}
			total += int64(len(chunk))
			sum.Write(chunk)
			return nil
		})
		r.Close()
		writeErr := <-done
		if attempt == 0 {
			if !errors.Is(err, io.ErrClosedPipe) || writeErr == nil {
				t.Fatal("interrupted upload accepted")
			}
			continue
		}
		if err != nil || writeErr != nil || total != int64(len(data)) || hex.EncodeToString(sum.Sum(nil)) != request.Artifacts[0].SHA256 {
			t.Fatal("retry failed", err, writeErr)
		}
	}
}

// TestCompletionStreamRejectsChanges exercises ordering, exact hashes, source replacement and final EOF.
// TestCompletionStreamRejectsChanges проверяет порядок, точные хеши, замену источника и конечный EOF.
func TestCompletionStreamRejectsChanges(t *testing.T) {
	data := bytes.Repeat([]byte("X"), CompletionChunkBytes+3)
	request := streamFixture(data)
	var wire bytes.Buffer
	if err := WriteCompletionStream(&wire, request); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCompletionManifest(&wire); err != nil {
		t.Fatal(err)
	}
	raw := wire.Bytes()
	check := func(body []byte) {
		t.Helper()
		err := ForwardCompletionStream(bytes.NewReader(body), request.Artifacts, func(int, int64, []byte) error { return nil })
		if err == nil {
			t.Fatal("corrupt transfer accepted")
		}
	}
	for _, pos := range []int{0, 6, 14, 16, 16 + CompletionChunkBytes + 11, len(raw) - 1} {
		altered := bytes.Clone(raw)
		altered[pos] ^= 1
		check(altered)
	}
	check(raw[:len(raw)-1])
	check(append(bytes.Clone(raw), 0))
	for _, changed := range [][]byte{data[:2], append(bytes.Clone(data), 1), bytes.Repeat([]byte("Y"), len(data))} {
		request.Artifacts[0].Open = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(changed)), nil }
		if WriteCompletionStream(io.Discard, request) == nil {
			t.Fatal("mutable source accepted")
		}
	}
}
