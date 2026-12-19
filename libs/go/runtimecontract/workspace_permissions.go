package runtimecontract

// RuntimeWorkspacePermissions separates changes to the execution copy from staging results.
// The explicit zero value grants no file operations and never expands the caller's authority.
// RuntimeWorkspacePermissions разделяет изменения рабочей копии и подготовку результатов.
// Явное нулевое значение закрывает все операции и не расширяет полномочия вызывающего.
type RuntimeWorkspacePermissions struct {
	Read           bool `json:"read"`
	Create         bool `json:"create"`
	Update         bool `json:"update"`
	Remove         bool `json:"remove"`
	PublishFiles   bool `json:"publish_files"`
	PublishFolders bool `json:"publish_folders"`
}

// EffectiveWorkspacePermissions retains the existing tools, without a dedicated deletion tool,
// for environments published before operation-specific permissions became available.
// EffectiveWorkspacePermissions сохраняет прежний набор инструментов без отдельного удаления
// для окружений, опубликованных до появления раздельных разрешений на операции.
func (r RuntimeResourcePolicy) EffectiveWorkspacePermissions() RuntimeWorkspacePermissions {
	if r.WorkspacePermissions != nil {
		return *r.WorkspacePermissions
	}
	return RuntimeWorkspacePermissions{Read: true, Create: true, Update: true, PublishFiles: true, PublishFolders: true}
}

// WorkspaceCommandsPermitted excludes direct access to work when any filesystem right is withheld.
// WorkspaceCommandsPermitted исключает прямой доступ к work при запрете любой файловой операции.
func (r RuntimeResourcePolicy) WorkspaceCommandsPermitted() bool {
	p := r.WorkspacePermissions
	return p == nil || p.Read && p.Create && p.Update && p.Remove
}

// ValidateWorkspaceResults checks file/folder rights independently of local edit rights.
// Reserved completion records retain their separate provenance checks at the transport boundary.
// ValidateWorkspaceResults проверяет права передачи файлов и папок независимо от локальной записи.
// Зарезервированные квитанции сохраняют отдельные проверки происхождения на транспортной границе.
func (r RuntimeResourcePolicy) ValidateWorkspaceResults(files []RunnerArtifact) error {
	p := r.EffectiveWorkspacePermissions()
	for _, file := range files {
		if file.FolderPath != "" {
			if !p.PublishFolders {
				return errCompletionStream
			}
		} else if !p.PublishFiles && file.FileName != "result.md" && file.FileName != "workspace-write-result.json" {
			return errCompletionStream
		}
	}
	return r.WorkspaceLimits.ValidateResults(files)
}
