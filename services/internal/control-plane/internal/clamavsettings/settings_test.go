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
	spec := entity.ArtifactScanningSpec{MirrorURL: mirror, ScanTimeoutSeconds: 30, ArtifactMode: "disabled"}
	initial, err := store.Get(ctx)
	if err != nil || initial.Version != 1 || initial.ObservedVersion != 1 || initial.ArtifactMode != "required" {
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
