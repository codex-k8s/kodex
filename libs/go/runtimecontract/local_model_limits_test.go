package runtimecontract_test

import (
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"testing"
)

// TestLocalWindows checks model isolation, reset, canonical round trips and static ceilings.
// TestLocalWindows проверяет раздельные настройки, сброс, канонизацию и ограничения каталога.
func TestLocalWindows(t *testing.T) {
	c := modelProviderFixture()
	c.RouteKind = "DIRECT"
	c.API = runtimecontract.ModelAPIChatCompletions
	c.Models = []runtimecontract.ModelProviderModel{}
	c.AddressCIDRs = []string{"192.168.10.50/32"}
	c.BaseURL = "http://192.168.10.50:8080/v1"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	key := c.DefinitionKey() + "/"
	raw := "[context.local_windows]\n\"" + key + "org/model.1\" = 262144\n\"" + key + "model-2\" = 131072\n"
	canonical, digest, err := runtimecontract.CanonicalConfigOverlay(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, hash, err := runtimecontract.CanonicalConfigOverlay(canonical)
	if err != nil || canonical != again || hash != digest {
		t.Fatal("unstable window preferences")
	}
	for id, want := range map[string]int{"org/model.1": 262144, "model-2": 131072, "unknown": 8192} {
		selected, ok := c.Model(id)
		schema := runtimecontract.OverlaySchemaForModel(nil, "", selected)
		if !ok || len(runtimecontract.DiagnoseConfigOverlayWithSchema(canonical, schema)) != 0 || len(schema.Fields) != 10 {
			t.Fatal("invalid editor schema")
		}
		got, err := selected.ResolveRuntimeContext(canonical)
		if err != nil || got.WindowTokens != want || got.MaximumOutputTokens != 1024 || got.CatalogWindowTokens != 8192 {
			t.Fatalf("window = %+v, %v", got, err)
		}
		reset, err := selected.ResolveRuntimeContext("")
		if err != nil || reset.WindowTokens != 8192 {
			t.Fatal("reset failed")
		}
	}
	c.ProviderID = "different"
	other, _ := c.Model("org/model.1")
	if got, err := other.ResolveRuntimeContext(raw); err != nil || got.WindowTokens != 8192 {
		t.Fatal("window leaked to another provider")
	}
	fixed := runtimecontract.ModelProviderModel{ID: "org/model.1", ContextWindowTokens: 4096, MaximumOutputTokens: 1024}
	if got, err := fixed.ResolveRuntimeContext(raw); err != nil || got.WindowTokens != 4096 {
		t.Fatal("window leaked to fixed model")
	}
	if _, err := fixed.ResolveRuntimeContext("context.window_tokens = 4097"); err == nil {
		t.Fatal("static ceiling bypassed")
	}
	for _, invalid := range []string{"1024", "2000001", "1.5", "true", "\"12345\"", "[16384]"} {
		if _, err := runtimecontract.ParseConfigOverlay("context.local_windows.\"" + key + "a\" = " + invalid); err == nil {
			t.Fatal("accepted invalid window", invalid)
		}
	}
	for _, bad := range []string{"[context.local_windows]", "context.local_windows = 4096", "context.local_windows.bad = 4096", "context.local_windows.\"opencode-x/\" = 4096"} {
		if _, err := runtimecontract.ParseConfigOverlay(bad); err == nil {
			t.Fatal("accepted malformed table")
		}
	}
}
