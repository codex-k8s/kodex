import type { Artifact } from "./generated/openapi/types.gen";

// Имена зарезервированы только в корне выдачи исполнителя. В пользовательском
// вводе, вложенной папке и результате интеграции это могут быть обычные файлы.
export function isRunnerServiceArtifact(artifact: Artifact): boolean {
  return Boolean(
    artifact.source === "AGENT_RESULT" &&
    artifact.runRef &&
    artifact.sessionRef &&
    !artifact.folderPath &&
    !artifact.captureOrigin &&
    artifact.lifecycleState === "ACTIVE" &&
    artifactContentAdmitted(artifact.scanState) &&
    ((artifact.fileName === "result.md" &&
      artifact.mediaType === "text/markdown") ||
      (artifact.fileName === "workspace-write-result.json" &&
        artifact.mediaType === "application/json")),
  );
}

/** Обычные файлы с явным NOT_SCANNED остаются доступными без выдуманной AV-аттестации.
 * Функция не проверяет права/receipt и не применяется к импорту skills или исполняемых bundles. */
export function artifactContentAdmitted(state: unknown): boolean {
  return state === "CLEAN" || state === "NOT_SCANNED";
}
