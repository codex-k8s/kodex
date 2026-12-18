package filetransfer

import (
	"errors"
	"io"
)

// WebFile carries an execution-bound stream with a terminal digest available only after EOF.
// The receiver closes the body even when the destination cannot be created.
// WebFile передаёт поток текущего исполнения с контрольной суммой, доступной только после EOF.
// Получатель закрывает поток даже при невозможности создать файл.
type WebFile struct {
	Body   io.ReadCloser
	Digest func() string
}

var (
	// ErrDownloadDenied reports a refusal without exposing the URL or upstream headers.
	// ErrDownloadDenied сообщает об отказе без раскрытия адреса и заголовков ответа.
	ErrDownloadDenied = errors.New("The public download was denied. Check the environment web policy.")
	// ErrDownloadContent reports a response rejected by the controller's transfer policy.
	// ErrDownloadContent сообщает об отклонении ответа политикой передачи файлов.
	ErrDownloadContent = errors.New("Use a complete public file within the workspace quota.")
)
