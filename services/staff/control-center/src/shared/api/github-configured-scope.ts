import type { GitHubDiscoveredRepository } from "@/shared/api/generated/openapi/types.gen";
import { isRecord } from "@/shared/lib/exact-object";

export const githubRepositoryNamePattern =
  /^[A-Za-z0-9_.-]{1,100}\/[A-Za-z0-9_.-]{1,100}$/;
export type GitHubRepositoryChoice = Pick<
  GitHubDiscoveredRepository,
  "id" | "fullName"
>;
export type GitHubScopeKind = "ALL_ACCESSIBLE" | "SELECTED";

export function githubConfiguredScope(configuration: Record<string, unknown>) {
  const kind: GitHubScopeKind =
    configuration.scope_kind === "SELECTED" ? "SELECTED" : "ALL_ACCESSIBLE";
  const repositories: GitHubRepositoryChoice[] = [];
  if (kind === "SELECTED" && typeof configuration.repositories === "string") {
    try {
      const source: unknown = JSON.parse(configuration.repositories);
      if (Array.isArray(source) && source.length <= 100) {
        for (const repo of source) {
          if (
            isRecord(repo) &&
            typeof repo.id === "number" &&
            Number.isSafeInteger(repo.id) &&
            repo.id > 0 &&
            typeof repo.full_name === "string" &&
            githubRepositoryNamePattern.test(repo.full_name)
          )
            repositories.push({ id: repo.id, fullName: repo.full_name });
        }
      }
    } catch {
      // При ошибке список пуст. Окончательную проверку выполняет сервер.
    }
  }
  return { kind, repositories };
}
