package value

import "context"

// presentationLocaleKey isolates a request-scoped display hint from authenticated principal data.
// presentationLocaleKey отделяет локальную языковую подсказку запроса от данных аутентификации.
type presentationLocaleKey struct{}

// WithPresentationLocale pins a bounded optional hint to this request only.
// Unsupported or absent values remove the hint without changing authority or shared preferences.
// WithPresentationLocale закрепляет ограниченную подсказку только за текущим запросом.
// Неизвестное или пустое значение снимает подсказку без изменений прав и общих настроек.
func WithPresentationLocale(ctx context.Context, locale string) context.Context {
	if locale != "ru" && locale != "en" {
		locale = ""
	}
	return context.WithValue(ctx, presentationLocaleKey{}, locale)
}

// PresentationLocale reads the request hint, returning an empty string on background operations.
// PresentationLocale читает языковую подсказку запроса, возвращая пустую строку в фоновых операциях.
func PresentationLocale(ctx context.Context) string {
	locale, _ := ctx.Value(presentationLocaleKey{}).(string)
	return locale
}
