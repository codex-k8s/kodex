package artifactpolicy

import (
	"encoding/binary"
	"io"
	"strings"

	"github.com/richardlehane/mscfb"
)

const maximumDocumentPreviewBytes = 16 << 20

// DocumentPreviewAvailable recognizes formats rendered as inert text, tables, or
// canvas pixels. Only an exact admitted revision may use the preview route.
func DocumentPreviewAvailable(mediaType, state string, size int64) bool {
	if state != ScanClean || size < 1 || size > maximumDocumentPreviewBytes {
		return false
	}
	switch mediaType {
	case "application/pdf", "application/msword", "application/vnd.ms-excel",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return true
	default:
		return false
	}
}

func documentVerdict(mediaType string, size int64) Verdict {
	verdict := Verdict{MediaType: mediaType, ScanState: ScanClean, PreviewState: PreviewUnavailable}
	if DocumentPreviewAvailable(mediaType, ScanClean, size) {
		verdict.PreviewState = PreviewAvailable
	}
	return verdict
}

// inspectLegacyOffice admits Word 97+ and Excel BIFF compound documents only
// after checking their root streams and rejecting active compound members.
func inspectLegacyOffice(content io.ReaderAt, size int64, extension string) Verdict {
	failed := Verdict{MediaType: "application/octet-stream", ScanState: ScanFailed, PreviewState: PreviewUnavailable}
	blocked := Verdict{MediaType: "application/octet-stream", ScanState: ScanQuarantined, PreviewState: PreviewBlocked}
	if size < 512 || size > maximumDocumentPreviewBytes || (extension != ".doc" && extension != ".xls") {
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
		}
	}
	if mediaType == "" || (tableName != "" && !tableStreams[tableName]) {
		return failed
	}
	return documentVerdict(mediaType, size)
}

func legacyActiveMember(name string) bool {
	switch name {
	case "macros", "vba", "_vba_project_cur", "_vba_project", "projectwm", "encryptedpackage", "objectpool", "package", "\x01ole10native":
		return true
	}
	return dangerousArchiveEntry(name)
}
