package app

import (
	"bytes"
	"io"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// readTestCompletion verifies the complete wire format and materializes only small test fixtures.
// readTestCompletion проверяет весь поток и сохраняет в памяти только маленькие тестовые файлы.
func readTestCompletion(r io.Reader, request *runtimecontract.RunnerCompletionRequest) error {
	payload, err := runtimecontract.ReadCompletionManifest(r)
	if err != nil {
		return err
	}
	files := make([]bytes.Buffer, len(payload.Artifacts))
	remaining := 1 << 20
	err = runtimecontract.ForwardCompletionStream(r, payload.Artifacts, func(index int, offset int64, data []byte) error {
		remaining -= len(data)
		if remaining < 0 || offset != int64(files[index].Len()) {
			return io.ErrUnexpectedEOF
		}
		_, err := files[index].Write(data)
		return err
	})
	if err != nil {
		return err
	}
	for i := range files {
		payload.Artifacts[i].Open = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(files[i].Bytes())), nil }
	}
	*request = payload
	return nil
}

// testArtifactBytes opens only the requested fixture and enforces a small independent read limit.
// testArtifactBytes открывает выбранный тестовый файл и ограничивает размер чтения отдельно.
func testArtifactBytes(t *testing.T, file runtimecontract.RunnerArtifact) []byte {
	t.Helper()
	stream, err := file.Open()
	if err != nil {
		t.Error(err)
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(stream, (16<<20)+1))
	if stream.Close() != nil || err != nil || int64(len(body)) != file.SizeBytes || len(body) > 16<<20 {
		t.Error("artifact read failed")
		return nil
	}
	return body
}
