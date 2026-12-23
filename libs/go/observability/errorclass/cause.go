package errorclass

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"syscall"
)

// failure retains an inspectable cause behind a fixed operation description.
// failure сохраняет доступную для проверки причину за фиксированным описанием операции.
type failure struct {
	operation string
	err       error
}

// Error exposes only the caller's fixed description.
// Error возвращает только фиксированное описание вызывающего кода.
func (f *failure) Error() string { return f.operation }

// Unwrap preserves typed inspection and cancellation.
// Unwrap сохраняет типизированный анализ причины и отмены.
func (f *failure) Unwrap() error { return f.err }

// Wrap records a reviewed operation, never request or provider text, at a former lossy boundary.
// A nil cause denotes a local rejection without an underlying error.
// Wrap сохраняет проверенное описание операции там, где раньше терялась причина.
// При локальном отказе без вложенной ошибки причина может быть nil.
func Wrap(operation string, err error) error { return &failure{operation, err} }

// Report detaches the private chain for reporters that recursively serialize wrapped exceptions.
// Report отделяет исходную цепочку от отчёта для систем, рекурсивно сериализующих ошибки.
func Report(err error) error {
	var op *failure
	if errors.As(err, &op) && op != nil {
		class, detail := describe(err)
		if detail == "" {
			return fmt.Errorf("%s (%s)", op.operation, class)
		}
		return fmt.Errorf("%s (%s): %s", op.operation, class, detail)
	}
	return err
}

// Cause returns one nested diagnostic attribute. It does not call an arbitrary Error or LogValue.
// Scope, operation, domain code and retry decisions belong to the observing boundary.
// Cause формирует одно поле диагностики без вызова произвольных Error или LogValue.
// Область, операция, доменный код и решение о повторе задаются на границе наблюдения.
func Cause(err error) slog.Attr {
	if err == nil {
		return slog.Attr{}
	}
	var op *failure
	fields := make([]slog.Attr, 0, 6)
	causeType := fmt.Sprintf("%T", err)
	if errors.As(err, &op) && op != nil {
		fields = append(fields, slog.String("operation", op.operation))
		if op.err != nil {
			causeType = fmt.Sprintf("%T", op.err)
		}
	}
	class, detail := describe(err)
	fields = append(fields, slog.String("class", class), slog.String("type", causeType))
	if detail != "" {
		fields = append(fields, slog.String("error", detail))
	}
	var number syscall.Errno
	if errors.As(err, &number) {
		fields = append(fields, slog.Uint64("errno", uint64(number)))
	}
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax) && syntax != nil:
		fields = append(fields, slog.Int64("offset", syntax.Offset))
	case errors.As(err, &mismatch) && mismatch != nil:
		fields = append(fields, slog.Int64("offset", mismatch.Offset))
	}
	if code, ok := ResponseCode(err); ok {
		fields = append(fields, slog.Int("status_code", code))
	}
	return slog.GroupAttrs("cause", fields...)
}

// describe chooses trusted technical messages without copying paths, URLs or SDK payloads.
// describe выбирает техническую причину без копирования путей, URL или данных SDK.
func describe(err error) (string, string) {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled", context.Canceled.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded", context.DeadlineExceeded.Error()
	}
	if class := TLS(err); class != "unknown" {
		return class, "TLS certificate verification failed"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		if dns == nil {
			return "dns", "DNS lookup failed"
		}
		switch Network(err) {
		case "dns_not_found":
			return "dns_not_found", "DNS name not found"
		case "dns_timeout":
			return "dns_timeout", "DNS lookup timed out"
		case "dns_temporary":
			return "dns_temporary", "temporary DNS lookup failure"
		default:
			return "dns", "DNS lookup failed"
		}
	}
	var number syscall.Errno
	if errors.As(err, &number) {
		class := Network(err)
		if class == "unknown" || class == "network" {
			class = "system"
		}
		return class, number.Error()
	}
	for _, item := range []struct {
		err   error
		class string
	}{
		{fs.ErrPermission, "permission_denied"}, {fs.ErrNotExist, "not_found"}, {fs.ErrExist, "already_exists"},
		{fs.ErrClosed, "closed"}, {io.ErrShortWrite, "short_write"}, {io.ErrShortBuffer, "short_buffer"},
		{io.ErrClosedPipe, "closed_pipe"}, {io.ErrUnexpectedEOF, "unexpected_eof"}, {io.EOF, "eof"},
	} {
		if errors.Is(err, item.err) {
			return item.class, item.err.Error()
		}
	}
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &syntax) {
		return "json_syntax", "invalid JSON syntax"
	}
	if errors.As(err, &mismatch) {
		return "json_type", "unexpected JSON value type"
	}
	var sql interface{ SQLState() string }
	if errors.As(err, &sql) {
		code := sql.SQLState()
		switch code {
		case "23505":
			return "database_conflict", "SQLSTATE 23505 unique violation"
		case "23503":
			return "database_reference", "SQLSTATE 23503 foreign key violation"
		case "40001":
			return "database_serialization", "SQLSTATE 40001 serialization failure"
		case "40P01":
			return "database_deadlock", "SQLSTATE 40P01 deadlock detected"
		case "57014":
			return "database_canceled", "SQLSTATE 57014 query canceled"
		}
		if class := Postgres(code); class != "database" {
			return class, "SQLSTATE " + code
		}
		return "database", ""
	}
	var network net.Error
	if errors.As(err, &network) && network != nil {
		if network.Timeout() {
			return "network_timeout", "network operation timed out"
		}
		return "network", "network request failed"
	}
	if code, ok := ResponseCode(err); ok {
		return "http", http.StatusText(code)
	}
	var op *failure
	if errors.As(err, &op) && op != nil && op.err == nil {
		return "local", ""
	}
	return "unknown", ""
}

// responseError carries an HTTP status without a response body or request URL.
// responseError хранит HTTP-статус без тела ответа и URL.
type responseError struct{ code int }

// Error returns a standardized status message.
// Error возвращает стандартное описание статуса.
func (e *responseError) Error() string { return http.StatusText(e.code) }

// HTTPStatus wraps an upstream response code, retaining the existing public error message.
// HTTPStatus сохраняет код ответа зависимости и прежний публичный текст ошибки.
func HTTPStatus(message string, code int) error { return Wrap(message, &responseError{code}) }

// ResponseCode extracts a response status without making retry policy a shared concern.
// ResponseCode извлекает код ответа, оставляя решение о повторе вызывающему коду.
func ResponseCode(err error) (int, bool) {
	var status *responseError
	if errors.As(err, &status) && status != nil {
		return status.code, true
	}
	return 0, false
}
