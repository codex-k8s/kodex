package codex

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestApprovedMemoryContextExposesOnlyCurrentContent checks the current model input shape with
// a bounded summary, and an empty snapshot that leaves no previous memory in the projection.
// TestApprovedMemoryContextExposesOnlyCurrentContent проверяет текущий вход с ограниченной
// выдержкой и пустой снимок, который не подаёт данные прежней памяти.
func TestApprovedMemoryContextExposesOnlyCurrentContent(t *testing.T) {
	records := []runtimecontract.RuntimeMemoryRecord{{RecordRef: "memr_abcdefgh", RevisionRef: "memv_abcdefgh",
		BindingRef: "ctxb_abcdefgh", Title: "Fixture", Summary: "Current approved summary"}}
	text, err := approvedMemoryContext(records)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"Fixture", "Current approved summary"} {
		if !strings.Contains(text, expected) {
			t.Fatal("current approved context is missing")
		}
	}
	for _, internal := range []string{"memr_", "memv_", "ctxb_", "provenance"} {
		if strings.Contains(text, internal) {
			t.Fatal("private owner metadata entered model context")
		}
	}
	if empty, err := approvedMemoryContext(nil); err != nil || empty != "" {
		t.Fatal("empty context retained previous memory")
	}
}

// TestApprovedSkillCatalogPinsManifestAndRelativeAssets checks that the current selection includes
// the exact pins and paths already admitted by the verified runtime context.
// TestApprovedSkillCatalogPinsManifestAndRelativeAssets сверяет точные привязки и пути
// текущего выбранного навыка из проверенного контекста исполнения.
func TestApprovedSkillCatalogPinsManifestAndRelativeAssets(t *testing.T) {
	root := t.TempDir()
	const bundle = "sklb_abcdefgh"
	folder := filepath.Join(root, "skills", bundle)
	bundles := []runtimecontract.RuntimeSkillBundle{{BundleRef: bundle, Name: "Fixture", Description: "Check a reference",
		Files: []runtimecontract.RuntimeSkillFile{
			{Path: "SKILL.md", SizeBytes: 32, Digest: "sha256:" + strings.Repeat("b", 64)},
			{Path: "references/template.txt", Digest: "sha256:" + strings.Repeat("a", 64), SizeBytes: 9},
		}}}
	raw, err := approvedSkillsCatalog(root, bundles)
	var entries []struct {
		ID       string
		Manifest struct{ Path, Source, Digest string }
		Files    []struct{ Path, Source, Digest string }
	}
	if err != nil || json.Unmarshal([]byte(raw), &entries) != nil || len(entries) != 1 || entries[0].ID != "skill-1" ||
		entries[0].Manifest.Source != filepath.Join(folder, "SKILL.md") || entries[0].Manifest.Digest != bundles[0].Files[0].Digest ||
		len(entries[0].Files) != 1 || entries[0].Files[0].Path != "references/template.txt" ||
		entries[0].Files[0].Source != filepath.Join(folder, "references", "template.txt") || entries[0].Files[0].Digest != bundles[0].Files[1].Digest {
		t.Fatal("approved native skill catalog lost current pins")
	}
	bundles[0].Files = bundles[0].Files[1:]
	if _, err := approvedSkillsCatalog(root, bundles); err == nil {
		t.Fatal("skill without a manifest pin was accepted")
	}
}
