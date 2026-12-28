package main

import (
	"io/fs"
	"testing"
)

// TestBackupACLScope covers every registered version and excludes unknown statements from reviewed execution.
// RU: TestBackupACLScope проверяет все зарегистрированные версии и запрещает неизвестные команды при подтверждении.
func TestBackupACLScope(t *testing.T) {
	files, err := fs.Glob(workspaceBackupStatements, "workspace_backup_sql/restore_*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("restore profiles unavailable")
	}
	for _, name := range files {
		raw, err := workspaceBackupStatements.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		all, targets, err := backupACLScope(string(raw))
		if err != nil || all == (len(targets) > 0) {
			t.Fatalf("missing repair scope for %s", name)
		}
	}
	if _, _, err := backupACLScope(""); err == nil {
		t.Fatal("unregistered statement accepted")
	}
}
