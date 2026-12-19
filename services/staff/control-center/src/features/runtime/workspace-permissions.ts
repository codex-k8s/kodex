import type { RuntimeWorkspacePermissions } from "@/shared/api/generated/openapi/types.gen";
import { hasExactKeys, isRecord } from "@/shared/lib/exact-object";

export const copyRights = ["read", "create", "update", "remove"] as const;
export const publishRights = ["publishFiles", "publishFolders"] as const;
const rights = [...copyRights, ...publishRights];

export function validWorkspacePermissions(
  value: unknown,
): value is RuntimeWorkspacePermissions {
  return (
    isRecord(value) &&
    hasExactKeys(value, rights) &&
    rights.every((key) => typeof value[key] === "boolean")
  );
}

export function readOnlyPermissions(): RuntimeWorkspacePermissions {
  return {
    read: true,
    create: false,
    update: false,
    remove: false,
    publishFiles: false,
    publishFolders: false,
  };
}

// Прямой запуск не позволяет разделить права файловой системы внутри одной программы.
export function commandsBlockedByFiles(
  permissions?: RuntimeWorkspacePermissions,
): boolean {
  return !!permissions && !copyRights.every((key) => permissions[key]);
}
