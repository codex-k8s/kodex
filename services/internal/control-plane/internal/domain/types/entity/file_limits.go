package entity

// FileLimits records the installation file limit applied to new and active sessions.
// FileLimits хранит версию общего ограничения размера файлов для новых и активных сессий.
type FileLimits struct {
	FileSizeLimitMib int32
	Version          int64
}
