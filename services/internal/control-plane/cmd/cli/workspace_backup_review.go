package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// inspectBackupACLCommand obtains a catalog-only summary under a read-only transaction.
	// RU: inspectBackupACLCommand читает только системные каталоги в транзакции без права записи.
	inspectBackupACLCommand = "inspect-workspace-backup-acl"
	// repairBackupACLCommand admits only the independently reviewed catalog and fixed repair statement.
	// RU: repairBackupACLCommand допускает только согласованный каталог и штатный SQL восстановления.
	repairBackupACLCommand = "restore-workspace-backup-acl-reviewed"
)

// backupACLPlan reports direct grants for the named reader without exposing connection details or unrelated roles.
// RU: backupACLPlan сообщает прямые права читателя без раскрытия параметров соединения и посторонних ролей.
type backupACLPlan struct {
	Target   string   `json:"target"`
	Version  int64    `json:"version"`
	Digest   string   `json:"digest"`
	Expected int      `json:"expected"`
	Missing  []string `json:"missing"`
}

// backupACLScope projects only the two registered families of embedded repair statements into catalog filters.
// RU: backupACLScope преобразует в фильтры каталогов только две известные группы встроенных команд восстановления.
func backupACLScope(statement string) (bool, []string, error) {
	if regexp.MustCompile(`(?m)^GRANT\s+SELECT\s+ON\s+ALL TABLES IN SCHEMA public, control_plane TO kodex_backup_reader;$`).MatchString(statement) &&
		regexp.MustCompile(`(?m)^GRANT\s+USAGE, SELECT\s+ON\s+ALL SEQUENCES IN SCHEMA public, control_plane TO kodex_backup_reader;$`).MatchString(statement) {
		return true, nil, nil
	}
	var names []string
	for _, grant := range regexp.MustCompile(`(?m)^GRANT SELECT ON\s+([a-z0-9_.,\s]+)\s+TO kodex_backup_reader;`).FindAllStringSubmatch(statement, -1) {
		for _, name := range strings.Split(grant[1], ",") {
			names = append(names, strings.TrimSpace(name))
		}
	}
	if len(names) == 0 {
		return false, nil, errors.New("unsupported backup ACL scope")
	}
	sort.Strings(names)
	return false, names, nil
}

// inspectBackupACL binds versions, SQL bytes and the exact database and privilege preimage in the caller's transaction.
// RU: inspectBackupACL закрепляет версию, байты SQL, базу и исходные права в транзакции вызывающего.
func inspectBackupACL(ctx context.Context, tx *sql.Tx) (backupACLPlan, []byte, error) {
	plan := backupACLPlan{Missing: []string{}}
	selector, err := workspaceBackupStatements.ReadFile("workspace_backup_sql/version.sql")
	if err != nil {
		return plan, nil, err
	}
	if err := tx.QueryRowContext(ctx, string(selector)).Scan(&plan.Version); err != nil {
		return plan, nil, err
	}
	file, err := workspaceBackupRestoreFile(plan.Version)
	if err != nil {
		return plan, nil, err
	}
	statement, err := workspaceBackupStatements.ReadFile("workspace_backup_sql/" + file)
	if err != nil {
		return plan, nil, err
	}
	all, names, err := backupACLScope(string(statement))
	if err != nil {
		return plan, nil, err
	}
	query, err := workspaceBackupStatements.ReadFile("workspace_backup_sql/inspect_acl.sql")
	if err != nil {
		return plan, nil, err
	}
	rows, err := tx.QueryContext(ctx, string(query), all, strings.Join(names, ","))
	if err != nil {
		return plan, nil, err
	}
	defer rows.Close()
	hash, target := sha256.New(), sha256.New()
	encoder := json.NewEncoder(io.MultiWriter(hash, target))
	if err := encoder.Encode([]any{plan.Version, sha256.Sum256(statement)}); err != nil {
		return plan, nil, err
	}
	for rows.Next() {
		var label, privilege, identity, acl string
		var granted bool
		if err := rows.Scan(&label, &privilege, &granted, &acl, &identity); err != nil {
			return plan, nil, err
		}
		if err := encoder.Encode([]any{label, privilege, identity}); err != nil {
			return plan, nil, err
		}
		if err := json.NewEncoder(hash).Encode([]any{acl, granted}); err != nil {
			return plan, nil, err
		}
		plan.Expected++
		if !granted {
			plan.Missing = append(plan.Missing, privilege+" "+label)
		}
	}
	if err := rows.Err(); err != nil {
		return plan, nil, err
	}
	if (!all && plan.Expected != len(names)+1) || (all && plan.Expected < 7) {
		return plan, nil, errors.New("backup ACL scope unavailable")
	}
	plan.Target = fmt.Sprintf("%x", target.Sum(nil))
	plan.Digest = fmt.Sprintf("%x", hash.Sum(nil))
	return plan, statement, nil
}

// reviewedBackupACL previews without running repair SQL and checks the same catalog before and after the confirmed write.
// RU: reviewedBackupACL показывает план без выполнения SQL ремонта и сверяет тот же каталог до и после подтверждённой записи.
func reviewedBackupACL(ctx context.Context, database *sql.DB, command, expected string, output io.Writer) error {
	inspect := command == inspectBackupACLCommand
	if (!inspect && (command != repairBackupACLCommand || len(expected) != 64)) || (inspect && expected != "") {
		return errors.New("invalid backup ACL review")
	}
	bounded, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	tx, err := database.BeginTx(bounded, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: inspect})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !inspect {
		lock, err := workspaceBackupStatements.ReadFile("workspace_backup_sql/lock_acl.sql")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(bounded, string(lock)); err != nil {
			return err
		}
	}
	plan, statement, err := inspectBackupACL(bounded, tx)
	if err != nil {
		return err
	}
	if !inspect {
		if plan.Digest != expected || len(plan.Missing) == 0 {
			return errors.New("reviewed backup ACL changed")
		}
		if _, err := tx.ExecContext(bounded, string(statement)); err != nil {
			return err
		}
		after, _, err := inspectBackupACL(bounded, tx)
		if err != nil {
			return err
		}
		if after.Target != plan.Target || after.Version != plan.Version || after.Expected != plan.Expected || len(after.Missing) != 0 {
			return errors.New("backup ACL repair readback mismatch")
		}
		plan = after
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(plan)
}
