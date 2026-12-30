package entity

import (
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
	"time"
)

// AutomationRule exposes a machine address only to authorized managers and never returns its credential.
// AutomationRule показывает машинный адрес только управляющим и никогда не возвращает ключ.
type AutomationRule struct {
	Ref, ProjectRef, Name, State, Endpoint string
	Version                                int64
	NextActions                            []string
	Draft                                  *automation.Definition
	CurrentRevision                        *AutomationRevision
	UpdatedAt                              time.Time
}

// AutomationRevision identifies immutable routing and the exact targets reviewed on publication.
// AutomationRevision задаёт неизменяемые правила и точные цели, проверенные при публикации.
type AutomationRevision struct {
	Revision  int64
	Digest    string
	Rule      automation.Definition
	CreatedAt time.Time
}

// AutomationReceiver describes an approved destination without exposing either protected key.
// AutomationReceiver описывает разрешённое назначение без выдачи обоих защищённых ключей.
type AutomationReceiver struct {
	Ref, ProjectRef, Name, Origin, Path, AuthScheme string
	Version                                         int64
	Enabled, Idempotent                             bool
	NextActions                                     []string
}

// AutomationEvent indexes decisions, withholding inaccessible run links and all stored input.
// AutomationEvent объединяет решения без закрытых ссылок на запуски и сохранённого ввода.
type AutomationEvent struct {
	Ref, RuleRef, EventType, State, Reason, ParentRunRef, ChainRef string
	Version, Revision                                              int64
	Depth                                                          int32
	CreatedAt                                                      time.Time
	NextActions                                                    []string
	Actions                                                        []AutomationAction
}

// AutomationAction reports one branch independently of the success of its siblings.
// AutomationAction описывает одну ветку независимо от успеха соседних.
type AutomationAction struct {
	Ref, BranchKey, Reason, State, RunRef, DeliveryRef string
	Version                                            int64
	Attempt                                            int32
	NextActions                                        []string
	Attempts                                           []AutomationAttempt
	NextAttemptAt                                      *time.Time
}

// AutomationAttempt is a public receipt without a lease, request body or receiver response.
// AutomationAttempt содержит публичную квитанцию без аренды и тел запроса и ответа.
type AutomationAttempt struct {
	Attempt, HTTPStatus int32
	Outcome, Code       string
	CreatedAt           time.Time
	CompletedAt         *time.Time
}
