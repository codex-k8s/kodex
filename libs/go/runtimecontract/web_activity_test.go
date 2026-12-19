package runtimecontract

import (
	"fmt"
	"strings"
	"testing"
)

// TestPublicWebActivity rejects response content and credentials while retaining Cyrillic searches.
// TestPublicWebActivity проверяет защиту ключей и содержимого с сохранением кириллического запроса.
func TestPublicWebActivity(t *testing.T) {
	fields := PublicWebParameters("https://search.example.org/search?q=%D0%BA%D0%BE%D1%82&token=private")
	if fields["url"] != "https://search.example.org/search" || fields["search"] != "кот" || !ValidPublicWebActivity(fields, "text/html · 73 B") {
		t.Fatal("missing web context")
	}
	for _, input := range []string{"https://example.org/secret/private?q=Bearer+private", "https://example.org/?token=private", "https://private@example.org/", "https://example.org/?q=token%3Dprivate"} {
		if strings.Contains(fmt.Sprint(PublicWebParameters(input)), "private") {
			t.Fatal("private URL was exposed")
		}
	}
	if !ValidPublicWebActivity(fields, "PUBLIC_WEB_TEXT_TOO_LARGE") {
		t.Fatal("inline size denial rejected")
	}
	if ValidPublicWebActivity(fields, "private response") {
		t.Fatal("response copied")
	}
	fields["url"] = "https://example.org/?key=private"
	if ValidPublicWebActivity(fields, "") {
		t.Fatal("unfiltered query persisted")
	}
	fields["url"] = []any{"private"}
	if ValidPublicWebActivity(fields, "") {
		t.Fatal("structured value admitted")
	}
}
