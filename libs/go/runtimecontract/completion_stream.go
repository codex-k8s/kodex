package runtimecontract

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"
	"unicode/utf8"
)

const (
	// CompletionMediaType identifies a framed manifest and a single ordered result set.
	// CompletionMediaType обозначает манифест и единственный упорядоченный набор результатов.
	CompletionMediaType = "application/vnd.kodex.completion-stream"
	// CompletionStreamTimeout bounds one transfer attempt without extending execution authority.
	// CompletionStreamTimeout ограничивает одну передачу и не продлевает права исполнения.
	CompletionStreamTimeout = 2 * time.Minute
	// CompletionChunkBytes fixes the nonfinal chunk size to bound frame overhead.
	// CompletionChunkBytes задаёт размер каждой непоследней части для ограничения числа кадров.
	CompletionChunkBytes = 64 << 10
)

// errCompletionStream conceals file names, digests and bytes on invalid framing or content.
// errCompletionStream исключает из ошибки имена файлов, хеши и данные при нарушении формата или содержимого.
var errCompletionStream = errors.New("invalid execution completion stream")

// WriteCompletionStream reopens one source at a time. No commit follows a changed or unclosed source.
// WriteCompletionStream открывает по одному источнику. Изменение или ошибка закрытия исключает подтверждение.
func WriteCompletionStream(w io.Writer, request RunnerCompletionRequest) error {
	if err := request.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(request)
	if err != nil || len(raw) > MaximumCompletionWireBytes {
		return errCompletionStream
	}
	if err = binary.Write(w, binary.BigEndian, uint32(len(raw))); err != nil {
		return err
	}
	if err = writeCompletionBytes(w, raw); err != nil {
		return err
	}
	buf := make([]byte, CompletionChunkBytes)
	for i, file := range request.Artifacts {
		if file.Open == nil {
			return errCompletionStream
		}
		src, err := file.Open()
		if err != nil {
			return err
		}
		if src == nil {
			return errCompletionStream
		}
		err = transferCompletionFile(buf, file, func(offset int64, data []byte) error {
			if _, err := io.ReadFull(src, data); err != nil {
				return err
			}
			head := completionHeader(i, offset, len(data))
			if err := writeCompletionBytes(w, head[:]); err != nil {
				return err
			}
			return writeCompletionBytes(w, data)
		})
		if err == nil {
			err = requireCompletionEOF(src)
		}
		closeErr := src.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	commit := completionHeader(len(request.Artifacts), 0, 0)
	return writeCompletionBytes(w, commit[:])
}

// ReadCompletionManifest reads exactly the bounded JSON header without consuming the first frame.
// ReadCompletionManifest читает только ограниченный заголовок JSON и оставляет первый кадр в потоке.
func ReadCompletionManifest(r io.Reader) (RunnerCompletionRequest, error) {
	var request RunnerCompletionRequest
	var n uint32
	if binary.Read(r, binary.BigEndian, &n) != nil || n == 0 || n > MaximumCompletionWireBytes {
		return request, errCompletionStream
	}
	raw := make([]byte, n)
	if _, err := io.ReadFull(r, raw); err != nil || !utf8.Valid(raw) {
		return request, errCompletionStream
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
		return RunnerCompletionRequest{}, errCompletionStream
	}
	return request, nil
}

// ForwardCompletionStream verifies framing and digests before allowing the caller to commit.
// The receiver must keep no mutable reference to a forwarded chunk.
// ForwardCompletionStream сверяет кадры и хеши перед разрешением фиксации.
// Получатель не должен хранить изменяемую ссылку на переданную часть.
func ForwardCompletionStream(r io.Reader, files []RunnerArtifact, send func(index int, offset int64, data []byte) error) error {
	if err := ValidateCompletionFiles(files); err != nil {
		return err
	}
	buf := make([]byte, CompletionChunkBytes)
	var head [16]byte
	for i, file := range files {
		err := transferCompletionFile(buf, file, func(offset int64, data []byte) error {
			if _, err := io.ReadFull(r, head[:]); err != nil || head != completionHeader(i, offset, len(data)) {
				return errCompletionStream
			}
			if _, err := io.ReadFull(r, data); err != nil {
				return errCompletionStream
			}
			return send(i, offset, bytes.Clone(data))
		})
		if err != nil {
			return err
		}
	}
	if _, err := io.ReadFull(r, head[:]); err != nil || head != completionHeader(len(files), 0, 0) {
		return errCompletionStream
	}
	return requireCompletionEOF(r)
}

// transferCompletionFile uses the declared length for a unique sequence of frames on both ends.
// transferCompletionFile определяет единственную последовательность кадров по длине на обеих сторонах.
func transferCompletionFile(buf []byte, file RunnerArtifact, transfer func(int64, []byte) error) error {
	sum := sha256.New()
	for offset := int64(0); offset < file.SizeBytes; {
		chunk := buf[:min(int64(len(buf)), file.SizeBytes-offset)]
		if err := transfer(offset, chunk); err != nil {
			return err
		}
		sum.Write(chunk)
		offset += int64(len(chunk))
	}
	if hex.EncodeToString(sum.Sum(nil)) != file.SHA256 {
		return errCompletionStream
	}
	return nil
}

// completionHeader encodes a file index, byte offset and length. Only the commit has zero length.
// completionHeader кодирует индекс файла, смещение и длину. Нулевая длина допустима лишь для подтверждения.
func completionHeader(index int, offset int64, length int) [16]byte {
	var head [16]byte
	binary.BigEndian.PutUint32(head[:4], uint32(index))
	binary.BigEndian.PutUint64(head[4:12], uint64(offset))
	binary.BigEndian.PutUint32(head[12:], uint32(length))
	return head
}

// requireCompletionEOF refuses extra data, incomplete HTTP bodies and producer errors.
// requireCompletionEOF отклоняет лишние данные, неполное тело HTTP и ошибки отправителя.
func requireCompletionEOF(r io.Reader) error {
	var b [1]byte
	if n, err := r.Read(b[:]); n != 0 || err != io.EOF {
		return errCompletionStream
	}
	return nil
}

// writeCompletionBytes propagates cancellation and rejects short writes even without an error.
// writeCompletionBytes передаёт ошибку отмены и отклоняет неполную запись даже без ошибки.
func writeCompletionBytes(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}
