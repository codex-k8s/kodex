import type { RuntimeEnvironmentPolicyInput } from "@/shared/api/generated/openapi/types.gen";

export const accessPresets = [
  "isolated",
  "reader",
  "corporate",
  "publicReader",
  "open",
] as const;
export type AccessPreset = (typeof accessPresets)[number];

export function applyAccessPreset(
  policy: RuntimeEnvironmentPolicyInput,
  preset: AccessPreset,
): RuntimeEnvironmentPolicyInput {
  const resources = { ...policy.resources };
  delete resources.workspaceCommands;
  delete resources.workspacePermissions;
  delete resources.workspacePackages;
  const managedWorkspace = preset !== "isolated";
  const publicAccess = preset === "publicReader" || preset === "open";
  if (managedWorkspace) {
    resources.workspaceCommands = { mode: publicAccess ? "YOLO" : "CORPORATE" };
    const write = preset !== "reader";
    resources.workspacePermissions = {
      read: true,
      create: write,
      update: write,
      remove: write,
      publishFiles: write,
      publishFolders: write,
    };
    if (preset === "open") resources.workspacePackages = { mode: "PUBLIC" };
  }
  return {
    ...policy,
    resources,
    managedWorkspace,
    webAccess: {
      mode:
        preset === "open"
          ? "FULL_PUBLIC"
          : publicAccess
            ? "PUBLIC_READ_ONLY"
            : "NONE",
      ...(publicAccess && policy.webAccess.excludedDomains?.length
        ? { excludedDomains: [...policy.webAccess.excludedDomains] }
        : {}),
      rules: [],
    },
  };
}
