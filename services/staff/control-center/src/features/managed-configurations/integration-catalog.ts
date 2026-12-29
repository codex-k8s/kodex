import type { IntegrationGitCatalogEntry } from "@/shared/api/generated/openapi/types.gen";
import { readPackageDocument } from "./package-file";

export const catalogPath = "kodex-catalog.v1.json";
const schema = "kodex.integration-catalog/v1";

export function validCatalogEntries(
  entries: unknown,
): entries is IntegrationGitCatalogEntry[] {
  if (!Array.isArray(entries) || !entries.length || entries.length > 32)
    return false;
  const paths = new Set<string>();
  const versions = new Set<string>();
  for (const entry of entries as unknown[]) {
    if (
      !entry ||
      typeof entry !== "object" ||
      Object.keys(entry).sort().join(",") !== "key,path,sha256,version"
    )
      return false;
    const { key, version, path, sha256 } = entry as Record<string, unknown>;
    if (
      typeof key !== "string" ||
      key.length > 120 ||
      !/^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$/.test(key) ||
      typeof version !== "string" ||
      version.length > 32 ||
      !/^[1-9][0-9]*\.[0-9]+\.[0-9]+$/.test(version) ||
      typeof path !== "string" ||
      path.length > 256 ||
      path === catalogPath ||
      !/^[a-zA-Z0-9_][a-zA-Z0-9_./-]*\.json$/.test(path) ||
      path.split("/").some((part) => !part || part === "." || part === "..") ||
      typeof sha256 !== "string" ||
      !/^[a-f0-9]{64}$/.test(sha256)
    )
      return false;
    const id = key + "@" + version;
    if (paths.has(path) || versions.has(id)) return false;
    paths.add(path);
    versions.add(id);
  }
  return true;
}

export async function readCatalog(
  file: File,
  digest: string,
): Promise<IntegrationGitCatalogEntry[]> {
  if (file.size > 32768) throw new Error("Catalog is too large");
  const { document } = await readPackageDocument(file, digest, true);
  if (
    Object.keys(document).sort().join(",") !== "entries,schema" ||
    document.schema !== schema ||
    !validCatalogEntries(document.entries)
  )
    throw new Error("Invalid integration catalog");
  return document.entries;
}
