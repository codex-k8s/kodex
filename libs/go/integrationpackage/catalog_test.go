package integrationpackage

import (
	"strings"
	"testing"
)

// TestCatalogPins checks a multi-version index and rejects the whole snapshot for any malformed entry.
// TestCatalogPins проверяет несколько версий и полный отказ от снимка при любой неверной записи.
func TestCatalogPins(t *testing.T) {
	digest := strings.Repeat("a", 64)
	item := `{"key":"example","version":"1.0.0","path":"v1/package.json","sha256":"` + digest + `"}`
	second := strings.NewReplacer("1.0.0", "2.0.0", "v1/", "v2/").Replace(item)
	raw := `{"schema":"kodex.integration-catalog/v1","entries":[` + item + "," + second + `]}`
	entries, err := ParseCatalog([]byte(raw))
	if err != nil || len(entries) != 2 || entries[1].Version != "2.0.0" || entries[0].SHA256 != digest {
		t.Fatal("valid index rejected")
	}
	for _, bad := range []string{
		raw + "{}", raw + strings.Repeat(" ", 32<<10), strings.Replace(raw, "/v1", "/v2", 1),
		strings.Replace(raw, "v2/", "v1/", 1), strings.Replace(raw, "v2/", "v2/../", 1),
		strings.Replace(raw, "v2/", "v2//", 1), strings.Replace(raw, "v2/package.json", CatalogPath, 1),
		strings.Replace(raw, "v2/", "https://invalid/", 1), strings.Replace(raw, "2.0.0", "1.0.0", 1),
		strings.Replace(raw, "2.0.0", "latest", 1), strings.Replace(raw, digest, strings.ToUpper(digest), 1),
		strings.Replace(raw, `"key":`, `"key":"other","k\u0065y":`, 1), strings.Replace(raw, `"key":`, `"Key":`, 1),
		strings.Replace(raw, `"entries":`, `"entries":[],"entries":`, 1), strings.Replace(raw, `"key":`, `"extra":1,"key":`, 1),
		strings.Replace(raw, item+","+second, "", 1), strings.Replace(raw, second, strings.Repeat(second+",", 32)+second, 1),
	} {
		if got, err := ParseCatalog([]byte(bad)); err == nil || got != nil {
			t.Fatal("invalid index accepted")
		}
	}
}
