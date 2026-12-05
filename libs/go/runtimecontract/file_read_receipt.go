package runtimecontract

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

const (
	// FileReadPageReceiptKind identifies the versioned metadata for one verified text slice.
	// FileReadPageReceiptKind обозначает версионированные сведения об одном проверенном фрагменте.
	FileReadPageReceiptKind = "read_file_page"
	// MaximumFileReadPageReceiptBytes bounds the encoded receipt independently of content.
	// MaximumFileReadPageReceiptBytes ограничивает размер квитанции независимо от содержимого.
	MaximumFileReadPageReceiptBytes = 2000
	// MaximumFileReadPageBytes is the largest text slice admitted by the managed tool.
	// MaximumFileReadPageBytes ограничивает размер фрагмента, выдаваемого управляемым инструментом.
	MaximumFileReadPageBytes = 16 * 1024
	// MaximumFileReadPageInteger keeps version and revision numbers exact in browser JSON.
	// MaximumFileReadPageInteger сохраняет точность номера версии и ревизии в JSON браузера.
	MaximumFileReadPageInteger int64 = 9007199254740991
)

// fileReadPageOpaqueRefPattern matches the legacy opaque catalog and artifact grammar.
// fileReadPageOpaqueRefPattern сохраняет действующий формат ссылок каталога и файла.
var fileReadPageOpaqueRefPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,96}$`)

// fileReadPageEntryRefPattern matches the owner-assigned catalog entry grammar.
// fileReadPageEntryRefPattern совпадает с форматом ссылки записи, назначаемой владельцем.
var fileReadPageEntryRefPattern = regexp.MustCompile(`^vfe_[a-f0-9]{32}$`)

// ErrInvalidFileReadPageReceipt reports a malformed or unknown receipt without exposing its contents.
// ErrInvalidFileReadPageReceipt обозначает неверную или неизвестную квитанцию без раскрытия её данных.
var ErrInvalidFileReadPageReceipt = errors.New("invalid file read page receipt")

// FileReadPageReceipt carries immutable coordinates and content commitments, without the file
// name, original text or authority to read again. Field order defines the canonical v1 JSON.
// FileReadPageReceipt хранит неизменяемые координаты и дайджесты, без имени, прочитанного текста
// и полномочий на новое чтение. Порядок полей задаёт канонический JSON версии 1.
type FileReadPageReceipt struct {
	Version         int    `json:"version"`
	Kind            string `json:"kind"`
	CatalogRef      string `json:"catalog_ref"`
	CatalogDigest   string `json:"catalog_digest"`
	Purpose         string `json:"purpose"`
	EntryRef        string `json:"entry_ref"`
	ArtifactRef     string `json:"artifact_ref"`
	FileRevision    int64  `json:"file_revision"`
	FileVersion     int64  `json:"file_version"`
	SizeBytes       int64  `json:"size_bytes"`
	OffsetBytes     int64  `json:"offset_bytes"`
	NextOffsetBytes int64  `json:"next_offset_bytes"`
	EOF             bool   `json:"eof"`
	SourceDigest    string `json:"source_digest"`
	ChunkDigest     string `json:"chunk_digest"`
}

// Validate checks the v1 discriminator, exact coordinate grammar and bounds. It neither validates
// the source contents nor resolves the caller's authority.
// Validate проверяет тип версии 1, формат координат и границы. Содержимое и полномочия
// вызывающего проверяются отдельно.
func (receipt FileReadPageReceipt) Validate() error {
	if receipt.Version != 1 || receipt.Kind != FileReadPageReceiptKind ||
		!strings.HasPrefix(receipt.CatalogRef, "vfc_") || !fileReadPageOpaqueRefPattern.MatchString(receipt.CatalogRef) ||
		!strings.HasPrefix(receipt.ArtifactRef, "art_") || !fileReadPageOpaqueRefPattern.MatchString(receipt.ArtifactRef) ||
		!fileReadPageEntryRefPattern.MatchString(receipt.EntryRef) || !ValidSHA256Text(receipt.CatalogDigest) ||
		!slices.Contains([]string{FilePurposeProject, FilePurposeWorkspaceInput, FilePurposeRunResult, FilePurposeSkill}, receipt.Purpose) ||
		!strings.HasPrefix(receipt.SourceDigest, "sha256:") || !ValidSHA256Text(strings.TrimPrefix(receipt.SourceDigest, "sha256:")) ||
		!strings.HasPrefix(receipt.ChunkDigest, "sha256:") || !ValidSHA256Text(strings.TrimPrefix(receipt.ChunkDigest, "sha256:")) ||
		receipt.FileRevision < 1 || receipt.FileRevision > MaximumFileReadPageInteger ||
		receipt.FileVersion < 1 || receipt.FileVersion > MaximumFileReadPageInteger ||
		receipt.SizeBytes < 0 || receipt.SizeBytes > MaximumArtifactTransferBytes ||
		receipt.OffsetBytes < 0 || receipt.NextOffsetBytes < receipt.OffsetBytes || receipt.NextOffsetBytes > receipt.SizeBytes ||
		receipt.NextOffsetBytes-receipt.OffsetBytes > MaximumFileReadPageBytes ||
		receipt.EOF != (receipt.NextOffsetBytes == receipt.SizeBytes) || !receipt.EOF && receipt.NextOffsetBytes == receipt.OffsetBytes {
		return ErrInvalidFileReadPageReceipt
	}
	return nil
}

// ParseFileReadPageReceipt accepts only canonical v1 JSON produced from a validated receipt.
// Reencoding rejects unknown, duplicate, missing and case-aliased properties before use.
// ParseFileReadPageReceipt принимает только канонический JSON проверенной квитанции версии 1.
// Повторное кодирование исключает неизвестные, повторные, отсутствующие поля и другой регистр.
func ParseFileReadPageReceipt(raw string) (FileReadPageReceipt, error) {
	var receipt FileReadPageReceipt
	if len(raw) > MaximumFileReadPageReceiptBytes || json.Unmarshal([]byte(raw), &receipt) != nil || receipt.Validate() != nil {
		return FileReadPageReceipt{}, ErrInvalidFileReadPageReceipt
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || string(canonical) != raw {
		return FileReadPageReceipt{}, ErrInvalidFileReadPageReceipt
	}
	return receipt, nil
}
