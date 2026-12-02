package entity

// VFSUploadTarget describes the current owner-resolved destination for a folder upload.
type VFSUploadTarget struct {
	Path, ProjectRef, Kind, Name, TargetRef string
	TargetVersion                           int64
}
