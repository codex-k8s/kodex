package app

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/runner"
)

// statusSnapshot is the JSON projection of the current cycle and last verified backup.
// RU: statusSnapshot представляет JSON-проекцию текущего цикла и последней проверенной копии.
type statusSnapshot struct {
	State              string    `json:"state"`
	LastAttemptAt      time.Time `json:"lastAttemptAt,omitempty"`
	LastSuccessAt      time.Time `json:"lastSuccessAt,omitempty"`
	LastVerifiedBackup string    `json:"lastVerifiedBackup,omitempty"`
	LastFailureStage   string    `json:"lastFailureStage,omitempty"`
	LastFailureReason  string    `json:"lastFailureReason,omitempty"`
}

// backupCycleFailure is the bounded diagnostic of one unsuccessful cycle and can be compared across polls.
// RU: backupCycleFailure хранит закрытую диагностику неуспешного цикла и позволяет сравнивать её между обходами.
type backupCycleFailure struct {
	stage  string
	reason string
}

// statusStore protects the technical status snapshot across worker and HTTP goroutines.
// RU: statusStore защищает техническую проекцию состояния между worker и HTTP goroutines.
type statusStore struct {
	mutex    sync.RWMutex
	snapshot statusSnapshot
}

// newStatusStore starts with an explicit not-yet-ready state.
// RU: newStatusStore начинает с явного состояния до достижения готовности.
func newStatusStore() *statusStore {
	return &statusStore{snapshot: statusSnapshot{State: "starting"}}
}

// record publishes the cycle state and accepts only newer verified backup evidence.
// RU: record обновляет состояние цикла и принимает только более свежие сведения о проверенной копии.
func (store *statusStore) record(failure backupCycleFailure, attempted bool, backup runner.BackupResult) bool {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	switch {
	case attempted:
		store.snapshot.State = "running"
		store.snapshot.LastAttemptAt = time.Now().UTC()
	case failure.stage != "":
		store.snapshot.State = "degraded"
	default:
		store.snapshot.State = "idle"
	}
	store.snapshot.LastFailureStage = failure.stage
	store.snapshot.LastFailureReason = failure.reason
	if !backup.VerifiedAfter(store.snapshot.LastSuccessAt) {
		return false
	}
	store.snapshot.LastSuccessAt = backup.CompletedAt
	store.snapshot.LastVerifiedBackup = backup.BackupID
	return true
}

// lastVerifiedAt returns the time of the latest accepted evidence for contention recovery checks.
// RU: lastVerifiedAt возвращает время последнего принятого свидетельства для проверки восстановления после занятости.
func (store *statusStore) lastVerifiedAt() time.Time {
	store.mutex.RLock()
	defer store.mutex.RUnlock()
	return store.snapshot.LastSuccessAt
}

// initialize seeds status from authoritative startup readback before HTTP serving begins.
// RU: initialize задаёт состояние из авторитетного стартового readback до запуска HTTP-обслуживания.
func (store *statusStore) initialize(backupID string, completedAt time.Time) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	store.snapshot.State = "idle"
	store.snapshot.LastSuccessAt = completedAt
	store.snapshot.LastVerifiedBackup = backupID
}

// ServeHTTP returns a synchronized JSON copy of technical status without exposing secrets.
// RU: ServeHTTP возвращает синхронизированную JSON-копию технического состояния без секретов.
func (store *statusStore) ServeHTTP(writer http.ResponseWriter, _ *http.Request) {
	store.mutex.RLock()
	snapshot := store.snapshot
	store.mutex.RUnlock()
	writer.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(writer).Encode(snapshot)
}
