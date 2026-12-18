package entity

// FileLimits records the versioned installation ceilings for files and attachments sent to active sessions.
// FileLimits хранит версию общих пределов для файлов и вложений, досылаемых в активные сессии.
type FileLimits struct {
	FileSizeLimitMib     int32
	DeliverySizeLimitMib int32
	Version              int64
}
