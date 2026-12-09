package opencode

import (
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

const (
	// MaximumCheckpointBytes limits a native export, independently of message-page and model-context limits.
	// MaximumCheckpointBytes ограничивает native export отдельно от страницы сообщений и контекста модели.
	MaximumCheckpointBytes = runtimecontract.MaximumSessionSourceBytes
)

var (
	// ErrCheckpoint rejects damaged or foreign exports without replacing them with an empty session.
	// ErrCheckpoint отклоняет повреждённый или чужой export без подмены пустой сессией.
	ErrCheckpoint = errors.New("OpenCode native checkpoint is invalid")
)

// Checkpoint describes a validated official export; it does not authorize its owner or prove writer join.
// Checkpoint описывает проверенный официальный export, но не авторизует владельца и не доказывает writer join.
type Checkpoint struct {
	SessionID string
	SHA256    string
	SizeBytes int64
}
