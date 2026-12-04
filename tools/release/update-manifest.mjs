import { createHash, createPublicKey, verify } from "node:crypto";

export const updateManifestSchema = "kodex.update-manifest/v1";
export const updateManifestLimit = 8192;
export const updateLockLimit = 262144;

export const updateRepository = "codex-k8s/kodex";
const schemaNames = ["control-plane", "internal-rpc-authority", "email-bridge"];
const tagPattern = /^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})(?:-rc\.([1-9][0-9]{0,8}))?$/u;
const sha256Pattern = /^(?!0{64}$)[a-f0-9]{64}$/u;
const sha1Pattern = /^(?!0{40}$)[a-f0-9]{40}$/u;

function requireValue(condition, code) {
  if (!condition) throw new Error(code);
}

function releaseVersion(tag) {
  if (typeof tag !== "string") return undefined;
  const match = tagPattern.exec(tag);
  if (!match || match[0] !== tag) return undefined;
  const [, major, minor, patch, candidate] = match;
  return { numbers: [Number(major), Number(minor), Number(patch)], candidate: candidate ? Number(candidate) : undefined };
}

function compareVersions(left, right) {
  for (const [index, value] of left.numbers.entries()) {
    if (value !== right.numbers[index]) return value - right.numbers[index];
  }
  return (left.candidate ?? 1_000_000_000) - (right.candidate ?? 1_000_000_000);
}

// Выбирает тег из полного снимка. Теги остальных схем именования игнорируются,
// а повтор подходящего тега означает несогласованное чтение списка.
export function latestUpdateTag(tags, channel) {
  requireValue(channel === "stable" || channel === "rc", "UPDATE_CHANNEL_REJECTED");
  requireValue(Array.isArray(tags) && tags.length <= 10000, "UPDATE_TAG_LIST_REJECTED");
  let latest;
  const seen = new Set();
  for (const tag of tags) {
    requireValue(typeof tag === "string" && tag.length <= 1024, "UPDATE_TAG_LIST_REJECTED");
    const version = releaseVersion(tag);
    if (!version || (channel === "stable" && version.candidate !== undefined)) continue;
    requireValue(!seen.has(tag), "UPDATE_TAG_LIST_REPEATED");
    seen.add(tag);
    if (!latest || compareVersions(version, latest.version) > 0) latest = { tag, version };
  }
  return latest?.tag;
}

// git ls-remote возвращает отдельный peeled ref для аннотированного тега.
// Срез от неизвестного или оборванного источника не выдается за пустой список.
export function readUpdateTagSnapshot(raw, channel) {
  requireValue(typeof raw === "string" && raw.length <= 1024 * 1024 &&
    (!raw || raw.endsWith("\n")), "UPDATE_GIT_REFS_REJECTED");
  const tags = new Map();
  const peeled = new Map();
  for (const line of raw ? raw.slice(0, -1).split("\n") : []) {
    const [sha, ref, extra] = line.split("\t");
    requireValue(validHex(sha, sha1Pattern) && ref?.startsWith("refs/tags/") &&
      ref.length <= 1034 && !/[\u0000-\u0020\u007f]/u.test(ref) && extra === undefined, "UPDATE_GIT_REFS_REJECTED");
    const isPeeled = ref.endsWith("^{}");
    const tag = ref.slice("refs/tags/".length, isPeeled ? -3 : undefined);
    requireValue(tag.length && !tag.includes("^"), "UPDATE_GIT_REFS_REJECTED");
    const index = isPeeled ? peeled : tags;
    requireValue(!index.has(tag), "UPDATE_GIT_REFS_REJECTED");
    index.set(tag, sha);
  }
  requireValue([...peeled.keys()].every((tag) => tags.has(tag)), "UPDATE_GIT_REFS_REJECTED");
  const tag = latestUpdateTag([...tags.keys()], channel);
  return tag ? { tag, sourceSHA: peeled.get(tag) ?? tags.get(tag) } : null;
}

function exactKeys(value, keys) {
  return value !== null && typeof value === "object" && !Array.isArray(value) &&
    Object.keys(value).length === keys.length && keys.every((key) => Object.hasOwn(value, key));
}

function validSchemaHeads(value) {
  return exactKeys(value, schemaNames) &&
    schemaNames.every((name) => Number.isSafeInteger(value[name]) && value[name] > 0);
}

function validHex(value, pattern) {
  return typeof value === "string" && value.trim() === value && pattern.test(value);
}

function decodeJSON(bytes, code) {
  try {
    return JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
  } catch {
    throw new Error(code);
  }
}

function signedManifest(bytes, signature, publicKeyPEM, expectedKeySHA256) {
  requireValue(Buffer.isBuffer(bytes) && bytes.length > 0 && bytes.length <= updateManifestLimit,
    "UPDATE_MANIFEST_SIZE_REJECTED");
  requireValue(Buffer.isBuffer(signature) && signature.length === 64, "UPDATE_SIGNATURE_REJECTED");
  requireValue(Buffer.isBuffer(publicKeyPEM) && publicKeyPEM.length <= 4096 &&
    publicKeyPEM.toString("utf8").startsWith("-----BEGIN PUBLIC KEY-----\n") &&
    validHex(expectedKeySHA256, sha256Pattern), "UPDATE_SIGNER_REJECTED");
  let key;
  try {
    key = createPublicKey(publicKeyPEM);
  } catch {
    throw new Error("UPDATE_SIGNER_REJECTED");
  }
  const keySHA256 = createHash("sha256").update(key.export({ type: "spki", format: "der" })).digest("hex");
  requireValue(key.asymmetricKeyType === "ed25519" && keySHA256 === expectedKeySHA256, "UPDATE_SIGNER_REJECTED");
  requireValue(verify(null, bytes, key, signature), "UPDATE_SIGNATURE_REJECTED");

  const manifest = decodeJSON(bytes, "UPDATE_MANIFEST_REJECTED");
  // Компактная JSON-форма исключает неоднозначность дублированных ключей.
  const compact = JSON.stringify(manifest);
  requireValue(bytes.equals(Buffer.from(compact)) || bytes.equals(Buffer.from(compact + "\n")),
    "UPDATE_MANIFEST_ENCODING_REJECTED");
  return manifest;
}

// Закрепляет одну исходную версию и точные байты lock относительно наблюдаемого
// тега из доверенного репозитория. Пригодность lock к применению проверяет штатный валидатор поставки.
export function verifyUpdateManifest({ bytes, signature, publicKeyPEM, expectedKeySHA256, observedTag, observedSourceSHA, releaseLock }) {
  const manifest = signedManifest(bytes, signature, publicKeyPEM, expectedKeySHA256);
  requireValue(exactKeys(manifest, ["schema", "repository", "tag", "sourceSHA", "profile", "schemaHeads", "releaseLockSHA256"]) &&
    manifest.schema === updateManifestSchema && manifest.repository === updateRepository &&
    releaseVersion(manifest.tag) && validHex(manifest.sourceSHA, sha1Pattern) &&
    ["web-only", "web-with-mattermost"].includes(manifest.profile) && validSchemaHeads(manifest.schemaHeads) &&
    validHex(manifest.releaseLockSHA256, sha256Pattern), "UPDATE_MANIFEST_REJECTED");
  requireValue(manifest.tag === observedTag && manifest.sourceSHA === observedSourceSHA, "UPDATE_TAG_SOURCE_MISMATCH");
  requireValue(Buffer.isBuffer(releaseLock) && releaseLock.length > 0 && releaseLock.length <= updateLockLimit &&
    createHash("sha256").update(releaseLock).digest("hex") === manifest.releaseLockSHA256, "UPDATE_LOCK_DIGEST_MISMATCH");
  const lock = decodeJSON(releaseLock, "UPDATE_RELEASE_LOCK_REJECTED");
  requireValue(lock?.source_sha === manifest.sourceSHA && lock.profile === manifest.profile &&
    validSchemaHeads(lock.schema_heads) && schemaNames.every((name) => lock.schema_heads[name] === manifest.schemaHeads[name]),
    "UPDATE_LOCK_PINS_MISMATCH");
  return manifest;
}

export function assertUpdateInstallation(installed) {
  requireValue(installed && ["web-only", "web-with-mattermost"].includes(installed.profile) &&
    validSchemaHeads(installed.schemaHeads), "UPDATE_INSTALLATION_PINS_REJECTED");
}

// Сравнение версий не подменяет допуск смены схемы, применение образов или readiness установки.
export function assessUpdate(manifest, installed) {
  assertUpdateInstallation(installed);
  const current = releaseVersion(installed.tag);
  if (!current) return "INSTALLED_VERSION_UNKNOWN";
  if (compareVersions(releaseVersion(manifest.tag), current) <= 0) return "NO_NEWER_RELEASE";
  if (installed.profile !== manifest.profile) return "PROFILE_MISMATCH";
  if (schemaNames.some((name) => installed.schemaHeads[name] !== manifest.schemaHeads[name])) return "SCHEMA_CHANGE_REQUIRES_PLAN";
  return "SAME_SCHEMA_CANDIDATE";
}
