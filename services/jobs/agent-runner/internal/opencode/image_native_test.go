package opencode

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestNativeV2ImageAtChatBoundary checks the pinned OpenCode writer and compatible transport with
// a local fixture. No external model or provider credential participates.
// TestNativeV2ImageAtChatBoundary проверяет закреплённый OpenCode и совместимый транспорт
// на локальной фикстуре. Внешняя модель и реквизиты провайдера не участвуют.
func TestNativeV2ImageAtChatBoundary(t *testing.T) {
	binary := qualifiedV2Binary(t)
	var original bytes.Buffer
	if err := png.Encode(&original, image.NewGray(image.Rect(0, 0, 24, 16))); err != nil {
		t.Fatal(err)
	}
	wanted := "data:image/png;base64," + base64.StdEncoding.EncodeToString(original.Bytes())
	var found atomic.Bool
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/delivery-access") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err == nil && bytes.Contains(b, []byte(wanted)) && bytes.Contains(b, []byte("image_url")) {
			found.Store(true)
		}
		writeV2FixtureReply(w)
	}))
	defer endpoint.Close()
	home := t.TempDir()
	server := startV2Fixture(t, binary, home, home, endpoint.URL+"/v1", func(config map[string]any) {
		model := config["providers"].(map[string]any)["fixture"].(map[string]any)["models"].(map[string]any)["synthetic"].(map[string]any)
		model["capabilities"] = map[string]any{"input": []string{"text", "image"}}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	session := newV2FixtureSession(t, ctx, server.Client)
	file, err := NewAttachment("scan.png", "image/png", original.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ID: "msg_" + strings.Repeat("c", 32), Text: "Check the picture.", Delivery: DeliverySteer, Files: []Attachment{file}}
	if _, err := server.Client.ExecuteV2Turn(ctx, session, home, input, nil); err != nil {
		t.Fatal(err)
	}
	if !found.Load() {
		t.Fatal("original image missing from model transport")
	}
}
