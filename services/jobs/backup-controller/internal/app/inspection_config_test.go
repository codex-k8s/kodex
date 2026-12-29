package app

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// TestInspectionCommandsRequireExactReleaseAndOwnerLocators checks the real CLI configuration registry without reading credential files or invoking storage.
// TestInspectionCommandsRequireExactReleaseAndOwnerLocators проверяет настоящий CLI-реестр без чтения credential files либо обращения к хранилищу.
func TestInspectionCommandsRequireExactReleaseAndOwnerLocators(t *testing.T) {
	t.Setenv("DEPLOYMENT_ENVIRONMENT", "staging")
	t.Setenv("BACKUP_CONTROLLER_RELEASE_REVISION", "sha256:"+strings.Repeat("a", 64))
	t.Setenv("BACKUP_CONTROLLER_BACKUP_ID", "20261025T000000Z-0123456789abcdef")
	t.Setenv("BACKUP_CONTROLLER_RESTORE_ID", "qa-restore-test")
	t.Setenv("BACKUP_CONTROLLER_EXPECTED_APPROVAL_ID", "qa-approval-test")
	t.Setenv("BACKUP_CONTROLLER_EXPECTED_TARGET_SHA256", "sha256:"+strings.Repeat("b", 64))
	for _, command := range []string{"list-verified", "inspect-candidate", "inspect-backup", "inspect-restore-drill", "inspect-restore-targets", "inspect-restore-cleanup", "cleanup-restore-drill"} {
		configuration, err := loadConfig(command)
		if err != nil {
			t.Fatalf("registered command rejected: %s: %v", command, err)
		}
		configuration.ReleaseRevision = "sha256:" + strings.Repeat("0", 64)
		if configuration.validate(command) == nil {
			t.Fatal("placeholder release became executable")
		}
	}
	configuration, err := loadConfig("inspect-restore-drill")
	if err != nil {
		t.Fatal(err)
	}
	for _, defect := range []string{"backup", "restore", "approval", "target"} {
		invalid := configuration
		switch defect {
		case "backup":
			invalid.BackupID = "../foreign"
		case "restore":
			invalid.RestoreID = ""
		case "approval":
			invalid.ExpectedApprovalID = ""
		case "target":
			invalid.ExpectedTargetSHA256 = ""
		}
		if invalid.validate("inspect-restore-drill") == nil {
			t.Fatal("missing or unsafe owner locator accepted")
		}
	}
}

// TestReviewedVerificationCommand rejects missing or misplaced pins instead of silently running a different action.
// TestReviewedVerificationCommand отклоняет потерянный отпечаток и подмену команды до первого обращения к S3.
func TestReviewedVerificationCommand(t *testing.T) {
	t.Setenv("DEPLOYMENT_ENVIRONMENT", "staging")
	t.Setenv("BACKUP_CONTROLLER_RELEASE_REVISION", "sha256:"+strings.Repeat("a", 64))
	t.Setenv("BACKUP_CONTROLLER_BACKUP_ID", "20261025T000000Z-0123456789abcdef")
	for _, pin := range []string{"", "wrong"} {
		t.Setenv("BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256", pin)
		if _, err := loadConfig("verify-reviewed"); err == nil {
			t.Fatal("missing or malformed digest accepted")
		}
	}
	t.Setenv("BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256", "sha256:"+strings.Repeat("b", 64))
	if _, err := loadConfig("verify-reviewed"); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig("verify"); err == nil {
		t.Fatal("unbound verification with a pinned digest accepted")
	}
	t.Setenv("BACKUP_CONTROLLER_BACKUP_ID", "")
	if _, err := loadConfig("verify-reviewed"); err == nil {
		t.Fatal("no locator")
	}
}

// TestReviewedControllerCommands rejects implicit approval while preserving existing scheduler and one-shot commands.
// RU: TestReviewedControllerCommands исключает неявное подтверждение и сохраняет действующие команды планировщика и разового запуска.
func TestReviewedControllerCommands(t *testing.T) {
	t.Setenv("DEPLOYMENT_ENVIRONMENT", "staging")
	t.Setenv("BACKUP_CONTROLLER_RELEASE_REVISION", "sha256:"+strings.Repeat("b", 64))
	const pin = "BACKUP_CONTROLLER_REVIEWED_RETENTION_SHA256"
	for _, digest := range []string{"", "invalid", "sha256:" + strings.Repeat("c", 64)} {
		t.Setenv(pin, digest)
		for _, command := range []string{"serve", "retain", "backup", "restore-drill", "inspect-backup-policy", "inspect-retention", "retain-reviewed", "backup-reviewed"} {
			reviewed := command == "retain-reviewed" || command == "backup-reviewed"
			allowed := reviewed && strings.HasPrefix(digest, "sha256:") || !reviewed && digest == ""
			if _, err := loadConfig(command); (err == nil) != allowed {
				t.Fatalf("unexpected approval for %s", command)
			}
		}
	}
	t.Setenv(pin, "")
	if _, err := loadConfig("restore-drill-reviewed"); err == nil {
		t.Fatal("restore without expected pins accepted")
	}
	t.Setenv("BACKUP_CONTROLLER_BACKUP_ID", "20261025T000000Z-0123456789abcdef")
	t.Setenv("BACKUP_CONTROLLER_RESTORE_ID", "qa-restore")
	t.Setenv("BACKUP_CONTROLLER_EXPECTED_APPROVAL_ID", "qa-approval")
	t.Setenv("BACKUP_CONTROLLER_EXPECTED_TARGET_SHA256", "sha256:"+strings.Repeat("c", 64))
	t.Setenv("BACKUP_CONTROLLER_EXPECTED_APPROVAL_EXPIRY", "2030-01-01T00:00:00Z")
	if _, err := loadConfig("restore-drill-reviewed"); err == nil {
		t.Fatal("missing restore manifest version accepted")
	}
	t.Setenv("BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256", "sha256:"+strings.Repeat("d", 64))
	if _, err := loadConfig("restore-drill-reviewed"); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig("restore-drill"); err == nil {
		t.Fatal("reviewed expiry used for legacy command")
	}
	t.Setenv("DEPLOYMENT_ENVIRONMENT", "production")
	if _, err := loadConfig("restore-drill-reviewed"); err == nil {
		t.Fatal("reviewed staging job allowed in production")
	}
	t.Setenv("DEPLOYMENT_ENVIRONMENT", "staging")
	t.Setenv("BACKUP_CONTROLLER_EXPECTED_APPROVAL_EXPIRY", "")
	if _, err := loadConfig("restore-drill-reviewed"); err == nil {
		t.Fatal("missing approval expiry accepted")
	}
}

// TestReviewedResultPreservesPartialBackup verifies that failures stay failures without leaking the underlying storage error.
// RU: TestReviewedResultPreservesPartialBackup проверяет сохранение ошибки и ID без выдачи диагностики хранилища.
func TestReviewedResultPreservesPartialBackup(t *testing.T) {
	t.Parallel()
	var output strings.Builder
	failure := errors.New("private storage error")
	encoder := json.NewEncoder(&output)
	if err := writeReviewedResult(encoder, "", "review", failure); !errors.Is(err, failure) || output.Len() != 0 {
		t.Fatal("unverified receipt published")
	}
	if err := writeReviewedResult(encoder, "verified", "review", failure); !errors.Is(err, failure) {
		t.Fatal("partial result marked successful")
	}
	if strings.TrimSpace(output.String()) != `{"backupId":"verified","digest":"review","status":"BACKUP_VERIFIED_RETENTION_UNCONFIRMED"}` {
		t.Fatal("incorrect partial receipt")
	}
	output.Reset()
	if err := writeReviewedResult(encoder, "verified", "review", nil); err != nil ||
		strings.TrimSpace(output.String()) != `{"backupId":"verified","digest":"review"}` {
		t.Fatal("successful response changed")
	}
}
