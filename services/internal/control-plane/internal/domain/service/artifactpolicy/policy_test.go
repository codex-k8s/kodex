package artifactpolicy

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"
)

// TestInspect checks representative Markdown, invalid JSON and executable inputs produce the
// expected scan and preview pair.
// TestInspect проверяет ожидаемую пару scan и preview для типичных Markdown, неверного JSON и
// исполняемого ввода.
func TestInspect(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, fileName, mediaType string
		body                      []byte
		state, preview            string
	}{
		{name: "markdown", fileName: "brief.md", mediaType: "application/octet-stream", body: []byte("# Brief\n"), state: ScanClean, preview: PreviewAvailable},
		{name: "invalid json", fileName: "input.json", mediaType: "application/json", body: []byte("{"), state: ScanFailed, preview: PreviewUnavailable},
		{name: "executable", fileName: "tool.exe", mediaType: "application/octet-stream", body: []byte("MZpayload"), state: ScanQuarantined, preview: PreviewBlocked},
	} {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			verdict := Inspect(test.fileName, test.mediaType, test.body)
			if verdict.ScanState != test.state || verdict.PreviewState != test.preview {
				t.Fatalf("unexpected verdict: %#v", verdict)
			}
		})
	}
}

// TestInspectReaderStreamsTextLargerThanLegacyLimit checks a synthetic seventeen-MiB text section
// passes reader inspection beyond the legacy limit without constructing that full body fixture.
// TestInspectReaderStreamsTextLargerThanLegacyLimit проверяет допуск синтетической текстовой
// секции семнадцать MiB за прежним лимитом без построения полного body оснастки.
func TestInspectReaderStreamsTextLargerThanLegacyLimit(t *testing.T) {
	t.Parallel()
	const size = int64(17 << 20)
	reader := io.NewSectionReader(repeatedByteReaderAt{size: size, value: 'a'}, 0, size)
	verdict, err := InspectReader("notes.txt", "text/plain", reader, size)
	if err != nil {
		t.Fatal(err)
	}
	if verdict.ScanState != ScanClean || verdict.PreviewState != PreviewAvailable {
		t.Fatalf("unexpected verdict: %#v", verdict)
	}
}

// TestInspectReaderQuarantinesDeclaredOrNamedActiveContent checks an active declared MIME or
// filename extension quarantines an otherwise plain-text body and blocks preview.
// TestInspectReaderQuarantinesDeclaredOrNamedActiveContent проверяет карантин и блокировку preview
// обычного текстового body при active declared MIME либо расширении имени.
func TestInspectReaderQuarantinesDeclaredOrNamedActiveContent(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, fileName, mediaType string
	}{
		{name: "declared", fileName: "page.txt", mediaType: "text/html"},
		{name: "extension", fileName: "page.html", mediaType: "text/plain"},
	} {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			body := []byte("plain text")
			verdict, err := InspectReader(test.fileName, test.mediaType, bytes.NewReader(body), int64(len(body)))
			if err != nil {
				t.Fatal(err)
			}
			if verdict.ScanState != ScanQuarantined || verdict.PreviewState != PreviewBlocked {
				t.Fatalf("active content was not quarantined: %#v", verdict)
			}
		})
	}
}

// TestInspectOfficeDocumentAndMacro checks bounded Office content-type metadata yields the exact
// document MIME while an added VBA member causes quarantine.
// TestInspectOfficeDocumentAndMacro проверяет точный document MIME по ограниченным Office
// content-type метаданным и карантин при добавленном VBA элементе.
func TestInspectOfficeDocumentAndMacro(t *testing.T) {
	t.Parallel()
	document := officeArchive(t, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "word", false)
	verdict := Inspect("proposal.docx", "application/octet-stream", document)
	if verdict.ScanState != ScanClean || verdict.MediaType != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		t.Fatalf("unexpected document verdict: %#v", verdict)
	}
	macro := officeArchive(t, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "word", true)
	verdict = Inspect("proposal.docm", "application/octet-stream", macro)
	if verdict.ScanState != ScanQuarantined {
		t.Fatalf("macro archive was not quarantined: %#v", verdict)
	}
}

// TestPresentationPreview confines PDF conversion to scanned, bounded PowerPoint revisions.
// TestPresentationPreview допускает к преобразованию в PDF только проверенные версии PowerPoint в пределах лимита.
func TestPresentationPreview(t *testing.T) {
	t.Parallel()
	// presentation binds the metadata in this synthetic archive to the detected media type.
	// presentation связывает метаданные тестового архива с ожидаемым типом презентации.
	const presentation = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	for _, mediaType := range []string{"application/vnd.ms-powerpoint", presentation} {
		if !DocumentPreviewAvailable(mediaType, ScanClean, 1) || !DocumentPreviewAvailable(mediaType, ScanClean, maximumDocumentPreviewBytes) {
			t.Fatalf("valid presentation denied: %s", mediaType)
		}
		for _, invalid := range []struct {
			state string
			size  int64
		}{
			{ScanClean, 0}, {ScanClean, -1}, {ScanClean, maximumDocumentPreviewBytes + 1},
			{ScanQuarantined, 1}, {ScanFailed, 1}, {"", 1},
		} {
			if DocumentPreviewAvailable(mediaType, invalid.state, invalid.size) {
				t.Fatalf("invalid presentation admitted: %s %+v", mediaType, invalid)
			}
		}
	}
	clean := Inspect("slides.pptx", "application/octet-stream", officeArchive(t, presentation, "ppt", false))
	if clean.MediaType != presentation || clean.ScanState != ScanClean || clean.PreviewState != PreviewAvailable {
		t.Fatalf("unexpected presentation verdict: %+v", clean)
	}
	macro := Inspect("slides.pptx", presentation, officeArchive(t, presentation, "ppt", true))
	if macro.ScanState != ScanQuarantined || macro.PreviewState != PreviewBlocked {
		t.Fatalf("presentation with macros admitted: %+v", macro)
	}
}

// officeArchive builds a minimal synthetic Office-like ZIP containing content-type metadata and an
// optional macro-named member for inspection tests.
// officeArchive создаёт минимальный синтетический Office-подобный ZIP с content-type метаданными и
// необязательным элементом с macro именем для тестов inspection.
func officeArchive(t *testing.T, mediaType, folder string, macro bool) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	part, err := writer.Create("[Content_Types].xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte(`<Types><Override ContentType="` + mediaType + `.main+xml"/></Types>`))
	if macro {
		part, err = writer.Create(folder + "/vbaProject.bin")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte("macro"))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// repeatedByteReaderAt represents a bounded synthetic file of repeated bytes for streaming tests
// without allocating its full declared size.
// repeatedByteReaderAt представляет ограниченный синтетический файл повторяющихся байт для
// streaming тестов без выделения памяти на полный объявленный размер.
type repeatedByteReaderAt struct {
	size  int64
	value byte
}

// ReadAt fills the requested range with a fixed synthetic byte and returns EOF on end or a short
// read according to the fixture size.
// ReadAt заполняет запрошенный диапазон фиксированным синтетическим байтом и возвращает EOF на
// конце либо коротком чтении по размеру оснастки.
func (reader repeatedByteReaderAt) ReadAt(target []byte, offset int64) (int, error) {
	if offset >= reader.size {
		return 0, io.EOF
	}
	count := len(target)
	if remaining := reader.size - offset; int64(count) > remaining {
		count = int(remaining)
	}
	for index := 0; index < count; index++ {
		target[index] = reader.value
	}
	if count != len(target) {
		return count, io.EOF
	}
	return count, nil
}

// TestInspectOpenDocument checks both package types, a mismatched root, encryption and scripts.
// TestInspectOpenDocument проверяет оба типа пакетов, чужой тип в манифесте, шифрование и скрипты.
func TestInspectOpenDocument(t *testing.T) {
	t.Parallel()
	for _, item := range []struct {
		name, mediaType string
	}{
		{"data.ods", "application/vnd.oasis.opendocument.spreadsheet"},
		{"note.odt", "application/vnd.oasis.opendocument.text"},
	} {
		if DocumentPreviewAvailable(item.mediaType, ScanQuarantined, 1) ||
			DocumentPreviewAvailable(item.mediaType, ScanClean, maximumDocumentPreviewBytes+1) {
			t.Fatalf("unsafe OpenDocument preview for %s", item.name)
		}
		for _, test := range []struct {
			marker, encryption, script, expected string
		}{
			{item.mediaType, "", "", ScanClean},
			{"application/zip", "", "", ScanFailed},
			{item.mediaType, "<manifest:encryption-data/>", "", ScanQuarantined},
			{item.mediaType, "", "Basic/Standard/main.xml", ScanQuarantined},
		} {
			var buffer bytes.Buffer
			writer := zip.NewWriter(&buffer)
			parts := map[string]string{
				"mimetype":              item.mediaType,
				"content.xml":           "<document/>",
				"META-INF/manifest.xml": `<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"><manifest:file-entry manifest:full-path="/" manifest:media-type="` + test.marker + `"/><manifest:file-entry manifest:full-path="content.xml">` + test.encryption + `</manifest:file-entry></manifest:manifest>`,
			}
			if test.script != "" {
				parts[test.script] = "script"
			}
			for name, content := range parts {
				part, err := writer.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(part, content); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			verdict := Inspect(item.name, "application/octet-stream", buffer.Bytes())
			if verdict.ScanState != test.expected || (test.expected == ScanClean && (verdict.MediaType != item.mediaType || verdict.PreviewState != PreviewAvailable)) {
				t.Fatalf("unexpected OpenDocument verdict for %s: %#v", item.name, verdict)
			}
		}
	}
}

// TestOpaqueOutputs keeps opaque downloads distinct from failed parser checks and quarantine.
// TestOpaqueOutputs отличает скачивание двоичного результата от отказа проверки и карантина.
func TestOpaqueOutputs(t *testing.T) {
	raw := []byte{0xff, 0, 1}
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"sample.bin", raw, ScanClean}, {"sample.txt", raw, ScanFailed}, {"sample.json", raw, ScanFailed}, {"sample.docx", raw, ScanFailed}, {"sample.svg", raw, ScanQuarantined}, {"sample.bin", []byte("MZexample"), ScanQuarantined}, {"sample.bin", []byte("PK\x03\x04"), ScanQuarantined},
	} {
		v, err := InspectOutputReader(tc.name, "application/octet-stream", bytes.NewReader(tc.data), int64(len(tc.data)))
		if err != nil {
			t.Fatal(err)
		}
		if v.ScanState != tc.want || v.PreviewState == PreviewAvailable || tc.want == ScanClean && v.MediaType != "application/octet-stream" {
			t.Fatal(tc.name, v)
		}
	}
	if Inspect("sample.bin", "application/octet-stream", raw).ScanState == ScanClean {
		t.Fatal("upload policy changed")
	}
}
