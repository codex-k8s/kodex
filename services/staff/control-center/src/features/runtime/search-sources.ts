import type { RuntimeWebAccess } from "@/shared/api/generated/openapi/types.gen";

export const searchSources = ["ru.wikipedia.org", "api.openalex.org"] as const;

// Пустая строка появляется при переключении режима. Заполняем её одним
// точным правилом. Существующие методы, порядок и ограничения сохраняются.
export function addSearchSource(
  access: RuntimeWebAccess,
  host: (typeof searchSources)[number],
): RuntimeWebAccess {
  if (
    access.mode !== "ALLOWLIST_READ_ONLY" ||
    !searchSources.includes(host) ||
    access.rules.some(
      (rule) => rule.domainPattern.trim().toLowerCase() === host,
    )
  )
    return access;
  const rules = access.rules.slice();
  const index = rules.findIndex((rule) => !rule.domainPattern.trim());
  if (index < 0 && rules.length >= 64) return access;
  rules[index < 0 ? rules.length : index] = {
    domainPattern: host,
    port: 443,
    protocol: "HTTPS",
    httpMethods: ["GET"],
  };
  return { ...access, rules };
}

export function searchHosts(access?: RuntimeWebAccess): string[] {
  if (access?.mode !== "ALLOWLIST_READ_ONLY") return [];
  return access.rules
    .filter(
      (rule) =>
        rule.httpMethods.includes("GET") &&
        rule.protocol === "HTTPS" &&
        rule.port === 443 &&
        /^[a-z0-9][a-z0-9.-]*\.[a-z]+$/.test(rule.domainPattern),
    )
    .map((rule) => rule.domainPattern);
}
