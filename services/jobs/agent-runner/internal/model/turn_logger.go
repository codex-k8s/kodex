package model

import (
	"log/slog"
	"regexp"
)

// diagnosticReference mirrors the opaque runner reference format for correlation only.
// diagnosticReference проверяет формат непрозрачных ссылок только для связи событий.
var diagnosticReference = regexp.MustCompile("^[a-z][a-z0-9]{1,11}_[A-Za-z0-9_-]{8,84}$")

// TurnLogger binds the validated input's execution identifiers once, without the lease or ticket.
// TurnLogger один раз привязывает идентификаторы проверенного входа без аренды и билета доступа.
func TurnLogger(logger *slog.Logger, input Input) *slog.Logger {
	if logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	logger = logger.With("attempt", input.Attempt)
	for _, field := range []struct{ key, ref string }{
		{"run_ref", input.RunRef}, {"node_ref", input.NodeRef}, {"session_ref", input.SessionRef}, {"turn_ref", input.TurnRef},
	} {
		if diagnosticReference.MatchString(field.ref) {
			logger = logger.With(field.key, field.ref)
		}
	}
	return logger
}
