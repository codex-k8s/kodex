package platform

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestBrandingComponent verifies the installed default, current authority, exact command replay, concurrency, restart reads, and reset.
// TestBrandingComponent проверяет начальное оформление, действующие полномочия, точный повтор команды, конкуренцию, чтение после рестарта и сброс.
func TestBrandingComponent(t *testing.T) {
	dsn := isolatedAssistantComponentDSN(t)
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("open disposable PostgreSQL")
	}
	defer pool.Close()
	repository, err := New(pool, "openai-codex", "unused-model", objectstoragetest.New())
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.ConfigureRoleImages(syntheticRoleImageComponentConfig()); err != nil {
		t.Fatal(err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Branding owner", CallerWorkload: "control-api-gateway", Operation: "platform.command.branding.update",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	current, err := service.GetBranding(ctx, owner)
	if err != nil || current.Version != 1 || current.DisplayName != "" || len(current.LogoPNG) != 0 || !current.CanEdit {
		t.Fatalf("read default branding: version=%d canEdit=%v err=%v", current.Version, current.CanEdit, err)
	}

	member := owner
	if err := pool.QueryRow(ctx, `INSERT INTO control_plane.subjects (organization_id,ref,issuer,external_subject_digest,display_name)
VALUES ($1::uuid,'usr_branding_member','verified-oidc-subject',repeat('b',64),'Branding member') RETURNING id`, owner.AuthorityTenant).Scan(&member.ActorID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.AddPlatformMembership, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "branding-add-member"},
		Payload: command.PlatformMembershipInput{UserRef: "usr_branding_member", Role: "MEMBER", Active: true},
	}); err != nil {
		t.Fatal(err)
	}
	if branding, err := service.GetBranding(ctx, member); err != nil || branding.CanEdit {
		t.Fatalf("member read: canEdit=%v err=%v", branding.CanEdit, err)
	}
	change := command.Command{
		Kind: command.UpdateBranding, Principal: member, Mutation: value.Mutation{IdempotencyKey: "branding-save", ExpectedVersion: &current.Version},
		Payload: command.BrandingInput{DisplayName: "Локальный пример", LogoImage: brandingJPEG(t, 12, 12)},
	}
	if _, err := service.Execute(ctx, change); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("member write: %v", err)
	}
	change.Principal = owner
	for range 2 {
		saved, err := service.Execute(ctx, change)
		if err != nil || saved.BrandingVersion != 2 {
			t.Fatalf("save or replay: version=%d err=%v", saved.BrandingVersion, err)
		}
	}
	var updates int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM control_plane.audit_events WHERE action = $1`, "controlplane.update_branding").Scan(&updates); err != nil || updates != 1 {
		t.Fatalf("branding audit count=%d err=%v", updates, err)
	}
	conflicting := change
	conflicting.Payload = command.BrandingInput{DisplayName: "Other name"}
	if _, err := service.Execute(ctx, conflicting); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("reused key mismatch: %v", err)
	}
	conflicting.Mutation.IdempotencyKey = "branding-competing-update"
	if _, err := service.Execute(ctx, conflicting); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale version: %v", err)
	}
	restarted, err := New(pool, "openai-codex", "unused-model", objectstoragetest.New())
	if err != nil {
		t.Fatal(err)
	}
	restartedService, err := platformservice.New(restarted)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := restartedService.GetBranding(ctx, member)
	if err != nil || stored.DisplayName != "Локальный пример" || stored.Version != 2 {
		t.Fatalf("read persisted presentation: version=%d err=%v", stored.Version, err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(stored.LogoPNG)); err != nil || cfg.Width != 12 || cfg.Height != 12 {
		t.Fatalf("read normalized logo: %v", err)
	}
	change.Mutation = value.Mutation{IdempotencyKey: "branding-reset", ExpectedVersion: &stored.Version}
	change.Payload = command.BrandingInput{}
	saved, err := service.Execute(ctx, change)
	if err != nil || saved.BrandingVersion != 3 {
		t.Fatalf("reset: version=%d err=%v", saved.BrandingVersion, err)
	}
	current, err = service.GetBranding(ctx, owner)
	if err != nil || current.Version != 3 || current.DisplayName != "" || len(current.LogoPNG) != 0 {
		t.Fatalf("read restored defaults: version=%d err=%v", current.Version, err)
	}
}

// TestNormalizeBrandingLogoRejectsInvalidInput verifies format, dimension, and encoded size checks before storage.
// TestNormalizeBrandingLogoRejectsInvalidInput проверяет отказ по формату, разрешению и размеру до сохранения файла.
func TestNormalizeBrandingLogoRejectsInvalidInput(t *testing.T) {
	for name, payload := range map[string][]byte{
		"svg":       []byte("<svg/>"),
		"wide":      brandingJPEG(t, brandingLogoDimension+1, 1),
		"too large": make([]byte, brandingLogoBytes+1),
		"truncated": []byte{0xff, 0xd8, 0xff},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := normalizeBrandingLogo(payload); !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("invalid logo accepted: %v", err)
			}
		})
	}
}

// brandingJPEG encodes a small synthetic raster fixture with no production data.
// brandingJPEG кодирует небольшое синтетическое изображение без данных рабочих стендов.
func brandingJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}
