import { createHash, createPublicKey } from "node:crypto";
import { lstatSync, realpathSync } from "node:fs";
import { dirname, isAbsolute, sep } from "node:path";
import { latestUpdateTag, updateRepository } from "./update-manifest.mjs";

const rejected = "UPDATE_SOURCE_PROFILE_REJECTED";
const registryHost = /^(?:[a-z0-9][a-z0-9-]*\.)+[a-z0-9][a-z0-9-]*(?::443)?$/u;

export function checkedRepository(value) {
  if (typeof value !== "string" || !/^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?\/[a-z0-9][a-z0-9._-]{0,99}$/u.test(value) ||
      value.includes("..") || value.endsWith(".") || value.endsWith(".git"))
    throw new Error(rejected);
  return value;
}

function exactPath(value) {
  return typeof value === "string" && isAbsolute(value) && realpathSync(value) === value;
}

// Доверие задаёт оператор до чтения релиза. Сеть и манифест не выбирают
// ни путь к ключу, ни источник учётных данных, ни разрешённый OCI-реестр.
export function readSourceProfile(values, readFile) {
  const path = values["source-profile"];
  if (path === undefined) return;
  if (!exactPath(path) || values["public-key"] !== undefined || values["signer-sha256"] !== undefined)
    throw new Error(rejected);
  const parent = lstatSync(dirname(path));
  if (parent.uid !== process.getuid() || (parent.mode & 0o777) !== 0o700) throw new Error(rejected);
  const bytes = readFile(path, 8192, true);
  const text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  const data = JSON.parse(text);
  const fields = ["schema", "repository", "channel", "publicKey", "signerSHA256", "nodePull", "repositoryPrefix"];
  if (data?.sourceRegistry !== undefined) fields.push("sourceRegistry");
  if (data?.gitTokenFile !== undefined) fields.push("gitTokenFile");
  const compact = text.replace(/"(?:[^"\\]|\\.)*"|[ \t\r\n]+/gu, (part) => part.startsWith('"') ? part : "");
  if (compact !== JSON.stringify(data) || data?.schema !== "kodex.update-source/v1" ||
      Object.keys(data).length !== fields.length || fields.some((key) => typeof data[key] !== "string") ||
      checkedRepository(data.repository) === updateRepository || !["stable", "rc"].includes(data.channel) ||
      (values.channel !== undefined && values.channel !== data.channel) ||
      (values.tag !== undefined && data.channel === "stable" && latestUpdateTag([values.tag], "stable") !== values.tag) ||
      !exactPath(data.publicKey) || (data.gitTokenFile !== undefined && !isAbsolute(data.gitTokenFile)) ||
      !registryHost.test(data.nodePull) || !registryHost.test(data.sourceRegistry ?? data.nodePull) ||
      !/^[a-z0-9][a-z0-9._-]*(?:\/[a-z0-9][a-z0-9._-]*)*$/u.test(data.repositoryPrefix))
    throw new Error(rejected);
  const sources = [values.bundle, values.directory, values.manifest && dirname(values.manifest)];
  for (const source of sources.filter(Boolean)) {
    const prefix = realpathSync(source) + sep;
    if ([path, data.publicKey, data.gitTokenFile].some((file) => file?.startsWith(prefix))) throw new Error(rejected);
  }
  const publicKeyPEM = readFile(data.publicKey, 4096);
  if (!publicKeyPEM.toString("utf8").startsWith("-----BEGIN PUBLIC KEY-----\n"))
    throw new Error("UPDATE_SIGNER_REJECTED");
  const key = createPublicKey(publicKeyPEM);
  const digest = createHash("sha256").update(key.export({ type: "spki", format: "der" })).digest("hex");
  if (key.asymmetricKeyType !== "ed25519" || data.signerSHA256 !== digest)
    throw new Error("UPDATE_SIGNER_REJECTED");
  const profileSHA256 = createHash("sha256").update(bytes).digest("hex");
  return {
    ...data, publicKeyPEM, profileSHA256,
    assertCurrent() {
      if (!bytes.equals(readFile(path, 8192, true)) || !publicKeyPEM.equals(readFile(data.publicKey, 4096)))
        throw new Error("UPDATE_SOURCE_CHANGED");
    },
    headers() {
      if (data.gitTokenFile === undefined) return {};
      if (!exactPath(data.gitTokenFile)) throw new Error(rejected);
      const token = readFile(data.gitTokenFile, 1024, true).toString("utf8").replace(/\n$/u, "");
      if (!/^[A-Za-z0-9_-]+$/u.test(token)) throw new Error(rejected);
      return { authorization: "Bearer " + token };
    },
  };
}

export function assertSourceRegistry(profile, lock) {
  if (!profile) return;
  const { nodePull, repositoryPrefix } = profile;
  const base = nodePull + "/" + repositoryPrefix + "/";
  if (lock.registry?.push !== (profile.sourceRegistry ?? nodePull) ||
      lock.registry?.node_pull !== nodePull || lock.registry?.repository_prefix !== repositoryPrefix ||
      !lock.external_images?.every((image) => image.pull_ref === base + image.component + "@" + image.digest))
    throw new Error("UPDATE_SOURCE_REGISTRY_REJECTED");
}
