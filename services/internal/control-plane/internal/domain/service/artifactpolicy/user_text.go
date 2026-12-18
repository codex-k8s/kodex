package artifactpolicy

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// InspectUserFileReader admits legacy text only for inert user documents and preserves all format and quarantine decisions.
// InspectUserFileReader допускает старые кодировки только в пользовательских текстах, сохраняя проверку форматов и карантин.
func InspectUserFileReader(name, declared string, reader Reader, size int64) (Verdict, error) {
	verdict, err := InspectReader(name, declared, reader, size)
	if err != nil || verdict.ScanState == ScanQuarantined || !containsString([]string{".txt", ".log", ".md", ".markdown", ".csv"}, strings.ToLower(filepath.Ext(name))) ||
		!containsString([]string{"text/plain", "text/markdown", "text/csv"}, verdict.MediaType) || size < 2 || size == math.MaxInt64 {
		return verdict, err
	}
	head := make([]byte, contentDetectionBytes)
	n, err := reader.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return Verdict{}, err
	}
	head = head[:n]
	strict := verdict.ScanState == ScanClean
	if bytes.HasPrefix(head, []byte{0xef, 0xbb, 0xbf}) {
		if !strict {
			return verdict, nil
		}
		head = head[3:]
	} else if verdict.ScanState == ScanClean {
		return verdict, nil
	} else {
		prefix, ok, err := legacyTextPrefix(reader, head, size)
		if err != nil || !ok {
			return verdict, err
		}
		head = prefix
	}
	detected := canonicalFallback(http.DetectContentType(head))
	if isExecutable(head) || isActiveContent("", detected, "") {
		return Verdict{MediaType: detected, ScanState: ScanQuarantined, PreviewState: PreviewBlocked}, nil
	}
	if detected != "text/plain" || len(head) == 0 {
		return verdict, nil
	}
	if !strict {
		verdict.ScanState, verdict.PreviewState = ScanClean, PreviewAvailable
	}
	return verdict, nil
}

// legacyTextPrefix checks the declared length, rejects binary controls and inspects a bounded prefix without changing the original bytes.
// legacyTextPrefix проверяет длину и управляющие коды, возвращая только начало текста для проверки сигнатур. Оригинал не меняется.
func legacyTextPrefix(reader Reader, head []byte, size int64) ([]byte, bool, error) {
	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	input := bufio.NewReaderSize(io.LimitReader(reader, size+1), 64<<10)
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(head, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(head, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	}
	var prefix []byte
	var consumed int64
	if order != nil {
		if size%2 != 0 || size <= 2 {
			return nil, false, nil
		}
		if _, err := input.Discard(2); err != nil {
			return nil, false, err
		}
		consumed = 2
	}
	pending := false
	for {
		b, err := input.ReadByte()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, err
		}
		consumed++
		if consumed > size {
			return nil, false, nil
		}
		ch := rune(b)
		if order != nil {
			next, err := input.ReadByte()
			if err == io.EOF {
				return nil, false, nil
			}
			if err != nil {
				return nil, false, err
			}
			consumed++
			ch = rune(order.Uint16([]byte{b, next}))
			if pending != (ch >= 0xdc00 && ch <= 0xdfff) {
				return nil, false, nil
			}
			pending = utf16.IsSurrogate(ch) && ch < 0xdc00
		}
		if ch < 0x20 && ch != '\r' && ch != '\n' && ch != '\t' && ch != '\f' || ch == 0x7f {
			return nil, false, nil
		}
		if len(prefix) < contentDetectionBytes {
			if ch > 127 {
				ch = '?'
			}
			prefix = append(prefix, byte(ch))
		}
	}
	return prefix, !pending && consumed == size, nil
}
