package clamavsettings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// TestOwnerMirrorSettings exercises a change, safe replay, stale write denial, and local projection.
// TestOwnerMirrorSettings проверяет изменение, повтор, отказ старой версии и локальную проекцию.
func TestOwnerMirrorSettings(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ConfigMap, Namespace: Namespace}})
	maps := client.CoreV1().ConfigMaps(Namespace)
	directory := t.TempDir()
	mirror := "https://mirror.example.invalid/signatures"
	store, err := newStore(maps, directory, officialMirror+","+mirror, "required", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	spec := entity.ArtifactScanningSpec{MirrorURL: mirror, ScanTimeoutSeconds: 30, ArtifactMode: "disabled", FileSizeLimitMib: 20, DeliverySizeLimitMib: 2}
	initial, err := store.Get(ctx)
	if err != nil || initial.Version != 1 || initial.ObservedVersion != 1 || initial.ArtifactMode != "required" || initial.FileSizeLimitMib != 512 || initial.DeliverySizeLimitMib != 8 {
		t.Fatalf("unexpected bootstrap: %+v %v", initial, err)
	}
	saved, err := store.Update(ctx, spec, 1, "actor-example", "operation-1")
	if err != nil || saved.Version != 2 || saved.ObservedVersion != 1 || saved.ArtifactScanningSpec != spec {
		t.Fatalf("unexpected saved desired state: %+v %v", saved, err)
	}
	same, err := store.Update(ctx, spec, 1, "actor-example", "operation-1")
	if err != nil || same.Version != 2 {
		t.Fatalf("exact replay failed: %+v %v", same, err)
	}
	if _, err := store.Update(ctx, spec, 1, "another-actor", "operation-1"); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("actor-bound replay accepted: %v", err)
	}
	altered := spec
	altered.ScanTimeoutSeconds = 31
	if _, err := store.Update(ctx, altered, 1, "actor-example", "operation-1"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("same key with new inputs accepted: %v", err)
	}
	if _, err := store.Update(ctx, altered, 1, "actor-example", "operation-2"); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale settings accepted: %v", err)
	}
	altered.MirrorURL = "https://outside.example.invalid"
	if _, err := store.Update(ctx, altered, 2, "actor-example", "operation-3"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("unapproved mirror accepted: %v", err)
	}
	object, err := maps.Get(ctx, ConfigMap, metav1.GetOptions{})
	if err != nil || !strings.Contains(object.Data[updaterKey], "PrivateMirror "+mirror+"\n") || !strings.Contains(object.Data[updaterKey], "TestDatabases yes\n") {
		t.Fatalf("freshclam projection missing: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, settingsKey), []byte(object.Data[settingsKey]), 0o600); err != nil {
		t.Fatal(err)
	}
	actual, err := store.Get(ctx)
	if err != nil || actual.ObservedVersion != actual.Version {
		t.Fatalf("effective version not observed: %+v %v", actual, err)
	}
	reconfigured, err := newStore(maps, directory, officialMirror, "required", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// The administrator can repair a selection dropped from the new deployment allowlist.
	actual, err = reconfigured.Get(ctx)
	if err != nil || actual.MirrorURL != mirror || len(actual.Mirrors) != 1 {
		t.Fatalf("old selection cannot be read for repair: %+v %v", actual, err)
	}
	spec.MirrorURL, spec.ArtifactMode = officialMirror, "required"
	if _, err := reconfigured.Update(ctx, spec, 2, "actor-example", "operation-4"); err != nil {
		t.Fatal(err)
	}
}

// TestMirrorURLRejectsAmbiguousDestinations prevents address, path and scheme confusion.
// TestMirrorURLRejectsAmbiguousDestinations проверяет строгий разбор адреса, пути и схемы.
func TestMirrorURLRejectsAmbiguousDestinations(t *testing.T) {
	for _, raw := range []string{
		"http://mirror.example.invalid", "https://mirror.example.invalid:443",
		"https://127.0.0.1", "https://[::1]", "https://token@mirror.example.invalid",
		"https://mirror.example.invalid/path?query", "https://mirror.example.invalid/path#",
		"https://mirror.example.invalid/%2f", "https://mirror.example.invalid/a/../b",
		"https://mirror.example.invalid/path/", "https://mirror.example.invalid\nPrivateMirror another.example.invalid",
	} {
		if validMirror(raw) {
			t.Fatalf("ambiguous mirror accepted: %q", raw)
		}
	}
}

// TestBadProjectionCannotDisableScanning ensures a corrupt update is never treated as safe input.
// TestBadProjectionCannotDisableScanning проверяет закрытый отказ повреждённой проекции.
func TestBadProjectionCannotDisableScanning(t *testing.T) {
	client := fake.NewSimpleClientset()
	dir := t.TempDir()
	store, err := newStore(client.CoreV1().ConfigMaps(Namespace), dir, officialMirror, "required", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, settingsKey), []byte(`{"artifactMode":"disabled","version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Effective(); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("malformed file accepted: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.Get(ctx); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("missing config map accepted: %v", err)
	}
}

// TestFileLimitSettings verifies legacy defaults, authoritative reads ahead of volume propagation and atomic preservation by older clients.
// TestFileLimitSettings проверяет исходные лимиты, чтение до обновления проекции и атомарное сохранение настроек старыми клиентами.
func TestFileLimitSettings(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ConfigMap, Namespace: Namespace},
		Data: map[string]string{
			settingsKey: `{"mirrorUrl":"https://database.clamav.net","artifactMode":"required","scanTimeoutSeconds":60,"version":2,"priorVersion":1,"lastKey":"` + strings.Repeat("a", 64) + `"}`,
			updaterKey:  updaterConfig(officialMirror),
		},
	})
	maps := client.CoreV1().ConfigMaps(Namespace)
	store, err := newStore(maps, t.TempDir(), officialMirror, "required", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := store.Get(ctx)
	if err != nil || initial.Version != 2 || initial.FileSizeLimitMib != 512 || initial.DeliverySizeLimitMib != 8 {
		t.Fatalf("invalid legacy recovery: %+v %v", initial, err)
	}
	spec := initial.ArtifactScanningSpec
	for _, tc := range []struct{ file, delivery int32 }{{-1, 8}, {513, 8}, {512, -1}, {512, 9}} {
		bad := spec
		bad.FileSizeLimitMib, bad.DeliverySizeLimitMib = tc.file, tc.delivery
		if _, err := store.Update(ctx, bad, 2, "owner", "size"); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("accepted out-of-range file budgets: %+v", tc)
		}
	}
	spec.FileSizeLimitMib, spec.DeliverySizeLimitMib = 1, 1
	if _, err := store.Update(ctx, spec, 2, "owner", "size"); err != nil {
		t.Fatal(err)
	}
	active, err := store.Get(ctx)
	if err != nil || active.Version != 3 || active.ObservedVersion != 1 || active.ArtifactScanningSpec != spec {
		t.Fatalf("desired limits depended on local volume: %+v %v", active, err)
	}
	if _, err := store.Update(ctx, initial.ArtifactScanningSpec, 2, "owner", "size"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("different limits replayed: %v", err)
	}
	legacy := spec
	legacy.FileSizeLimitMib, legacy.DeliverySizeLimitMib, legacy.ScanTimeoutSeconds = 0, 0, 45
	updated, err := store.Update(ctx, legacy, 3, "owner", "timeout")
	if err != nil || updated.Version != 4 || updated.FileSizeLimitMib != 1 || updated.DeliverySizeLimitMib != 1 || updated.ScanTimeoutSeconds != 45 {
		t.Fatalf("omitted limits were reset: %+v %v", updated, err)
	}
	replay, err := store.Update(ctx, legacy, 3, "owner", "timeout")
	if err != nil || replay.Version != 4 || replay.ArtifactScanningSpec != updated.ArtifactScanningSpec {
		t.Fatalf("legacy replay failed: %+v %v", replay, err)
	}
	object, err := maps.Get(ctx, ConfigMap, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	object.Data[settingsKey] = strings.Replace(object.Data[settingsKey], `"fileSizeLimitMib":1`, `"fileSizeLimitMib":513`, 1)
	if _, err := maps.Update(ctx, object, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("corrupted authoritative configuration accepted: %v", err)
	}
}
