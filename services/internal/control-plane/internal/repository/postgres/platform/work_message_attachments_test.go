package platform

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
)

// TestWorkMessageBinaryRevision exercises exact version reads after a newer upload. A mismatched
// digest, a stale storage tag or an incorrect size rejects the stream.
// TestWorkMessageBinaryRevision проверяет чтение точной ревизии после следующей загрузки.
// Подмена хеша, устаревшая метка хранилища или неверный размер исключают выдачу потока.
func TestWorkMessageBinaryRevision(t *testing.T) {
	t.Parallel()
	store := objectstoragetest.NewVersioned()
	repository := &Repository{objects: store}
	old := []byte("%PDF-1.6\n\x00\xdd\xff\n%%EOF")
	sum := sha256.Sum256(old)
	const key = "test/input"
	first, err := store.Put(t.Context(), objectstorage.PutInput{
		Key: key, MediaType: "application/pdf", SizeBytes: int64(len(old)), Body: bytes.NewReader(old), Digest: "sha256:" + hex.EncodeToString(sum[:]),
	})
	if err != nil {
		t.Fatal(err)
	}
	next := []byte("different version")
	digest := sha256.Sum256(next)
	if _, err := store.Put(t.Context(), objectstorage.PutInput{
		Key: key, MediaType: "text/plain", SizeBytes: int64(len(next)), Body: bytes.NewReader(next), Digest: "sha256:" + hex.EncodeToString(digest[:]),
	}); err != nil {
		t.Fatal(err)
	}
	input := workMessageAttachmentFile{
		SessionDeliveryAttachment: runtimecontract.SessionDeliveryAttachment{
			Ref: "art_doc", Name: "акт.pdf", MediaType: "application/pdf", SHA256: hex.EncodeToString(sum[:]), SizeBytes: int64(len(old)),
		}, key: key, version: first.VersionID, etag: first.ETag,
	}
	download, err := repository.openDeliveryFile(t.Context(), input)
	if err != nil {
		t.Fatal("open pinned original", err)
	}
	body, err := io.ReadAll(download.Reader)
	if closeErr := download.Reader.Close(); err != nil || closeErr != nil || !bytes.Equal(body, old) || download.Artifact.Digest != "sha256:"+input.SHA256 {
		t.Fatal("streamed wrong file version")
	}
	for _, mutate := range []func(*workMessageAttachmentFile){
		func(file *workMessageAttachmentFile) { file.SHA256 = strings.Repeat("0", 64) },
		func(file *workMessageAttachmentFile) { file.etag = "stale" },
		func(file *workMessageAttachmentFile) { file.SizeBytes++ },
	} {
		invalid := input
		mutate(&invalid)
		if out, err := repository.openDeliveryFile(t.Context(), invalid); !errors.Is(err, errs.ErrUnavailable) || out.Reader != nil {
			t.Fatal("inconsistent storage metadata exposed a stream")
		}
	}
}
