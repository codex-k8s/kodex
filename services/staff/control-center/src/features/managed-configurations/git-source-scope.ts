import { githubConfiguredScope } from "@/shared/api/github-configured-scope";
import type { IntegrationConnection } from "@/shared/api/generated/openapi/types.gen";

type Connection = Pick<
  IntegrationConnection,
  "definitionKey" | "publicConfiguration"
>;

// Подсказка по открытым настройкам. Отсутствие сведений в списке не доказывает
// запрет. При выборе перечитываем подключение, полномочия проверяет сервер.
export function gitSourceScope({
  definitionKey,
  publicConfiguration: config,
}: Connection) {
  if (definitionKey === "gitlab") {
    if (config.scope_kind && config.scope_kind !== "PROJECT")
      return "packageFile.gitlabProjectRequired";
    return typeof config.project_path === "string"
      ? [config.project_path]
      : undefined;
  }
  if (definitionKey !== "github") return undefined;
  if (config.scope_kind) {
    if (config.scope_kind !== "SELECTED" || !config.service_identity) return [];
    return githubConfiguredScope(config).repositories.map(
      (item) => item.fullName,
    );
  }
  if (
    typeof config.owner === "string" &&
    config.owner &&
    typeof config.repository === "string" &&
    config.repository
  )
    return [`${config.owner}/${config.repository}`];
  return undefined;
}

export function gitSourceRestriction(
  scope: ReturnType<typeof gitSourceScope>,
  repository: string,
) {
  if (!scope) return undefined;
  if (typeof scope === "string") return scope;
  if (!scope.length) return "gitSource.explicitScope";
  if (repository && !scope.includes(repository))
    return "gitSource.otherRepository";
  return undefined;
}
