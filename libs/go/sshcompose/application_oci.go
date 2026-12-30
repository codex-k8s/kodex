package sshcompose

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strings"
)

// MaximumApplicationBytes limits the entire transfer on the offline server, including framing.
// MaximumApplicationBytes ограничивает всю передачу на изолированный сервер с учётом заголовков.
const MaximumApplicationBytes = 48 << 20

// maximumApplicationLayer bounds the unpacked scratch layer independently of compression ratio.
// maximumApplicationLayer ограничивает распакованный слой scratch независимо от коэффициента сжатия.
const maximumApplicationLayer = 128 << 20

// maximumApplicationMetadata bounds a single OCI JSON document before decoding.
// maximumApplicationMetadata ограничивает один документ OCI JSON до разбора.
const maximumApplicationMetadata = 128 << 10

// ApplicationChunk carries a contiguous fragment of a single content-addressed transfer.
// ApplicationChunk передаёт непрерывный фрагмент одного потока с адресацией по содержимому.
type ApplicationChunk struct {
	Offset int64  `json:"offset"`
	Data   []byte `json:"data,omitempty"`
	End    bool   `json:"end,omitempty"`
}

// ApplicationBlobReader opens only a pinned manifest or blob within an authorized repository.
// ApplicationBlobReader открывает только закреплённый манифест либо объект разрешённого репозитория.
type ApplicationBlobReader func(context.Context, bool, string) (io.ReadCloser, error)

// applicationDescriptor excludes inline content, alternate sources and foreign layers.
// applicationDescriptor исключает встроенные данные, альтернативные источники и внешние слои.
type applicationDescriptor struct {
	MediaType string                                     `json:"mediaType"`
	Size      int64                                      `json:"size"`
	Digest    string                                     `json:"digest"`
	URLs      []string                                   `json:"urls"`
	Data      []byte                                     `json:"data"`
	Platform  struct{ OS, Architecture, Variant string } `json:"platform"`
}

// valid limits all descriptor-directed reads before the gateway opens them.
// valid ограничивает все чтения по дескрипторам до обращения шлюза.
func (d applicationDescriptor) valid(limit int64) bool {
	return len(d.URLs) == 0 && len(d.Data) == 0 && d.Size > 0 && d.Size <= limit && strings.HasPrefix(d.Digest, "sha256:") && digestPattern.MatchString(strings.TrimPrefix(d.Digest, "sha256:"))
}

// applicationManifest models only the pinned platform and executable layer of the closed recipe.
// applicationManifest описывает только закреплённую платформу и слой программы закрытого рецепта.
type applicationManifest struct {
	SchemaVersion int                     `json:"schemaVersion"`
	MediaType     string                  `json:"mediaType"`
	Manifests     []applicationDescriptor `json:"manifests"`
	Config        applicationDescriptor   `json:"config"`
	Layers        []applicationDescriptor `json:"layers"`
}

// applicationJSON verifies exact wire bytes and rejects ambiguous keys before projecting OCI fields.
// applicationJSON проверяет точные байты и отклоняет неоднозначные ключи до чтения полей OCI.
func applicationJSON(raw []byte, digest string, output any) error {
	if len(raw) == 0 || len(raw) > maximumApplicationMetadata || "sha256:"+Digest(raw) != digest || rejectDuplicateKeys(json.NewDecoder(bytes.NewReader(raw))) != nil || json.Unmarshal(raw, output) != nil {
		return ErrorInvalid
	}
	return nil
}

// applicationDocuments processes a single image or one explicit platform within a BuildKit index.
// Unknown attestation manifests never become executable platform candidates.
// applicationDocuments читает один образ либо одну явно указанную платформу в индексе BuildKit.
// Манифесты доказательств не становятся кандидатами для исполнения.
func applicationDocuments(app ApplicationDeployment, document func(bool, string, int64) ([]byte, error)) (applicationDescriptor, applicationDescriptor, []byte, error) {
	var empty applicationDescriptor
	if app.Validate() != nil {
		return empty, empty, nil, ErrorInvalid
	}
	raw, err := document(true, app.ManifestDigest, 0)
	var m applicationManifest
	if err != nil || applicationJSON(raw, app.ManifestDigest, &m) != nil || m.SchemaVersion != 2 {
		return empty, empty, nil, ErrorInvalid
	}
	if m.MediaType == "application/vnd.oci.image.index.v1+json" {
		var image applicationDescriptor
		for _, d := range m.Manifests {
			if d.Platform.OS == "unknown" && d.Platform.Architecture == "unknown" {
				continue
			}
			if d.Platform.OS != "linux" || d.Platform.Architecture != "amd64" || d.Platform.Variant != "" || image.Digest != "" {
				return empty, empty, nil, ErrorInvalid
			}
			image = d
		}
		if !image.valid(maximumApplicationMetadata) || image.MediaType != "application/vnd.oci.image.manifest.v1+json" {
			return empty, empty, nil, ErrorInvalid
		}
		raw, err = document(true, image.Digest, image.Size)
		m = applicationManifest{}
		if err != nil || applicationJSON(raw, image.Digest, &m) != nil || m.SchemaVersion != 2 {
			return empty, empty, nil, ErrorInvalid
		}
	}
	if m.MediaType != "application/vnd.oci.image.manifest.v1+json" || !m.Config.valid(maximumApplicationMetadata) || m.Config.MediaType != "application/vnd.oci.image.config.v1+json" || len(m.Layers) != 1 || !m.Layers[0].valid(MaximumApplicationBytes-3*(maximumApplicationMetadata+4)) || m.Layers[0].MediaType != "application/vnd.oci.image.layer.v1.tar+gzip" {
		return empty, empty, nil, ErrorInvalid
	}
	raw, err = document(false, m.Config.Digest, m.Config.Size)
	var config struct {
		OS, Architecture, Variant string
		Config                    struct {
			Cmd, Entrypoint []string
			WorkingDir      string
			Labels          map[string]string
			Volumes         map[string]any
		}
		RootFS struct {
			Type    string
			DiffIDs []string `json:"diff_ids"`
		}
	}
	if err != nil || applicationJSON(raw, m.Config.Digest, &config) != nil || config.OS != "linux" || config.Architecture != "amd64" || config.Variant != "" || config.RootFS.Type != "layers" || len(config.RootFS.DiffIDs) != 1 ||
		len(config.Config.Entrypoint) != 0 || len(config.Config.Volumes) != 0 || config.Config.WorkingDir != "/" || len(config.Config.Cmd) != 1 || config.Config.Cmd[0] != "/app/server" || config.Config.Labels["kodex.dev/application-input"] != app.InputSHA256 {
		return empty, empty, nil, ErrorInvalid
	}
	return m.Config, m.Layers[0], raw, nil
}

// StreamApplication sends bounded metadata followed by exactly one verified compressed scratch layer.
// StreamApplication передаёт ограниченные метаданные и ровно один проверяемый сжатый слой scratch.
func StreamApplication(ctx context.Context, app ApplicationDeployment, open ApplicationBlobReader, output io.Writer) error {
	if open == nil || output == nil {
		return ErrorInvalid
	}
	_, layer, _, err := applicationDocuments(app, func(manifest bool, digest string, size int64) ([]byte, error) {
		r, err := open(ctx, manifest, digest)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		raw, err := io.ReadAll(io.LimitReader(r, maximumApplicationMetadata+1))
		if err != nil || len(raw) > maximumApplicationMetadata || size != 0 && int64(len(raw)) != size || binary.Write(output, binary.BigEndian, uint32(len(raw))) != nil {
			return nil, ErrorInvalid
		}
		_, err = output.Write(raw)
		return raw, err
	})
	if err != nil {
		return err
	}
	r, err := open(ctx, false, layer.Digest)
	if err != nil {
		return err
	}
	defer r.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(output, h), io.LimitReader(r, layer.Size+1))
	if err != nil || n != layer.Size || "sha256:"+hex.EncodeToString(h.Sum(nil)) != layer.Digest || ctx.Err() != nil {
		return ErrorInvalid
	}
	return nil
}

// applicationImagePins binds both forms of an immutable Docker image ID to verified OCI bytes.
// applicationImagePins связывает обе формы идентификатора Docker с проверенными байтами OCI.
type applicationImagePins struct {
	Config, Manifest string
}

// matches accepts the verified configuration ID or the exact OCI platform manifest selected by containerd.
// matches принимает проверенный ID конфигурации либо точный манифест платформы OCI, выбранный containerd.
func (p applicationImagePins) matches(id string) bool {
	valid := func(value string) bool {
		return strings.HasPrefix(value, "sha256:") && digestPattern.MatchString(strings.TrimPrefix(value, "sha256:"))
	}
	return valid(p.Config) && valid(p.Manifest) && (id == p.Config || id == p.Manifest)
}

// prepareApplicationArchive independently verifies each descriptor, platform, layer and diff ID.
// It creates a private Docker archive without extracting repository paths onto the host.
// prepareApplicationArchive независимо проверяет каждый дескриптор, платформу, слой и diff ID.
// Создаёт закрытый архив Docker без распаковки путей репозитория на сервер.
func prepareApplicationArchive(ctx context.Context, app ApplicationDeployment, in io.ReadSeeker, directory string, output io.Writer) (applicationImagePins, error) {
	reader := io.LimitReader(in, MaximumApplicationBytes+1)
	var platform []byte
	config, layer, raw, err := applicationDocuments(app, func(manifest bool, _ string, size int64) ([]byte, error) {
		var n uint32
		if binary.Read(reader, binary.BigEndian, &n) != nil || n == 0 || n > maximumApplicationMetadata || size != 0 && int64(n) != size {
			return nil, ErrorInvalid
		}
		b := make([]byte, n)
		_, err := io.ReadFull(reader, b)
		if manifest {
			platform = b
		}
		return b, err
	})
	if err != nil {
		return applicationImagePins{}, err
	}
	file, err := os.CreateTemp(directory, ".layer-")
	if err != nil {
		return applicationImagePins{}, err
	}
	defer file.Close()
	if os.Remove(file.Name()) != nil {
		return applicationImagePins{}, ErrorInvalid
	}
	offset, err := in.Seek(0, io.SeekCurrent)
	if err != nil {
		return applicationImagePins{}, err
	}
	compressed, plain := sha256.New(), sha256.New()
	limited := &io.LimitedReader{R: reader, N: layer.Size}
	gz, err := gzip.NewReader(io.TeeReader(limited, compressed))
	if err != nil {
		return applicationImagePins{}, ErrorInvalid
	}
	defer gz.Close()
	n, err := io.Copy(io.MultiWriter(file, plain), io.LimitReader(gz, maximumApplicationLayer+1))
	var extra [1]byte
	_, end := io.ReadFull(reader, extra[:])
	var root struct {
		RootFS struct {
			DiffIDs []string `json:"diff_ids"`
		}
	}
	if err != nil || n > maximumApplicationLayer || limited.N != 0 || end != io.EOF || ctx.Err() != nil ||
		"sha256:"+hex.EncodeToString(compressed.Sum(nil)) != layer.Digest || json.Unmarshal(raw, &root) != nil || len(root.RootFS.DiffIDs) != 1 || "sha256:"+hex.EncodeToString(plain.Sum(nil)) != root.RootFS.DiffIDs[0] {
		return applicationImagePins{}, ErrorInvalid
	}
	if !applicationLayer(io.NewSectionReader(file, 0, n)) {
		return applicationImagePins{}, ErrorInvalid
	}
	if _, err = in.Seek(offset, io.SeekStart); err != nil {
		return applicationImagePins{}, err
	}
	// Docker с containerd использует ID манифеста. Пересборка из несжатого слоя меняет этот ID.
	pins := applicationImagePins{Config: config.Digest, Manifest: "sha256:" + Digest(platform)}
	blob := func(digest string) string { return "blobs/sha256/" + strings.TrimPrefix(digest, "sha256:") }
	configName, layerName := blob(config.Digest), blob(layer.Digest)
	tag := strings.TrimPrefix(app.ManifestDigest, "sha256:")
	descriptor := map[string]any{"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": pins.Manifest, "size": len(platform),
		"platform": map[string]string{"os": "linux", "architecture": "amd64"}, "annotations": map[string]string{"io.containerd.image.name": app.LocalImage(), "org.opencontainers.image.ref.name": tag}}
	index, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.index.v1+json", "manifests": []any{descriptor}})
	layout := []byte(`{"imageLayoutVersion":"1.0.0"}`)
	manifest, _ := json.Marshal([]map[string]any{{"Config": configName, "RepoTags": []string{app.LocalImage()}, "Layers": []string{layerName}}})
	tw := tar.NewWriter(output)
	for _, entry := range []struct {
		name string
		size int64
		r    io.Reader
	}{
		{"oci-layout", int64(len(layout)), bytes.NewReader(layout)},
		{"index.json", int64(len(index)), bytes.NewReader(index)},
		{blob(pins.Manifest), int64(len(platform)), bytes.NewReader(platform)},
		{configName, int64(len(raw)), bytes.NewReader(raw)},
		{layerName, layer.Size, in},
		{"manifest.json", int64(len(manifest)), bytes.NewReader(manifest)},
	} {
		if ctx.Err() != nil || tw.WriteHeader(&tar.Header{Name: entry.name, Mode: 0600, Size: entry.size}) != nil {
			return applicationImagePins{}, ErrorInvalid
		}
		if _, err := io.CopyN(tw, entry.r, entry.size); err != nil {
			return applicationImagePins{}, err
		}
	}
	return pins, tw.Close()
}

// applicationLayer accepts only the executable and its directory from the fixed scratch recipe.
// applicationLayer принимает только программу и её каталог из фиксированного рецепта scratch.
func applicationLayer(r io.Reader) bool {
	tr := tar.NewReader(r)
	directory, server := false, false
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return server
		}
		if err != nil || h.Linkname != "" || h.Mode&07000 != 0 {
			return false
		}
		switch {
		case h.Name == "app/" && h.Typeflag == tar.TypeDir && !directory:
			directory = true
		case h.Name == "app/server" && h.Typeflag == tar.TypeReg && h.Mode&0111 != 0 && h.Size > 0 && !server:
			server = true
		default:
			return false
		}
	}
}
