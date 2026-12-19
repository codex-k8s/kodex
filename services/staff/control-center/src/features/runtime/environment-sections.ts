import { runtimeTimeoutFields } from "./environment-form";

export const policySections = [
  "workspace",
  "files",
  "packages",
  "network",
  "results",
  "resources",
  "timeouts",
  "volumes",
] as const;
export type PolicySection = (typeof policySections)[number];

export function policySectionFor(field: string): PolicySection {
  const [, part, key] = field.split(".");
  if (part === "webAccess" || part === "networkDestinations") return "network";
  if (part === "volumes") return "volumes";
  if (part !== "resources") return "workspace";
  if (key === "workspaceCommands") return "workspace";
  if (key === "workspacePermissions") return "files";
  if (key === "workspacePackages") return "packages";
  if (key === "workspaceLimits") return "results";
  return runtimeTimeoutFields.some((name) => name === key)
    ? "timeouts"
    : "resources";
}
