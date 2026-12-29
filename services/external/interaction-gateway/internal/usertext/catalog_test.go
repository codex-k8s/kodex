package usertext

import (
	"strings"
	"testing"
)

// TestCatalogUsesConnectionLocale checks that both supported connection locales resolve a real catalog key rather than echoing it.
// RU: TestCatalogUsesConnectionLocale проверяет, что обе поддерживаемые локали подключения разрешают реальный ключ каталога, а не возвращают его имя.
func TestCatalogUsesConnectionLocale(t *testing.T) {
	t.Parallel()
	catalog, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if got := catalog.Localize("ru-RU", "MATTERMOST_GATE_STALE", nil); got == "MATTERMOST_GATE_STALE" {
		t.Fatal("Russian Mattermost message was not localized")
	}
	if got := catalog.Localize("en-US", "MATTERMOST_GATE_STALE", nil); got == "MATTERMOST_GATE_STALE" {
		t.Fatal("English Mattermost message was not localized")
	}
}

// TestGateCommands excludes unsupported changes requests from both the prompt and the retry hint.
// TestGateCommands исключает неподдерживаемый запрос изменений из приглашения и повторной подсказки.
func TestGateCommands(t *testing.T) {
	t.Parallel()
	catalog, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for locale, commands := range map[string][]string{
		"ru-RU": {"одобрить", "отклонить", "отменить"},
		"en-US": {"approve", "reject", "cancel"},
	} {
		for _, key := range []string{"MATTERMOST_GATE_REQUEST", "MATTERMOST_GATE_COMMAND_HELP"} {
			message := catalog.Localize(locale, key, map[string]any{"gateRef": "gate_fixture"})
			if strings.Contains(message, "changes:") || strings.Contains(message, "изменения:") {
				t.Fatalf("unsupported command offered by %s for %s", key, locale)
			}
			for _, command := range commands {
				if !strings.Contains(message, command) {
					t.Fatalf("missing gate command in %s for %s", key, locale)
				}
			}
		}
	}
}

// TestGateNoticePrivacy verifies that older templates carrying private approval details
// cannot expose them in either locale during an upgrade.
// TestGateNoticePrivacy проверяет, что при обновлении прежние шаблоны с закрытыми
// подробностями согласования не раскрывают их ни в одной локали.
func TestGateNoticePrivacy(t *testing.T) {
	t.Parallel()
	catalog, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for locale, instruction := range map[string]string{"ru-RU": "Проверьте", "en-US": "Review"} {
		message := catalog.Localize(locale, "MATTERMOST_GATE_REQUEST", map[string]any{
			"title": "Synthetic title", "context": "Synthetic result", "gateRef": "gate_fixture",
		})
		if strings.Contains(message, "Synthetic") || !strings.Contains(message, "gate_fixture") ||
			!strings.Contains(message, "Control Center") || !strings.Contains(message, instruction) {
			t.Errorf("unsafe or incomplete gate notice for %s", locale)
		}
	}
}

// TestResultMirrorIgnoresFileMetadata limits channel output to the approved text,
// even if a pending delivery from an earlier release carries a private file count.
// TestResultMirrorIgnoresFileMetadata ограничивает публикацию согласованным текстом,
// даже если в старой очереди сохранилось число закрытых файлов.
func TestResultMirrorIgnoresFileMetadata(t *testing.T) {
	t.Parallel()
	catalog, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for locale, want := range map[string]string{
		"ru-RU": "Kodex: результат «Report»\nSummary",
		"en-US": "Kodex: result for “Report”\nSummary",
	} {
		data := map[string]any{"title": "Report", "result": "Summary", "artifactCount": 17}
		for range 2 {
			if got := catalog.Localize(locale, "MATTERMOST_RUN_RESULT", data); got != want {
				t.Errorf("unexpected result mirror for %s: %q", locale, got)
			}
			delete(data, "artifactCount")
		}
	}
}
