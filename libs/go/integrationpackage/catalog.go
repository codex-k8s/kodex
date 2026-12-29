package integrationpackage

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// CatalogPath identifies the reserved root index in an exact Git tree.
// CatalogPath обозначает зарезервированный корневой индекс точного дерева Git.
const CatalogPath = "kodex-catalog.v1.json"

// CatalogSchema distinguishes this bounded list of JSON packages from executable manifests.
// CatalogSchema отличает ограниченный список пакетов JSON от исполняемых манифестов.
const CatalogSchema = "kodex.integration-catalog/v1"

// CatalogEntry describes one candidate file in the same commit, never a remote URL or grant.
// CatalogEntry описывает файл кандидата в том же коммите, не предоставляя ссылок наружу или прав.
type CatalogEntry struct {
	Key     string `json:"key"`
	Version string `json:"version"`
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
}

// catalogPath limits declared paths to portable JSON files below the repository root.
// catalogPath ограничивает пути переносимыми JSON-файлами внутри репозитория.
var catalogPath = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_./-]*\.json$`)

// catalogDigest accepts the exact lowercase SHA-256 of the original bytes.
// catalogDigest допускает только SHA-256 исходных байтов в нижнем регистре.
var catalogDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// errCatalog hides untrusted field contents from operator diagnostics.
// errCatalog исключает содержимое недоверенных полей из диагностики оператора.
var errCatalog = errors.New("integration catalog is invalid")

// ValidCatalogEntries checks all version and path pins before any one entry becomes selectable.
// ValidCatalogEntries проверяет версии и пути всех записей до допуска любой из них к выбору.
func ValidCatalogEntries(entries []CatalogEntry) bool {
	if len(entries) == 0 || len(entries) > 32 {
		return false
	}
	versions, paths := map[string]bool{}, map[string]bool{}
	for _, item := range entries {
		version := item.Key + "@" + item.Version
		if !validKey(item.Key) || len(item.Version) > 32 || !versionPattern.MatchString(item.Version) || !catalogDigest.MatchString(item.SHA256) ||
			len(item.Path) > 256 || item.Path == CatalogPath || !catalogPath.MatchString(item.Path) || versions[version] || paths[item.Path] {
			return false
		}
		for _, part := range strings.Split(item.Path, "/") {
			if part == "" || part == "." || part == ".." {
				return false
			}
		}
		versions[version], paths[item.Path] = true, true
	}
	return true
}

// ParseCatalog validates one index without coercion, duplicate keys or partial success.
// The caller must independently verify the selected manifest and its provenance.
// ParseCatalog проверяет индекс без преобразований типов, дублей ключей и частичного успеха.
// Вызывающая сторона отдельно проверяет выбранный манифест и его происхождение.
func ParseCatalog(raw []byte) ([]CatalogEntry, error) {
	if len(raw) > 32<<10 || !utf8.Valid(raw) {
		return nil, errCatalog
	}
	root, err := decodeJSONObject(raw)
	var schema string
	var rows []json.RawMessage
	if err != nil || len(root) != 2 || json.Unmarshal(root["schema"], &schema) != nil || schema != CatalogSchema ||
		json.Unmarshal(root["entries"], &rows) != nil || len(rows) > 32 {
		return nil, errCatalog
	}
	entries := make([]CatalogEntry, len(rows))
	for i, row := range rows {
		fields, err := decodeJSONObject(row)
		entry := &entries[i]
		if err != nil || len(fields) != 4 || json.Unmarshal(fields["key"], &entry.Key) != nil ||
			json.Unmarshal(fields["version"], &entry.Version) != nil || json.Unmarshal(fields["path"], &entry.Path) != nil ||
			json.Unmarshal(fields["sha256"], &entry.SHA256) != nil {
			return nil, errCatalog
		}
	}
	if !ValidCatalogEntries(entries) {
		return nil, errCatalog
	}
	return entries, nil
}
