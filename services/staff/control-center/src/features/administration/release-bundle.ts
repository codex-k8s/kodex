import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import { hasExactKeys, isRecord } from "@/shared/lib/exact-object";
import {
  isStableUpdateTag,
  isUpdateTag,
} from "@/shared/lib/release-update-tag";
import {
  isSHA256,
  isSourceSHA,
  publisher,
  verifiedImages,
  type ReleaseImage,
} from "./release-bundle-policy";

export const releaseLockLimit = 262144;
export const schemaNames = [
  "control-plane",
  "internal-rpc-authority",
  "email-bridge",
] as const;
type SchemaHeads = Record<(typeof schemaNames)[number], number>;
type Manifest = {
  tag: string;
  sourceSHA: string;
  profile: "web-only" | "web-with-mattermost";
  schemaHeads: SchemaHeads;
  releaseLockSHA256: string;
};
export type BundleCheck =
  | {
      ok: false;
      reason:
        | "source"
        | "files"
        | "read"
        | "crypto"
        | "signer"
        | "signature"
        | "manifest"
        | "mismatch"
        | "digest"
        | "lock";
    }
  | {
      ok: true;
      manifest: Manifest;
      images: readonly ReleaseImage[];
      manifestSHA256: string;
      signatureSHA256: string;
    };

// Сервер может прислать более ранний срок по WS и убрать отчёт.
// Для первого HTTP-снимка дополнительно ограничиваем возраст теми же двумя часами.
export function reportCandidate(report: ReleaseUpdateStatus, now = Date.now()) {
  const { status, checkedAt, candidateTag, channel, currentTag } = report;
  if (
    !checkedAt ||
    !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/u.test(checkedAt) ||
    !isUpdateTag(candidateTag) ||
    (channel !== "stable" && channel !== "rc") ||
    (channel === "stable" && !isStableUpdateTag(candidateTag)) ||
    (currentTag !== undefined && !isUpdateTag(currentTag)) ||
    currentTag === candidateTag ||
    ![
      "SAME_SCHEMA_CANDIDATE",
      "PROFILE_MISMATCH",
      "SCHEMA_CHANGE_REQUIRES_PLAN",
      "INSTALLED_VERSION_UNKNOWN",
    ].includes(status)
  )
    return;
  const checked = Date.parse(checkedAt);
  const expires = checked + 2 * 60 * 60 * 1000;
  if (checked <= now && now <= expires) return { tag: candidateTag, expires };
}

export function validHeads(value: unknown): value is SchemaHeads {
  return (
    isRecord(value) &&
    hasExactKeys(value, schemaNames) &&
    schemaNames.every(
      (name) =>
        typeof value[name] === "number" &&
        Number.isSafeInteger(value[name]) &&
        value[name] > 0,
    )
  );
}

export function decodeReleaseJSON(
  bytes: ArrayBuffer,
  format: "manifest" | "lock" | "snapshot" | "receipt",
): unknown {
  try {
    const text = new TextDecoder("utf-8", {
      fatal: true,
      ignoreBOM: true,
    }).decode(bytes);
    const parsed: unknown = JSON.parse(text);
    const encoded = JSON.stringify(parsed);
    if (format === "receipt") {
      if (text !== encoded + "\n") return;
    } else if (format === "manifest") {
      if (text !== encoded && text !== encoded + "\n") return;
    } else {
      // Как при подготовке выпуска в check-update.mjs, исключаем повторные
      // ключи и допускаем отступы только вне строк. Для хешей используются
      // исходные байты, без преобразований.
      const compact = text.replace(/"(?:[^"\\]|\\.)*"|[ \t\r\n]+/gu, (part) =>
        part.startsWith('"') ? part : "",
      );
      if (compact !== encoded) return;
    }
    return parsed;
  } catch {
    return;
  }
}
function validManifest(value: unknown): value is Manifest {
  return (
    isRecord(value) &&
    hasExactKeys(value, [
      "schema",
      "repository",
      "tag",
      "sourceSHA",
      "profile",
      "schemaHeads",
      "releaseLockSHA256",
    ]) &&
    value.schema === "kodex.update-manifest/v1" &&
    value.repository === "codex-k8s/kodex" &&
    isUpdateTag(value.tag) &&
    isSourceSHA(value.sourceSHA) &&
    (value.profile === "web-only" || value.profile === "web-with-mattermost") &&
    validHeads(value.schemaHeads) &&
    isSHA256(value.releaseLockSHA256)
  );
}
export function matchingSchemas(left: SchemaHeads, right: SchemaHeads) {
  return schemaNames.every((name) => left[name] === right[name]);
}

function releaseImages(lock: unknown, manifest: Manifest) {
  if (
    !isRecord(lock) ||
    lock.source_sha !== manifest.sourceSHA ||
    lock.profile !== manifest.profile
  )
    return;
  const heads = lock.schema_heads;
  if (!validHeads(heads) || !matchingSchemas(heads, manifest.schemaHeads))
    return;
  return verifiedImages(lock, manifest.sourceSHA);
}
export async function sha256(bytes: ArrayBuffer) {
  const hash = await crypto.subtle.digest("SHA-256", bytes);
  return Array.from(new Uint8Array(hash), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
}

export async function verifyReleaseBundle(
  files: readonly File[],
  tag: string,
  sourceSHA: string,
): Promise<BundleCheck> {
  if (!isUpdateTag(tag) || !isSourceSHA(sourceSHA))
    return { ok: false, reason: "source" };
  if (files.length !== 3) return { ok: false, reason: "files" };
  const manifestFile = files.find(
    (file) => file.name === "release-manifest.json",
  );
  const signatureFile = files.find(
    (file) => file.name === "release-manifest.sig",
  );
  const lockFile = files.find((file) => file.name === "release-lock.json");
  if (
    !manifestFile ||
    !signatureFile ||
    !lockFile ||
    manifestFile.size === 0 ||
    manifestFile.size > 8192 ||
    signatureFile.size !== 64 ||
    lockFile.size === 0 ||
    lockFile.size > releaseLockLimit
  )
    return { ok: false, reason: "files" };

  let manifestBytes: ArrayBuffer,
    signature: ArrayBuffer,
    lockBytes: ArrayBuffer;
  try {
    [manifestBytes, signature, lockBytes] = await Promise.all([
      manifestFile.arrayBuffer(),
      signatureFile.arrayBuffer(),
      lockFile.arrayBuffer(),
    ]);
    if (
      manifestBytes.byteLength !== manifestFile.size ||
      signature.byteLength !== signatureFile.size ||
      lockBytes.byteLength !== lockFile.size
    )
      return { ok: false, reason: "read" };
  } catch {
    return { ok: false, reason: "read" };
  }

  try {
    const keyBytes = Uint8Array.from(atob(publisher.spki), (ch) =>
      ch.charCodeAt(0),
    );
    if ((await sha256(keyBytes.buffer)) !== publisher.sha256)
      return { ok: false, reason: "signer" };
    const key = await crypto.subtle.importKey(
      "spki",
      keyBytes,
      "Ed25519",
      false,
      ["verify"],
    );
    if (!(await crypto.subtle.verify("Ed25519", key, signature, manifestBytes)))
      return { ok: false, reason: "signature" };

    // Разбор только после проверки подписи и хеша соответствующих байтов.
    const manifest = decodeReleaseJSON(manifestBytes, "manifest");
    if (!validManifest(manifest)) return { ok: false, reason: "manifest" };
    if (manifest.tag !== tag || manifest.sourceSHA !== sourceSHA)
      return { ok: false, reason: "mismatch" };
    if ((await sha256(lockBytes)) !== manifest.releaseLockSHA256)
      return { ok: false, reason: "digest" };
    const images = releaseImages(
      decodeReleaseJSON(lockBytes, "lock"),
      manifest,
    );
    if (!images) return { ok: false, reason: "lock" };
    return {
      ok: true,
      manifest,
      images,
      manifestSHA256: await sha256(manifestBytes),
      signatureSHA256: await sha256(signature),
    };
  } catch {
    return { ok: false, reason: "crypto" };
  }
}
