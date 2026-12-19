package workflow

import (
	"encoding/json"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// CaptureProgressPrompt describes the explicit capture phase and exact published artifact selectors.
// It is emitted only for the server mode, never grants file access or promises a continuation, and
// leaves normal final declarations unchanged. The owner must attach it to the pinned step revision.
// CaptureProgressPrompt описывает явную фазу capture и точные опубликованные файловые селекторы.
// Подсказка доступна только серверному режиму, не выдаёт доступа к файлам и не обещает продолжение;
// финальная декларация не меняется. Владелец добавляет её к закреплённой ревизии этапа.
func CaptureProgressPrompt(executionMode string, requirements []entity.WorkflowResultRequirement) (string, error) {
	if executionMode != ServerDAGV1 {
		return "", ErrResultInvalid
	}
	known, ok := captureProgressArtifacts(requirements)
	if !ok {
		return "", ErrResultInvalid
	}
	// artifactSelector exposes only published names as ordered JSON data, never owner evidence.
	// artifactSelector передаёт только опубликованные имена как JSON-данные, не owner evidence.
	type artifactSelector struct {
		Key       string `json:"key"`
		FileName  string `json:"fileName"`
		MediaType string `json:"mediaType"`
	}
	selectors := make([]artifactSelector, 0, len(known))
	keys := make([]string, 0, len(known))
	for _, requirement := range requirements {
		if _, exists := known[requirement.Key]; exists {
			selectors = append(selectors, artifactSelector{requirement.Key, requirement.FileName, requirement.MediaType})
			keys = append(keys, requirement.Key)
		}
	}
	encoded, err := json.Marshal(selectors)
	if err != nil {
		return "", ErrResultInvalid
	}
	example, err := json.Marshal(entity.WorkflowCaptureProgressDeclaration{
		Schema: CaptureProgressSchema, Phase: CaptureProgressPhase, Cause: CaptureProgressCause, ArtifactKeys: keys,
	})
	if err != nil {
		return "", ErrResultInvalid
	}
	return string(encoded) + "\n" + string(example), nil
}
