package app

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/internal-rpc-authority/internal/repository/kubernetes/pitr"
)

// TestReviewedRestoreConfig requires a nonzero reviewed digest and rejects drift before either specialized RPC.
// RU: TestReviewedRestoreConfig требует непустой подтверждённый отпечаток и блокирует подмену до обоих специализированных RPC.
func TestReviewedRestoreConfig(t *testing.T) {
	const prefix = "INTERNAL_RPC_AUTHORITY_"
	const digest = prefix + "EXPECTED_BACKUP_MANIFEST_SHA256"
	for key, value := range map[string]string{
		"RESTORE_ID":              "10000000-0000-4000-8000-000000000001",
		"IDEMPOTENCY_KEY":         "10000000-0000-4000-8000-000000000002",
		"CORRELATION_ID":          "10000000-0000-4000-8000-000000000003",
		"CNPG_BACKUP_NAME":        "internal-rpc-authority-backup",
		"CNPG_BARMAN_OBJECT_NAME": "internal-rpc-authority-backup",
		"RECOVERY_TARGET":         "2026-10-25T01:02:03Z",
	} {
		t.Setenv(prefix+key, value)
	}
	for _, action := range []string{"prepare", "complete"} {
		t.Setenv(prefix+"RESTORE_ACTION", action)
		t.Setenv(digest, "")
		original, err := LoadRestoreOperatorConfig()
		if err != nil || original.Action != action || original.verifyManifest(pitr.BackupManifest{}) != nil {
			t.Fatal("original restore changed")
		}
		t.Setenv(prefix+"RESTORE_ACTION", action+"-reviewed")
		for _, invalid := range []string{"", strings.Repeat("0", 64), strings.Repeat("z", 64)} {
			t.Setenv(digest, invalid)
			if _, err := LoadRestoreOperatorConfig(); err == nil {
				t.Fatal("unreviewed restore accepted")
			}
		}
		expected := strings.Repeat("a", 64)
		t.Setenv(digest, expected)
		cfg, err := LoadRestoreOperatorConfig()
		if err != nil || cfg.Action != action || cfg.verifyManifest(pitr.BackupManifest{DigestSHA256: expected}) != nil ||
			cfg.verifyManifest(pitr.BackupManifest{DigestSHA256: strings.Repeat("b", 64)}) == nil {
			t.Fatal("reviewed manifest mismatch")
		}
	}
}
