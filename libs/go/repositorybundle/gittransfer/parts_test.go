package gittransfer

import (
	"bytes"
	"context"
	"testing"
)

// TestRoundTrip checks both transfer boundaries, a short final part and a full 64 MiB round trip.
// TestRoundTrip проверяет оба порога передачи, короткую последнюю часть и обмен полными 64 МиБ.
func TestRoundTrip(t *testing.T) {
	for _, size := range []int{1, InlineLimit, InlineLimit + 1, PartSize, PartSize + 1, MaximumBytes} {
		body := bytes.Repeat([]byte{27}, size)
		parts := map[int64]*Part{}
		ref := "gitb_" + Digest(body)
		channel := func(ctx context.Context, r Request) (Response, error) {
			if p := r.Part; p != nil {
				if !p.Valid() || parts[p.Offset] != nil {
					t.Fatal("noncanonical part")
				}
				parts[p.Offset] = p
				return Response{Ref: ref, Next: p.Offset + int64(len(p.Content))}, nil
			}
			if r.Ref != ref {
				t.Fatal("unexpected locator")
			}
			return Response{Part: parts[r.Offset]}, nil
		}
		key, value, err := Export(t.Context(), body, Request{}, channel)
		if err != nil {
			t.Fatal(size, err)
		}
		var pins Request
		if size > InlineLimit {
			if key != "bundle_ref" || value != ref || len(parts) != (size+PartSize-1)/PartSize {
				t.Fatal("unexpected bundle reference")
			}
			pins.Ref, value = value, ""
		} else if key != "bundle_base64" || len(parts) != 0 {
			t.Fatal("unexpected inline encoding")
		}
		raw, err := Import(t.Context(), value, pins, channel)
		if err != nil || !bytes.Equal(body, raw) {
			t.Fatal(size, err)
		}
	}
}

// TestCorruptPart never returns partial data, including after a valid first part.
// TestCorruptPart исключает выдачу неполных данных, даже если первая часть корректна.
func TestCorruptPart(t *testing.T) {
	data := make([]byte, PartSize+1)
	digest := Digest(data)
	pins := Request{Ref: "gitb_" + digest}
	for _, variant := range []string{"offset", "size", "checksum", "digest", "content", "truncated", "excess", "gap"} {
		read := func(ctx context.Context, r Request) (Response, error) {
			end := min(int64(len(data)), r.Offset+PartSize)
			p := &Part{Offset: r.Offset, Total: int64(len(data)), Content: data[r.Offset:end], Digest: digest, Checksum: Digest(data[r.Offset:end])}
			if r.Offset != 0 {
				switch variant {
				case "offset":
					p.Offset = 0
				case "size":
					p.Total++
				case "checksum":
					p.Checksum = digest
				case "digest":
					p.Digest = p.Checksum
				case "content":
					p.Content = []byte{2}
					p.Checksum = Digest(p.Content)
				case "truncated":
					p.Content = nil
				case "excess":
					p.Total = MaximumBytes + 1
				case "gap":
					return Response{}, nil
				}
			}
			return Response{Part: p}, nil
		}
		if raw, err := Import(t.Context(), "", pins, read); err == nil || raw != nil {
			t.Fatal(variant)
		}
	}
	if _, err := Import(t.Context(), "YQ==", pins, nil); err == nil {
		t.Fatal("ambiguous transport")
	}
	if _, _, err := Export(t.Context(), data, Request{}, func(context.Context, Request) (Response, error) {
		return Response{Ref: pins.Ref, Next: PartSize - 1}, nil
	}); err == nil {
		t.Fatal("short acknowledgement")
	}
}
