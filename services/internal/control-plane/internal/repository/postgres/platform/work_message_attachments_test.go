package platform

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
)

// TestWorkMessageBinaryRevision exercises exact version reads after a newer upload. A mismatched
// digest, a stale storage tag or a text descriptor for binary bytes rejects the whole delivery.
// TestWorkMessageBinaryRevision проверяет чтение точной ревизии после следующей загрузки.
// Подмена хеша, устаревшая метка хранилища или текстовый тип для двоичных данных отклоняют досылку.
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
	files, reason, err := repository.materializeWorkMessageAttachments(t.Context(), []workMessageAttachmentFile{input})
	if err != nil || reason != "" || len(files) != 1 || !bytes.Equal(files[0].Content, old) || files[0].SHA256 != input.SHA256 {
		t.Fatalf("pinned document delivery failed: %s %v", reason, err)
	}
	for _, mutate := range []func(*workMessageAttachmentFile){
		func(file *workMessageAttachmentFile) { file.SHA256 = strings.Repeat("0", 64) },
		func(file *workMessageAttachmentFile) { file.etag = "stale" },
		func(file *workMessageAttachmentFile) { file.SizeBytes++ },
	} {
		invalid := input
		mutate(&invalid)
		if out, _, err := repository.materializeWorkMessageAttachments(t.Context(), []workMessageAttachmentFile{input, invalid}); !errors.Is(err, errs.ErrUnavailable) || len(out) != 0 {
			t.Fatal("inconsistent storage metadata exposed a partial delivery")
		}
	}
	text := input
	text.Name, text.MediaType = "акт.txt", "text/plain"
	if out, reason, err := repository.materializeWorkMessageAttachments(t.Context(), []workMessageAttachmentFile{input, text}); err != nil || len(out) != 0 || reason != workMessageAttachmentFormatUnsupported {
		t.Fatal("binary document was admitted as text")
	}
}
