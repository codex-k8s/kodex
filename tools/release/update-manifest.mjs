import { createHash, createPublicKey, verify } from "node:crypto";

export const updateManifestSchema = "kodex.update-manifest/v1";
export const updateManifestLimit = 8192;
export const updateLockLimit = 262144;

export const updateRepository = "codex-k8s/kodex";
const schemaNames = ["control-plane", "internal-rpc-authority", "email-bridge"];
const tagPattern = /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-rc\.([1-9][0-9]*))?$/u;
export const updateTagLimit = 1024;
const sha256Pattern = /^(?!0{64}$)[a-f0-9]{64}$/u;
const sha1Pattern = /^(?!0{40}$)[a-f0-9]{40}$/u;

function requireValue(condition, code) {
  if (!condition) throw new Error(code);
}

// Допускает точное имя refs/tags с теми же ограничениями на сегменты,
// что и Git. Ограничение длины совпадает с форматом снимка источника.
export function isUpdateTag(tag) {
  return typeof tag === "string" && tag.length > 0 && Buffer.byteLength(tag) <= updateTagLimit &&
    tag.isWellFormed() && !tag.includes("@{") && !tag.includes("..") &&
    !tag.endsWith(".") && !/[~^:?*\[\\\u0000-\u0020\u007f]/u.test(tag) &&
    tag.split("/").every((part) => part.length > 0 && !part.startsWith(".") && !part.endsWith(".lock"));
}

function releaseVersion(tag) {
  if (!isUpdateTag(tag)) return undefined;
  const match = tagPattern.exec(tag);
  if (!match) return undefined;
  const [, major, minor, patch, candidate] = match;
  return { numbers: [BigInt(major), BigInt(minor), BigInt(patch)], candidate: candidate ? BigInt(candidate) : undefined };
}

export function updateTagKind(tag) {
  if (!isUpdateTag(tag)) return undefined;
  const version = releaseVersion(tag);
  return version && version.candidate === undefined ? "stable" : "candidate";
}

function compareVersions(left, right) {
  for (const [index, value] of left.numbers.entries()) {
    if (value !== right.numbers[index]) return value < right.numbers[index] ? -1 : 1;
  }
  if (left.candidate === right.candidate) return 0;
  if (left.candidate === undefined) return 1;
  if (right.candidate === undefined) return -1;
  return left.candidate < right.candidate ? -1 : 1;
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
export function readUpdateTagSnapshot(raw, channel, selectedTag) {
  requireValue(channel === "stable" || channel === "rc", "UPDATE_CHANNEL_REJECTED");
  requireValue(selectedTag === undefined || isUpdateTag(selectedTag), "UPDATE_RELEASE_TAG_REJECTED");
  requireValue(typeof raw === "string" && raw.length <= 1024 * 1024 &&
    (!raw || raw.endsWith("\n")), "UPDATE_GIT_REFS_REJECTED");
  const tags = new Map();
  const peeled = new Map();
  for (const line of raw ? raw.slice(0, -1).split("\n") : []) {
    const [sha, ref, extra] = line.split("\t");
    requireValue(validHex(sha, sha1Pattern) && ref?.startsWith("refs/tags/") &&
      Buffer.byteLength(ref) <= updateTagLimit + 13 && extra === undefined, "UPDATE_GIT_REFS_REJECTED");
    const isPeeled = ref.endsWith("^{}");
    const tag = ref.slice("refs/tags/".length, isPeeled ? -3 : undefined);
    requireValue(isUpdateTag(tag), "UPDATE_GIT_REFS_REJECTED");
    const index = isPeeled ? peeled : tags;
    requireValue(!index.has(tag), "UPDATE_GIT_REFS_REJECTED");
    index.set(tag, sha);
  }
  requireValue([...peeled.keys()].every((tag) => tags.has(tag)), "UPDATE_GIT_REFS_REJECTED");
  const tag = selectedTag ?? latestUpdateTag([...tags.keys()], channel);
  return tag && tags.has(tag) ? { tag, sourceSHA: peeled.get(tag) ?? tags.get(tag) } : null;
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
    isUpdateTag(manifest.tag) && validHex(manifest.sourceSHA, sha1Pattern) &&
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
export function assessUpdate(manifest, installed, { explicit = false } = {}) {
  assertUpdateInstallation(installed);
  if (explicit) {
    if (installed.tag === manifest.tag) return "NO_NEWER_RELEASE";
  } else {
    const current = releaseVersion(installed.tag);
    const candidate = releaseVersion(manifest.tag);
    if (!current || !candidate) return "INSTALLED_VERSION_UNKNOWN";
    if (compareVersions(candidate, current) <= 0) return "NO_NEWER_RELEASE";
  }
  // Прошлый профиль допустим только у проверенной установленной версии.
  if (manifest.profile !== "web-only") return "PROFILE_MISMATCH";
  if (schemaNames.some((name) => installed.schemaHeads[name] !== manifest.schemaHeads[name])) return "SCHEMA_CHANGE_REQUIRES_PLAN";
  return "SAME_SCHEMA_CANDIDATE";
}
