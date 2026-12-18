package platform

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
)

// callbackContinuationTask carries owner-pinned child results and, only for the typed publication join, exact owner feedback into the new immutable Task. Model summaries never grant authority or prove a Git write; oversized input fails closed.
// callbackContinuationTask передаёт owner-pinned child results и, лишь для typed publication join, точное замечание владельца в новый immutable Task. Model summaries не выдают authority и не доказывают Git write; слишком большой ввод закрыто отклоняется.
func callbackContinuationTask(snapshot []byte) (string, error) {
	var context struct {
		OwnerReworkSchema      string                           `json:"ownerReworkSchema"`
		CompletedChildren      []json.RawMessage                `json:"completedChildren"`
		RemainingStepKeys      []string                         `json:"remainingStepKeys"`
		PublicationOutcome     json.RawMessage                  `json:"repositoryPublicationOutcome"`
		PublicationIntegration *integrationContinuationSnapshot `json:"repositoryPublicationIntegration"`
	}
	if json.Unmarshal(snapshot, &context) != nil || len(context.CompletedChildren) == 0 || context.RemainingStepKeys == nil {
		return "", errs.ErrConflict
	}
	if context.PublicationIntegration != nil {
		if len(context.PublicationOutcome) == 0 || string(context.PublicationOutcome) == "null" {
			return "", errs.ErrConflict
		}
		_, err := integrationContinuationTask(*context.PublicationIntegration)
		if err != nil {
			return "", err
		}
	} else if len(context.PublicationOutcome) != 0 {
		return "", errs.ErrConflict
	}
	hasPublication := context.PublicationIntegration != nil
	for _, child := range context.CompletedChildren {
		var fields map[string]json.RawMessage
		if json.Unmarshal(child, &fields) != nil {
			return "", errs.ErrConflict
		}
		if _, exists := fields["repositoryPublicationOutcome"]; exists {
			hasPublication = true
		}
	}
	task := "kodex.child-results.v1\n\n" + string(snapshot)
	if !runtimecontract.ValidAssistantTurnContent(task) {
		if context.OwnerReworkSchema == "kodex.legacy-owner-rework.v1" && utf8.ValidString(task) && !strings.ContainsRune(task, 0) && utf8.RuneCountInString(task) > runtimecontract.MaximumAssistantTurnCodepoints {
			return "", errs.ErrLegacyReworkReadLimit
		}
		if hasPublication && utf8.ValidString(task) && !strings.ContainsRune(task, 0) && utf8.RuneCountInString(task) > runtimecontract.MaximumAssistantTurnCodepoints {
			return "", errRepositoryBundleCallbackInputTooLarge
		}
		return "", errs.ErrConflict
	}
	return task, nil
}
