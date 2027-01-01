package httptransport

import (
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
)

// writeLogicalWorkPage enforces the route selectors and the owner response invariants before
// exposing the navigation tree. A malformed response is not a successful empty catalog.
// writeLogicalWorkPage проверяет селекторы запроса и инварианты ответа владельца перед выдачей
// дерева. Некорректный ответ не превращается в успешный пустой каталог.
func writeLogicalWorkPage(w http.ResponseWriter, response *controlplanev1.ListRunsResponse, projectRef, workRef string) {
	if response == nil || len(response.GetRuns()) != 0 ||
		!validCountedCatalogPage(response.GetTotal(), len(response.GetWorks()), response.GetPage()) ||
		response.GetMatchedRunRef() != workRef ||
		(workRef != "" && (len(response.GetWorks()) != 1 || response.GetTotal() != 1 || response.GetPage().GetNextPageToken() != "")) {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	seen := make(map[string]bool, len(response.GetWorks()))
	for _, item := range response.GetWorks() {
		ref := item.GetRootRunRef()
		if (projectRef != "" && item.GetProjectRef() != projectRef) || seen[ref] || !validLogicalWork(item) {
			writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
			return
		}
		seen[ref] = true
	}
	if !validLogicalWorkOrdinals(response.GetWorks()) {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeMessage(w, http.StatusOK, response, "", "works")
}

// validLogicalWorkOrdinals accepts a whole legacy page or a complete permutation from one
// for each title in each validated work. A gap must not reveal a hidden session.
// validLogicalWorkOrdinals допускает страницу прежней версии либо полную нумерацию с единицы
// для каждого названия в каждой проверенной работе. Пропуски не должны выдавать скрытые сессии.
func validLogicalWorkOrdinals(works []*controlplanev1.LogicalWork) bool {
	var legacy, numbered bool
	for _, work := range works {
		groups := make(map[string]map[int32]bool)
		for _, session := range work.Sessions {
			if session.TitleOrdinal == nil {
				legacy = true
				continue
			}
			numbered = true
			index := session.GetTitleOrdinal()
			group := groups[session.Title]
			if index < 1 || group[index] {
				return false
			}
			if group == nil {
				group = make(map[int32]bool)
				groups[session.Title] = group
			}
			group[index] = true
		}
		for _, group := range groups {
			for index := range group {
				if int64(index) > int64(len(group)) {
					return false
				}
			}
		}
	}
	return !legacy || !numbered
}

// validLogicalWork checks the logical identity, known enums and uniqueness of
// session rows. Owner authorization is enforced independently before projection.
// validLogicalWork проверяет идентичность работы, закрытые коды и отсутствие повторов сессий.
// Владелец отдельно проверяет доступность перед проекцией.
func validLogicalWork(item *controlplanev1.LogicalWork) bool {
	if item == nil || !effectiveCapabilityRef(item.RootRunRef) || !effectiveCapabilityRef(item.LatestRunRef) ||
		item.Title == "" || item.InitiatorName == "" || !validLogicalWorkTarget(item.Target) || !item.LastUsedAt.IsValid() ||
		!validLogicalWorkState(item.State) || item.Source == controlplanev1.RunSource_RUN_SOURCE_UNSPECIFIED {
		return false
	}
	if _, ok := controlplanev1.RunSource_name[int32(item.Source)]; !ok {
		return false
	}
	roots := make(map[string]bool, len(item.ExecutionRootRefs))
	for _, ref := range item.ExecutionRootRefs {
		if roots[ref] || !effectiveCapabilityRef(ref) {
			return false
		}
		roots[ref] = true
	}
	if len(roots) == 0 || !roots[item.RootRunRef] || item.ExecutionRootRefs[len(item.ExecutionRootRefs)-1] != item.LatestRunRef {
		return false
	}
	switch item.State {
	case controlplanev1.RunState_RUN_STATE_QUEUED, controlplanev1.RunState_RUN_STATE_RUNNING,
		controlplanev1.RunState_RUN_STATE_CANCELLING, controlplanev1.RunState_RUN_STATE_WAITING_HUMAN:
		if !roots[item.EarliestActiveRootRef] {
			return false
		}
	default:
		if item.EarliestActiveRootRef != "" {
			return false
		}
	}
	sessions := make(map[string]bool, len(item.Sessions))
	for _, session := range item.Sessions {
		if session == nil || sessions[session.SessionRef] || !effectiveCapabilityRef(session.SessionRef) ||
			!effectiveCapabilityRef(session.RunRef) || session.Title == "" || !validLogicalWorkState(session.State) ||
			(session.LastMessageAt != nil && !session.LastMessageAt.IsValid()) ||
			!session.LastUsedAt.IsValid() || (session.AgentRef != "" && !effectiveCapabilityRef(session.AgentRef)) {
			return false
		}
		sessions[session.SessionRef] = true
	}
	return true
}

// validLogicalWorkTarget requires the target's closed selector and bounded public revision.
// validLogicalWorkTarget требует известный селектор цели и положительную публичную версию.
func validLogicalWorkTarget(target *controlplanev1.RunTarget) bool {
	if target == nil || target.DisplayName == "" || target.TargetVersion < 1 || target.TargetVersion > maximumSafeJSONInteger {
		return false
	}
	switch ref := target.GetTarget().(type) {
	case *controlplanev1.RunTarget_AgentRef:
		return effectiveCapabilityRef(ref.AgentRef)
	case *controlplanev1.RunTarget_WorkflowRef:
		return effectiveCapabilityRef(ref.WorkflowRef)
	case *controlplanev1.RunTarget_SystemAssistantRef:
		return effectiveCapabilityRef(ref.SystemAssistantRef)
	default:
		return false
	}
}

// validLogicalWorkState closes the accepted state set around the generated enum values.
// validLogicalWorkState ограничивает допустимые состояния значениями сгенерированного перечисления.
func validLogicalWorkState(state controlplanev1.RunState) bool {
	_, known := controlplanev1.RunState_name[int32(state)]
	return known && state != controlplanev1.RunState_RUN_STATE_UNSPECIFIED
}
