package artifactpolicy

import (
	"encoding/binary"
	"io"
	"strings"

	"github.com/richardlehane/mscfb"
)

// maximumDocumentPreviewBytes limits each original sent to an isolated preview renderer.
// maximumDocumentPreviewBytes ограничивает размер оригинала для изолированного предпросмотра.
const maximumDocumentPreviewBytes = 16 << 20

// DocumentPreviewAvailable recognizes formats rendered as inert text, tables, or
// canvas pixels. Only an exact admitted revision may use the preview route.
// DocumentPreviewAvailable разрешает текстовый, табличный и растровый просмотр
// только для проверенной версии с известным типом и допустимым размером.
func DocumentPreviewAvailable(mediaType, state string, size int64) bool {
	if state != ScanClean || size < 1 || size > maximumDocumentPreviewBytes {
		return false
	}
	switch mediaType {
	case "application/pdf", "application/msword", "application/vnd.ms-excel", "application/vnd.ms-powerpoint",
		"application/vnd.oasis.opendocument.text", "application/vnd.oasis.opendocument.spreadsheet",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return true
	default:
		return false
	}
}

// documentVerdict projects preview availability after the format-specific content checks.
// documentVerdict определяет доступность просмотра после проверки содержимого по формату.
func documentVerdict(mediaType string, size int64) Verdict {
	verdict := Verdict{MediaType: mediaType, ScanState: ScanClean, PreviewState: PreviewUnavailable}
	if DocumentPreviewAvailable(mediaType, ScanClean, size) {
		verdict.PreviewState = PreviewAvailable
	}
	return verdict
}

// inspectLegacyOffice checks root streams of legacy Word, Excel and PowerPoint documents
// and rejects active compound members before returning the derived MIME type.
// inspectLegacyOffice сверяет корневые потоки старых документов Word, Excel и PowerPoint
// и отклоняет активные вложения до возврата вычисленного MIME.
func inspectLegacyOffice(content io.ReaderAt, size int64, extension string) Verdict {
	failed := Verdict{MediaType: "application/octet-stream", ScanState: ScanFailed, PreviewState: PreviewUnavailable}
	blocked := Verdict{MediaType: "application/octet-stream", ScanState: ScanQuarantined, PreviewState: PreviewBlocked}
	if size < 512 || size > maximumDocumentPreviewBytes || (extension != ".doc" && extension != ".xls" && extension != ".ppt") {
		return failed
	}
	document, err := mscfb.New(content)
	if err != nil {
		return failed
	}
	var mediaType, tableName string
	var tableStreams = map[string]bool{}
	for _, file := range document.File {
		name := strings.ToLower(file.Name)
		if legacyActiveMember(name) {
			return blocked
		}
		if len(file.Path) != 0 || file.FileInfo().IsDir() {
			continue
		}
		tableStreams[name] = file.Size > 0
		switch {
		case extension == ".doc" && name == "worddocument":
			var header [12]byte
			if _, err := io.ReadFull(file, header[:]); err != nil || binary.LittleEndian.Uint16(header[:2]) != 0xa5ec || binary.LittleEndian.Uint16(header[2:4]) < 0xc1 {
				return failed
			}
			flags := binary.LittleEndian.Uint16(header[10:12])
			if flags&0x8100 != 0 {
				return blocked
			}
			tableName, mediaType = "0table", "application/msword"
			if flags&0x0200 != 0 {
				tableName = "1table"
			}
		case extension == ".xls" && (name == "workbook" || name == "book"):
			var header [8]byte
			if _, err := io.ReadFull(file, header[:]); err != nil || binary.LittleEndian.Uint16(header[:2]) != 0x0809 || binary.LittleEndian.Uint16(header[6:8]) != 0x0005 {
				return failed
			}
			mediaType = "application/vnd.ms-excel"
		case extension == ".ppt" && name == "current user":
			// MS-PPT 2.3.2 identifies the current user record and its encryption token.
			// MS-PPT 2.3.2 задаёт тип записи текущего пользователя и признак шифрования.
			var header [20]byte
			if _, err := io.ReadFull(file, header[:]); err != nil ||
				binary.LittleEndian.Uint32(header[:4]) != 0x0ff60000 || binary.LittleEndian.Uint32(header[8:12]) != 20 {
				return failed
			}
			if binary.LittleEndian.Uint32(header[12:16]) != 0xe391c05f {
				return blocked
			}
			tableName, mediaType = "powerpoint document", "application/vnd.ms-powerpoint"
		}
	}
	if mediaType == "" || (tableName != "" && !tableStreams[tableName]) {
		return failed
	}
	return documentVerdict(mediaType, size)
}

// legacyActiveMember blocks executable and encrypted streams before inspecting the main stream.
// legacyActiveMember блокирует исполняемые и зашифрованные потоки до проверки основного потока.
func legacyActiveMember(name string) bool {
	switch name {
	case "macros", "vba", "_vba_project_cur", "_vba_project", "projectwm", "encryptedpackage", "objectpool", "package", "\x01ole10native":
		return true
	}
	return dangerousArchiveEntry(name)
}
