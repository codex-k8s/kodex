package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/jackc/pgx/v5"
)

// agentFileLimitQuery returns the smallest explicit limit among the authorized launch targets.
// agentFileLimitQuery выбирает наименьший явный предел среди проверенных адресатов запуска.
//
//go:embed sql/attachment_agent_file_limit.sql
var agentFileLimitQuery string

// validAgentFileLimits checks both optional overrides, reserving zero for inheritance.
// validAgentFileLimits проверяет обе настройки, ноль означает наследование.
func validAgentFileLimits(input command.AgentInput) bool {
	f, d := input.FileSizeLimitMib, input.DeliverySizeLimitMib
	return (f == nil || *f >= 0 && *f <= 512) && (d == nil || *d >= 0 && *d <= 8)
}

// exceedsFileLimit applies the smaller positive bound without rounding the original bytes.
// exceedsFileLimit применяет меньший положительный предел без округления исходного числа байтов.
func exceedsFileLimit(size int64, system, agent int32) bool {
	if agent > 0 {
		system = min(system, agent)
	}
	return size > int64(system)<<20
}

// enforceAgentFileLimit checks the largest authorized item before creating a run for all recipients.
// enforceAgentFileLimit проверяет крупнейший разрешённый файл перед созданием запуска для всех адресатов.
func enforceAgentFileLimit(ctx context.Context, tx pgx.Tx, org, project string, refs []string, size int64) error {
	var limit int32
	if err := tx.QueryRow(ctx, agentFileLimitQuery, pgx.StrictNamedArgs{
		"organization_id": org, "project_id": project, "refs": refs,
	}).Scan(&limit); err != nil {
		return errs.ErrUnavailable
	}
	if exceedsFileLimit(size, 512, limit) {
		return errs.ErrFileSizeLimitExceeded
	}
	return nil
}
