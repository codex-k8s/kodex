package runtimecontract

import (
	"encoding/json"
	"strings"
	"testing"
)

// inventoryFixture creates a digest-consistent platform inventory with every tool explicitly missing.
// inventoryFixture создаёт согласованный по дайджестам реестр платформы, где каждый инструмент явно отсутствует.
func inventoryFixture() ImageToolInventory {
	digest := strings.Repeat("a", 64)
	manifest := ImageToolManifest{Schema: ImageInventorySchema, SpecSHA256: digest, ImmutableBuildSHA256: digest, RuntimeContractSHA256: digest, Platform: "linux/amd64"}
	for _, probe := range ImageToolProbes() {
		manifest.Tools = append(manifest.Tools, ImageToolObservation{Name: probe.Name, Status: "MISSING", Required: probe.Required})
	}
	raw, _ := json.Marshal(manifest)
	return ImageToolInventory{Schema: ImageInventoryBindingSchema, ImageDigest: "sha256:" + digest, ProvenanceSHA256: digest, Platforms: []ImagePlatformInventory{{PlatformDigest: "sha256:" + digest, ManifestSHA256: ImageInventorySHA256(raw), Manifest: manifest}}}
}

// TestGoimportsProbeUsesSuccessfulFormattingReadinessNotUsage prevents a usage-error exit from
// standing in for the required successful empty-input formatting probe.
// TestGoimportsProbeUsesSuccessfulFormattingReadinessNotUsage не допускает подмены успешной
// проверки форматирования пустого входа завершением с ошибкой справки.
func TestGoimportsProbeUsesSuccessfulFormattingReadinessNotUsage(t *testing.T) {
	for _, probe := range ImageToolProbes() {
		if probe.Name != "goimports" {
			continue
		}
		if len(probe.Args) != 0 || !probe.Required {
			t.Fatal("goimports must format stdin EOF, not accept a failed usage probe")
		}
		return
	}
	t.Fatal("required goimports probe is absent")
}

// TestChromiumProbeObservesNativeExecutableBeforeDistributionWrapper pins the native version probe
// ahead of distribution wrappers that may need unavailable rootfs resources.
// TestChromiumProbeObservesNativeExecutableBeforeDistributionWrapper закрепляет проверку версии
// нативной программы перед обёртками дистрибутива, которым могут требоваться отсутствующие ресурсы rootfs.
func TestChromiumProbeObservesNativeExecutableBeforeDistributionWrapper(t *testing.T) {
	for _, probe := range ImageToolProbes() {
		if probe.Name == "chromium" {
			if len(probe.Paths) == 0 || probe.Paths[0] != "/usr/lib/chromium/chromium" || len(probe.Args) != 1 || probe.Args[0] != "--version" || !probe.Required {
				t.Fatal("native Chromium version probe is missing")
			}
			return
		}
	}
	t.Fatal("required Chromium probe is absent")
}

// TestImageToolInventoryClosedSchemaAndBinding rejects forged probe metadata, duplicate platforms,
// malformed JSON, and broken digests while ensuring error text does not disclose submitted values.
// TestImageToolInventoryClosedSchemaAndBinding отклоняет поддельные метаданные, повторные платформы,
// неверный JSON и дайджесты, проверяя отсутствие переданных значений в тексте ошибки.
func TestImageToolInventoryClosedSchemaAndBinding(t *testing.T) {
	value := inventoryFixture()
	raw, _ := json.Marshal(value)
	if _, err := DecodeImageToolInventory(raw); err != nil {
		t.Fatal("valid observed missing inventory rejected")
	}
	count := 0
	for _, probe := range ImageToolProbes() {
		if probe.Required {
			count++
		}
	}
	if count != 38 || len(ImageToolProbes()) != 51 {
		t.Fatal("required QA registry is incomplete")
	}
	for _, test := range []struct {
		name   string
		mutate func(*ImageToolInventory)
	}{
		{"digest", func(v *ImageToolInventory) { v.Platforms[0].ManifestSHA256 = strings.Repeat("b", 64) }},
		{"unknown tool", func(v *ImageToolInventory) { v.Platforms[0].Manifest.Tools[0].Name = "arbitrary" }},
		{"missing fabricated", func(v *ImageToolInventory) { v.Platforms[0].Manifest.Tools[0].Version = "1.2.3" }},
		{"not verified", func(v *ImageToolInventory) { v.Platforms[0].Manifest.Tools[0].Status = "AVAILABLE" }},
		{"duplicate", func(v *ImageToolInventory) { v.Platforms = append(v.Platforms, v.Platforms[0]) }},
		{"required forged", func(v *ImageToolInventory) { v.Platforms[0].Manifest.Tools[0].Required = false }},
		{"unsafe version", func(v *ImageToolInventory) {
			v.Platforms[0].Manifest.Tools[0] = ImageToolObservation{Name: "bash", Status: "VERIFIED", Path: "/bin/bash", Version: "PRIVATE_SENTINEL", SHA256: strings.Repeat("a", 64), Required: true}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			v := inventoryFixture()
			test.mutate(&v)
			data, _ := json.Marshal(v)
			if _, err := DecodeImageToolInventory(data); err == nil {
				t.Fatal("invalid inventory accepted")
			}
		})
	}
	for _, data := range [][]byte{
		[]byte(strings.Replace(string(raw), `"schema":`, `"schema":"duplicate","schema":`, 1)),
		[]byte(strings.Replace(string(raw), `"schema":`, `"private_payload":"PRIVATE_SENTINEL","schema":`, 1)),
		append(raw, []byte(`{}`)...), make([]byte, MaximumImageInventoryBytes+1),
	} {
		if _, err := DecodeImageToolInventory(data); err == nil || strings.Contains(err.Error(), "PRIVATE_SENTINEL") {
			t.Fatal("invalid JSON accepted or disclosed")
		}
	}
}

// TestImageToolManifestExactCanonicalBytes rejects even a trailing newline that changes manifest bytes.
// TestImageToolManifestExactCanonicalBytes отклоняет даже конечный перевод строки, меняющий байты манифеста.
func TestImageToolManifestExactCanonicalBytes(t *testing.T) {
	manifest := inventoryFixture().Platforms[0].Manifest
	raw, _ := json.Marshal(manifest)
	if _, err := DecodeImageToolManifest(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeImageToolManifest(append(raw, '\n')); err == nil {
		t.Fatal("noncanonical manifest accepted")
	}
}

// TestImageInputFeaturesBindExactCanonicalManifest preserves legacy bytes and requires every platform's closed feature proof.
// TestImageInputFeaturesBindExactCanonicalManifest сохраняет прежние байты и требует закрытое доказательство каждой платформы.
func TestImageInputFeaturesBindExactCanonicalManifest(t *testing.T) {
	legacy := inventoryFixture()
	old, _ := json.Marshal(legacy.Platforms[0].Manifest)
	if strings.Contains(string(old), "inputFeatures") || legacy.SupportsInputFeature(ContextWindowInputFeature) || (*ImageToolInventory)(nil).SupportsInputFeature(ContextWindowInputFeature) {
		t.Fatal("legacy inventory became feature proof")
	}
	supported := inventoryFixture()
	supported.Platforms[0].Manifest.InputFeatures = []string{ContextWindowInputFeature}
	raw, _ := json.Marshal(supported.Platforms[0].Manifest)
	supported.Platforms[0].ManifestSHA256 = ImageInventorySHA256(raw)
	if supported.Platforms[0].ManifestSHA256 == legacy.Platforms[0].ManifestSHA256 || !supported.SupportsInputFeature(ContextWindowInputFeature) {
		t.Fatal("feature was not digest-bound")
	}
	if _, err := DecodeImageToolManifest(raw); err != nil {
		t.Fatal(err)
	}
	stale := supported
	stale.Platforms = append([]ImagePlatformInventory(nil), supported.Platforms...)
	stale.Platforms[0].ManifestSHA256 = legacy.Platforms[0].ManifestSHA256
	if stale.SupportsInputFeature(ContextWindowInputFeature) {
		t.Fatal("stale manifest hash accepted")
	}
	other := legacy.Platforms[0]
	other.Manifest.Platform = "linux/arm64"
	raw, _ = json.Marshal(other.Manifest)
	other.ManifestSHA256 = ImageInventorySHA256(raw)
	supported.Platforms = append(supported.Platforms, other)
	if supported.SupportsInputFeature(ContextWindowInputFeature) {
		t.Fatal("one platform implied support on another")
	}
	for _, features := range [][]string{{"PRIVATE_SENTINEL"}, {ContextWindowInputFeature, ContextWindowInputFeature}} {
		manifest := legacy.Platforms[0].Manifest
		manifest.InputFeatures = features
		raw, _ := json.Marshal(manifest)
		if _, err := DecodeImageToolManifest(raw); err == nil || strings.Contains(err.Error(), "PRIVATE_SENTINEL") {
			t.Fatal("unknown or duplicate input feature accepted or disclosed")
		}
	}
}

// TestLocalWindowInventory requires both the legacy and the scoped feature in canonical order.
// TestLocalWindowInventory проверяет совместимость старых и новых деклараций образа.
func TestLocalWindowInventory(t *testing.T) {
	inv := inventoryFixture()
	p := &inv.Platforms[0]
	for _, features := range [][]string{{ContextWindowInputFeature}, {ContextWindowInputFeature, LocalWindowsInputFeature}, {LocalWindowsInputFeature}, {LocalWindowsInputFeature, ContextWindowInputFeature}} {
		p.Manifest.InputFeatures = features
		raw, _ := json.Marshal(p.Manifest)
		p.ManifestSHA256 = ImageInventorySHA256(raw)
		if inv.SupportsInputFeature(LocalWindowsInputFeature) != (len(features) == 2 && features[0] == ContextWindowInputFeature) {
			t.Fatal("invalid feature admission", features)
		}
	}
}

// TestGitLabInventoryCompatibility preserves the original 50-entry manifest and
// rejects missing predecessors, reordering and unregistered additions.
// TestGitLabInventoryCompatibility сохраняет исходную ведомость из 50 записей
// и отклоняет пропуски предшественников, перестановки и посторонние инструменты.
func TestGitLabInventoryCompatibility(t *testing.T) {
	manifest := inventoryFixture().Platforms[0].Manifest
	if tail := manifest.Tools[50]; tail.Name != "glab" || tail.Required {
		t.Fatal("glab must extend the optional inventory")
	}
	manifest.Tools = manifest.Tools[:50]
	raw, _ := json.Marshal(manifest)
	if _, err := DecodeImageToolManifest(raw); err != nil {
		t.Fatal("original manifest rejected", err)
	}
	manifest.Tools[49].Name = "glab"
	if manifest.Validate() == nil {
		t.Fatal("glab replaced a previous observation")
	}
	manifest.Tools = manifest.Tools[:49]
	if manifest.Validate() == nil {
		t.Fatal("truncated inventory accepted")
	}
}
