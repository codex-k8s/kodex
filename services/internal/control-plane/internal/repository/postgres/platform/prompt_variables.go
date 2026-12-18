package platform

import (
	"fmt"
	"math"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// promptStructuredVariables builds input/session/run/workflow/gate/project file descriptors and
// exact runtime image/tool metadata from supplied artifacts. It validates descriptors, scope and
// tool text, derives canonical input paths and exposes workspace guidance without reading files or
// granting capabilities. Workflow files mirror run files only when workflowRef is nonempty.
// promptStructuredVariables собирает файловые дескрипторы input/session/run/workflow/gate/project
// и точные метаданные runtime-образа и инструментов из переданных артефактов. Проверяет
// дескрипторы, область и тексты инструментов, выводит канонические пути input и инструкции
// workspace без чтения файлов и выдачи capabilities. Workflow получает файлы запуска только при
// непустом workflowRef.
func promptStructuredVariables(
	artifacts []map[string]any,
	tools []runtimecontract.RuntimeEnvironmentTool,
	image runtimecontract.RuntimeEnvironmentImage,
	environmentRef, inputAttachmentSetRef, workflowRef string,
) (map[string]any, error) {
	inputFiles := make([]any, 0)
	sessionFiles := make([]any, 0)
	runFiles := make([]any, 0, len(artifacts))
	workflowFiles := make([]any, 0, len(artifacts))
	gateFiles := make([]any, 0)
	projectFiles := make([]any, 0)
	for _, item := range artifacts {
		artifact, descriptor, err := promptArtifactDescriptor(item)
		if err != nil {
			return nil, err
		}
		runFiles = append(runFiles, descriptor)
		if workflowRef != "" {
			workflowFiles = append(workflowFiles, descriptor)
		}
		switch artifact.Scope {
		case runtimecontract.AttachmentScopeInput:
			inputFiles = append(inputFiles, descriptor)
			sessionFiles = append(sessionFiles, descriptor)
			if strings.Contains(strings.ToUpper(artifact.AttachmentPurpose), "GATE") {
				gateFiles = append(gateFiles, descriptor)
			}
		case runtimecontract.AttachmentScopeSession:
			sessionFiles = append(sessionFiles, descriptor)
		case runtimecontract.AttachmentScopeKnowledge:
			projectFiles = append(projectFiles, descriptor)
		default:
			return nil, fmt.Errorf("prompt artifact scope is invalid")
		}
	}
	inputManifestPath := "/workspace/input/manifest.json"
	inputFilesDir := "/workspace/input"
	if inputAttachmentSetRef != "" && len(inputFiles) != 0 {
		firstPath := inputFiles[0].(map[string]any)["path"].(string)
		prefix := "/workspace/input/" + inputAttachmentSetRef
		if !strings.HasPrefix(firstPath, prefix+"/files/") {
			return nil, fmt.Errorf("prompt input workspace path is invalid")
		}
		inputFilesDir = prefix + "/files"
		inputManifestPath = prefix + "/manifest.json"
	}
	toolDescriptors := make([]any, 0, len(tools))
	for _, tool := range tools {
		if strings.TrimSpace(tool.Name) == "" || strings.TrimSpace(tool.Description) == "" {
			return nil, fmt.Errorf("prompt runtime tool descriptor is invalid")
		}
		toolDescriptors = append(toolDescriptors, map[string]any{"name": tool.Name, "description": tool.Description, "command": tool.Command})
	}
	inputScope := promptFileScope(inputFiles, inputFilesDir, inputManifestPath)
	inputScope["workspace"] = map[string]any{
		"working_directory":            runtimecontract.RuntimeWorkspaceWorkingRoot,
		"editable_input_directory":     runtimecontract.RuntimeWorkspaceWorkingRoot + strings.TrimPrefix(inputFilesDir, runtimecontract.RuntimeWorkspaceRoot),
		"original_input_directory":     inputFilesDir,
		"original_input_manifest":      inputManifestPath,
		"readonly_knowledge_directory": runtimecontract.RuntimeWorkspaceRoot + "/knowledge",
		"readonly_context_directory":   runtimecontract.RuntimeContextRoot,
		"guide_path":                   runtimecontract.RuntimeWorkspaceWorkingRoot + "/WORKSPACE.md",
	}
	return map[string]any{
		"input":    inputScope,
		"session":  promptFileScope(sessionFiles, "/workspace/input", "/workspace/input/manifest.json"),
		"run":      promptFileScope(runFiles, "/workspace", "/workspace/input/manifest.json"),
		"workflow": promptFileScope(workflowFiles, "/workspace", "/workspace/input/manifest.json"),
		"gate":     promptFileScope(gateFiles, "/workspace/input", "/workspace/input/manifest.json"),
		"project":  promptFileScope(projectFiles, "/workspace/knowledge", "/workspace/input/manifest.json"),
		"runtime": map[string]any{"environment": map[string]any{
			"ref":   environmentRef,
			"image": map[string]any{"reference": image.Reference, "digest": image.Digest},
			"tools": toolDescriptors,
		}},
	}, nil
}

// promptArtifactDescriptor converts a supplied JSON-shaped artifact map into a runner artifact and
// prompt descriptor with a canonical workspace path. Numeric metadata must pass the float64
// integer converter and required refs/digest/media type/revision/version checks; only INPUT
// exposes a derived working-copy path. It performs no content verification, manifest lookup or
// authorization.
// promptArtifactDescriptor преобразует переданную карту артефакта формы JSON в runner-артефакт и
// дескриптор с каноническим путём workspace. Числовые поля проходят преобразование целого float64,
// обязательные ссылки, дайджест, тип, ревизия и версия проверяются; только INPUT получает путь
// рабочей копии. Проверка содержимого, поиск манифеста и авторизация не выполняются.
func promptArtifactDescriptor(item map[string]any) (runtimecontract.RunnerInputArtifact, map[string]any, error) {
	artifact := runtimecontract.RunnerInputArtifact{
		Ref: stringMapValue(item, "ref"), FileName: stringMapValue(item, "fileName"),
		MediaType: stringMapValue(item, "mediaType"), Digest: stringMapValue(item, "digest"),
		Source: stringMapValue(item, "source"), Scope: stringMapValue(item, "scope"),
		AttachmentSetRef:  stringMapValue(item, "attachmentSetRef"),
		AttachmentPurpose: stringMapValue(item, "attachmentPurpose"), Provenance: stringMapValue(item, "provenance"),
	}
	var ok bool
	if artifact.SizeBytes, ok = int64MapValue(item, "sizeBytes"); !ok {
		return runtimecontract.RunnerInputArtifact{}, nil, fmt.Errorf("prompt artifact size is invalid")
	}
	if artifact.Revision, ok = int64MapValue(item, "revision"); !ok {
		return runtimecontract.RunnerInputArtifact{}, nil, fmt.Errorf("prompt artifact revision is invalid")
	}
	if artifact.Version, ok = int64MapValue(item, "version"); !ok {
		return runtimecontract.RunnerInputArtifact{}, nil, fmt.Errorf("prompt artifact version is invalid")
	}
	if artifact.Position, ok = int64MapValue(item, "position"); !ok {
		return runtimecontract.RunnerInputArtifact{}, nil, fmt.Errorf("prompt artifact position is invalid")
	}
	path, err := runtimecontract.ArtifactWorkspacePath(artifact.AttachmentSetRef, artifact)
	if err != nil || artifact.Ref == "" || artifact.Digest == "" || artifact.MediaType == "" || artifact.Revision < 1 || artifact.Version < 1 {
		return runtimecontract.RunnerInputArtifact{}, nil, fmt.Errorf("prompt artifact descriptor is invalid")
	}
	descriptor := map[string]any{
		"artifact_ref": artifact.Ref, "revision_ref": fmt.Sprintf("%s@%d", artifact.Ref, artifact.Revision),
		"name": artifact.FileName, "media_type": artifact.MediaType, "size": artifact.SizeBytes,
		"sha256": artifact.Digest, "path": path, "source": artifact.Source,
		"version": artifact.Version, "purpose": artifact.AttachmentPurpose,
		"original_read_only": true,
	}
	if artifact.Scope == runtimecontract.AttachmentScopeInput {
		descriptor["working_copy_path"] = runtimecontract.RuntimeWorkspaceWorkingRoot + strings.TrimPrefix(path, runtimecontract.RuntimeWorkspaceRoot)
	}
	return artifact, descriptor, nil
}

// promptFileScope packages a supplied file slice, its length, directory and manifest path into a
// new map. File entries remain shared and paths are not validated here.
// promptFileScope упаковывает переданный срез файлов, его длину, каталог и путь манифеста в новую
// карту. Файловые записи остаются общими, пути здесь не проверяются.
func promptFileScope(files []any, directory, manifestPath string) map[string]any {
	return map[string]any{"files": files, "files_count": len(files), "files_dir": directory, "manifest_path": manifestPath}
}

// stringMapValue returns a string-typed map entry, or the empty string for absent or differently
// typed values. It performs no trimming, parsing or validation.
// stringMapValue возвращает строковое значение карты либо пустую строку при отсутствии или другом
// типе. Не удаляет пробелы, не разбирает и не проверяет значение.
func stringMapValue(values map[string]any, key string) string {
	value, _ := values[key].(string)
	return value
}

// int64MapValue accepts only float64 map entries, rejects NaN, infinity, fractional values and
// values outside the float64 comparisons with int64 bounds, then converts to int64. Other Go
// numeric types are rejected; this is a JSON-number conversion, not a general numeric parser.
// int64MapValue принимает только float64 из карты, отклоняет NaN, бесконечность, дробные значения
// и значения вне сравниваемых во float64 границ int64, затем преобразует в int64. Другие числовые
// типы Go отклоняются; это преобразование JSON-числа, а не универсальный числовой разбор.
func int64MapValue(values map[string]any, key string) (int64, bool) {
	value, ok := values[key].(float64)
	if !ok || math.IsNaN(value) || math.IsInf(value, 0) || value != math.Trunc(value) || value < math.MinInt64 || value > math.MaxInt64 {
		return 0, false
	}
	return int64(value), true
}
