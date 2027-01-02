package platform

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// prepareAutomationContent streams a single pinned version once before issuing a link. Only inline mode retains the bytes.
// prepareAutomationContent один раз читает закреплённую версию до выпуска ссылки. Байты остаются только для вложения.
func (r *Repository) prepareAutomationContent(ctx context.Context, obj objectstorage.Receipt, inline bool) (*string, []string, error) {
	if r.objects == nil {
		return nil, nil, errs.ErrUnavailable
	}
	if obj.SizeBytes < 0 || obj.SizeBytes > maximumAttachmentSetBytes || inline && obj.SizeBytes > 3<<19 {
		return nil, nil, errs.ErrInvalid
	}
	if _, ok := r.objects.(objectstorage.PartReader); !inline && !ok {
		return nil, nil, errs.ErrUnavailable
	}
	if obj.SizeBytes > 0 && (objectstorage.RangeRead{Object: obj, Digest: obj.Digest, Length: 1}).ValidatePart() != nil {
		return nil, nil, errs.ErrConflict
	}
	stored, err := r.objects.Get(ctx, obj.Key, obj.VersionID)
	if err != nil {
		return nil, nil, mapObjectStorageError(err)
	}
	if stored.Body == nil {
		return nil, nil, errs.ErrUnavailable
	}
	defer func() {
		if stored.Body != nil {
			_ = stored.Body.Close()
		}
	}()
	if stored.Receipt != obj {
		return nil, nil, errs.ErrConflict
	}
	hash := sha256.New()
	var payload []byte
	if inline {
		payload = make([]byte, 0, obj.SizeBytes)
		defer func() { clear(payload) }()
	}
	var parts []string
	buf := make([]byte, value.AutomationPartLimit)
	defer clear(buf)
	for remaining := obj.SizeBytes; remaining > 0; {
		block := buf[:min(int64(len(buf)), remaining)]
		if _, err = io.ReadFull(stored.Body, block); err != nil {
			return nil, nil, errs.ErrConflict
		}
		_, _ = hash.Write(block)
		if inline {
			payload = append(payload, block...)
		} else {
			sum := sha256.Sum256(block)
			parts = append(parts, "sha256:"+hex.EncodeToString(sum[:]))
		}
		remaining -= int64(len(block))
	}
	if n, e := io.ReadFull(stored.Body, buf[:1]); n != 0 || e != io.EOF || "sha256:"+hex.EncodeToString(hash.Sum(nil)) != obj.Digest {
		return nil, nil, errs.ErrConflict
	}
	err = stored.Body.Close()
	stored.Body = nil
	if err != nil {
		return nil, nil, errs.ErrUnavailable
	}
	if !inline {
		return nil, parts, nil
	}
	encoded := base64.StdEncoding.EncodeToString(payload)
	return &encoded, nil, nil
}

// readAutomationContent verifies one or two independently committed parts, including any bytes outside an unaligned request.
// readAutomationContent проверяет один или два закреплённых фрагмента, включая байты вне невыровненного диапазона.
func (r *Repository) readAutomationContent(ctx context.Context, obj objectstorage.Receipt, pin automationPin, offset int64, limit int32) ([]byte, error) {
	const size = int64(value.AutomationPartLimit)
	reader, ok := r.objects.(objectstorage.PartReader)
	if !ok {
		return nil, errs.ErrUnavailable
	}
	if offset < 0 || offset > obj.SizeBytes || obj.SizeBytes > maximumAttachmentSetBytes || limit < 1 || limit > value.AutomationPartLimit || int64(len(pin.Parts)) != (obj.SizeBytes+size-1)/size {
		return nil, errs.ErrInvalid
	}
	end := min(obj.SizeBytes, offset+int64(limit))
	if end == offset {
		actual, err := r.objects.Head(ctx, obj.Key, obj.VersionID)
		if err != nil {
			return nil, mapObjectStorageError(err)
		}
		if actual != obj {
			return nil, errs.ErrConflict
		}
		return []byte{}, nil
	}
	out := make([]byte, 0, end-offset)
	for start := offset / size * size; start < end; start += size {
		length := min(size, obj.SizeBytes-start)
		expected := pin.Parts[start/size]
		data, err := reader.ReadVerifiedPart(ctx, objectstorage.RangeRead{Object: obj, Offset: start, Length: length, Digest: expected})
		if err != nil {
			return nil, mapObjectStorageError(err)
		}
		digest := sha256.Sum256(data)
		if int64(len(data)) != length || "sha256:"+hex.EncodeToString(digest[:]) != expected {
			return nil, errs.ErrConflict
		}
		out = append(out, data[max(offset-start, 0):min(end-start, length)]...)
		clear(data)
	}
	return out, nil
}
