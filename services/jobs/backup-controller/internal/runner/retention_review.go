package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/manifest"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/retention"
)

// RetentionScope binds one interactive cleanup to the same repository, operation and retention thresholds.
// RU: RetentionScope связывает одну интерактивную очистку с тем же репозиторием, действием и порогами хранения.
type RetentionScope struct {
	Policy      Policy
	Environment string
	Prefix      string
	Backup      bool
}

// RetentionReview exposes exact removal IDs, source aliases and an opaque digest, excluding private storage locators.
// RU: RetentionReview показывает точные ID удаления, имена источников и отпечаток без закрытых адресов хранения.
type RetentionReview struct {
	Digest    string   `json:"digest"`
	Delete    []string `json:"delete"`
	Remaining int      `json:"remaining"`
	Protected bool     `json:"protected"`
	Databases []string `json:"databases"`
	Stores    []string `json:"stores"`
}

// retentionApproval carries a checked command digest and, after backup, the one newly verified ID.
// RU: retentionApproval хранит проверенный отпечаток команды и единственный новый ID после копирования.
type retentionApproval struct {
	scope    RetentionScope
	expected string
	created  string
}

// selectRetention uses the scheduler policy and reserves one new slot only for a prospective backup.
// RU: selectRetention использует политику планировщика и резервирует одно место лишь в плане будущего копирования.
func selectRetention(values []manifest.Manifest, drilled map[string]time.Time, now time.Time, policy Policy, prospective bool) ([]string, error) {
	candidates := make([]retention.Candidate, 0, len(values)+1)
	for _, value := range values {
		candidates = append(candidates, retention.Candidate{BackupID: value.BackupID,
			CompletedAt: value.CompletedAt, Drilled: !drilled[value.BackupID].IsZero()})
	}
	if prospective {
		candidates = append(candidates, retention.Candidate{BackupID: "future", CompletedAt: now})
	}
	return retention.Select(candidates, now, policy.MinimumAge, policy.Keep)
}

// makeReview fingerprints the prior verified catalog and exact deletion set, excluding only the new backup made here.
// RU: makeReview закрепляет прежний проверенный каталог и список удаления, исключая лишь созданную здесь копию.
func (runner *Runner) makeReview(values []manifest.Manifest, drilled map[string]time.Time, scope RetentionScope, created string) (RetentionReview, error) {
	prospective := scope.Backup && created == ""
	selected, err := selectRetention(values, drilled, runner.now(), scope.Policy, prospective)
	protected := errors.Is(err, retention.ErrNoVerifiedRestorePoint)
	if err != nil && !protected {
		return RetentionReview{}, err
	}
	result := RetentionReview{Delete: append([]string{}, selected...), Protected: protected, Remaining: len(values) - len(selected),
		Databases: []string{}, Stores: []string{}}
	if prospective {
		result.Remaining++
	}
	for _, db := range runner.credentials.Databases {
		result.Databases = append(result.Databases, db.Name)
	}
	for _, store := range runner.credentials.ObjectStores {
		result.Stores = append(result.Stores, store.Name)
	}
	destination := runner.credentials.Destination
	h := sha256.New()
	encoder := json.NewEncoder(h)
	if err := encoder.Encode([]any{scope, runner.releaseRevision, destination.Endpoint, destination.Bucket, destination.Prefix,
		destination.Region, destination.UsePathStyle, result}); err != nil {
		return RetentionReview{}, err
	}
	for _, db := range runner.credentials.Databases {
		if err := encoder.Encode([]any{db.Name, db.Host, db.Port, db.Database, db.SchemaKind, db.TLSMode, db.TLSServerName}); err != nil {
			return RetentionReview{}, err
		}
	}
	for _, store := range runner.credentials.ObjectStores {
		if err := encoder.Encode([]any{store.Name, store.Endpoint, store.Bucket, store.Prefix, store.Region, store.UsePathStyle}); err != nil {
			return RetentionReview{}, err
		}
	}
	found := false
	sort.Slice(values, func(i, j int) bool { return values[i].BackupID < values[j].BackupID })
	for _, value := range values {
		if created != "" && created == value.BackupID {
			found = true
			continue
		}
		if err := encoder.Encode([]any{value, drilled[value.BackupID]}); err != nil {
			return RetentionReview{}, err
		}
	}
	if created != "" && (!scope.Backup || !found) {
		return RetentionReview{}, errors.New("created backup missing from verified catalog")
	}
	result.Digest = fmt.Sprintf("sha256:%x", h.Sum(nil))
	return result, nil
}

// InspectRetention reads the same verified catalog as the scheduler without acquiring a write lock or modifying S3.
// RU: InspectRetention читает тот же проверенный каталог, что планировщик, без блокировки записи и изменения S3.
func (runner *Runner) InspectRetention(ctx context.Context, scope RetentionScope) (RetentionReview, error) {
	values, drilled, err := runner.repository.Catalog(ctx)
	if err != nil {
		return RetentionReview{}, err
	}
	return runner.makeReview(values, drilled, scope, "")
}

// match rejects stale or missing approvals before an operation can affect repository contents.
// RU: match отклоняет устаревшие и отсутствующие подтверждения до воздействия на содержимое репозитория.
func (approval retentionApproval) match(review RetentionReview) error {
	if approval.expected == "" || review.Digest != approval.expected {
		return errors.New("reviewed retention plan has changed")
	}
	return nil
}

// ApplyReviewed checks the plan before optional backup and again under the repository lock before the first deletion.
// RU: ApplyReviewed сверяет план перед возможным копированием и под блокировкой репозитория перед первым удалением.
func (runner *Runner) ApplyReviewed(ctx context.Context, scope RetentionScope, expected string) (string, error) {
	approval := retentionApproval{scope: scope, expected: expected}
	review, err := runner.InspectRetention(ctx, scope)
	if err != nil {
		return "", err
	}
	if err := approval.match(review); err != nil {
		return "", err
	}
	if scope.Backup {
		if err := runner.Check(ctx); err != nil {
			return "", err
		}
		created, err := runner.Backup(ctx)
		if err != nil {
			return "", err
		}
		approval.created = created.BackupID
	}
	return approval.created, runner.retain(ctx, scope.Policy, &approval)
}

// verifyRemainder checks the exact surviving IDs before releasing the reviewed operation's lock.
// RU: verifyRemainder сверяет точные ID оставшихся копий до освобождения блокировки подтверждённой операции.
func verifyRemainder(before, after []manifest.Manifest, selected []string) error {
	expected := make(map[string]bool, len(before))
	for _, item := range before {
		expected[item.BackupID] = true
	}
	for _, id := range selected {
		delete(expected, id)
	}
	for _, item := range after {
		if !expected[item.BackupID] {
			return errors.New("unexpected backup in retained catalog")
		}
		delete(expected, item.BackupID)
	}
	if len(expected) != 0 {
		return errors.New("retained backup missing from catalog")
	}
	return nil
}
