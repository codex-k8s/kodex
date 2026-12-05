package runtimecontract

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// TestParseFileReadPageReceipt requires canonical metadata and valid coordinates before a
// consumer can use a receipt to find its authoritative source.
// TestParseFileReadPageReceipt требует канонические метаданные и допустимые координаты
// до обращения потребителя к авторитетному источнику.
func TestParseFileReadPageReceipt(t *testing.T) {
	expected := FileReadPageReceipt{
		Version: 1, Kind: FileReadPageReceiptKind,
		CatalogRef: "vfc_fixture", CatalogDigest: strings.Repeat("a", 64),
		Purpose: FilePurposeProject, EntryRef: "vfe_" + strings.Repeat("b", 32),
		ArtifactRef: "art_fixture", FileRevision: 3, FileVersion: 5,
		SizeBytes: 27, OffsetBytes: 17, NextOffsetBytes: 27, EOF: true,
		SourceDigest: "sha256:" + strings.Repeat("c", 64),
		ChunkDigest:  "sha256:" + strings.Repeat("d", 64),
	}
	encoded, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(encoded)
	if receipt, err := ParseFileReadPageReceipt(raw); err != nil || receipt != expected {
		t.Fatalf("canonical receipt did not round-trip: %v", err)
	}
	for _, invalid := range []string{
		strings.Replace(raw, `"version":1`, `"version":2`, 1),
		strings.Replace(raw, `"version":1`, `"version":1,"version":1`, 1),
		strings.Replace(raw, `"version":1`, `"Version":1`, 1),
		strings.Replace(raw, `"kind":`, `"text":"unexpected","kind":`, 1),
		strings.Replace(raw, `"offset_bytes":17`, `"offset_bytes":28`, 1),
		strings.Replace(raw, `"eof":true`, `"eof":false`, 1),
		raw + " ",
		strings.Repeat(" ", MaximumFileReadPageReceiptBytes) + raw,
	} {
		if receipt, err := ParseFileReadPageReceipt(invalid); !errors.Is(err, ErrInvalidFileReadPageReceipt) || receipt != (FileReadPageReceipt{}) {
			t.Fatal("invalid receipt produced an accepted value")
		}
	}
}
