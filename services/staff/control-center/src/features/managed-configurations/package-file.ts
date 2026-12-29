import validate from "@/shared/api/generated/integration-package/validate";
import { parseConfigurationDocument } from "./document";

export const maxPackageBytes = 256 * 1024;

// Поля предпросмотра читаются только после проверки полного пакета по схеме.
interface PackageSpec {
  name: string;
  description: string;
  adapter: string;
  credential?: { kind: string };
  configurationFields: { key: string; required: boolean }[];
  networkDestinations: {
    hostname?: string;
    configurationField?: string;
    port: number;
    tls: string;
  }[];
  capabilities: {
    key: string;
    name: string;
    operation: string;
    risk: string;
    approvalPolicy: string;
    resourceScope: { kind: string };
    openapi?: { method: string; serverOrigin?: string; path: string };
  }[];
}

export interface PackageFilePreview {
  metadata: { key: string; version: string; origin: string };
  spec: PackageSpec;
  sha256: string;
  content: string;
}

// В синтаксически корректном JSON каждому свойству соответствует ровно одно
// двоеточие вне строк. JSON.parse сворачивает дубли, включая экранированные имена.
function checkMembers(source: string, value: unknown): void {
  let members = 0;
  for (const token of source.matchAll(/"(?:[^"\\]|\\.)*"|:/g))
    if (token[0] === ":") members++;
  function visit(item: unknown): void {
    if (!item || typeof item !== "object") return;
    if (Array.isArray(item)) return item.forEach(visit);
    for (const [key, child] of Object.entries(item)) {
      if (key === "__proto__" || key === "constructor" || key === "prototype")
        throw new Error("Unsafe package property");
      members--;
      visit(child);
    }
  }
  visit(value);
  if (members !== 0) throw new Error("Duplicate package property");
}

export class PackageDigestMismatch extends Error {}

export async function readPackageDocument(
  file: File,
  expectedDigest?: string,
  rejectBOM = false,
) {
  if (!/\.json$/i.test(file.name) || !file.size || file.size > maxPackageBytes)
    throw new Error("Invalid package file");
  const bytes = await file.arrayBuffer();
  if (bytes.byteLength !== file.size)
    throw new Error("Incomplete package file");
  const hash = await crypto.subtle.digest("SHA-256", bytes);
  const sha256 = Array.from(new Uint8Array(hash), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
  if (expectedDigest !== undefined && expectedDigest !== sha256)
    throw new PackageDigestMismatch("Package digest mismatch");
  const source = new TextDecoder("utf-8", {
    fatal: true,
    ignoreBOM: rejectBOM,
  }).decode(bytes);
  const document = parseConfigurationDocument(source, "JSON");
  checkMembers(source, document);
  return { document, sha256 };
}

export async function previewPackageFile(
  file: File,
  expectedDigest?: string,
): Promise<PackageFilePreview> {
  const { document, sha256 } = await readPackageDocument(file, expectedDigest);
  if (!validate(document)) throw new Error("Invalid integration package");
  const metadata = document.metadata as PackageFilePreview["metadata"];
  const spec = document.spec as PackageSpec;
  for (const { openapi } of spec.capabilities) {
    if (!openapi) continue;
    if (openapi.serverOrigin) {
      const url = new URL(openapi.serverOrigin);
      if (
        url.protocol !== "https:" ||
        url.username ||
        url.password ||
        url.search ||
        url.hash ||
        url.pathname !== "/"
      )
        throw new Error("Invalid package server origin");
    }
    if (!openapi.path.startsWith("/") || /[?#]/.test(openapi.path))
      throw new Error("Invalid package operation path");
  }
  const edited = { ...document, metadata: { ...metadata, origin: "UI" } };
  let content = JSON.stringify(edited, null, 2);
  if (new TextEncoder().encode(content).length > maxPackageBytes)
    content = JSON.stringify(edited);
  if (new TextEncoder().encode(content).length > maxPackageBytes)
    throw new Error("Package content is too large");
  return { metadata, spec, sha256, content };
}
