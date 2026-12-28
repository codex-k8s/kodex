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
			message := catalog.Localize(locale, key, map[string]any{"title": "Test", "context": "Task"})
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
