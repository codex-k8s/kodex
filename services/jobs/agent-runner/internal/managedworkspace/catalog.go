package managedworkspace

import "github.com/codex-k8s/kodex/libs/go/runtimecontract"

// objectSchema closes local tool objects; bounds and authority remain enforced by handlers.
// objectSchema закрывает local tool objects; handlers дополнительно проверяют пределы и authority.
func objectSchema(required []string, properties map[string]any) map[string]any {
	return map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": properties}
}

// textSchema describes bounded UTF-8 JSON strings, never an executable shell command line.
// textSchema описывает bounded UTF-8 JSON strings, не исполняемую shell command line.
func textSchema(maximum int) map[string]any {
	return map[string]any{"type": "string", "maxLength": maximum}
}

// workspacePathSchema describes the existing lexical boundary without normalizing caller paths.
// workspacePathSchema описывает действующую границу путей без нормализации ввода вызывающего.
func workspacePathSchema() map[string]any {
	value := textSchema(1024)
	value["description"] = "Canonical relative path in this session's workspace: work, work/subdirectory/file, outbox, or outbox/file. Only top-level outbox entries can be selected. Absolute paths (including /workspace/work/file), trailing slashes, dot or parent components and backslashes are rejected. Another session's workspace is not accessible through this tool."
	return value
}

// integerSchema encodes inclusive local tool bounds without client-side coercion or defaults.
// integerSchema кодирует включительные границы local tool без client-side coercion либо defaults.
func integerSchema(minimum, maximum int64) map[string]any {
	return map[string]any{"type": "integer", "minimum": minimum, "maximum": maximum}
}

// Tools owns the separate job catalog. These descriptors never modify the controller's primary
// binding digest; its explicit get_workspace_policy marker fences legacy runner compatibility.
// Tools владеет отдельным job catalog. Descriptors не меняют primary binding digest controller;
// явный marker get_workspace_policy закрыто проверяет совместимость со старыми runner.
func Tools(input runtimecontract.RunnerInput) []map[string]any {
	result := make([]map[string]any, 0, 9)
	for _, name := range runtimecontract.RuntimeWorkspaceToolNames(input) {
		var description string
		var arguments, output map[string]any
		switch name {
		case runtimecontract.WorkspaceToolList:
			description = "List one work directory or the outbox root; follow next_after only when has_more is true. No private state or platform input paths."
			arguments = objectSchema([]string{"path"}, map[string]any{"path": workspacePathSchema(), "after": textSchema(255)})
			entry := objectSchema([]string{"path", "kind", "size_bytes"}, map[string]any{"path": textSchema(1280), "kind": map[string]any{"enum": []string{"FILE", "DIRECTORY"}}, "size_bytes": integerSchema(0, 1<<40)})
			output = objectSchema([]string{"entries", "has_more", "next_after"}, map[string]any{"entries": map[string]any{"type": "array", "maxItems": 200, "items": entry}, "has_more": map[string]any{"type": "boolean"}, "next_after": textSchema(255)})
		case runtimecontract.WorkspaceToolRead:
			description = "Read a UTF-8 source chunk from this session's workspace, with complete file SHA-256 for compare-and-swap edits. To read another employee's published result, use authorized platform artifact tools get_file_manifest and read_file when available; its workspace path does not identify a local file. maximum_bytes is 4..32768 per call (default 32768), even when the file is larger. offset_bytes and next_offset_bytes are byte offsets; follow next_offset_bytes for further chunks. The complete file ceiling is one MiB."
			arguments = objectSchema([]string{"path"}, map[string]any{"path": workspacePathSchema(), "offset_bytes": integerSchema(0, maximumFileBytes), "maximum_bytes": integerSchema(4, 32768)})
			output = objectSchema([]string{"text", "sha256", "size_bytes", "offset_bytes", "next_offset_bytes"}, map[string]any{"text": textSchema(32768), "sha256": textSchema(64), "size_bytes": integerSchema(0, maximumFileBytes), "offset_bytes": integerSchema(0, maximumFileBytes), "next_offset_bytes": integerSchema(0, maximumFileBytes)})
		case runtimecontract.WorkspaceToolDownload:
			description = "Download a public file of any type via a permitted GET into a NEW, non-hidden path under work. HTTPS is supported. HTTP requires PUBLIC_READ_ONLY or FULL_PUBLIC. No credentials. Check the returned SHA-256 before use. To deliver, stage separately via write_workspace_file with source_path."
			arguments = objectSchema([]string{"path", "url"}, map[string]any{"path": textSchema(1024), "url": textSchema(2048)})
			output = objectSchema([]string{"sha256", "size_bytes"}, map[string]any{"sha256": textSchema(64), "size_bytes": integerSchema(0, input.WorkspacePolicy.MaximumWritableBytes)})
		case runtimecontract.WorkspaceToolMkdir:
			description = "Create one new empty directory below work. The parent must exist. Never targets input originals or published results."
			arguments = objectSchema([]string{"path"}, map[string]any{"path": textSchema(1024)})
			output = objectSchema([]string{"path"}, map[string]any{"path": textSchema(1024)})
		case runtimecontract.WorkspaceToolRemove:
			description = "Remove one file or empty directory below work. Supply its exact SHA-256 or EMPTY_DIRECTORY. Never recursive. Do not retry unknown outcomes."
			arguments = objectSchema([]string{"path", "expected_sha256"}, map[string]any{"path": textSchema(1024), "expected_sha256": textSchema(64)})
			output = objectSchema([]string{"path"}, map[string]any{"path": textSchema(1024)})
		case runtimecontract.WorkspaceToolWrite:
			description = "With source_path always supply explanation describing the purpose of the file or folder. Include only nonempty files and folders, no links. Explain the result to the user in your final answer. STAGED confirms the local snapshot only. Outbox files are submitted for publication at completion. expected_sha256 must be the complete previous hash from read_workspace_file, or ABSENT to create a new file. A local write is not a publication receipt."
			arguments = objectSchema([]string{"path", "expected_sha256"}, map[string]any{"path": workspacePathSchema(), "source_path": workspacePathSchema(), "explanation": textSchema(2048), "text": textSchema(maximumFileBytes), "expected_sha256": textSchema(64)})
			sources := "text (UTF-8) or source_path (existing file or folder under work, copied to outbox/name with ABSENT)"
			description = "Supply exactly one of " + sources + ". " + description
			if p := input.EnvironmentPolicy.Resources.WorkspacePermissions; p != nil {
				properties := arguments["properties"].(map[string]any)
				if !p.PublishFiles && !p.PublishFolders {
					delete(properties, "source_path")
					delete(properties, "explanation")
					description = "Write UTF-8 text to work only. Use ABSENT to create a file or the previous SHA-256 to update it. Publication is disabled."
				} else if !p.Create && !p.Update && !p.PublishFiles {
					delete(properties, "text")
					description = "Stage an existing folder from work via source_path and explanation to outbox/name with ABSENT. No direct file writes."
				}
			}
			output = objectSchema([]string{"sha256"}, map[string]any{"sha256": textSchema(64), "staged_path": textSchema(1024), "status": map[string]any{"enum": []string{"STAGED"}}})
		case runtimecontract.WorkspaceToolInstall:
			ecosystems := []string{}
			for _, ecosystem := range []string{runtimecontract.PackagePython, runtimecontract.PackageNode} {
				if runtimecontract.RuntimeWorkspacePackageAllowed(input, ecosystem, nil) {
					ecosystems = append(ecosystems, ecosystem)
				}
			}
			description = "Install one exact package version and its dependencies in a NEW work subdirectory whose parent exists. Python uses binary wheels only. Add the directory to sys.path. Node uses npm without scripts or bin links. Load packages from the directory's node_modules. Never retry unknown outcomes."
			properties := map[string]any{"ecosystem": map[string]any{"type": "string", "enum": ecosystems}, "name": textSchema(160), "version": textSchema(96), "path": textSchema(1024)}
			arguments = objectSchema([]string{"ecosystem", "name", "version", "path"}, properties)
			output = arguments
		case runtimecontract.WorkspaceToolExecute:
			description = "Run exactly one environment-selected command with separate arguments in work, inside a secret-free container. No personal Git/API/model tokens are supplied. Timeout or unknown outcome must not be automatically retried. This result is local execution, not external CI evidence."
			directory := textSchema(1024)
			directory["description"] = "Canonical relative directory: work for /workspace/work, or work/subdirectory. No absolute paths, trailing slashes, dot or parent components in directory. Programs see the work mount, never /workspace/input. For attached files use command_path when present, otherwise the working_copy_path under /workspace/work. Program arguments may also use paths relative to this directory."
			selector := map[string]any{"type": "string", "enum": runtimecontract.RuntimeWorkspaceSelectedCommands(input)}
			if policy := input.EnvironmentPolicy.Resources.WorkspaceCommands; policy.Expanded() {
				selector = map[string]any{"type": "string", "pattern": runtimecontract.WorkspaceCommandNamePattern}
				if len(policy.DeniedCommands) > 0 {
					selector["not"] = map[string]any{"enum": policy.DeniedCommands}
				}
				description = "Run one installed image program by exact name with separate arguments in work. Run scripts in work via bash or python3. Keep caches in /tmp. Use python3 -m venv --symlinks /tmp/env and /tmp/env/bin/python -m pip via bash. Install only verified local wheels or npm archives offline without scripts. Keep symlinks out of work. Check get_workspace_policy for direct-call restrictions and quotas. No provider credentials or direct Internet access. Never replay a timeout or unknown outcome automatically."
			}
			arguments = objectSchema([]string{"command", "arguments", "directory", "timeout_seconds"}, map[string]any{"command": selector, "arguments": map[string]any{"type": "array", "maxItems": 64, "items": textSchema(8192)}, "directory": directory, "timeout_seconds": integerSchema(1, int64(input.EnvironmentPolicy.Resources.CommandTimeoutSeconds()))})
			output = objectSchema([]string{"status", "exit_code", "output", "truncated"}, map[string]any{"status": map[string]any{"type": "string", "enum": []string{"SUCCEEDED", "FAILED", "TIMED_OUT", "CANCELLED", "UNKNOWN"}}, "exit_code": integerSchema(-1, 255), "output": textSchema(maximumCommandOutput), "truncated": map[string]any{"type": "boolean"}})
		case runtimecontract.WorkspaceToolCheckout:
			description = "Materialize one complete authorized GitLab source snapshot at an exact commit SHA into a NEW work directory. Uses managed commit/tree/file read grants, never PAT or git transport. Returns API_SNAPSHOT provenance, not a full git clone or fabricated local HEAD. Symlinks, submodules, unsafe paths, partial pages and oversized files are rejected."
			destination := textSchema(1024)
			destination["description"] = "Canonical relative NEW directory in this session's workspace, such as work/source. Absolute paths, trailing slashes, dot and parent components are rejected. Another session's workspace is not accessible through this tool."
			arguments = objectSchema([]string{"connection_ref", "project_path", "project_id", "commit_sha", "destination"}, map[string]any{"connection_ref": textSchema(96), "project_path": textSchema(255), "project_id": integerSchema(1, 9007199254740991), "commit_sha": textSchema(64), "destination": destination})
			output = objectSchema([]string{"representation", "source_commit_sha", "destination", "files", "bytes", "manifest_sha256"}, map[string]any{"representation": map[string]any{"const": "API_SNAPSHOT"}, "source_commit_sha": textSchema(64), "destination": textSchema(1024), "files": integerSchema(0, 128), "bytes": integerSchema(0, 8<<20), "manifest_sha256": textSchema(64)})
		}
		result = append(result, map[string]any{"name": name, "description": description, "inputSchema": arguments, "outputSchema": output})
	}
	return result
}
