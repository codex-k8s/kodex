export type NavigationSection =
  | "home"
  | "projects"
  | "runs"
  | "decisions"
  | "integrations"
  | "administration"
  | "project"
  | "agents"
  | "workflows"
  | "project-runs"
  | "files"
  | "automations"
  | "runtime-environments"
  | "runtime-secrets"
  | "role-images"
  | "project-access"
  | "provider-accounts";

const routeSections: Readonly<Record<string, NavigationSection>> = {
  "context-resource": "files",
  "project-context-resource": "files",
  "organization-agents": "agents",
  "organization-workflows": "workflows",
  "organization-automations": "automations",
  "organization-environments": "runtime-environments",
  "organization-secrets": "runtime-secrets",
  "organization-files": "files",
  "organization-members": "project-access",
  home: "home",
  projects: "projects",
  runs: "runs",
  run: "runs",
  decisions: "decisions",
  integrations: "integrations",
  administration: "administration",
  "provider-accounts": "administration",
  access: "administration",
  audit: "administration",
  project: "project",
  agents: "agents",
  agent: "agents",
  workflows: "workflows",
  workflow: "workflows",
  "new-run": "project-runs",
  "project-runs": "project-runs",
  "project-run": "project-runs",
  files: "files",
  "files-trash": "files",
  automations: "automations",
  "runtime-environments": "runtime-environments",
  "runtime-environment-new": "runtime-environments",
  "runtime-environment": "runtime-environments",
  "runtime-secrets": "runtime-secrets",
  "role-images": "role-images",
  "role-image-new": "role-images",
  "role-image": "role-images",
  "project-access": "project-access",
};

export function activeNavigationSection(
  routeName: unknown,
  configurationKind?: unknown,
): NavigationSection | undefined {
  if (
    configurationKind === "INTEGRATION_DEFINITION" &&
    (routeName === "configuration" || routeName === "configuration-catalog")
  )
    return "integrations";
  return typeof routeName === "string" ? routeSections[routeName] : undefined;
}

export function routeProjectRef(
  params: Record<string, unknown>,
): string | undefined {
  const value = params.projectRef;
  return typeof value === "string" && value.length > 0 ? value : undefined;
}

export function configurationRouteProjectRef(
  routeName: unknown,
  params: Record<string, unknown>,
  query: Record<string, unknown>,
): string | undefined {
  if (
    routeName !== "configuration" ||
    (params.kind !== "ROLE_IMAGE" && params.kind !== "PROMPT_TEMPLATE")
  )
    return;
  return routeProjectRef(query);
}
