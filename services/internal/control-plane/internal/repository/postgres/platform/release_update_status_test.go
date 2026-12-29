package platform

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestReleaseUpdateProjection rejects stale, ambiguous and incompatible report shapes before rendering version claims.
// TestReleaseUpdateProjection отклоняет устаревшие, неоднозначные и некорректные отчёты до показа версий.
func TestReleaseUpdateProjection(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	report := releaseProjection{
		Schema: releaseProjectionSchema, CheckedAt: now.Format(releaseProjectionTimeFormat),
		Status: "SAME_SCHEMA_CANDIDATE", Channel: "rc", CurrentTag: "v1.0.0", CandidateTag: "v1.1.0-rc.2",
	}
	data := encodeReleaseProjectionFixture(t, report)
	fresh := decodeReleaseUpdateStatus(data, now.Add(30*time.Minute))
	if fresh.Status != report.Status || fresh.CandidateTag != report.CandidateTag || !fresh.CheckedAt.Equal(now) {
		t.Fatal("fresh verified release observation was lost")
	}
	for _, readAt := range []time.Time{now.Add(-time.Millisecond), now.Add(2*time.Hour + time.Millisecond)} {
		stale := decodeReleaseUpdateStatus(data, readAt)
		if stale.Status != "STALE_CHECK" || stale.CurrentTag != "" || stale.CandidateTag != "" {
			t.Fatal("stale release exposed version claims")
		}
	}
	for _, body := range []string{
		strings.Replace(string(data), `"channel":"rc"`, `"channel":"stable"`, 1),
		strings.Replace(string(data), `"channel":"rc"`, `"channel":"rc","channel":"rc"`, 1),
		strings.Replace(string(data), `"channel":"rc"`, `"channel":"rc","unexpected":"extra"`, 1),
		strings.Replace(string(data), `"status":"SAME_SCHEMA_CANDIDATE"`, `"status":"CHECK_FAILED"`, 1),
		string(data) + "\n{}",
	} {
		if invalid := decodeReleaseUpdateStatus([]byte(body), now); invalid.Status != "REPORT_UNAVAILABLE" || invalid.CandidateTag != "" {
			t.Fatal("invalid release projection was disclosed")
		}
	}
}

// TestPreviewReleaseUpdateProjection keeps preview installations comparable but requires exact preview selection.
// TestPreviewReleaseUpdateProjection разрешает сравнение установленных предварительных версий и требует точного выбора таких выпусков.
func TestPreviewReleaseUpdateProjection(t *testing.T) {
	for _, tag := range []string{"v0.1.0-prealpha.11", "v0.1.0-beta.1"} {
		report := releaseProjection{Status: "SAME_SCHEMA_CANDIDATE", Channel: "rc", CurrentTag: tag, CandidateTag: "v0.1.0-rc.1"}
		if !validReleaseProjection(report) {
			t.Fatal("ordered installed version rejected")
		}
		report.Status = "INSTALLED_VERSION_UNKNOWN"
		if validReleaseProjection(report) {
			t.Fatal("ordered installed version treated as unknown")
		}
		report.Status, report.CurrentTag, report.CandidateTag = "SAME_SCHEMA_CANDIDATE", "v0.0.9", tag
		if validReleaseProjection(report) {
			t.Fatal("automatic preview accepted")
		}
		report.SelectedTag = tag
		if !validReleaseProjection(report) {
			t.Fatal("explicit preview rejected")
		}
		report.Channel = "stable"
		if validReleaseProjection(report) {
			t.Fatal("preview accepted in stable channel")
		}
	}
}

// TestExplicitReleaseUpdateProjection confirms manual selection works without an ordered installed version.
// TestExplicitReleaseUpdateProjection проверяет ручной выбор при отсутствии упорядочиваемой установленной версии.
func TestExplicitReleaseUpdateProjection(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	name := "preview/team#12"
	report := releaseProjection{
		Schema: releaseProjectionSchema, CheckedAt: now.Format(releaseProjectionTimeFormat),
		Status: "SAME_SCHEMA_CANDIDATE", Channel: "rc", CandidateTag: name, SelectedTag: name,
	}
	if result := decodeReleaseUpdateStatus(encodeReleaseProjectionFixture(t, report), now); result.Status != report.Status || result.CandidateTag != name {
		t.Fatal("explicit release observation was lost")
	}

	report.SelectedTag = "different"
	if result := decodeReleaseUpdateStatus(encodeReleaseProjectionFixture(t, report), now); result.Status != "REPORT_UNAVAILABLE" {
		t.Fatal("mismatched explicit release observation was accepted")
	}
}

// TestAdministrationReleaseUpdateComponent reads a real projected file through the normal owner query and denies member and project-scoped disclosure.
// TestAdministrationReleaseUpdateComponent читает проекцию штатным запросом владельца и закрывает её для участника и области проекта.
func TestAdministrationReleaseUpdateComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, _, err := newRunComponentFixture(t, ctx, pool, false)
	if err != nil {
		t.Fatal(err)
	}
	owner.Permission = "platform.query.administration.get"
	reportPath := filepath.Join(t.TempDir(), "status.json")
	repository.ConfigureReleaseUpdateStatus(reportPath)

	bootstrap, err := service.GetBootstrapState(ctx, owner)
	if err != nil || !slices.Contains(bootstrap.NextActions, "EDIT") {
		t.Fatal("administration link missing for owner", err)
	}
	status, err := service.GetAdministration(ctx, owner)
	if err != nil || status.ReleaseUpdate == nil || status.ReleaseUpdate.Status != "NOT_CHECKED" {
		t.Fatal("owner did not see the initial check status", err)
	}
	report := releaseProjection{
		Schema: releaseProjectionSchema, CheckedAt: time.Now().UTC().Format(releaseProjectionTimeFormat),
		Status: "SCHEMA_CHANGE_REQUIRES_PLAN", Channel: "stable", CurrentTag: "v1.0.0", CandidateTag: "v1.1.0",
	}
	if err := os.WriteFile(reportPath, encodeReleaseProjectionFixture(t, report), 0o444); err != nil {
		t.Fatal(err)
	}
	status, err = service.GetAdministration(ctx, owner)
	if err != nil || status.ReleaseUpdate == nil || status.ReleaseUpdate.CandidateTag != report.CandidateTag || status.ReleaseUpdate.Status != report.Status {
		t.Fatal("owner did not see the new projection", err)
	}

	observation, err := service.GetReleaseUpdateObservation(ctx, owner)
	if err != nil || observation.Report != *status.ReleaseUpdate {
		t.Fatal("narrow authorized read differed from administration", err)
	}

	member := owner
	const memberRef = "usr_release_status_member"
	if err := pool.QueryRow(ctx, `INSERT INTO control_plane.subjects (organization_id,ref,issuer,external_subject_digest,display_name)
VALUES ($1::uuid,$2,'verified-oidc-subject',repeat('c',64),'Release status member') RETURNING id`, owner.AuthorityTenant, memberRef).Scan(&member.ActorID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.AddPlatformMembership, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "release-status-member"},
		Payload: command.PlatformMembershipInput{UserRef: memberRef, Role: "MEMBER", Active: true},
	}); err != nil {
		t.Fatal(err)
	}
	projectScoped := owner
	projectScoped.ProjectRef = "prj_release_status"
	for _, actor := range []value.Principal{member, projectScoped} {
		bootstrap, err := service.GetBootstrapState(ctx, actor)
		if err != nil || slices.Contains(bootstrap.NextActions, "EDIT") {
			t.Fatal("unexpected bootstrap for restricted actor", err)
		}
		state, err := service.GetAdministration(ctx, actor)
		if (!errors.Is(err, errs.ErrForbidden) && !errors.Is(err, errs.ErrNotFound)) || state.Assistant.Ref != "" || state.ReleaseUpdate != nil || len(state.Incidents) != 0 || state.Profile != "" {
			t.Fatal("restricted actor received administrative data or an unexpected error", err)
		}
		observed, err := service.GetReleaseUpdateObservation(ctx, actor)
		if observed != (platformrepo.ReleaseUpdateObservation{}) || (!errors.Is(err, errs.ErrForbidden) && !errors.Is(err, errs.ErrNotFound)) {
			t.Fatal("narrow observation disclosed data without organization eligibility", err)
		}
	}

	if err := os.Remove(reportPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reportPath, []byte(`{"invalid":true}`), 0o444); err != nil {
		t.Fatal(err)
	}
	status, err = service.GetAdministration(ctx, owner)
	if err != nil || status.ReleaseUpdate == nil || *status.ReleaseUpdate != (platformrepo.ReleaseUpdate{Status: "REPORT_UNAVAILABLE"}) {
		t.Fatal("invalid projection did not produce the report error", err)
	}
}

// encodeReleaseProjectionFixture builds the exact compact schema also produced by the scheduler.
// encodeReleaseProjectionFixture формирует тот же компактный контракт, который пишет проверяющая команда.
func encodeReleaseProjectionFixture(t *testing.T, report releaseProjection) []byte {
	t.Helper()
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
