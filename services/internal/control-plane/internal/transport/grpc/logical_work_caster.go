package grpc

import (
	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// castLogicalWork maps only the actor-visible work summary, without including runtime inputs,
// conversation content or executor credentials.
// castLogicalWork отображает доступную карточку работы без runtime-входов, сообщений и credentials.
func castLogicalWork(item entity.LogicalWork) *controlplanev1.LogicalWork {
	return &controlplanev1.LogicalWork{
		RootRunRef: item.RootRunRef, LatestRunRef: item.LatestRunRef, ExecutionRootRefs: item.ExecutionRootRefs,
		EarliestActiveRootRef: item.EarliestActiveRootRef,
		ProjectRef:            item.ProjectRef, Title: item.Title, State: runState(item.State), Target: castRunTarget(item.Target),
		InitiatorName: item.InitiatorName, Source: runSource(item.Source), LastUsedAt: timestamp(item.LastUsedAt),
		Sessions: castResponseItems(item.Sessions, castLogicalWorkSession),
	}
}

// castLogicalWorkSession projects one real session and its latest accessible physical run.
// castLogicalWorkSession отображает одну реальную сессию и её последний доступный запуск.
func castLogicalWorkSession(item entity.LogicalWorkSession) *controlplanev1.LogicalWorkSession {
	return &controlplanev1.LogicalWorkSession{
		SessionRef: item.SessionRef, RunRef: item.RunRef, Title: item.Title, AgentRef: item.AgentRef,
		State: runState(item.State), LastUsedAt: timestamp(item.LastUsedAt), Paused: item.Paused,
		LastMessageAt: timestamp(item.LastMessageAt), TitleOrdinal: &item.TitleOrdinal,
	}
}
