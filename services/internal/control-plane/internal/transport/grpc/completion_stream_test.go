package grpc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestCompletionReader verifies a large file and rejects changes, gaps, duplicate commits and loss of admission.
// TestCompletionReader проверяет большой файл и отказ при подмене, пропуске, повторе подтверждения и отзыве.
func TestCompletionReader(t *testing.T) {
	const length = (17 << 20) + 5
	chunk := bytes.Repeat([]byte{25}, runtimecontract.CompletionChunkBytes)
	sum := sha256.New()
	for pos := 0; pos < length; pos += len(chunk) {
		sum.Write(chunk[:min(len(chunk), length-pos)])
	}
	file := runtimecontract.RunnerArtifact{SizeBytes: length, SHA256: hex.EncodeToString(sum.Sum(nil))}
	for _, scenario := range []string{"ok", "offset", "index", "empty", "short", "hash", "extra", "missing", "false", "revoked", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			offset := 0
			reader := &completionReader{files: []runtimecontract.RunnerArtifact{file}}
			reader.recv = func() (*cp.CompleteExecutionRequest, error) {
				if offset >= length {
					if scenario == "cancelled" {
						return nil, status.Error(codes.Canceled, "cancelled")
					}
					if scenario == "missing" || offset > length && scenario != "extra" {
						return nil, io.EOF
					}
					offset++
					return &cp.CompleteExecutionRequest{Part: &cp.CompleteExecutionRequest_Commit{Commit: scenario != "false"}}, nil
				}
				part := &cp.CompletionChunk{Offset: int64(offset), Data: chunk[:min(len(chunk), length-offset)]}
				if offset != 0 {
					switch scenario {
					case "offset":
						part.Offset--
					case "index":
						part.Index++
					case "empty":
						part.Data = nil
					case "short":
						part.Data = part.Data[:len(part.Data)-1]
					case "hash":
						part.Data = bytes.Clone(part.Data)
						part.Data[0]++
					case "revoked":
						return nil, status.Error(codes.PermissionDenied, "revoked")
					}
				}
				offset += len(part.Data)
				return &cp.CompleteExecutionRequest{Part: &cp.CompleteExecutionRequest_Chunk{Chunk: part}}, nil
			}
			err := reader.WriteArtifact(0, io.Discard)
			if err == nil {
				err = reader.Finish()
			}
			if (err == nil) != (scenario == "ok") || reader.finished != (err == nil) {
				t.Fatal("incorrect completion", err)
			}
			if scenario == "revoked" && status.Code(reader.failure) != codes.PermissionDenied {
				t.Fatal("revocation lost")
			}
			if scenario == "ok" && reader.Finish() == nil {
				t.Fatal("repeated finish accepted")
			}
		})
	}
}
