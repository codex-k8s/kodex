// Package gittransfer defines the bounded workspace Git data path shared by both endpoints.
// Package gittransfer определяет общий закрытый канал передачи пакетов Git с ограничением размера.
package gittransfer

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
)

// InlineLimit keeps the original result and invocation envelopes within their size budget.
// InlineLimit сохраняет прежний предел для данных результата и вызова интеграции.
const InlineLimit = 32 << 10

// MaximumBytes bounds the complete, verified bundle before Git consumes any of it.
// MaximumBytes ограничивает полный проверенный пакет до передачи Git.
const MaximumBytes = 64 << 20

// PartSize is exact for every nonfinal part and also serves as the offset alignment.
// PartSize задаёт точный размер промежуточной части и выравнивание смещения.
const PartSize = 512 << 10

// CallbackMethod identifies the dedicated authenticated callback, never a model tool.
// CallbackMethod обозначает закрытый метод обратного вызова без доступа из модели.
const CallbackMethod = "git-transfer"

// ErrTransfer hides the part and the underlying storage or transport diagnostics.
// ErrTransfer скрывает содержимое части и внутреннюю диагностику хранилища или транспорта.
var ErrTransfer = errors.New("workspace Git transfer not confirmed")

// digestPattern accepts only lowercase SHA-256 without a prefix.
// digestPattern допускает только SHA-256 в нижнем регистре без префикса.
var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

// ValidDigest checks the wire digest before it enters any storage key.
// ValidDigest проверяет формат дайджеста до включения в ключ хранилища.
func ValidDigest(value string) bool { return digestPattern.MatchString(value) }

// ValidRef accepts only an opaque bundle locator. Access always requires separate ownership checks.
// ValidRef принимает только непрозрачный указатель пакета. Для доступа всегда проверяется владелец.
func ValidRef(ref string) bool { return len(ref) == 69 && ref[:5] == "gitb_" && ValidDigest(ref[5:]) }

// Digest calculates the canonical lowercase SHA-256 of exact bytes.
// Digest вычисляет канонический SHA-256 точных байтов в нижнем регистре.
func Digest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

// TargetDigest pins canonical push selectors excluding either form of transport.
// TargetDigest закрепляет канонические параметры публикации без полей обоих видов передачи.
func TargetDigest(fields map[string]any) string {
	pins := make(map[string]any, len(fields))
	for key, value := range fields {
		if key != "bundle_base64" && key != "bundle_ref" {
			pins[key] = value
		}
	}
	data, err := json.Marshal(pins)
	if err != nil || len(pins) == 0 {
		return ""
	}
	return Digest(data)
}

// Part binds exact binary content to both its position and the entire immutable bundle.
// Part связывает двоичные данные со смещением и полным неизменяемым пакетом.
type Part struct {
	Offset   int64  `json:"offset"`
	Total    int64  `json:"total_bytes"`
	Digest   string `json:"bundle_sha256"`
	Checksum string `json:"part_sha256"`
	Content  []byte `json:"content"`
}

// Valid checks limits before arithmetic, preventing gaps, overlaps and oversized final parts.
// Valid проверяет пределы до вычислений, исключая пропуски, пересечения и лишние байты в конце.
func (p Part) Valid() bool {
	return p.Offset >= 0 && p.Offset%PartSize == 0 && p.Total > InlineLimit && p.Total <= MaximumBytes && p.Offset < p.Total && int64(len(p.Content)) == min(PartSize, p.Total-p.Offset) && ValidDigest(p.Digest) && Digest(p.Content) == p.Checksum
}

// Key binds one stage mutation to its caller, lease, exact target and immutable coordinates.
// Key привязывает одну запись к вызывающему, аренде, цели и неизменяемым координатам.
func (p Part) Key(leaseRef, sourceRef, target string) string {
	return Digest([]byte(leaseRef + "\x00" + sourceRef + "\x00" + target + "\x00" + p.Digest + "\x00" + strconv.FormatInt(p.Total, 10) + "\x00" + strconv.FormatInt(p.Offset, 10) + "\x00" + p.Checksum))
}

// Request carries either a prepared push part or one fetch offset over the authenticated callback.
// Request передаёт по защищённому каналу часть публикации либо смещение чтения.
type Request struct {
	Grant      string `json:"grant_ref"`
	Invocation string `json:"invocation_ref,omitempty"`
	Ref        string `json:"bundle_ref,omitempty"`
	Offset     int64  `json:"offset,omitempty"`
	Target     string `json:"target_sha256,omitempty"`
	Part       *Part  `json:"part,omitempty"`
}

// Response is exclusively a stage acknowledgement or one data part.
// Response содержит только подтверждение записи или одну часть данных.
type Response struct {
	Ref  string `json:"bundle_ref,omitempty"`
	Next int64  `json:"next_offset,omitempty"`
	Part *Part  `json:"part,omitempty"`
}

// Call is bound by the caller to the current turn or invocation lease.
// Call привязывается вызывающим к текущей аренде хода или вызова интеграции.
type Call func(context.Context, Request) (Response, error)

// Export uses the unchanged inline envelope for small bundles. Larger bundles require contiguous
// acknowledgements of one reference before it can enter the ordinary integration request or response.
// Export сохраняет прежний формат для малых пакетов. Для больших пакетов нужны последовательные
// подтверждения одной ссылки до включения в обычный запрос или ответ интеграции.
func Export(ctx context.Context, raw []byte, pins Request, call Call) (string, string, error) {
	if len(raw) == 0 || len(raw) > MaximumBytes {
		return "", "", ErrTransfer
	}
	if len(raw) <= InlineLimit {
		return "bundle_base64", base64.StdEncoding.EncodeToString(raw), nil
	}
	if call == nil {
		return "", "", ErrTransfer
	}
	digest := Digest(raw)
	ref := ""
	for offset := 0; offset < len(raw); offset += PartSize {
		data := raw[offset:min(offset+PartSize, len(raw))]
		pins.Part = &Part{Offset: int64(offset), Total: int64(len(raw)), Digest: digest, Checksum: Digest(data), Content: data}
		ack, err := call(ctx, pins)
		if err != nil || ctx.Err() != nil || ack.Part != nil || !ValidRef(ack.Ref) || ref != "" && ref != ack.Ref || ack.Next != int64(offset+len(data)) {
			return "", "", ErrTransfer
		}
		ref = ack.Ref
	}
	return "bundle_ref", ref, nil
}

// Import accepts exactly one encoding and verifies every offset, digest and total before releasing any bytes.
// Import принимает только один формат и проверяет смещения, дайджесты и размер до выдачи данных.
func Import(ctx context.Context, encoded string, pins Request, call Call) ([]byte, error) {
	if encoded != "" {
		if pins.Ref != "" || len(encoded) > base64.StdEncoding.EncodedLen(InlineLimit) {
			return nil, ErrTransfer
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(raw) == 0 || len(raw) > InlineLimit || base64.StdEncoding.EncodeToString(raw) != encoded {
			return nil, ErrTransfer
		}
		return raw, nil
	}
	if call == nil || !ValidRef(pins.Ref) || pins.Offset != 0 {
		return nil, ErrTransfer
	}
	var raw []byte
	var digest string
	for {
		response, err := call(ctx, pins)
		p := response.Part
		if err != nil || ctx.Err() != nil || response.Ref != "" || response.Next != 0 || p == nil || p.Offset != pins.Offset || !p.Valid() {
			clear(raw)
			return nil, ErrTransfer
		}
		if raw == nil {
			digest = p.Digest
			raw = make([]byte, p.Total)
		}
		if digest != p.Digest || int64(len(raw)) != p.Total {
			clear(raw)
			return nil, ErrTransfer
		}
		copy(raw[p.Offset:], p.Content)
		pins.Offset += int64(len(p.Content))
		if pins.Offset == p.Total {
			break
		}
	}
	if Digest(raw) != digest {
		clear(raw)
		return nil, ErrTransfer
	}
	return raw, nil
}
