package entity

import "time"

// LogicalWork is the actor-visible projection of one original launch and descendant execution
// roots. The original launch reference is the stable identity for chat navigation.
// LogicalWork — доступная субъекту проекция исходного запуска и его производных корней
// исполнения. Ссылка исходного запуска остаётся устойчивой идентичностью чата.
type LogicalWork struct {
	RootRunRef, LatestRunRef, ProjectRef string
	Title, State, InitiatorName, Source  string
	ExecutionRootRefs                    []string
	EarliestActiveRootRef                string
	Target                               RunTarget
	LastUsedAt                           time.Time
	Sessions                             []LogicalWorkSession
}

// LogicalWorkSession represents one actual session with the latest authorized execution member.
// LogicalWorkSession представляет одну реальную сессию с её последним доступным исполнением.
type LogicalWorkSession struct {
	SessionRef, RunRef, Title, AgentRef, State string
	TitleOrdinal                               int32
	LastUsedAt                                 time.Time
	LastMessageAt                              time.Time
	Paused                                     bool
}
