package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract/roleimagebuild"
)

// maximumRoleEnvironmentCatalogBytes bounds catalog bytes read before JSON decoding to one MiB.
// maximumRoleEnvironmentCatalogBytes ограничивает чтение каталога перед разбором JSON одним МиБ.
const maximumRoleEnvironmentCatalogBytes = 1 << 20

// roleEnvironmentCatalog models the versioned local document; only environment base tuples become the allowlist.
// Context remains raw JSON and is not interpreted as authority by this loader.
// roleEnvironmentCatalog описывает версионированный локальный документ; в список разрешений попадают только пары баз окружений.
// Контекст остаётся сырым JSON и не трактуется загрузчиком как источник полномочий.
type roleEnvironmentCatalog struct {
	SchemaVersion uint64                  `json:"schemaVersion"`
	Context       json.RawMessage         `json:"context"`
	Environments  []roleEnvironmentRecord `json:"environments"`
}

// roleEnvironmentRecord accepts catalog presentation and setup fields while exposing exact base reference/digest pairs.
// Only the public origin requires an available standard environment with an exact platform.
// roleEnvironmentRecord принимает поля представления и настройки каталога и задаёт точные пары ссылки и дайджеста базы.
// Только публичный источник требует доступного стандартного окружения с точной платформой.
type roleEnvironmentRecord struct {
	Key                       string   `json:"key"`
	NameMessageKey            string   `json:"nameMessageKey"`
	DescriptionMessageKey     string   `json:"descriptionMessageKey"`
	UnavailableMessageKey     string   `json:"unavailableMessageKey"`
	SoftwareMessageKeys       []string `json:"softwareMessageKeys"`
	Recommended               bool     `json:"recommended"`
	Available                 bool     `json:"available"`
	CustomInstallationAllowed bool     `json:"customInstallationAllowed"`
	BaseImageReference        string   `json:"baseImageReference"`
	BaseImageDigest           string   `json:"baseImageDigest"`
	// PublicBaseImage binds the optional official origin to one local mirror entry.
	// PublicBaseImage привязывает необязательный официальный источник к одной записи зеркала.
	PublicBaseImage string `json:"publicBaseImage,omitempty"`
	// BaseDockerfile is display-only, like the package metadata. No file content authorizes a base.
	// BaseDockerfile служит только для просмотра, как и сведения о пакетах. Содержимое не разрешает базу.
	BaseDockerfile json.RawMessage                              `json:"baseDockerfile,omitempty"`
	Platforms      []struct{ OS, Architecture, Variant string } `json:"platforms"`
	Packages       []json.RawMessage                            `json:"packages"`
	Tools          []json.RawMessage                            `json:"tools"`
}

// baseAllowlist maps exact mirror pins to an optional public origin from the local catalog.
// baseAllowlist связывает точные пары зеркала с необязательным публичным источником из каталога.
type baseAllowlist map[string]string

// loadBaseAllowlist reads a bounded catalog from a clean absolute path and rejects unknown fields or trailing JSON.
// Version 1 and 1..100 nonduplicate, syntactically valid base tuples are required; no remote lookup is performed.
// loadBaseAllowlist читает ограниченный каталог по нормализованному абсолютному пути и отклоняет неизвестные поля и лишний JSON.
// Требуются версия 1 и 1..100 неповторяющихся синтаксически корректных пар баз; удалённый поиск не выполняется.
func loadBaseAllowlist(path string) (baseAllowlist, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("role environment catalog path is invalid")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("open role environment catalog")
	}
	defer file.Close()
	value, err := io.ReadAll(io.LimitReader(file, maximumRoleEnvironmentCatalogBytes+1))
	if err != nil || len(value) == 0 || len(value) > maximumRoleEnvironmentCatalogBytes {
		return nil, errors.New("read bounded role environment catalog")
	}
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.DisallowUnknownFields()
	var document roleEnvironmentCatalog
	if err := decoder.Decode(&document); err != nil {
		return nil, errors.New("decode role environment catalog")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) ||
		document.SchemaVersion != 1 || len(document.Environments) == 0 ||
		len(document.Environments) > 100 {
		return nil, errors.New("role environment catalog is invalid")
	}
	result := make(baseAllowlist, len(document.Environments))
	for _, environment := range document.Environments {
		if !validRepository(environment.BaseImageReference) ||
			!digestPattern.MatchString(environment.BaseImageDigest) {
			return nil, errors.New("role environment base image is invalid")
		}
		key := environment.BaseImageReference + "@" + environment.BaseImageDigest
		if _, exists := result[key]; exists {
			return nil, errors.New("role environment base image is duplicated")
		}
		if environment.PublicBaseImage != "" && (environment.Key != "standard" || !environment.Available ||
			environment.PublicBaseImage != roleimagebuild.PublicRunnerPin(key) || len(environment.Platforms) != 1 ||
			environment.Platforms[0].OS != "linux" || environment.Platforms[0].Architecture != "amd64" || environment.Platforms[0].Variant != "") {
			return nil, errors.New("role environment public runner pin is invalid")
		}
		result[key] = environment.PublicBaseImage
	}
	return result, nil
}

// Allows tests the exact combined reference/digest key without normalization, fallback or external access.
// Allows проверяет точный составной ключ ссылки и дайджеста без нормализации, запасного варианта или внешнего доступа.
func (allowlist baseAllowlist) Allows(reference, digest string) bool {
	_, ok := allowlist[reference+"@"+digest]
	return ok
}
