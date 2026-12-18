package entity

// ArtifactScanningSpec combines verification and file limits. Zero limits in an older update preserve the active values.
// ArtifactScanningSpec объединяет параметры проверки и ограничения файлов. Нулевые лимиты в старом запросе сохраняют действующие значения.
type ArtifactScanningSpec struct {
	MirrorURL            string `json:"mirrorUrl"`
	ArtifactMode         string `json:"artifactMode"`
	ScanTimeoutSeconds   int32  `json:"scanTimeoutSeconds"`
	FileSizeLimitMib     int32  `json:"fileSizeLimitMib"`
	DeliverySizeLimitMib int32  `json:"deliverySizeLimitMib"`
}

// ArtifactScanningSettings separates desired settings from local volume propagation.
// ArtifactScanningSettings отделяет сохранённые настройки от их локальной проекции.
type ArtifactScanningSettings struct {
	ArtifactScanningSpec
	Version         int64
	ObservedVersion int64
	Mirrors         []string
}
