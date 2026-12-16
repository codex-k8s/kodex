package runtimecontract

import (
	"archive/zip"
	"bytes"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"
)

// MaximumNativeAttachmentBytes caps the aggregate input handed to a single native prompt.
// MaximumNativeAttachmentBytes ограничивает сумму байтов вложений одного запроса к исполнителю.
const MaximumNativeAttachmentBytes = 8 << 20

// documentTypes binds each admitted file extension to one canonical delivery type.
// documentTypes связывает каждое допустимое расширение с одним типом передаваемого документа.
var documentTypes = map[string]string{
	".txt":      "text/plain",
	".md":       "text/markdown",
	".markdown": "text/markdown",
	".png":      "image/png",
	".jpg":      "image/jpeg",
	".jpeg":     "image/jpeg",
	".pdf":      "application/pdf",
	".doc":      "application/msword",
	".xls":      "application/vnd.ms-excel",
	".ppt":      "application/vnd.ms-powerpoint",
	".docx":     "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx":     "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx":     "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".ods":      "application/vnd.oasis.opendocument.spreadsheet",
	".odt":      "application/vnd.oasis.opendocument.text",
}

// NormalizeDocumentMediaType checks a bounded basename and its exact MIME assignment before
// reading any bytes. Text, JSON and a renamed binary are not interchangeable on active delivery.
// NormalizeDocumentMediaType проверяет ограниченное базовое имя и точный MIME до чтения байтов.
// При досылке текст, JSON и переименованный двоичный файл не взаимозаменяемы.
func NormalizeDocumentMediaType(name, mediaType string) (string, bool) {
	normalized, _, err := mime.ParseMediaType(mediaType)
	if err != nil || !validArtifactFileName(name) || !utf8.ValidString(name) ||
		documentTypes[strings.ToLower(path.Ext(name))] != normalized || normalized == "" {
		return "", false
	}
	return normalized, true
}

// ValidDocumentContent checks the delivered signature after the owner has pinned the exact
// revision, scan and digest. It does not grant file access or replace the upload scanner.
// ValidDocumentContent сверяет сигнатуру после закрепления владельцем точной ревизии,
// результата проверки и хеша. Доступ к файлу и проверка при загрузке остаются у владельца.
func ValidDocumentContent(name, mediaType string, content []byte) bool {
	normalized, ok := NormalizeDocumentMediaType(name, mediaType)
	if !ok || len(content) == 0 || len(content) > MaximumNativeAttachmentBytes {
		return false
	}
	switch normalized {
	case "text/plain", "text/markdown":
		return validAttachmentText(content)
	case "application/pdf", "image/png", "image/jpeg":
		return http.DetectContentType(content) == normalized
	case "application/msword", "application/vnd.ms-excel", "application/vnd.ms-powerpoint":
		return len(content) >= 512 && bytes.HasPrefix(content, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1})
	default:
		return validDocumentArchive(normalized, content)
	}
}

// validDocumentArchive checks the format marker in bounded ZIP metadata without extracting
// the document body. Ordinary archives and swapped Office formats do not match.
// validDocumentArchive сверяет признак формата в ограниченных метаданных ZIP без распаковки
// тела документа. Обычные архивы и подмена одного офисного формата другим отклоняются.
func validDocumentArchive(mediaType string, content []byte) bool {
	if !bytes.HasPrefix(content, []byte("PK\x03\x04")) {
		return false
	}
	reader, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil || len(reader.File) > 512 {
		return false
	}
	openDocument := strings.HasPrefix(mediaType, "application/vnd.oasis.opendocument.")
	name := "[Content_Types].xml"
	if openDocument {
		name = "mimetype"
	}
	file, err := reader.Open(name)
	if err != nil {
		return false
	}
	defer file.Close()
	const limit = 256 << 10
	marker, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(marker) > limit {
		return false
	}
	if openDocument {
		return string(marker) == mediaType
	}
	return strings.Contains(strings.ToLower(string(marker)), mediaType+".main+xml")
}

// validAttachmentText checks all bytes for UTF-8 and NUL, and rejects a binary signature.
// validAttachmentText проверяет все байты на UTF-8 и NUL и отклоняет двоичную сигнатуру.
func validAttachmentText(content []byte) bool {
	return utf8.Valid(content) && bytes.IndexByte(content, 0) < 0 && strings.HasPrefix(http.DetectContentType(content), "text/")
}

// ValidNativeAttachment retains pre-existing native text and image inputs for a new prompt.
// Active inbox delivery must use ValidDocumentContent with the narrower file type policy.
// ValidNativeAttachment сохраняет прежний допуск текста и изображений для нового запроса.
// Для досылки в активную сессию применяется более узкая проверка ValidDocumentContent.
func ValidNativeAttachment(name, mediaType string, content []byte) bool {
	normalized, _, err := mime.ParseMediaType(mediaType)
	if err != nil || !validArtifactFileName(name) || !utf8.ValidString(name) ||
		len(content) == 0 || len(content) > MaximumNativeAttachmentBytes {
		return false
	}
	if _, known := documentTypes[strings.ToLower(path.Ext(name))]; known {
		return ValidDocumentContent(name, normalized, content)
	}
	if normalized == "image/gif" || normalized == "image/webp" {
		return http.DetectContentType(content) == normalized
	}
	return (strings.HasPrefix(normalized, "text/") || normalized == "application/json") && validAttachmentText(content)
}
