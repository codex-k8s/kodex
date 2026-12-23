package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/codex-k8s/kodex/services/internal/internal-rpc-authority/internal/domain/failure"
	"github.com/codex-k8s/kodex/services/internal/internal-rpc-authority/internal/domain/repository"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// snapshotIncident tracks one reload loop's last failure independently from its readiness bit.
// snapshotIncident запоминает последний отказ одного цикла перечитывания независимо от признака готовности.
type snapshotIncident struct {
	message  string
	reason   string
	revision uint64
	retained bool
}

// report emits one record per changed stage, cause, target revision or retention decision.
// It accepts only fixed messages from the loop and never forwards error text or material.
// report журналирует изменение этапа, причины, целевой ревизии или решения об удержании.
// Принимает только фиксированные сообщения цикла и не передаёт текст ошибки или содержимое снимка.
func (last *snapshotIncident) report(logger *slog.Logger, message, class string, revision uint64, retained bool, err error) {
	next := snapshotIncident{message: message, reason: snapshotReason(err), revision: revision, retained: retained}
	if *last == next {
		return
	}
	*last = next
	emit := logger.Error
	if retained {
		emit = logger.Warn
	}
	emit(message, "error_class", class, "reason", next.reason, "source_revision", revision, "retained", retained)
}

// snapshotReason maps wrapped failures to fixed categories for diagnosis without changing the admission rules.
// snapshotReason сопоставляет обёрнутые ошибки с фиксированными причинами для диагностики, не меняя правила допуска.
func snapshotReason(err error) string {
	switch {
	case errors.Is(err, repository.ErrSnapshotRollback):
		return "watermark_rejected"
	case errors.Is(err, repository.ErrNotReady):
		return "store_not_ready"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	switch code := status.Code(err); code {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.PermissionDenied, codes.Unauthenticated, codes.FailedPrecondition:
		return code.String()
	}
	switch {
	case failure.IsKind(err, failure.PersistenceUnavailable):
		return "persistence"
	case failure.IsKind(err, failure.SnapshotRejected):
		return "snapshot_rejected"
	default:
		return "unclassified"
	}
}
