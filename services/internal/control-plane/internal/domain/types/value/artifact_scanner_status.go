package value

// ArtifactScannerStatus separates the loaded database from the updater's observations on disk.
// ArtifactScannerStatus разделяет загруженную базу процесса и наблюдения обновлятора на диске.
type ArtifactScannerStatus struct {
	ScannerStatus, SignatureVersion, SignatureTime                             string
	UpdaterStatus, UpdateAttempt, UpdateSuccess, UpdateNext, DownloadedVersion string
}
