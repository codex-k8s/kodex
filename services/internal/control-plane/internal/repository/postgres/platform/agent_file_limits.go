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

// validAgentFileLimits checks the optional override, reserving zero for inheritance.
// validAgentFileLimits проверяет настройку, ноль означает наследование.
func validAgentFileLimits(input command.AgentInput) bool {
	f := input.FileSizeLimitMib
	return f == nil || *f >= 0 && *f <= 512
}

// effectiveFileLimitBytes resolves inheritance without allowing an agent to increase the installation limit.
// effectiveFileLimitBytes учитывает наследование и не позволяет сотруднику увеличить предел установки.
func effectiveFileLimitBytes(system, agent int32) int64 {
	if agent > 0 {
		system = min(system, agent)
	}
	return int64(system) << 20
}

// exceedsFileLimit applies the smaller positive bound without rounding the original bytes.
// exceedsFileLimit применяет меньший положительный предел без округления исходного числа байтов.
func exceedsFileLimit(size int64, system, agent int32) bool {
	return size > effectiveFileLimitBytes(system, agent)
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
