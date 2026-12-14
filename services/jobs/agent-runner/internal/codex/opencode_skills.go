package codex

import (
	"encoding/json"
	"path/filepath"
	"strconv"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// nativeSkillID names the visible selector without using an internal object reference.
// nativeSkillID назначает видимое имя выбора без внутренней ссылки на объект.
func nativeSkillID(index int) string {
	return "skill-" + strconv.Itoa(index+1)
}

// approvedSkillsCatalog projects paths and pins from the already verified snapshot.
// Asset bodies stay in the read-only mount and never become an arbitrary filesystem allowlist.
// approvedSkillsCatalog проецирует пути и привязки проверенного снимка.
// Файлы остаются в read-only mount и не дают доступ к произвольной файловой системе.
func approvedSkillsCatalog(root string, bundles []runtimecontract.RuntimeSkillBundle) (string, error) {
	// file binds one allowed relative name to the verified read-only source inode's expected bytes.
	// file связывает допустимое относительное имя с ожидаемыми байтами read-only источника.
	type file struct {
		Path   string `json:"path"`
		Source string `json:"source"`
		Digest string `json:"digest"`
		Bytes  int64  `json:"bytes"`
	}
	// skill supplies only current verified catalog metadata to the native provider.
	// skill передаёт нативному исполнителю метаданные текущего проверенного каталога.
	type skill struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Manifest    file   `json:"manifest"`
		Files       []file `json:"files"`
	}
	result := make([]skill, 0, len(bundles))
	for index, bundle := range bundles {
		entry := skill{ID: nativeSkillID(index), Name: bundle.Name, Description: bundle.Description, Files: []file{}}
		for _, pin := range bundle.Files {
			resource := file{Path: pin.Path, Source: filepath.Join(root, "skills", bundle.BundleRef, filepath.FromSlash(pin.Path)),
				Digest: pin.Digest, Bytes: pin.SizeBytes}
			if pin.Path == "SKILL.md" {
				entry.Manifest = resource
			} else {
				entry.Files = append(entry.Files, resource)
			}
		}
		if entry.Manifest.Path == "" {
			return "", runtimecontract.ErrRuntimeContext
		}
		result = append(result, entry)
	}
	raw, err := json.Marshal(result)
	if err != nil || len(raw) > 10<<20 {
		return "", runtimecontract.ErrRuntimeContext
	}
	return string(raw), nil
}
