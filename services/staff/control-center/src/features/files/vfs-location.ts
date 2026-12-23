export interface VfsFolderLocation {
  path: string;
  name: string;
}

// Для возврата в модальном окне сохраняем только область поиска и фильтры.
// При повторном открытии узлы, состояние доступа и действия читает сервер.
export interface EmbeddedVfsLocation {
  trail: VfsFolderLocation[];
  vfsQuery?: string;
  vfsState?: (typeof vfsLifecycleStates)[number];
  vfsKinds?: string;
}

export function parseVfsTrail(value: unknown): VfsFolderLocation[] {
  if (typeof value !== "string" || value.length > 8192) return [];
  try {
    const parsed: unknown = JSON.parse(value);
    if (!Array.isArray(parsed) || parsed.length > 24) return [];
    const result: VfsFolderLocation[] = [];
    for (const item of parsed) {
      if (!item || typeof item !== "object") return [];
      const folder = item as Partial<VfsFolderLocation>;
      if (
        typeof folder.path !== "string" ||
        typeof folder.name !== "string" ||
        !folder.path.startsWith("/projects/") ||
        folder.path.length > 2048 ||
        !folder.name ||
        folder.name.length > 512 ||
        /[\p{Cc}\\]/u.test(folder.path) ||
        folder.path.split("/").some((part) => part === "." || part === "..") ||
        result.some((previous) => previous.path === folder.path)
      )
        return [];
      result.push({ path: folder.path, name: folder.name });
    }
    return result;
  } catch {
    return [];
  }
}

export function safeVfsReturn(
  value: unknown,
  projectRef: string,
): string | undefined {
  if (
    typeof value !== "string" ||
    value.length > 16384 ||
    !value.startsWith("/") ||
    value.startsWith("//")
  )
    return undefined;
  try {
    const url = new URL(value, "https://kodex.invalid");
    if (
      url.origin !== "https://kodex.invalid" ||
      url.hash ||
      !["/files", `/projects/${encodeURIComponent(projectRef)}/files`].includes(
        url.pathname,
      ) ||
      [...url.searchParams.keys()].some(
        (key) =>
          !["vfsTrail", "vfsQuery", "view", "vfsState", "vfsKinds"].includes(
            key,
          ),
      )
    )
      return undefined;
    const trail = url.searchParams.get("vfsTrail");
    if (
      new Set(url.searchParams.keys()).size !==
      [...url.searchParams.keys()].length
    )
      return undefined;
    const state = url.searchParams.get("vfsState");
    if (state && !vfsLifecycleStates.some((value) => value === state))
      return undefined;
    const kinds = url.searchParams.get("vfsKinds");
    if (
      kinds &&
      kinds.split(",").some((kind) => !vfsKinds.some((value) => value === kind))
    )
      return undefined;
    if (trail && !parseVfsTrail(trail).length) return undefined;
    if (url.searchParams.has("view") && url.searchParams.get("view") !== "vfs")
      return undefined;
    return `${url.pathname}${url.search}`;
  } catch {
    return undefined;
  }
}
import type { VfsKind } from "@/shared/api/generated/openapi/types.gen";

export const vfsKinds: VfsKind[] = [
  "DIRECTORY",
  "PROJECT",
  "AGENT",
  "WORKFLOW",
  "RUN",
  "INPUT",
  "RESULT",
  "SKILL",
  "MEMORY",
  "AUTOMATION",
  "ENVIRONMENT",
  "AVATAR",
];
export const vfsLifecycleStates = ["ACTIVE", "DELETED"] as const;

// Показываем только имена подкаталогов. Для переходов и действий остаётся исходный путь VFS.
export function resultFolderLabel(parent: string): string {
  const match =
    /^\/projects\/[^/]+\/runs\/[^/]+\/workspace\/results\/(.+)$/u.exec(parent);
  if (!match?.[1]) return "";
  const parts = match[1].split("/");
  if (!parts.every((part) => part.startsWith("dir:") && part.length > 4))
    return "";
  return parts.map((part) => part.slice(4)).join(" / ");
}

export function validDirectoryName(name: string) {
  return Boolean(
    name &&
    name.trim() === name &&
    name !== "." &&
    name !== ".." &&
    Array.from(name).length <= 120 &&
    !/[\\/:*?"<>|]/u.test(name) &&
    !Array.from(name).some(
      (c) =>
        c.charCodeAt(0) < 32 ||
        (c.charCodeAt(0) >= 127 && c.charCodeAt(0) <= 159),
    ),
  );
}
export function projectDirectory(
  project: string,
  path: unknown,
): path is string {
  const root = "/projects/" + project + "/files";
  return (
    typeof path === "string" &&
    (path === root ||
      (path.startsWith(root + "/") &&
        path
          .slice(root.length + 1)
          .split("/")
          .every(
            (part) =>
              part.startsWith("dir:") && validDirectoryName(part.slice(4)),
          ))) &&
    new TextEncoder().encode(path).length <= 1000
  );
}
