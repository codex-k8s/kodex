package errorclass

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
)

// databaseFailure simulates a driver without importing it.
// databaseFailure имитирует драйвер без зависимости от него.
type databaseFailure string

// SQLState exposes the test code.
// SQLState возвращает код проверки.
func (e databaseFailure) SQLState() string { return string(e) }

// Error detects any unexpected fallback to raw driver output.
// Error выявляет непредусмотренное форматирование ответа драйвера.
func (e databaseFailure) Error() string { panic("unexpected error formatting") }

// TestCause checks real JSON fields and wrapped dependency failures.
// TestCause проверяет поля JSON и обёрнутые ошибки зависимостей.
func TestCause(t *testing.T) {
	for _, tc := range []struct {
		err    error
		class  string
		detail string
	}{
		{context.Canceled, "canceled", "context canceled"},
		{context.DeadlineExceeded, "deadline_exceeded", "context deadline exceeded"},
		{&os.PathError{Op: "write", Path: "private", Err: syscall.ENOSPC}, "system", syscall.ENOSPC.Error()},
		{&url.Error{Op: "Post", URL: "private", Err: syscall.ECONNREFUSED}, "connection_refused", syscall.ECONNREFUSED.Error()},
		{&net.DNSError{Name: "private", IsNotFound: true}, "dns_not_found", "DNS name not found"},
		{x509.HostnameError{Host: "private"}, "tls_verification", "TLS certificate verification failed"},
		{io.ErrUnexpectedEOF, "unexpected_eof", "unexpected EOF"},
		{&json.UnmarshalTypeError{Field: "private"}, "json_type", "unexpected JSON value type"},
		{databaseFailure("40P01"), "database_deadlock", "SQLSTATE 40P01 deadlock detected"},
		{databaseFailure("private"), "database", ""},
		{errors.New("private"), "unknown", ""},
	} {
		t.Run(tc.class, func(t *testing.T) {
			var out bytes.Buffer
			err := Wrap("commit result", tc.err)
			if errors.Unwrap(err) != tc.err || err.Error() != "commit result" {
				t.Fatal("lost cause or changed public error")
			}
			slog.New(slog.NewJSONHandler(&out, nil)).Error("failed", Cause(fmt.Errorf("private: %w", err)))
			var record struct {
				Cause struct {
					Class, Type, Error, Operation string
					Errno                         int
				}
			}
			if json.Unmarshal(out.Bytes(), &record) != nil || strings.Contains(out.String(), "private") || record.Cause.Class != tc.class || record.Cause.Error != tc.detail || record.Cause.Operation != "commit result" || record.Cause.Type != fmt.Sprintf("%T", tc.err) {
				t.Fatalf("unexpected diagnostic %s", out.String())
			}
			if tc.class == "system" && record.Cause.Errno != int(syscall.ENOSPC) {
				t.Fatal("missing errno")
			}
			if report := Report(err); errors.Unwrap(report) != nil || strings.Contains(report.Error(), "private") {
				t.Fatal("report retained dependency data")
			}
		})
	}
}

// TestResponseCode distinguishes upstream rejection from a local failure.
// TestResponseCode различает отказ зависимости и локальный отказ.
func TestResponseCode(t *testing.T) {
	if !Cause(nil).Equal(slog.Attr{}) {
		t.Fatal("nil error produced a diagnostic")
	}
	if _, ok := ResponseCode(Wrap("invalid envelope", nil)); ok {
		t.Fatal("unexpected response")
	}
	err := errors.Join(HTTPStatus("delivery rejected", 503), errors.New("private"))
	if code, ok := ResponseCode(err); !ok || code != 503 {
		t.Fatal("lost HTTP status")
	}
}
