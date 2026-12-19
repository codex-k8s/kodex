package artifactpolicy

import (
	"bytes"
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

// TestUserTextOriginals isolates viewer encodings from the strict validation of configuration, source files and JSON.
// TestUserTextOriginals отделяет кодировки просмотра от строгой проверки конфигурации, исходных файлов и JSON.
func TestUserTextOriginals(t *testing.T) {
	wide := func(s string, order binary.AppendByteOrder) []byte {
		var data []byte
		for _, unit := range utf16.Encode([]rune("\ufeff" + s)) {
			data = order.AppendUint16(data, unit)
		}
		return data
	}
	cp := []byte("\xcf\xf0\xe8\xe2\xe5\xf2!\r\n")
	for _, test := range []struct {
		name    string
		content []byte
		want    string
	}{
		{"a.txt", cp, ScanClean}, {"a.MD", cp, ScanClean}, {"a.csv", cp, ScanClean},
		{"a.markdown", bytes.Repeat(cp, 20000), ScanClean}, {"a.log", []byte{0x82, 0xa0}, ScanClean},
		{"a.txt", wide("Данные 👋", binary.LittleEndian), ScanClean},
		{"a.csv", wide("цена,商品", binary.BigEndian), ScanClean},
		{"a.txt", wide("<html>test", binary.BigEndian), ScanQuarantined},
		{"a.txt", wide("#!/bin/sh", binary.LittleEndian), ScanQuarantined},
		{"a.txt", []byte("\ufeff<html>test"), ScanQuarantined},
		{"a.txt", []byte("\ufeff\xff"), ScanFailed},
		{"a.txt", []byte{0xfe, 0xff, 0xd8, 1}, ScanFailed},
		{"a.txt", []byte{0xff, 0xfe, 'x'}, ScanFailed},
		{"a.md", []byte{0xff, 1, 2}, ScanFailed},
		{"a.txt", append(bytes.Repeat(cp, 10000), 0), ScanFailed},
		{"a.json", cp, ScanFailed}, {"a.bin", cp, ScanFailed},
	} {
		body := bytes.Clone(test.content)
		v, err := InspectUserFileReader(test.name, "application/octet-stream", bytes.NewReader(body), int64(len(body)))
		if err != nil || v.ScanState != test.want || !bytes.Equal(body, test.content) || (v.PreviewState == PreviewAvailable) != (test.want == ScanClean) {
			t.Errorf("%s: got %v, %v, want %s", test.name, v, err, test.want)
		}
	}
	if Inspect("source.md", "text/markdown", cp).ScanState != ScanFailed {
		t.Fatal("strict text inspection changed")
	}
	for _, size := range []int64{int64(len(cp)) - 1, int64(len(cp)) + 1} {
		v, err := InspectUserFileReader("a.csv", "text/csv", bytes.NewReader(cp), size)
		if err == nil && v.ScanState == ScanClean {
			t.Fatal("accepted inconsistent text size")
		}
	}
}
