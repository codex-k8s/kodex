package app

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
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

// set atomically records a cycle stage and changes the verified backup fields only after successful copying.
// RU: set атомарно фиксирует этап цикла и меняет сведения о проверенной копии только после успешного копирования.
func (store *statusStore) set(state, backupID string, failure backupCycleFailure, attempted, succeeded bool) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	store.snapshot.State = state
	store.snapshot.LastFailureStage = failure.stage
	store.snapshot.LastFailureReason = failure.reason
	now := time.Now().UTC()
	if attempted {
		store.snapshot.LastAttemptAt = now
	}
	if succeeded {
		store.snapshot.LastSuccessAt = now
		store.snapshot.LastVerifiedBackup = backupID
	}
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
