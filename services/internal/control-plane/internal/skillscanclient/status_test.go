package skillscanclient

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestSignatureStatusBoundaries fixes the exact instants shared by streaming and admission.
// TestSignatureStatusBoundaries закрепляет единые для проверки и допуска границы срока базы.
func TestSignatureStatusBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for age, want := range map[time.Duration]string{
		-24*time.Hour - time.Second: "FUTURE", -24 * time.Hour: "READY",
		6*24*time.Hour - time.Second: "READY", 6 * 24 * time.Hour: "EXPIRING",
		7 * 24 * time.Hour: "EXPIRING", 7*24*time.Hour + time.Second: "STALE",
	} {
		got := signatureStatus("ClamAV 1.5.4/28127/"+now.Add(-age).Format(time.ANSIC), now)
		if got.ScannerStatus != want || got.SignatureVersion != "28127" {
			t.Errorf("age %v: got %+v", age, got)
		}
	}
	for _, raw := range []string{"", "ClamAV 1.5.4/0/" + now.Format(time.ANSIC), "ClamAV 1.5.4/1/invalid", "invalid/1/" + now.Format(time.ANSIC)} {
		if got := signatureStatus(raw, now); got.ScannerStatus != "UNAVAILABLE" || got.SignatureVersion != "" {
			t.Errorf("invalid reply produced %+v", got)
		}
	}
}

// TestReadyRecoversFromStaleEngine proves that the next probe observes a new database without a restart.
// TestReadyRecoversFromStaleEngine подтверждает восстановление на следующей проверке без перезапуска.
func TestReadyRecoversFromStaleEngine(t *testing.T) {
	now := time.Now().UTC()
	socket, streamed := streamScannerFixture(t, []string{"ClamAV 1/100/" + now.Add(-8*24*time.Hour).Format(time.ANSIC), "ClamAV 1/101/" + now.Format(time.ANSIC)}, "")
	client, err := New(socket, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if client.Ready(t.Context()) == nil || client.Ready(t.Context()) != nil || streamed.Load() != 0 {
		t.Fatal("probe ignored loaded signatures or started a stream")
	}
}

// TestReadUpdate rejects invalid records atomically without changing the engine verdict.
// TestReadUpdate отвергает повреждённые записи целиком и не меняет вердикт движка.
func TestReadUpdate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".kodex-update")
	valid := "CDN_BLOCKED 1798500000 1798490000 1798586400 28226\n"
	base := value.ArtifactScannerStatus{ScannerStatus: "STALE", UpdaterStatus: "UNKNOWN"}
	for _, line := range []string{"", "arbitrary 1 1 1 1", "UPDATED 1 1 1 raw", valid + valid, "STALE 1 0 999999999999 0"} {
		if err := os.WriteFile(path, []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
		got := base
		readUpdate(dir, &got)
		if got != base {
			t.Fatalf("invalid record changed status: %+v", got)
		}
	}
	if err := os.WriteFile(path, []byte(valid), 0600); err != nil {
		t.Fatal(err)
	}
	got := base
	readUpdate(dir, &got)
	if got.ScannerStatus != "STALE" || got.UpdaterStatus != "CDN_BLOCKED" || got.UpdateAttempt == "" || got.UpdateSuccess == "" || got.UpdateNext == "" || got.DownloadedVersion != "28226" {
		t.Fatalf("incomplete record: %+v", got)
	}
}
