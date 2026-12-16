package runtimecontract

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// documentMarker builds just the bounded metadata used by the delivery signature check.
// documentMarker создаёт только ограниченные метаданные для сверки сигнатуры при доставке.
func documentMarker(t *testing.T, mediaType string) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	name, value := "[Content_Types].xml", mediaType+".main+xml"
	if strings.HasPrefix(mediaType, "application/vnd.oasis.") {
		name, value = "mimetype", mediaType
	}
	file, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(value)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

// TestDocumentAttachmentTypes checks the same signatures on both delivery paths and rejects
// a renamed text file, a different archive type and a substituted binary body.
// TestDocumentAttachmentTypes проверяет одни и те же сигнатуры на обоих путях доставки
// и отклоняет переименованный текст, другой тип архива и подмену двоичных данных.
func TestDocumentAttachmentTypes(t *testing.T) {
	t.Parallel()
	compound := make([]byte, 512)
	copy(compound, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1})
	for _, item := range []struct {
		name, mediaType string
		content         []byte
	}{
		{"отчёт.TXT", "text/plain; charset=utf-8", []byte("Пример")},
		{"note.md", "text/markdown", []byte("# Документ")},
		{"source.pdf", "application/pdf", []byte("%PDF-1.7\n\x00")},
		{"scan.PNG", "image/png", []byte("\x89PNG\r\n\x1a\n")},
		{"scan.jpg", "image/jpeg", []byte("\xff\xd8\xff")},
		{"scan.jpeg", "image/jpeg", []byte("\xff\xd8\xff")},
		{"report.doc", "application/msword", compound},
		{"prices.xls", "application/vnd.ms-excel", compound},
		{"slides.ppt", "application/vnd.ms-powerpoint", compound},
		{"report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", nil},
		{"prices.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", nil},
		{"slides.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", nil},
		{"prices.ods", "application/vnd.oasis.opendocument.spreadsheet", nil},
		{"info.odt", "application/vnd.oasis.opendocument.text", nil},
	} {
		body := item.content
		if body == nil {
			body = documentMarker(t, item.mediaType)
		}
		if !ValidDocumentContent(item.name, item.mediaType, body) || !ValidNativeAttachment(item.name, item.mediaType, body) {
			t.Errorf("rejected supported document %s", item.name)
		}
		if ValidDocumentContent(item.name, item.mediaType, []byte("invalid\x00")) ||
			ValidDocumentContent("../"+item.name, item.mediaType, body) ||
			ValidDocumentContent(item.name, item.mediaType, nil) {
			t.Errorf("accepted invalid document %s", item.name)
		}
	}
	if ValidDocumentContent("image.pdf", "text/plain", []byte("text")) ||
		ValidDocumentContent("text.txt", "text/plain", []byte("%PDF-1.7")) ||
		ValidDocumentContent("wrong.ods", documentTypes[".ods"], documentMarker(t, documentTypes[".odt"])) ||
		ValidDocumentContent("wrong.xlsx", documentTypes[".xlsx"], documentMarker(t, documentTypes[".pptx"])) {
		t.Fatal("accepted inconsistent name, MIME type or signature")
	}
}

// TestDocumentDeliveryBudgets separates existing native text formats from the active inbox
// and verifies the maximum binary package plus worst-case text escaping fits the private wire.
// TestDocumentDeliveryBudgets разделяет прежние текстовые форматы и активную досылку
// и проверяет запас транспорта для максимального набора и экранирования текста.
func TestDocumentDeliveryBudgets(t *testing.T) {
	t.Parallel()
	for name, mediaType := range map[string]string{"data.json": "application/json", "table.csv": "text/csv", "log.log": "text/plain"} {
		if !ValidNativeAttachment(name, mediaType, []byte("{}")) || ValidDocumentContent(name, mediaType, []byte("{}")) {
			t.Errorf("incorrect text policy for %s", name)
		}
	}
	body := bytes.Repeat([]byte("X"), MaximumNativeAttachmentBytes+1)
	if !ValidNativeAttachment("message.txt", "text/plain", body[:MaximumNativeAttachmentBytes]) ||
		ValidNativeAttachment("message.txt", "text/plain", body) {
		t.Fatal("incorrect native attachment budget")
	}
	intent := SessionDeliveryIntent{Text: strings.Repeat("<", 32768)}
	for range MaximumSessionDeliveryAttachments {
		intent.Attachments = append(intent.Attachments, SessionDeliveryAttachment{
			Name: strings.Repeat("<", 251) + ".pdf", MediaType: "application/pdf", Ref: strings.Repeat("x", 128),
			SHA256: strings.Repeat("a", 64), Content: body[:MaximumSessionDeliveryAttachmentBytes/MaximumSessionDeliveryAttachments],
		})
	}
	encoded, err := json.Marshal(intent)
	if err != nil || len(encoded) >= MaximumSessionDeliveryWireBytes {
		t.Fatal("session delivery payload exceeds the private wire budget")
	}
}
