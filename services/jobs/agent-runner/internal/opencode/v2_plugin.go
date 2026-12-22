package opencode

import (
	"context"
	_ "embed"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// v2ManagedPlugin is application-owned, dependency-free native configuration.
// v2ManagedPlugin — штатный native plugin без сторонних зависимостей.
//
//go:embed managed_v2_plugin.mjs
var v2ManagedPlugin []byte

// v2Measurement is the dependency-free bounded provider SSE accounting module.
// v2Measurement — ограниченный модуль подсчёта provider SSE без сторонней зависимости.
//
//go:embed model_measurement.mjs
var v2Measurement []byte

// v2ModelInputSnapshot contains the managed pre-fetch sanitizer, embedded with the plugin.
// v2ModelInputSnapshot содержит санитаризацию перед отправкой, встроенную в управляемый plugin.
//
//go:embed model_input_snapshot.mjs
var v2ModelInputSnapshot []byte

// v2ModelAttachmentAccess links the native request and privately validates owner file access.
// v2ModelAttachmentAccess связывает запрос модели с приватной проверкой доступа владельца.
//
//go:embed model_attachment_access.mjs
var v2ModelAttachmentAccess []byte

// v2ManagedContext adds current, non-persisted owner-approved memory to the primary model request.
// v2ManagedContext добавляет текущую утверждённую память только во вход основного запроса модели.
//
//go:embed managed_context.mjs
var v2ManagedContext []byte

// v2RuntimeContext projects current permissions against the native tool set at each inference.
// v2RuntimeContext сопоставляет текущие права и нативный каталог при каждом запросе модели.
//
//go:embed runtime_context.mjs
var v2RuntimeContext []byte

// InstallV2Plugin writes a local V2 plugin package into a private, runner-owned HOME.
// OpenCode requires its configured plugin target to be a directory.
// InstallV2Plugin записывает локальный пакет V2 в приватный HOME. OpenCode требует каталог плагина.
func InstallV2Plugin(home string) (string, error) {
	info, err := os.Lstat(home)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 || !filepath.IsAbs(home) || filepath.Clean(home) != home {
		return "", ErrProtocol
	}
	directory := filepath.Join(home, "kodex-managed-plugin")
	if err := os.Mkdir(directory, 0o700); err != nil {
		return "", ErrProtocol
	}
	if os.WriteFile(filepath.Join(directory, "package.json"), []byte("{\"type\":\"module\"}\n"), 0o400) != nil ||
		os.WriteFile(filepath.Join(directory, "index.js"), v2ManagedPlugin, 0o400) != nil ||
		os.WriteFile(filepath.Join(directory, "model_measurement.mjs"), v2Measurement, 0o400) != nil ||
		os.WriteFile(filepath.Join(directory, "model_input_snapshot.mjs"), v2ModelInputSnapshot, 0o400) != nil ||
		os.WriteFile(filepath.Join(directory, "runtime_context.mjs"), v2RuntimeContext, 0o400) != nil ||
		os.WriteFile(filepath.Join(directory, "managed_context.mjs"), v2ManagedContext, 0o400) != nil ||
		os.WriteFile(filepath.Join(directory, "model_attachment_access.mjs"), v2ModelAttachmentAccess, 0o400) != nil {
		return "", ErrProtocol
	}
	return (&url.URL{Scheme: "file", Path: directory}).String(), nil
}

// CheckV2Plugin confirms that native tool filtering and model request hooks were installed at
// the exact location before prompt admission. A missing or failed plugin closes execution.
// CheckV2Plugin проверяет активность фильтра и перехвата model request до приёма в указанной локации.
func (client *Client) CheckV2Plugin(ctx context.Context, location string) error {
	if !filepath.IsAbs(location) || filepath.Clean(location) != location {
		return ErrProtocol
	}
	var result struct {
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
		Data []struct {
			ID    string `json:"id"`
			State struct {
				Status string `json:"status"`
			} `json:"state"`
		} `json:"data"`
	}
	path := "/api/plugin?" + url.Values{"location[directory]": {location}}.Encode()
	activation, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	retry := time.NewTicker(40 * time.Millisecond)
	defer retry.Stop()
	for {
		result.Data = nil
		if err := client.call(activation, http.MethodGet, path, nil, &result); err != nil {
			return err
		}
		if result.Location.Directory != location {
			return ErrProtocol
		}
		for _, plugin := range result.Data {
			if plugin.ID != "kodex.managed" {
				continue
			}
			if plugin.State.Status == "active" {
				return nil
			}
			return ErrProtocol
		}
		// Native readiness can precede location-local plugin inventory activation.
		// Готовность native сервера может опережать активацию плагина выбранной локации.
		select {
		case <-activation.Done():
			return ErrProtocol
		case <-retry.C:
		}
	}
}
