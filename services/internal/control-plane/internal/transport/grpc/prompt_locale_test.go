package grpc

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// TestPromptLocaleHint restricts optional language metadata to one supported UI locale
// from the web gateway. Metadata on its own cannot authenticate a caller.
// TestPromptLocaleHint ограничивает языковую подсказку одной поддерживаемой локалью
// веб-шлюза. Сами метаданные не могут подтвердить личность вызывающего.
func TestPromptLocaleHint(t *testing.T) {
	for _, test := range []struct {
		values []string
		want   string
	}{
		{[]string{"ru"}, "ru"}, {nil, ""}, {[]string{"en"}, "en"}, {[]string{"ru", "ru"}, ""}, {[]string{"RU"}, ""}, {[]string{"{{.user.ref}}"}, ""},
	} {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.MD{"x-kodex-ui-locale": test.values})
		if requestLocale(ctx, "control-api-gateway") != test.want || requestLocale(ctx, "runtime-controller") != "" {
			t.Fatal("unexpected locale acceptance")
		}
		if _, err := principal(ctx, "/fixture.Launch/Run"); status.Code(err) != codes.Unauthenticated {
			t.Fatal("locale changed authorization")
		}
	}
}
