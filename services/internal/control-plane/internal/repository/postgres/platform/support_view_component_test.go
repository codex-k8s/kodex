package platform

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestSupportViewsComponent exercises session-scoped read authority, receipt replay, revocation
// and private file visibility against an isolated installation with synthetic participants.
// TestSupportViewsComponent проверяет область сессии, повторы квитанций, отзыв права и видимость
// личных файлов на изолированной установке с синтетическими участниками.
func TestSupportViewsComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	t.Run("OIDC logout", supportOIDCLogout)
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	r := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	configureComponentArtifactScanner(t, r)
	seedObservedCatalogFixture(t, ctx, r)
	service, owner := newProjectOwnerComponentService(t, ctx, r)
	execute := newComponentCommandExecutor(t, ctx, service, "support-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Support", Language: "en"}).Project.Ref
	target := entity.AccessScope{Kind: "PROJECT", ProjectRef: project}
	member := func(name, role string) (value.Principal, string, *entity.Membership) {
		t.Helper()
		p, ref := previewAuthorityActor(t, ctx, r, service, owner, "support-"+name, []string{"project.view", "artifact.view", "artifact.upload", "artifact.download"}, target)
		added := execute(command.AddPlatformMembership, owner, name, nil, command.PlatformMembershipInput{UserRef: ref, Role: role, Active: true})
		return p, ref, added.Membership
	}
	alice, aliceRef, membership := member("alice", "MEMBER")
	bob, bobRef, _ := member("bob", "MEMBER")
	admin, adminRef, _ := member("admin", "ADMINISTRATOR")
	t.Run("participant pages", func(t *testing.T) {
		all, next, err := service.ListPlatformMemberships(ctx, owner, query.Filter{Page: query.Page{Size: 100}})
		if err != nil || len(all) < 3 || next != "" {
			t.Fatalf("unexpected participant list: count=%d, err=%v", len(all), err)
		}
		var firstCursor string
		for _, reader := range []value.Principal{owner, admin} {
			filter := query.Filter{Page: query.Page{Size: 1}}
			for index, expected := range all {
				items, cursor, err := service.ListPlatformMemberships(ctx, reader, filter)
				if err != nil || len(items) != 1 || items[0].Ref != expected.Ref || items[0].User.Ref != expected.User.Ref ||
					(cursor != "") != (index+1 < len(all)) {
					t.Fatalf("participant page %d: count=%d more=%t err=%v", index, len(items), cursor != "", err)
				}
				if firstCursor == "" {
					firstCursor = cursor
				}
				filter.Page.Token = cursor
			}
		}
		filter := query.Filter{Page: query.Page{Size: 1, Token: "membership_missing"}}
		if _, _, err := service.ListPlatformMemberships(ctx, owner, filter); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("unexpected result for invalid participant cursor: %v", err)
		}
		filter.Page.Token = firstCursor
		if _, _, err := service.ListPlatformMemberships(ctx, admin, filter); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("different account reused participant cursor: %v", err)
		}
		if _, _, err := service.ListPlatformMemberships(ctx, alice, filter); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("ordinary member read the next participant page: %v", err)
		}
	})
	for _, p := range []*value.Principal{&alice, &admin, &owner} {
		p.CredentialSessionDigest = value.SessionDigest("session-" + p.ActorID)
		p.CredentialAuthenticatedAt = time.Now()
		p.CredentialACR = "1"
		p.CredentialAMR = []string{"pwd"}
		p.Permission = "platform.query.artifacts.get"
	}
	upload := func(p value.Principal, name, folder string) entity.Artifact {
		t.Helper()
		file, err := service.UploadArtifact(ctx, p, value.Mutation{IdempotencyKey: "support-file-" + name}, platformrepo.ArtifactUpload{
			ProjectRef: project, FolderPath: folder, FileName: "view-" + name + ".txt", MediaType: "text/plain", SizeBytes: int64(len(name)), Reader: strings.NewReader(name)})
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	shared := upload(owner, "shared", "/projects/"+project+"/files")
	firstFile, ownerFile := upload(alice, "private", ""), upload(owner, "operator", "")
	secondFile := upload(bob, "second", "")
	adminFile := upload(admin, "administrator", "")
	personal, operator, other := firstFile.Ref, ownerFile.Ref, secondFile.Ref
	compareFiles := func(actor value.Principal, visible, hidden entity.Artifact) {
		t.Helper()
		filter := query.Filter{ProjectRef: project, Query: "view-", Page: query.Page{Size: 1}}
		for i, ref := range []string{visible.Ref, shared.Ref} {
			page, count, next, err := service.ListArtifacts(ctx, actor, filter)
			if err != nil || count != 2 || len(page) != 1 || page[0].Ref != ref || (next != "") != (i == 0) {
				t.Fatalf("participant file page %d: total=%d, err=%v", i, count, err)
			}
			filter.Page.Token = next
		}
		// В обзорах нет поисковой строки. Сверяем полный разрешённый набор, включая его порядок.
		for _, scope := range []string{"", project} {
			overview, err := service.GetOverview(ctx, actor, scope)
			recent := overview.RecentArtifacts
			if err != nil || len(recent) != 2 || recent[0].Ref != visible.Ref || recent[1].Ref != shared.Ref {
				t.Fatalf("unexpected recent files: scoped=%t count=%d err=%v", scope != "", len(recent), err)
			}
		}
		folder := query.Filter{ProjectRef: project, ResourceRef: "/projects/" + project + "/files"}
		nodes, total, next, err := service.ListVFSNodes(ctx, actor, folder)
		if err != nil || len(nodes) != 2 || total != 2 || next != "" {
			t.Fatalf("unexpected project folder: count=%d total=%d err=%v", len(nodes), total, err)
		}
		seen := map[string]bool{}
		for _, node := range nodes {
			seen[node.EntityRef] = true
		}
		if !seen[visible.Ref] || !seen[shared.Ref] {
			t.Fatal("folder differs from visible files")
		}
		versions, total, next, err := service.ListArtifactRevisions(ctx, actor, visible.Ref, query.Page{Size: 1})
		if err != nil || len(versions) != 1 || total != 1 || next != "" || versions[0].Ref != visible.CurrentRevisionRef {
			t.Fatalf("visible revision history: total=%d err=%v", total, err)
		}
		for _, purpose := range []string{"PREVIEW", "DOWNLOAD"} {
			body, err := service.DownloadArtifactRevision(ctx, actor, visible.Ref, visible.CurrentRevisionRef, purpose)
			if err != nil || body.Reader == nil || body.GrantRef == "" {
				t.Fatalf("missing authorized %s: %v", purpose, err)
			}
			content, readErr := io.ReadAll(body.Reader)
			if body.Reader.Close() != nil || readErr != nil || "view-"+string(content)+".txt" != visible.FileName || body.Artifact.Ref != visible.Ref {
				t.Fatalf("incorrect %s output", purpose)
			}
			var bound bool
			if err := pool.QueryRow(ctx, `SELECT subject_id = $2::uuid AND purpose = $3 AND consumed_at IS NOT NULL
				FROM control_plane.artifact_download_grants WHERE ref = $1`, body.GrantRef, actor.ActorID, purpose).Scan(&bound); err != nil || !bound {
				t.Fatalf("grant not consumed by effective subject: %v", err)
			}
		}
		filter.Query = hidden.FileName
		if nodes, count, next, err := service.SearchVFS(ctx, actor, filter); err != nil || count != 0 || len(nodes) != 0 || next != "" {
			t.Fatalf("other member VFS: total=%d err=%v", count, err)
		}
		if found, count, next, err := service.Search(ctx, actor, filter); err != nil || count != 0 || len(found) != 0 || next != "" {
			t.Fatalf("other member search: total=%d err=%v", count, err)
		}
		if _, err := service.GetArtifactRevision(ctx, actor, hidden.Ref, hidden.CurrentRevisionRef); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("other member revision: %v", err)
		}
		for _, purpose := range []string{"PREVIEW", "DOWNLOAD"} {
			if _, err := service.DownloadArtifactRevision(ctx, actor, hidden.Ref, hidden.CurrentRevisionRef, purpose); !errors.Is(err, errs.ErrNotFound) {
				t.Fatalf("other member %s: %v", purpose, err)
			}
		}
	}
	// checkClosedFiles retries exact and current URLs after the view ceases to authorize the subject.
	// checkClosedFiles повторяет чтение текущей и точной версии после утраты допуска к просмотру.
	checkClosedFiles := func(actor value.Principal, file entity.Artifact) {
		t.Helper()
		for _, purpose := range []string{"PREVIEW", "DOWNLOAD"} {
			current, err := service.DownloadArtifact(ctx, actor, file.Ref, purpose)
			if !errors.Is(err, errs.ErrForbidden) || current.Reader != nil || current.GrantRef != "" {
				t.Fatalf("closed view issued a current %s grant: %v", purpose, err)
			}
			exact, err := service.DownloadArtifactRevision(ctx, actor, file.Ref, file.CurrentRevisionRef, purpose)
			if !errors.Is(err, errs.ErrForbidden) || exact.Reader != nil || exact.GrantRef != "" {
				t.Fatalf("closed view issued a pinned %s grant: %v", purpose, err)
			}
		}
		if items, count, next, err := service.ListArtifacts(ctx, actor, query.Filter{ProjectRef: project}); !errors.Is(err, errs.ErrForbidden) || count != 0 || len(items) != 0 || next != "" {
			t.Fatalf("closed view disclosed the file catalog: count=%d err=%v", count, err)
		}
	}
	compareFiles(owner, ownerFile, firstFile)
	compareFiles(admin, adminFile, firstFile)
	compareFiles(alice, firstFile, secondFile)
	compareFiles(bob, secondFile, firstFile)
	initial, err := service.GetBootstrapState(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	check := func(p value.Principal, state string, canStart bool) {
		t.Helper()
		v, err := service.GetSupportView(ctx, p)
		if err != nil || v.State != state || v.CanStart != canStart || (state != "ACTIVE" && (v.SubjectName != "" || v.SubjectRef != "" || v.Ref != "" || v.ExpiresAt != "")) {
			t.Fatalf("support state=%s canStart=%v want=%s/%v err=%v", v.State, v.CanStart, state, canStart, err)
		}
	}
	const reason = "Synthetic request"
	start := func(p value.Principal, key, subject, cause string, want error) entity.SupportView {
		t.Helper()
		v, err := service.StartSupportView(ctx, p, value.Mutation{IdempotencyKey: "support-start-" + key}, subject, cause)
		if !errors.Is(err, want) {
			t.Fatalf("start %s: %v, want %v", key, err, want)
		}
		return v
	}
	check(owner, "IDLE", true)
	check(alice, "IDLE", false)
	check(admin, "IDLE", false)
	stale := owner
	stale.CredentialAuthenticatedAt = time.Now().Add(-6 * time.Minute)
	start(stale, "stale", aliceRef, reason, errs.ErrFreshAuthenticationRequired)
	stale = owner
	stale.CredentialAMR = nil
	start(stale, "noninteractive", aliceRef, reason, errs.ErrFreshAuthenticationRequired)
	stale = owner
	stale.CredentialSessionDigest = ""
	start(stale, "nosession", aliceRef, reason, errs.ErrForbidden)
	start(admin, "unbound", aliceRef, reason, errs.ErrForbidden)
	start(owner, "self", initial.Actor.Ref, reason, errs.ErrForbidden)
	start(owner, "elevated", adminRef, reason, errs.ErrForbidden)
	if _, err := pool.Exec(ctx, `WITH foreign_org AS (
 INSERT INTO control_plane.organizations(ref,name) VALUES ('org_support_foreign','Foreign support fixture') RETURNING id)
 INSERT INTO control_plane.subjects(organization_id,ref,issuer,external_subject_digest,display_name)
 SELECT id,'usr_support_foreign','fixture',repeat('f',64),'Foreign support user' FROM foreign_org`); err != nil {
		t.Fatal(err)
	}
	start(owner, "foreign", "usr_support_foreign", reason, errs.ErrForbidden)
	start(owner, "unknown", "usr_unavailable", reason, errs.ErrForbidden)
	start(owner, "blank", aliceRef, "   ", errs.ErrInvalid)
	start(owner, "long", aliceRef, strings.Repeat("я", 501), errs.ErrInvalid)
	view := start(owner, "owner", aliceRef, reason, nil)
	expires, err := time.Parse(time.RFC3339Nano, view.ExpiresAt)
	if err != nil || time.Until(expires) < 9*time.Minute || time.Until(expires) > 10*time.Minute || view.State != "ACTIVE" || view.Ref == "" || view.SubjectRef != aliceRef || view.CanStart {
		t.Fatal("invalid active view")
	}
	if replay := start(owner, "owner", aliceRef, reason, nil); replay != view {
		t.Fatal("replay changed admission")
	}
	staleReplay := owner
	staleReplay.CredentialAuthenticatedAt = time.Now().Add(-6 * time.Minute)
	if replay := start(staleReplay, "owner", aliceRef, reason, nil); replay != view {
		t.Fatal("late replay changed the active window")
	}
	start(owner, "owner", aliceRef, "changed", errs.ErrIdempotencyReuse)
	start(owner, "nested", aliceRef, reason, errs.ErrConflict)
	check(owner, "ACTIVE", false)
	if err := r.CheckSupportResponse(ctx, owner, true); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("late original response: %v", err)
	}
	if _, err := r.SupportPrincipal(ctx, owner, false, view.Ref); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("write: %v", err)
	}
	for _, ref := range []string{"", "sv_stale"} {
		if _, err := r.SupportPrincipal(ctx, owner, true, ref); !errors.Is(err, errs.ErrSupportViewChanged) {
			t.Fatalf("missing or stale binding: %v", err)
		}
	}
	bootstrap := owner
	bootstrap.Permission = "platform.query.bootstrap.get"
	if p, err := r.SupportPrincipal(ctx, bootstrap, true, ""); err != nil || p.SupportViewRef != view.Ref {
		t.Fatalf("bootstrap binding: %v", err)
	}
	effective, err := r.SupportPrincipal(ctx, owner, true, view.Ref)
	if err != nil || effective.ActorID != alice.ActorID || effective.SupportActorID != owner.ActorID || effective.SupportViewRef != view.Ref || !effective.CredentialAuthenticatedAt.IsZero() {
		t.Fatalf("switch identity: %v", err)
	}
	if state, err := service.GetBootstrapState(ctx, effective); err != nil || state.SupportViewRef != view.Ref || state.Actor.Ref != aliceRef || state.PlatformRole == "OWNER" {
		t.Fatalf("bootstrap: %v", err)
	}
	if _, err := service.GetArtifact(ctx, effective, personal); err != nil {
		t.Fatalf("read as member: %v", err)
	}
	if _, err := service.GetArtifact(ctx, effective, operator); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("operator file disclosed: %v", err)
	}
	compareFiles(effective, firstFile, secondFile)
	if err := r.CheckSupportResponse(ctx, effective, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SupportPrincipal(ctx, effective, true, view.Ref); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("nested: %v", err)
	}
	second := owner
	second.CredentialSessionDigest = value.SessionDigest("second")
	check(second, "IDLE", true)
	stop := value.Mutation{IdempotencyKey: "support-stop"}
	if _, err := service.StopSupportView(ctx, second, stop, view.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("stop in another session: %v", err)
	}
	for range 2 {
		if v, err := service.StopSupportView(ctx, owner, stop, view.Ref); err != nil || v.State != "IDLE" {
			t.Fatalf("stop: %v", err)
		}
	}
	start(owner, "owner", aliceRef, reason, errs.ErrConflict)
	otherLogin := owner
	otherLogin.CredentialRevision++
	start(otherLogin, "owner", aliceRef, "changed", errs.ErrConflict)
	start(otherLogin, "different-revision", bobRef, reason, errs.ErrFreshAuthenticationRequired)
	if _, err := service.StopSupportView(ctx, otherLogin, stop, view.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("replayed stop under a different revision: %v", err)
	}
	for _, read := range []bool{false, true} {
		if _, err := r.SupportPrincipal(ctx, owner, read, view.Ref); !errors.Is(err, errs.ErrSupportViewChanged) {
			t.Fatalf("request became operator after stop: %v", err)
		}
	}
	if err := r.CheckSupportResponse(ctx, effective, true); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("late response: %v", err)
	}
	if _, err := service.GetArtifact(ctx, effective, personal); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("stale principal: %v", err)
	}
	if _, err := service.GetArtifact(ctx, owner, personal); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("access after stop: %v", err)
	}

	checkClosedFiles(effective, firstFile)
	compareFiles(owner, ownerFile, firstFile)
	start(owner, "repeat", aliceRef, reason, errs.ErrFreshAuthenticationRequired)
	denied := owner
	denied.CorrelationRef = "support-denied-new-subject"
	start(denied, "switch", bobRef, reason, errs.ErrFreshAuthenticationRequired)
	check(owner, "IDLE", true)
	future := owner
	future.CredentialAuthenticatedAt = time.Now().Add(20 * time.Second)
	start(future, "future", bobRef, reason, errs.ErrFreshAuthenticationRequired)
	owner.CredentialAuthenticatedAt = time.Now()
	next := start(owner, "switch", bobRef, reason, nil)
	if _, err := service.StopSupportView(ctx, owner, stop, view.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("stale stop: %v", err)
	}
	if err := r.CheckSupportResponse(ctx, effective, true); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("stale view after switch: %v", err)
	}
	switched, err := r.SupportPrincipal(ctx, owner, true, next.Ref)
	if err != nil || switched.ActorID != bob.ActorID {
		t.Fatalf("second view: %v", err)
	}
	checkClosedFiles(effective, firstFile)
	compareFiles(switched, secondFile, firstFile)
	if _, err := service.GetArtifact(ctx, switched, personal); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("stale file after switch: %v", err)
	}
	if _, err := service.GetArtifact(ctx, switched, other); err != nil {
		t.Fatalf("second member file: %v", err)
	}
	if _, err := service.StopSupportView(ctx, owner, value.Mutation{IdempotencyKey: "support-stop-next"}, next.Ref); err != nil {
		t.Fatal(err)
	}
	role := createRoleImageAccessRole(t, ctx, service, owner, "support-supervisor-role", "Support view", []string{"support.view"}, []string{"ORGANIZATION"})
	binding := createRoleImageAccessBinding(t, ctx, service, owner, "support-grant", adminRef, role.CurrentVersion.Ref, entity.AccessScope{Kind: "ORGANIZATION"})
	check(admin, "IDLE", true)
	adminView := start(admin, "bound", aliceRef, reason, nil)
	delegated, err := r.SupportPrincipal(ctx, admin, true, adminView.Ref)
	if err != nil {
		t.Fatal(err)
	}
	compareFiles(delegated, firstFile, secondFile)
	execute(command.RevokeAccessBinding, owner, "revoke", &binding.Version, command.AccessBindingInput{BindingRef: binding.Ref})
	if err := r.CheckSupportResponse(ctx, delegated, true); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("revoked response: %v", err)
	}
	check(admin, "REVOKED", false)
	checkClosedFiles(delegated, firstFile)
	compareFiles(admin, adminFile, firstFile)
	_, err = pool.Exec(ctx, `INSERT INTO control_plane.support_views
 (ref,organization_id,actor_id,subject_id,session_digest,credential_revision,request_digest,reason,started_at,expires_at)
 SELECT 'sv_expired',organization_id,actor_id,subject_id,$2,credential_revision,request_digest,reason,statement_timestamp()-interval '11 minutes',statement_timestamp()-interval '1 minute'
 FROM control_plane.support_views WHERE ref=$1`, view.Ref, second.CredentialSessionDigest)
	if err != nil {
		t.Fatal(err)
	}
	expired := effective
	expired.CredentialSessionDigest = second.CredentialSessionDigest
	expired.SupportViewRef = "sv_expired"
	checkClosedFiles(expired, firstFile)
	second.Permission = "platform.query.bootstrap.get"
	if restored, err := r.SupportPrincipal(ctx, second, true, ""); err != nil || restored.ActorID != owner.ActorID || restored.SupportViewRef != "" {
		t.Fatalf("expired bootstrap: %v", err)
	}
	check(second, "EXPIRED", true)
	audit := evidenceRetentionAdministrator(t, ctx, pool.Config().ConnConfig)
	var rejected int
	err = audit.QueryRow(ctx, `SELECT count(*) FROM control_plane.support_view_events e
 JOIN control_plane.audit_events a ON a.ref=e.audit_ref
 WHERE a.correlation_ref='support-denied-new-subject' AND e.view_ref IS NULL
 AND a.resource_ref='support_view' AND e.subject_id=$1::uuid AND e.actor_id=$2::uuid AND e.event_kind='DENIED'`, bob.ActorID, owner.ActorID).Scan(&rejected)
	if err != nil || rejected != 1 {
		t.Fatalf("new subject denial: %d %v", rejected, err)
	}
	var linked int
	err = audit.QueryRow(ctx, `SELECT count(DISTINCT e.event_kind) FROM control_plane.support_view_events e
 JOIN control_plane.support_views v ON e.view_ref=v.ref AND e.actor_id=v.actor_id AND e.subject_id=v.subject_id
 WHERE e.view_ref=$1 AND e.actor_id=$2::uuid AND e.subject_id=$3::uuid AND v.reason=$4`, view.Ref, owner.ActorID, alice.ActorID, reason).Scan(&linked)
	if err != nil || linked != 4 {
		t.Fatalf("audit parties: %d %v", linked, err)
	}
	var audited int
	err = pool.QueryRow(ctx, `SELECT count(DISTINCT action) FROM control_plane.audit_events WHERE resource_kind='SUPPORT_VIEW' AND safe_summary NOT LIKE '%'||$1::text||'%'`, reason).Scan(&audited)
	if err != nil || audited != 6 {
		t.Fatalf("audit actions: %d %v", audited, err)
	}
	t.Run("administrator grant restored between support requests", func(t *testing.T) {
		grant := createRoleImageAccessBinding(t, ctx, service, owner, "support-grant-new", adminRef, role.CurrentVersion.Ref, entity.AccessScope{Kind: "ORGANIZATION"})
		admin.CredentialAuthenticatedAt = time.Now()
		v := start(admin, "bound-again", bobRef, reason, nil)
		execute(command.RevokeAccessBinding, owner, "revoke-new", &grant.Version, command.AccessBindingInput{BindingRef: grant.Ref})
		createRoleImageAccessBinding(t, ctx, service, owner, "support-grant-restored", adminRef, role.CurrentVersion.Ref, entity.AccessScope{Kind: "ORGANIZATION"})
		if _, err := r.SupportPrincipal(ctx, admin, true, v.Ref); !errors.Is(err, errs.ErrSupportViewChanged) {
			t.Fatalf("restored grant retained old view: %v", err)
		}
		check(admin, "REVOKED", true)
	})
	t.Run("membership restored between support requests", func(t *testing.T) {
		assertMembership := func(active bool) {
			t.Helper()
			rows, next, err := service.ListAccessBindings(ctx, owner, query.AccessBindingFilter{SubjectRef: aliceRef, SubjectKind: "USER", Page: query.Page{Size: 100}})
			if err != nil || next != "" {
				t.Fatalf("list bindings: %v", err)
			}
			found := false
			for _, row := range rows {
				if row.PresentationKind != "PLATFORM_MEMBERSHIP" {
					continue
				}
				if found || row.Ref != membership.Ref || row.Version != membership.Version || row.State != "ACTIVE" {
					t.Fatal("unexpected membership assignment")
				}
				found = true
			}
			if membership.Active != active || found != active {
				t.Fatalf("membership active=%v assignment visible=%v want %v", membership.Active, found, active)
			}
		}
		change := func(kind command.Kind, key string, active bool) {
			t.Helper()
			membership = execute(kind, owner, key, &membership.Version, command.PlatformMembershipInput{MembershipRef: membership.Ref, Role: "MEMBER", Active: active}).Membership
			assertMembership(active)
		}
		assertMembership(true)
		owner.CredentialAuthenticatedAt = time.Now()
		v := start(owner, "membership", aliceRef, reason, nil)
		principal, err := r.SupportPrincipal(ctx, owner, true, v.Ref)
		if err != nil {
			t.Fatal(err)
		}
		change(command.RemovePlatformMembership, "suspend", false)
		change(command.ChangePlatformMembership, "restore", true)
		if err := r.CheckSupportResponse(ctx, principal, true); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("view survived membership revocation: %v", err)
		}
		check(owner, "REVOKED", true)
		if _, err := service.GetArtifact(ctx, principal, personal); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("stale principal after membership restore: %v", err)
		}
		var closed int
		if err := audit.QueryRow(ctx, `SELECT count(*) FROM control_plane.support_view_events WHERE view_ref=$1 AND actor_id=$2::uuid AND subject_id=$3::uuid AND event_kind='REVOKED'`, v.Ref, owner.ActorID, alice.ActorID).Scan(&closed); err != nil || closed != 1 {
			t.Fatalf("membership closure audit: %d %v", closed, err)
		}
		change(command.ChangePlatformMembership, "pause", false)
		owner.CredentialAuthenticatedAt = time.Now()
		start(owner, "inactive", aliceRef, reason, errs.ErrForbidden)
	})
}

// supportOIDCLogout checks that session revocation closes the active view and rejects the remaining
// download chunks, even when the previous admission and client locator still match.
// supportOIDCLogout проверяет закрытие просмотра при отзыве сессии и запрет оставшихся частей
// скачивания даже при совпадении прежнего допуска и ссылки клиента.
func supportOIDCLogout(t *testing.T) {
	r, pool, identity := standardOIDCSessionFixture(t)
	ctx := t.Context()
	identity.Operation = platformrepo.StandardOIDCResolveOperation
	binding, err := r.ResolveStandardOIDCIdentity(ctx, identity)
	if err != nil {
		t.Fatal(err)
	}
	owner := value.Principal{ActorID: binding.ActorID, AuthorityTenant: binding.OrganizationID, CredentialRevision: binding.Revision, CredentialSessionDigest: value.SessionDigest(identity.SessionID), CredentialAuthenticatedAt: binding.AuthenticatedAt, CredentialACR: "1", CredentialAMR: []string{"pwd"}, CallerWorkload: identity.CallerWorkload, Permission: "platform.command.support-view.start", CorrelationRef: "support-oidc-logout"}
	previous := owner
	identity.AuthenticatedAt = identity.AuthenticatedAt.Add(30 * time.Second)
	identity.IssuedAt = identity.IssuedAt.Add(time.Second)
	identity.TokenID = "40000000-0000-4000-8000-000000000002"
	renewed, err := r.ResolveStandardOIDCIdentity(ctx, identity)
	if err != nil || renewed.ActorID != binding.ActorID || renewed.SessionID != binding.SessionID || renewed.Revision == binding.Revision {
		t.Fatalf("second authentication in the same provider session: %v", err)
	}
	owner.CredentialRevision, owner.CredentialAuthenticatedAt = renewed.Revision, renewed.AuthenticatedAt
	identity.Subject, identity.SessionID, identity.DisplayName = "20000000-0000-4000-8000-000000000022", "30000000-0000-4000-8000-000000000022", "Synthetic support user"
	if _, err := r.ResolveStandardOIDCIdentity(ctx, identity); !errors.Is(err, errs.ErrOIDCAccessPending) {
		t.Fatal("expected pending user")
	}
	service, err := platformservice.New(r)
	if err != nil {
		t.Fatal(err)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{Query: identity.DisplayName, Page: query.Page{Size: 10}}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatal("missing user")
	}
	execute := newComponentCommandExecutor(t, ctx, service, "support-session-")
	execute(command.AddPlatformMembership, owner, "member", nil, command.PlatformMembershipInput{UserRef: subjects[0].Ref, Role: "MEMBER", Active: true})
	wrongAuth := owner
	wrongAuth.CredentialAuthenticatedAt = time.Now().Add(-1 * time.Second)
	if _, err := service.StartSupportView(ctx, wrongAuth, value.Mutation{IdempotencyKey: "support-oidc-session"}, subjects[0].Ref, "Synthetic reason"); !errors.Is(err, errs.ErrFreshAuthenticationRequired) {
		t.Fatalf("mismatched interactive session: %v", err)
	}
	view, err := service.StartSupportView(ctx, owner, value.Mutation{IdempotencyKey: "support-oidc-session"}, subjects[0].Ref, "Synthetic reason")
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.SupportPrincipal(ctx, owner, true, view.Ref)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("separate revisions of one sid", func(t *testing.T) {
		if _, err := r.ReadStandardOIDCSession(ctx, previous.AuthorityTenant, previous.ActorID, previous.CredentialRevision, false); err != nil {
			t.Fatalf("previous credential must still be valid: %v", err)
		}
		if v, err := service.GetSupportView(ctx, previous); !errors.Is(err, errs.ErrSupportViewChanged) || v != (entity.SupportView{}) {
			t.Fatalf("view status under previous credential: %v", err)
		}
		bootstrap := previous
		bootstrap.Permission = "platform.query.bootstrap.get"
		if actor, err := r.SupportPrincipal(ctx, bootstrap, true, ""); !errors.Is(err, errs.ErrSupportViewChanged) || actor.ActorID != "" {
			t.Fatalf("bootstrap under previous credential: %v", err)
		}
		if actor, err := r.SupportPrincipal(ctx, previous, true, view.Ref); !errors.Is(err, errs.ErrSupportViewChanged) || actor.ActorID != "" {
			t.Fatalf("read under previous credential: %v", err)
		}
		late := p
		late.CredentialRevision = previous.CredentialRevision
		if err := r.CheckSupportResponse(ctx, late, true); !errors.Is(err, errs.ErrSupportViewChanged) {
			t.Fatalf("disclosure under previous credential: %v", err)
		}
		key := value.Mutation{IdempotencyKey: "support-oidc-session"}
		if v, err := service.StartSupportView(ctx, previous, key, subjects[0].Ref, "Synthetic reason"); !errors.Is(err, errs.ErrSupportViewChanged) || v != (entity.SupportView{}) {
			t.Fatalf("replayed start under previous credential: %v", err)
		}
		if v, err := service.StopSupportView(ctx, previous, value.Mutation{IdempotencyKey: "support-previous-stop"}, view.Ref); !errors.Is(err, errs.ErrSupportViewChanged) || v != (entity.SupportView{}) {
			t.Fatalf("stop under previous credential: %v", err)
		}
		if err := r.RevokeStandardOIDCSession(ctx, previous.AuthorityTenant, previous.ActorID, previous.CredentialRevision); err != nil {
			t.Fatal(err)
		}
		if v, err := service.StartSupportView(ctx, owner, key, subjects[0].Ref, "Synthetic reason"); err != nil || v != view {
			t.Fatalf("replayed admission after previous credential logout: %v", err)
		}
		if err := r.CheckSupportResponse(ctx, p, true); err != nil {
			t.Fatalf("active download after previous credential logout: %v", err)
		}
	})
	for range 2 {
		if err := r.RevokeStandardOIDCSession(ctx, owner.AuthorityTenant, owner.ActorID, owner.CredentialRevision); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.CheckSupportResponse(ctx, p, true); !errors.Is(err, errs.ErrSupportViewChanged) {
		t.Fatalf("download after logout: %v", err)
	}
	var closed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM control_plane.support_views WHERE ref=$1 AND state='REVOKED' AND ended_at IS NOT NULL`, view.Ref).Scan(&closed); err != nil || closed != 1 {
		t.Fatal("support session not closed at logout")
	}
}
