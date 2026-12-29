package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// catalogRoleTrace changes the role once after the exact scope query on a dedicated test connection.
// catalogRoleTrace однократно меняет роль после точного запроса области в отдельном тестовом соединении.
type catalogRoleTrace struct {
	revoke func()
}

// TraceQueryStart tags only the scope lookup, without retaining its arguments.
// TraceQueryStart отмечает только получение области, не сохраняя аргументы.
func (trace *catalogRoleTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if data.SQL == queryRepositoryResolvescopeSelectMembershipsOrganizationIdSubjectIdActive {
		return context.WithValue(ctx, trace, true)
	}
	return ctx
}

// TraceQueryEnd waits for the owner's command on another pool before continuing the read.
// TraceQueryEnd дожидается команды владельца в другом пуле до продолжения чтения.
func (trace *catalogRoleTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if ctx.Value(trace) == true && data.Err == nil && trace.revoke != nil {
		revoke := trace.revoke
		trace.revoke = nil
		revoke()
	}
}

// tracedRoleRepository isolates role changes at scope resolution from the owner's normal pool.
// tracedRoleRepository перехватывает определение роли только в выделенном пуле, отдельно от команд владельца.
func tracedRoleRepository(t *testing.T, ctx context.Context, r *Repository, trace *catalogRoleTrace) *Repository {
	t.Helper()
	cfg := r.pool.Config()
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("create role test pool")
	}
	t.Cleanup(pool.Close)
	reader := *r
	reader.pool = pool
	return &reader
}

// checkCatalogRoleSnapshot revokes an administrator between initial scope resolution and
// the read snapshot. The remaining grant allows project discovery but no files or audit.
// checkCatalogRoleSnapshot отзывает роль администратора между определением субъекта и
// снимком чтения. Оставшееся право открывает только проект, без файлов и аудита.
func checkCatalogRoleSnapshot(t *testing.T, ctx context.Context, r *Repository, service *platformservice.Service, owner value.Principal, common entity.Artifact) {
	t.Helper()
	trace := &catalogRoleTrace{}
	reader := tracedRoleRepository(t, ctx, r, trace)
	for _, name := range []string{"files", "audit"} {
		t.Run(name, func(t *testing.T) {
			key := "role-snapshot-" + name
			actor, ref := previewAuthorityActor(t, ctx, r, service, owner, key, []string{"project.view"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: common.ProjectRef})
			execute := newComponentCommandExecutor(t, ctx, service, key+"-")
			membership := execute(command.AddPlatformMembership, owner, "admin", nil, command.PlatformMembershipInput{UserRef: ref, Role: "ADMINISTRATOR", Active: true}).Membership
			principal, err := r.ResolvePrincipal(ctx, actor)
			if err != nil {
				t.Fatal(err)
			}
			// check compares rows and totals, including the first response after revocation.
			// check сопоставляет строки и счётчик, включая первый ответ после отзыва.
			check := func(visible, changing bool) {
				t.Helper()
				filter := query.Filter{ProjectRef: common.ProjectRef, Page: query.Page{Size: 1}}
				var rows int
				var total int64
				var cursor string
				var err error
				if name == "files" {
					filter.Query = common.FileName
					var files []entity.Artifact
					files, total, cursor, err = reader.ListArtifacts(ctx, principal, filter)
					rows = len(files)
				} else {
					filter.ResourceRef = common.Ref
					var events []entity.AuditEvent
					events, cursor, err = reader.ListAuditEvents(ctx, principal, filter)
					rows = len(events)
				}
				if err != nil && !(changing && errors.Is(err, errs.ErrForbidden)) {
					t.Fatalf("read catalog: %v", err)
				}
				if visible && (rows != 1 || name == "files" && total != 1) || !visible && (rows != 0 || total != 0 || cursor != "") {
					t.Fatalf("visible=%t changing=%t rows=%d total=%d continuation=%t", visible, changing, rows, total, cursor != "")
				}
			}
			check(true, false)
			trace.revoke = func() {
				execute(command.RemovePlatformMembership, owner, "remove", &membership.Version, command.PlatformMembershipInput{MembershipRef: membership.Ref, Role: "ADMINISTRATOR", Active: false})
			}
			check(false, true)
			if trace.revoke != nil {
				t.Fatal("scope lookup was not observed")
			}
			check(false, false)
		})
	}
}
