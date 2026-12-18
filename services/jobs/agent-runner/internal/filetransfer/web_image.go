package filetransfer

import (
	"errors"
	"io"
)

// WebImage carries one controller response until the workspace writer verifies the stream.
// The receiver always closes the body, even when the file cannot be created.
// WebImage передаёт ответ контроллера до проверки потока при записи в рабочую папку.
// Получатель закрывает поток даже при невозможности создать файл.
type WebImage struct {
	Body      io.ReadCloser
	MediaType string
	Size      int64
	Digest    string
}

var (
	// ErrImageDenied reports only an explicit refusal, without exposing a URL or upstream headers.
	// ErrImageDenied сообщает о явном отказе без раскрытия адреса и заголовков ответа.
	ErrImageDenied = errors.New("The public image request was denied. Check the environment web policy.")
	// ErrImageFormat distinguishes an unsupported source from a network or authorization failure.
	// ErrImageFormat отделяет неподдерживаемый источник от ошибок сети или полномочий.
	ErrImageFormat = errors.New("Use a direct public JPEG, PNG, GIF or WebP image up to 16 MiB and a matching file extension.")
)
