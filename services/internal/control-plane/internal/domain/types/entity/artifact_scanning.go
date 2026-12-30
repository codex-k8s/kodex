package entity

import "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"

// ArtifactScanningSpec selects verification mode, time budget and an operator-allowed update URL.
// ArtifactScanningSpec задаёт режим, бюджет времени и адрес обновления из списка оператора.
type ArtifactScanningSpec struct {
	MirrorURL          string `json:"mirrorUrl"`
	ArtifactMode       string `json:"artifactMode"`
	ScanTimeoutSeconds int32  `json:"scanTimeoutSeconds"`
}

// ArtifactScanningSettings separates desired settings from local volume propagation.
// ArtifactScanningSettings отделяет сохранённые настройки от их локальной проекции.
type ArtifactScanningSettings struct {
	ArtifactScanningSpec
	Version         int64
	ObservedVersion int64
	Mirrors         []string
	Scanner         value.ArtifactScannerStatus `json:"-"`
}
