package runtimecontract

import (
	"errors"
	"regexp"
)

const (
	// MaximumModelInputSnapshotBytes bounds one diagnostic capture, independently of native prompt limits.
	// MaximumModelInputSnapshotBytes ограничивает один диагностический снимок независимо от лимита native prompt.
	MaximumModelInputSnapshotBytes = 2 << 20
	// ModelInputSnapshotChunkBytes keeps every transport frame and owner read bounded.
	// ModelInputSnapshotChunkBytes ограничивает транспортный кадр и авторитетное чтение.
	ModelInputSnapshotChunkBytes = 32 << 10
)

// ErrModelInputSnapshot deliberately excludes any diagnostic content from an error.
// ErrModelInputSnapshot намеренно исключает диагностическое содержимое из ошибки.
var ErrModelInputSnapshot = errors.New("model input snapshot chunk is invalid")

var (
	modelInputRequestRefPattern = regexp.MustCompile(`^request_[a-f0-9]{48}$`)
	modelInputDigestPattern     = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// ModelInputChunk represents a sanitized byte range with an immutable request manifest.
// ModelInputChunk представляет санитаризованный диапазон байтов с неизменяемым манифестом запроса.
type ModelInputChunk struct {
	RequestRef   string `json:"request_ref"`
	Phase        string `json:"phase"`
	Kind         string `json:"kind"`
	OccurredAtMS int64  `json:"occurred_at_ms"`
	Status       string `json:"status"`
	TotalBytes   int64  `json:"total_bytes"`
	SHA256       string `json:"sha256"`
	Index        int32  `json:"index"`
	Count        int32  `json:"count"`
	Content      []byte `json:"content"`
}

// ValidModelInputRequestRef limits diagnostic selectors and nullable read cursors to opaque server refs.
// ValidModelInputRequestRef ограничивает диагностические селекторы непрозрачными серверными ссылками.
func ValidModelInputRequestRef(value string) bool {
	return modelInputRequestRefPattern.MatchString(value)
}

// Validate checks exact chunk geometry and separates omitted content from captured bytes.
// Validate проверяет точную геометрию части и отличает недоступное содержимое от сохранённых байтов.
func (chunk ModelInputChunk) Validate() error {
	if !ValidModelInputRequestRef(chunk.RequestRef) || chunk.OccurredAtMS < 1 || chunk.TotalBytes < 0 {
		return ErrModelInputSnapshot
	}
	phase, ok := map[string]string{"primary": "NORMAL", "compaction": "COMPACTION", "generate": "AUXILIARY", "title": "AUXILIARY"}[chunk.Kind]
	if !ok || chunk.Phase != phase {
		return ErrModelInputSnapshot
	}
	if chunk.Status != "CAPTURED" {
		if chunk.Index == 0 && chunk.Count == 1 && len(chunk.Content) == 0 && chunk.SHA256 == "" &&
			(chunk.Status == "SIZE_LIMIT" && chunk.TotalBytes > MaximumModelInputSnapshotBytes || chunk.Status == "STRUCTURE_LIMIT" && chunk.TotalBytes == 0) {
			return nil
		}
		return ErrModelInputSnapshot
	}
	count := (chunk.TotalBytes + ModelInputSnapshotChunkBytes - 1) / ModelInputSnapshotChunkBytes
	if chunk.TotalBytes == 0 || chunk.TotalBytes > MaximumModelInputSnapshotBytes || !modelInputDigestPattern.MatchString(chunk.SHA256) ||
		int64(chunk.Count) != count || chunk.Index < 0 || chunk.Index >= chunk.Count ||
		int64(len(chunk.Content)) != min(int64(ModelInputSnapshotChunkBytes), chunk.TotalBytes-int64(chunk.Index)*ModelInputSnapshotChunkBytes) {
		return ErrModelInputSnapshot
	}
	return nil
}
