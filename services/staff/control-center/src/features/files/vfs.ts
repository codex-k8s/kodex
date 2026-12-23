import { projectDirectory } from "./vfs-location";
import { requestSignal } from "@/shared/api/client";
import {
  listVfsNodes,
  searchVfs,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  SearchVfsData,
  VfsNode,
  VfsNodePage,
} from "@/shared/api/generated/openapi/types.gen";
import { unwrap } from "@/shared/api/problem";

export async function loadVfsPage(options: {
  path: string;
  query: string;
  projectRef?: string;
  pageToken?: string;
  pageSize?: number;
  lifecycleState?: SearchVfsData["query"]["lifecycleState"];
  kinds?: SearchVfsData["query"]["kinds"];
  signal: AbortSignal;
}): Promise<VfsNodePage> {
  const { projectRef, pageToken } = options;
  const signal = AbortSignal.any([options.signal, requestSignal()]);
  const query = options.query.trim();
  const queryLength = Array.from(query).length;
  if (queryLength === 1 || queryLength > 200)
    throw new Error("Invalid VFS search query length");
  const pagination = {
    projectRef,
    pageToken,
    pageSize: Math.min(100, Math.max(1, Math.floor(options.pageSize ?? 20))),
    path: options.path,
    ...(options.lifecycleState
      ? { lifecycleState: options.lifecycleState }
      : {}),
    ...(options.kinds?.length ? { kinds: options.kinds } : {}),
  };
  const page = (
    await unwrap(
      query
        ? searchVfs({ query: { ...pagination, query }, signal })
        : listVfsNodes({
            query: pagination,
            signal,
          }),
    )
  ).data;
  validateVfsPage(page, options);
  return page;
}

export function validateVfsPage(
  page: VfsNodePage,
  options: { projectRef?: string; path: string; query: string },
): void {
  const target = page.uploadTarget;
  if (target) {
    const root = `/projects/${target.projectRef}`;
    const scopePath = {
      PROJECT: `${root}/files`,
      AGENT: `${root}/agents/${target.targetRef}/workspace/inputs`,
      ENVIRONMENT: `${root}/environments/${target.targetRef}/workspace/inputs`,
    }[target.kind];
    if (
      Boolean(options.query.trim()) ||
      typeof target.name !== "string" ||
      !target.name.trim() ||
      !/^[a-zA-Z0-9_-]{8,96}$/.test(target.projectRef) ||
      !/^[a-zA-Z0-9_-]{8,96}$/.test(target.targetRef) ||
      !Number.isSafeInteger(target.targetVersion) ||
      target.targetVersion < 1 ||
      target.path !== options.path ||
      (target.kind === "PROJECT"
        ? !projectDirectory(target.projectRef, target.path)
        : target.path !== scopePath) ||
      (target.kind === "PROJECT" && target.targetRef !== target.projectRef) ||
      (options.projectRef && target.projectRef !== options.projectRef)
    )
      throw new Error("Invalid VFS upload target");
  }
  if (
    !Array.isArray(page.items) ||
    !Number.isSafeInteger(page.total) ||
    page.total < 0 ||
    typeof page.nextPageToken !== "string" ||
    page.nextPageToken.length > 2048
  )
    throw new Error("Invalid VFS page");
  const refs = new Set<string>();
  for (const node of page.items) {
    if (
      !(node as VfsNode | null) ||
      typeof node.ref !== "string" ||
      !node.ref ||
      refs.has(node.ref) ||
      typeof node.name !== "string" ||
      !node.name ||
      typeof node.path !== "string" ||
      !node.path.startsWith("/projects/") ||
      typeof node.parentPath !== "string" ||
      typeof node.directory !== "boolean" ||
      ![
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
      ].includes(node.kind) ||
      !Number.isSafeInteger(node.sizeBytes) ||
      node.sizeBytes < 0 ||
      typeof node.projectRef !== "string" ||
      !node.projectRef ||
      typeof node.entityRef !== "string" ||
      typeof node.runRef !== "string" ||
      typeof node.digest !== "string" ||
      !Number.isSafeInteger(node.version) ||
      node.version < 0 ||
      typeof node.revisionRef !== "string" ||
      !Number.isSafeInteger(node.revision) ||
      node.revision < 0 ||
      !["ACTIVE", "DELETED", "ARCHIVED"].includes(node.lifecycleState) ||
      ![
        "",
        "PENDING",
        "SCANNING",
        "CLEAN",
        "NOT_SCANNED",
        "QUARANTINED",
        "FAILED",
      ].includes(node.scanState) ||
      !["", "ARTIFACT", "SKILL_BUNDLE", "MEMORY_RECORD"].includes(
        node.resourceKind,
      ) ||
      typeof node.selectable !== "boolean" ||
      ![
        "AVAILABLE",
        "DIRECTORY",
        "PERMISSION_REQUIRED",
        "IMMUTABLE_CONTEXT",
        "LIFECYCLE_BLOCKED",
        "ARTIFACT_USED_BY_SKILL",
        "ARTIFACT_NOT_ACTIVE",
        "ARTIFACT_NOT_DELETED",
        "ARTIFACT_HAS_BINDINGS",
        "ARTIFACT_HAS_RETAINED_REVISIONS",
        "ACTIVE_RUN_USES_ARTIFACT",
      ].includes(node.selectionReason) ||
      !Array.isArray(node.nextActions) ||
      node.nextActions.some(
        (action) =>
          ![
            "DOWNLOAD",
            "DELETE",
            "RESTORE",
            "PURGE",
            "ARCHIVE",
            "BIND",
          ].includes(action),
      ) ||
      (options.projectRef && options.projectRef !== node.projectRef) ||
      (!options.query.trim() && node.parentPath !== options.path) ||
      (options.query.trim() &&
        node.path !== options.path &&
        !node.path.startsWith(`${options.path.replace(/\/$/, "")}/`))
    )
      throw new Error("Invalid VFS node or scope");
    refs.add(node.ref);
  }
}

export function vfsEntityRoute(node: VfsNode): string | undefined {
  if (!node.projectRef || !node.entityRef) return undefined;
  const project = `/projects/${encodeURIComponent(node.projectRef)}`;
  const entity = encodeURIComponent(node.entityRef);
  switch (node.kind) {
    case "SKILL":
      return `${project}/context/skills/${entity}`;
    case "MEMORY":
      return `${project}/context/memory/${entity}`;
    case "PROJECT":
      return project;
    case "AGENT":
      return `${project}/agents/${entity}`;
    case "WORKFLOW":
      return `${project}/workflows/${entity}`;
    case "RUN":
      return `${project}/runs/${entity}`;
    case "AUTOMATION":
      return `${project}/automations?scheduleRef=${entity}`;
    case "ENVIRONMENT":
      return `${project}/environments/${entity}`;
    case "INPUT":
    case "RESULT":
    case "AVATAR":
      return `${project}/files?artifactRef=${entity}`;
    default:
      return undefined;
  }
}
