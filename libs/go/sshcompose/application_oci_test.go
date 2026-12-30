package sshcompose

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fixtureApplicationOCI creates exact bytes for an offline single-platform OCI index and scratch layer.
// fixtureApplicationOCI создаёт точные байты автономного одноплатформенного индекса OCI и слоя scratch.
func fixtureApplicationOCI(t *testing.T, arch, name string) (ApplicationDeployment, ApplicationBlobReader) {
	t.Helper()
	var layer, compressed bytes.Buffer
	tw := tar.NewWriter(&layer)
	if tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: 4}) != nil {
		t.Fatal("layer header")
	}
	if _, err := tw.Write([]byte("test")); err != nil || tw.Close() != nil {
		t.Fatal("layer contents")
	}
	w := gzip.NewWriter(&compressed)
	if _, err := w.Write(layer.Bytes()); err != nil || w.Close() != nil {
		t.Fatal("compression")
	}
	label := strings.Repeat("c", 64)
	blobs := map[string][]byte{}
	descriptor := func(kind string, raw []byte) applicationDescriptor {
		digest := "sha256:" + Digest(raw)
		blobs[digest] = raw
		return applicationDescriptor{MediaType: "application/vnd.oci.image." + kind, Digest: digest, Size: int64(len(raw))}
	}
	config, _ := json.Marshal(map[string]any{"architecture": arch, "os": "linux", "config": map[string]any{"WorkingDir": "/", "Cmd": []string{"/app/server"}, "Labels": map[string]string{"kodex.dev/application-input": label}}, "rootfs": map[string]any{"type": "layers", "diff_ids": []string{"sha256:" + Digest(layer.Bytes())}}})
	manifest, _ := json.Marshal(applicationManifest{MediaType: "application/vnd.oci.image.manifest.v1+json", SchemaVersion: 2, Config: descriptor("config.v1+json", config), Layers: []applicationDescriptor{descriptor("layer.v1.tar+gzip", compressed.Bytes())}})
	platform := descriptor("manifest.v1+json", manifest)
	platform.Platform.OS, platform.Platform.Architecture = "linux", "amd64"
	index, _ := json.Marshal(applicationManifest{MediaType: "application/vnd.oci.image.index.v1+json", SchemaVersion: 2, Manifests: []applicationDescriptor{platform}})
	root := descriptor("index.v1+json", index)
	return ApplicationDeployment{Service: ApplicationService{ContainerPort: 8080, HealthPath: "/health"}, InputSHA256: label, AdmissionSHA256: strings.Repeat("a", 64), ManifestDigest: root.Digest}, func(_ context.Context, _ bool, key string) (io.ReadCloser, error) {
		if blobs[key] == nil {
			return nil, ErrorInvalid
		}
		return io.NopCloser(bytes.NewReader(blobs[key])), nil
	}
}

// TestApplicationArchivePinsAndLimits rejects changed platform, paths, input, compression, size and trailing bytes.
// TestApplicationArchivePinsAndLimits отклоняет изменения платформы, путей, входа, сжатия, размера и хвоста.
func TestApplicationArchivePinsAndLimits(t *testing.T) {
	app, open := fixtureApplicationOCI(t, "amd64", "app/server")
	var wire bytes.Buffer
	if err := StreamApplication(t.Context(), app, open, &wire); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	config, err := prepareApplicationArchive(t.Context(), app, bytes.NewReader(wire.Bytes()), dir, io.Discard)
	if err != nil || !config.matches(config.Config) || !config.matches(config.Manifest) || config.matches(app.ManifestDigest) {
		t.Fatal("valid archive rejected")
	}
	raw := wire.Bytes()
	for _, bad := range [][]byte{raw[:len(raw)-1], append(bytes.Clone(raw), 1), bytes.Clone(raw), {0xff, 0xff, 0xff, 0xff}} {
		if len(bad) == len(raw) {
			bad[len(bad)-2] ^= 1
		}
		if _, err := prepareApplicationArchive(t.Context(), app, bytes.NewReader(bad), dir, io.Discard); err == nil {
			t.Fatal("altered archive accepted")
		}
	}
	altered := app
	altered.InputSHA256 = strings.Repeat("8", 64)
	if StreamApplication(t.Context(), altered, open, io.Discard) == nil {
		t.Fatal("wrong build label")
	}
	platform, wrong := fixtureApplicationOCI(t, "arm64", "app/server")
	if StreamApplication(t.Context(), platform, wrong, io.Discard) == nil {
		t.Fatal("wrong platform")
	}
	escaped, badPath := fixtureApplicationOCI(t, "amd64", "../server")
	wire.Reset()
	if StreamApplication(t.Context(), escaped, badPath, &wire) != nil {
		t.Fatal("fixture transport")
	}
	if _, err := prepareApplicationArchive(t.Context(), escaped, bytes.NewReader(wire.Bytes()), dir, io.Discard); err == nil {
		t.Fatal("foreign layer path")
	}
	transfer, err := beginApplicationTransfer(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer transfer.close()
	for _, bad := range []ApplicationChunk{{Offset: 1, Data: []byte{1}}, {End: true}, {Data: make([]byte, ApplicationChunkSize+1)}, {Data: []byte{1}, End: true}} {
		if transfer.appendChunk(bad) == nil {
			t.Fatal("invalid offset or frame accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = transfer.prepare(ctx, app); err == nil {
		t.Fatal("cancelled transfer accepted")
	}
}

// applicationFixtureRunner counts imports and observes only the expected local tag and configuration.
// applicationFixtureRunner считает импорты и наблюдает только ожидаемые локальные метку и конфигурацию.
type applicationFixtureRunner struct {
	imports, starts int
	digest, image   string
}

// Rootless confines the modeled load to the unprivileged profile.
// Rootless ограничивает модельную загрузку непривилегированным профилем.
func (*applicationFixtureRunner) Rootless(context.Context) bool { return true }

// LoadApplication checks that verification produced a nonempty import file before recording the effect.
// LoadApplication проверяет создание непустого архива до регистрации эффекта.
func (r *applicationFixtureRunner) LoadApplication(_ context.Context, path, image string, pins applicationImagePins) error {
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return ErrorInvalid
	}
	r.imports++
	r.digest, r.image = pins.Config, image
	return nil
}

// Run prevents the fixture from accepting pulls, builds or source bind mounts.
// Run запрещает фикстуре принять скачивание, сборку либо подключение исходников.
func (r *applicationFixtureRunner) Run(_ context.Context, args []string) error {
	if !strings.Contains(strings.Join(args, " "), "up --no-build --pull never") || len(args) < 6 {
		return ErrorInvalid
	}
	raw, err := os.ReadFile(args[5])
	if err != nil || bytes.Contains(raw, []byte(`"bind"`)) || !bytes.Contains(raw, []byte(r.image)) {
		return ErrorInvalid
	}
	r.starts++
	return nil
}

// Evidence returns exact runtime pins to exercise the post-load and restart readback.
// Evidence передаёт точные параметры окружения для проверки после загрузки и перезапуска.
func (r *applicationFixtureRunner) Evidence(_ context.Context, project string) (ContainerEvidence, error) {
	return ContainerEvidence{Project: project, ConfigDigest: r.digest, Image: r.image, ID: strings.Repeat("c", 64), Readonly: true, Memory: 384 << 20, NanoCPUs: 750000000, PIDs: 64, Restart: "no", Mounts: []ContainerMount{{Type: "volume", Name: project + "_state", Destination: "/state", RW: true}}}, nil
}

// TestApplicationHelperOnce verifies the complete signed SSHv2 stream, lost-ack lookup and cleanup.
// TestApplicationHelperOnce проверяет весь подписанный поток SSHv2, чтение при потере ответа и очистку.
func TestApplicationHelperOnce(t *testing.T) {
	app, open := fixtureApplicationOCI(t, "amd64", "app/server")
	var wire bytes.Buffer
	if err := StreamApplication(t.Context(), app, open, &wire); err != nil {
		t.Fatal(err)
	}
	permit := fixturePermit(t, fixtureBundle(t))
	permit.Target.RuntimeImage = ApplicationTarget
	permit.Version, permit.Application = ApplicationProtocol, &app
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	runner := &applicationFixtureRunner{}
	helper := Helper{Target: permit.Target, OwnerKeys: map[string]ed25519.PublicKey{Digest(public): public}, RootDirectory: t.TempDir(), Runner: runner, Health: func(context.Context, int, string) bool { return true }}
	for _, purpose := range []string{"DEPLOY", "STATUS", "DEPLOY"} {
		permit.Purpose = purpose
		signed, err := Sign(permit, private, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		reader, writer := io.Pipe()
		var result bytes.Buffer
		done := make(chan error, 1)
		go func() { done <- helper.Serve(t.Context(), reader, &result) }()
		send := func(request Request) {
			if err := json.NewEncoder(writer).Encode(request); err != nil {
				t.Fatal(err)
			}
		}
		send(Request{Permit: signed})
		if purpose == "DEPLOY" && runner.imports == 0 {
			send(Request{Chunk: &ApplicationChunk{Data: wire.Bytes()}})
			send(Request{Chunk: &ApplicationChunk{Offset: int64(wire.Len()), End: true}})
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		_ = writer.Close()
		var response Response
		if Decode(bytes.TrimSpace(result.Bytes()), &response, 16384) != nil || response.Receipt == nil || response.Receipt.State != "SUCCEEDED" || response.Receipt.ConfigDigest != runner.digest || !response.Receipt.Matches(permit) || runner.imports != 1 || runner.starts != 1 {
			t.Fatal("application effect or evidence mismatch")
		}
	}
	if files, _ := filepath.Glob(filepath.Join(helper.RootDirectory, ".application-*")); len(files) != 0 {
		t.Fatal("transfer leaked files")
	}
}
