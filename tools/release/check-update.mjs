#!/usr/bin/env node

import { spawnSync } from "node:child_process";
import { createHash, createPrivateKey, createPublicKey, sign } from "node:crypto";
import {
  closeSync, constants, fstatSync, fsyncSync, lstatSync, mkdtempSync, openSync,
  readSync, realpathSync, renameSync, rmSync, writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { isDeepStrictEqual, parseArgs } from "node:util";
import {
  assertUpdateInstallation, assessUpdate, isUpdateTag, latestUpdateTag, readUpdateTagSnapshot, updateLockLimit, updateManifestLimit, updateTagKind,
  updateManifestSchema, updateRepository, verifyUpdateManifest,
} from "./update-manifest.mjs";

import { assertSourceRegistry, checkedRepository, readSourceProfile } from "./update-source-profile.mjs";
import { discoverOrganizationTag, readPublishedUpdate, updateAssets } from "./update-release-source.mjs";
import { publishUpdateStatus, updateStatusTarget } from "./update-status-projection.mjs";
import {
  readUpdateCheck,
  recordUpdateCheck,
  updateCheckContext,
  updateDiagnosticCode,
} from "./update-check-status.mjs";

const publisherKey = fileURLToPath(new URL("./publisher-key.pem", import.meta.url));
const publisherKeySHA256 = "9a48c2edb57997016357e1416fe3368d03ee0221e089a0b5f538ed01fb5b9177";
const validator = fileURLToPath(new URL("./validate-release-lock.sh", import.meta.url));
const schemaHeadReader = fileURLToPath(new URL("./schema-heads.py", import.meta.url));
const localGitEnvironment = {
  PATH: process.env.PATH ?? "/usr/bin:/bin",
  LC_ALL: "C",
  GIT_CONFIG_GLOBAL: "/dev/null",
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_TERMINAL_PROMPT: "0",
  GIT_NO_LAZY_FETCH: "1",
};

function readBoundedFile(path, limit, privateFile = false) {
  if (!path) throw new Error("UPDATE_INPUT_REQUIRED");
  const file = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
  try {
    const stat = fstatSync(file);
    if (!stat.isFile() || stat.size > limit) throw new Error("UPDATE_INPUT_SIZE_REJECTED");
    if (privateFile && (stat.uid !== process.getuid() ||
      (stat.mode & 0o777) !== 0o600 || stat.nlink !== 1))
      throw new Error("UPDATE_STATUS_TARGET_REJECTED");
    const buffer = Buffer.alloc(limit + 1);
    let used = 0;
    while (used < buffer.length) {
      const received = readSync(file, buffer, used, buffer.length - used, null);
      if (received === 0) break;
      used += received;
    }
    if (used > limit) throw new Error("UPDATE_INPUT_SIZE_REJECTED");
    return buffer.subarray(0, used);
  } finally {
    closeSync(file);
  }
}

function options(names, args, optional = []) {
  const { values, tokens } = parseArgs({
    args,
    tokens: true,
    options: Object.fromEntries([...names, ...optional].map((name) => [name, { type: "string" }])),
  });
  if (!names.every((name) => Object.hasOwn(values, name)) || tokens.length !== Object.keys(values).length)
    throw new Error("UPDATE_INPUT_REQUIRED");
  if (values.bundle !== undefined && values.tag === undefined) throw new Error("UPDATE_INPUT_REQUIRED");
  return values;
}

// Существующий валидатор читает тот же снимок байтов, на котором проверен
// подписанный digest. Результат этой команды не выдаёт полномочий на rollout.
function validateReleaseLock(lock, manifest) {
  const directory = mkdtempSync(join(tmpdir(), "kodex-update-lock-"));
  try {
    const path = join(directory, "release-lock.json");
    writeFileSync(path, lock, { flag: "wx", mode: 0o600 });
    const result = spawnSync(validator, [
      "--lock", path,
      "--source-sha", manifest.sourceSHA,
      "--sha256", manifest.releaseLockSHA256,
      "--profile", manifest.profile,
    ], { stdio: "ignore", timeout: 5000 });
    if (result.status !== 0) throw new Error("UPDATE_RELEASE_LOCK_REJECTED");
  } finally {
    rmSync(directory, { force: true, recursive: true });
  }
}

function readInstallation(path) {
  const bytes = readBoundedFile(path, updateManifestLimit);
  let snapshot;
  try {
    snapshot = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
  } catch {
    throw new Error("UPDATE_INSTALLATION_PINS_REJECTED");
  }
  assertUpdateInstallation(snapshot);
  return { bytes, snapshot };
}

// Ключ выпуска закреплён в доверенной поставке установщика и не читается из архива.
function verificationOptions(required, args, optional = []) {
  const values = options(required, args, [...optional, "public-key", "signer-sha256", "source-profile"]);
  const profile = readSourceProfile(values, readBoundedFile);
  if (values["source-profile-sha256"] !== undefined && values["source-profile-sha256"] !== profile?.profileSHA256)
    throw new Error("UPDATE_SOURCE_CHANGED");
  if (profile) return { ...values, profile, "signer-sha256": profile.signerSHA256 };
  if ((values["public-key"] === undefined) !== (values["signer-sha256"] === undefined))
    throw new Error("UPDATE_SIGNER_REJECTED");
  return {
    "public-key": publisherKey,
    "signer-sha256": publisherKeySHA256,
    ...values,
  };
}

// Если установщику передан каталог stage, смена профиля отменяет прежний
// выбор и при повторном получении. Квитанция не заменяет проверку подписи.
function assertStagedSource(values, manifest, files) {
  const directory = values.bundle ?? values.directory ?? (values.manifest && dirname(values.manifest));
  if (directory === undefined || values["stage-sha256"] !== undefined) return;
  const path = join(directory, "stage-receipt.json");
  if (!lstatSync(path, { throwIfNoEntry: false })) return;
  const receipt = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(readBoundedFile(path, updateManifestLimit, true)));
  const { tag, sourceSHA, releaseLockSHA256 } = manifest;
  if (receipt?.schema !== "kodex.update-stage/v1" || receipt.signerSHA256 !== values["signer-sha256"] ||
      receipt.sourceProfileSHA256 !== values.profile?.profileSHA256 ||
      !isDeepStrictEqual(receipt.candidate, { tag, sourceSHA, releaseLockSHA256 }) ||
      receipt.manifestSHA256 !== hash(files.bytes) || receipt.signatureSHA256 !== hash(files.signature))
    throw new Error("UPDATE_STAGE_RECEIPT_MISMATCH");
}

function verifyRelease(values, source, files) {
  const { releaseLock } = files;
  const manifest = verifyUpdateManifest({
    ...files,
    publicKeyPEM: values.profile?.publicKeyPEM ?? readBoundedFile(values["public-key"], 4096),
    expectedRepository: values.profile?.repository,
    expectedKeySHA256: values["signer-sha256"],
    observedTag: source.tag,
    observedSourceSHA: source.sourceSHA,
  });
  validateReleaseLock(releaseLock, manifest);
  assertStagedSource(values, manifest, files);
  if (values.profile) {
    assertSourceRegistry(values.profile, JSON.parse(releaseLock));
    values.profile.assertCurrent();
  }
  return manifest;
}

// Перед выпуском подписываем только единый профиль установки.
function requireReleaseTarget(manifest) {
  if (manifest.profile !== "web-only") throw new Error("UPDATE_RELEASE_PROFILE_REJECTED");
}

function check(values, source, files, installation) {
  const manifest = verifyRelease(values, source, files);
  const installed = installation ?? readInstallation(values.installed).snapshot;
  const status = assessUpdate(manifest, installed, { explicit: values.channel !== undefined && values.tag !== undefined });
  const currentTag = isUpdateTag(installed.tag) ? installed.tag : null;
  return { status, currentTag, candidate: manifest };
}

function checkLocalFiles(values) {
  return check(values, { tag: values.tag, sourceSHA: values["source-sha"] }, {
    bytes: readBoundedFile(values.manifest, updateManifestLimit),
    signature: readBoundedFile(values.signature, 64),
    releaseLock: readBoundedFile(values["release-lock"], updateLockLimit),
  });
}

// Читаем точный локальный ref и его объект без подмены или загрузки из сети.
function readLocalRevision(args) {
  const result = spawnSync("git", ["--no-replace-objects", "-c", "protocol.allow=never", ...args], {
    env: localGitEnvironment,
    stdio: ["ignore", "pipe", "ignore"],
    encoding: "utf8",
    maxBuffer: 1024,
    timeout: 5000,
  });
  const revision = result.stdout?.trim();
  if (result.status !== 0 || !/^(?!0{40}$)[a-f0-9]{40}$/u.test(revision ?? ""))
    throw new Error("UPDATE_LOCAL_TAG_REJECTED");
  return revision;
}

function validateSourceSchemaHeads(manifest) {
  const result = spawnSync("python3", [schemaHeadReader, "--repository", ".", "--source-sha", manifest.sourceSHA], {
    env: localGitEnvironment,
    stdio: ["ignore", "pipe", "ignore"],
    encoding: "utf8",
    maxBuffer: 1024,
    timeout: 5000,
  });
  if (result.status !== 0) throw new Error("UPDATE_SCHEMA_SOURCE_REJECTED");
  const schemaHeads = JSON.parse(result.stdout);
  if (Object.entries(schemaHeads).some(([name, head]) => manifest.schemaHeads[name] !== head))
    throw new Error("UPDATE_LOCK_SCHEMA_SOURCE_MISMATCH");
}

function signReleaseManifest(bytes, path, expectedKeySHA256) {
  let pem;
  try {
    pem = readBoundedFile(path, 4096, true);
    const key = createPrivateKey(pem);
    const publicKey = createPublicKey(key);
    const fingerprint = createHash("sha256").update(publicKey.export({ type: "spki", format: "der" })).digest("hex");
    if (key.asymmetricKeyType !== "ed25519" || fingerprint !== expectedKeySHA256)
      throw new Error("UPDATE_SIGNER_REJECTED");
    return {
      signature: sign(null, bytes, key),
      publicKeyPEM: Buffer.from(publicKey.export({ type: "spki", format: "pem" })),
    };
  } catch {
    throw new Error("UPDATE_SIGNER_REJECTED");
  } finally {
    pem?.fill(0);
  }
}

function privateOutputParent(path) {
  const parent = resolve(path);
  const parentStat = lstatSync(parent);
  if (!parentStat.isDirectory() || parentStat.uid !== process.getuid() ||
      (parentStat.mode & 0o777) !== 0o700) throw new Error("UPDATE_OUTPUT_PARENT_REJECTED");
  return realpathSync(parent);
}

function hash(bytes) {
  return createHash("sha256").update(bytes).digest("hex");
}

function writeVerifiedFile(path, bytes, limit) {
  writeFileSync(path, bytes, { flag: "wx", mode: 0o600, flush: true });
  const readback = readBoundedFile(path, limit, true);
  if (!readback.equals(bytes)) throw new Error("UPDATE_OUTPUT_READBACK_MISMATCH");
  return readback;
}

function writeReleaseAssets(directory, files) {
  const readback = {};
  for (const [key, { name, limit }] of Object.entries(updateAssets)) {
    readback[key] = writeVerifiedFile(join(directory, name), files[key], limit);
  }
  return readback;
}

function syncDirectory(directory) {
  const descriptor = openSync(directory, constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW);
  try {
    fsyncSync(descriptor);
  } finally {
    closeSync(descriptor);
  }
}

function prepareRelease(values) {
  const tag = values.tag;
  if (!isUpdateTag(tag)) throw new Error("UPDATE_RELEASE_TAG_REJECTED");
  const parent = privateOutputParent(values["output-parent"]);
  const ref = ["show-ref", "--verify", "--hash", "--", "refs/tags/" + tag];
  const tagObject = readLocalRevision(ref);
  const sourceSHA = readLocalRevision(["rev-parse", "--verify", "--end-of-options", tagObject + "^{commit}"]);

  const releaseLock = readBoundedFile(values["release-lock"], updateLockLimit);
  const releaseLockSHA256 = createHash("sha256").update(releaseLock).digest("hex");
  if (releaseLockSHA256 !== values["release-lock-sha256"]) throw new Error("UPDATE_LOCK_DIGEST_MISMATCH");
  const lockText = new TextDecoder("utf-8", { fatal: true }).decode(releaseLock);
  const lock = JSON.parse(lockText);
  // Формат штатного build-release допускает отступы. Сверка после удаления
  // пробелов вне строк сохраняет исходные байты lock и выявляет повтор ключа.
  const compact = lockText.replace(/"(?:[^"\\]|\\.)*"|[ \t\r\n]+/gu, (part) => part.startsWith('"') ? part : "");
  if (compact !== JSON.stringify(lock)) throw new Error("UPDATE_RELEASE_LOCK_REJECTED");
  if (lock?.source_sha !== sourceSHA) throw new Error("UPDATE_TAG_SOURCE_MISMATCH");
  const manifest = {
    schema: updateManifestSchema, repository: checkedRepository(values.repository ?? updateRepository), tag, sourceSHA,
    profile: lock.profile, schemaHeads: lock.schema_heads, releaseLockSHA256,
  };
  requireReleaseTarget(manifest);
  assertUpdateInstallation(manifest);
  validateReleaseLock(releaseLock, manifest);
  validateSourceSchemaHeads(manifest);
  if (readLocalRevision(ref) !== tagObject) throw new Error("UPDATE_TAG_CHANGED");

  const bytes = Buffer.from(JSON.stringify(manifest) + "\n");
  const expectedKeySHA256 = values["signer-sha256"];
  const { signature, publicKeyPEM } = signReleaseManifest(bytes, values["private-key"], expectedKeySHA256);
  const files = { bytes, signature, releaseLock };

  const directory = mkdtempSync(join(parent, "kodex-update-"));
  try {
    const readback = writeReleaseAssets(directory, files);
    verifyUpdateManifest({
      ...readback, publicKeyPEM, expectedKeySHA256, observedTag: tag, observedSourceSHA: sourceSHA, expectedRepository: manifest.repository,
    });
    if (readLocalRevision(ref) !== tagObject) throw new Error("UPDATE_TAG_CHANGED");
    return { status: "RELEASE_ASSETS_PREPARED", directory, tag, sourceSHA, releaseLockSHA256 };
  } catch (error) {
    rmSync(directory, { force: true, recursive: true });
    throw error;
  }
}

async function checkPublishedRelease(values, installation) {
  const source = await discover(values.channel, values.tag, values.profile);
  if (source.status === "NO_RELEASE_TAGS") return source;
  const { outcome } = await readVerifiedPublishedRelease(values, installation, source);
  return outcome;
}

// Свежая установка получает подписанные pins без вымышленного снимка прежней установки.
async function acquireRelease(values) {
  const parent = privateOutputParent(values["output-parent"]);
  const source = await discover(values.profile?.channel ?? "rc", values.tag, values.profile);
  const files = await readExactReleaseAssets(values, source);
  const manifest = verifyRelease(values, source, files);
  const directory = mkdtempSync(join(parent, "kodex-release-"));
  try {
    verifyRelease(values, source, writeReleaseAssets(directory, files));
    syncDirectory(directory);
    syncDirectory(parent);
    return { status: "RELEASE_ACQUIRED", directory, ...manifest };
  } catch (error) {
    rmSync(directory, { force: true, recursive: true });
    throw error;
  }
}

async function readExactReleaseAssets(values, source) {
  const files = values.bundle === undefined
    ? await readPublishedUpdate(source.tag, { profile: values.profile })
    : readVerifiedReleaseAssets(privateOutputParent(values.bundle));
  // Повторное чтение обнаруживает изменение тега или новый релиз во время загрузки.
  const current = await discover(values.channel ?? values.profile?.channel ?? "rc", values.tag, values.profile);
  if (current.tag !== source.tag || current.sourceSHA !== source.sourceSHA || current.objectSHA !== source.objectSHA) throw new Error("UPDATE_TAG_CHANGED");
  return files;
}

async function readVerifiedPublishedRelease(values, installation, source) {
  const files = await readExactReleaseAssets(values, source);
  return { files, outcome: check(values, source, files, installation) };
}

// Официальный источник задан платформой. Системные и пользовательские git-настройки,
// redirects и интерактивный ввод исключены из проверки публичного репозитория.
async function discover(channel, selectedTag, profile) {
  latestUpdateTag([], channel);
  if (selectedTag !== undefined && (!isUpdateTag(selectedTag) ||
      (channel === "stable" && updateTagKind(selectedTag) !== "stable"))) throw new Error("UPDATE_RELEASE_TAG_REJECTED");
  if (profile) return discoverOrganizationTag(profile, selectedTag);
  const selectedRef = selectedTag === undefined ? [] : ["refs/tags/" + selectedTag, "refs/tags/" + selectedTag + "^{}"];
  const directory = mkdtempSync(join(tmpdir(), "kodex-update-tags-"));
  try {
    const result = spawnSync("git", [
      "-c", "http.sslVerify=true", "-c", "http.followRedirects=false",
      "-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
      "ls-remote", "--tags", "https://github.com/" + updateRepository + ".git", ...selectedRef,
    ], {
      cwd: directory,
      env: {
        PATH: process.env.PATH ?? "/usr/bin:/bin",
        LC_ALL: "C",
        GIT_CONFIG_GLOBAL: "/dev/null",
        GIT_CONFIG_NOSYSTEM: "1",
        GIT_TERMINAL_PROMPT: "0",
      },
      encoding: "utf8",
      maxBuffer: 1024 * 1024,
      timeout: 10000,
    });
    if (result.status !== 0) throw new Error("UPDATE_GIT_READ_FAILED");
    const observed = readUpdateTagSnapshot(result.stdout, channel, selectedTag);
    if (!observed && selectedTag !== undefined) throw new Error("UPDATE_SELECTED_TAG_NOT_FOUND");
    return observed ? { status: "TAG_DISCOVERED", ...observed } : { status: "NO_RELEASE_TAGS" };
  } finally {
    rmSync(directory, { force: true, recursive: true });
  }
}

const scheduledOptions = ["channel", "installed", "state-dir"];
const installationChanged = "UPDATE_INSTALLATION_CHANGED";
const sameSchemaCandidate = "SAME_SCHEMA_CANDIDATE";

function selectedCandidate(values, outcome) {
  const candidate = outcome.candidate;
  if (outcome.status !== sameSchemaCandidate || !candidate ||
      candidate.tag !== values["candidate-tag"] ||
      candidate.sourceSHA !== values["candidate-source-sha"] ||
      candidate.releaseLockSHA256 !== values["candidate-lock-sha256"])
    throw new Error("UPDATE_CANDIDATE_SELECTION_REJECTED");
  return candidate;
}

function checkContext(values, installation) {
  const context = updateCheckContext(
    values.channel, values["signer-sha256"], installation.bytes, installation.snapshot, values.tag,
  );
  if (values.profile) {
    values.profile.assertCurrent();
    context.sourceProfileSHA256 = values.profile.profileSHA256;
  }
  return context;
}

async function runRecordedCheck(values) {
  const targetFile = process.env.KODEX_UPDATE_STATUS_TARGET;
  if (targetFile && values.profile) throw new Error("UPDATE_SOURCE_PROJECTION_REJECTED");
  const target = targetFile
    ? updateStatusTarget(JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(
      readBoundedFile(targetFile, updateManifestLimit, true),
    )))
    : undefined;
  const installation = readInstallation(values.installed);
  const context = checkContext(values, installation);
  const report = await recordUpdateCheck(
    values["state-dir"],
    context,
    async () => {
      const outcome = await checkPublishedRelease(values, installation.snapshot);
      if (!readInstallation(values.installed).bytes.equals(installation.bytes))
        throw new Error(installationChanged);
      return outcome;
    },
  );
  if (target) {
    const projection = report.errorCode === installationChanged ? { ...report, currentTag: null } : report;
    publishUpdateStatus(projection, target);
  }
  if (report.status === "CHECK_FAILED") process.exitCode = 1;
  return report;
}

function readRecordedCheck(values) {
  return readUpdateCheck(
    values["state-dir"], checkContext(values, readInstallation(values.installed)),
  );
}

// Закрепляет проверенные байты кандидата и исходный снимок установки для оператора.
async function stageRelease(values) {
  const parent = privateOutputParent(values["output-parent"]);
  const installation = readInstallation(values.installed);
  const context = checkContext(values, installation);
  const readSelection = () => {
    const report = readUpdateCheck(values["state-dir"], context);
    selectedCandidate(values, report);
    return report;
  };
  const candidate = readSelection().candidate;
  const source = await discover(context.channel, context.selectedTag, values.profile);
  if (source.tag !== candidate.tag || source.sourceSHA !== candidate.sourceSHA)
    throw new Error("UPDATE_TAG_CHANGED");
  const { files, outcome } = await readVerifiedPublishedRelease(values, installation.snapshot, source);
  selectedCandidate(values, outcome);

  const directory = mkdtempSync(join(parent, "kodex-update-staged-"));
  try {
    const readback = writeReleaseAssets(directory, files);
    selectedCandidate(values, check(values, source, readback, installation.snapshot));
    if (!readInstallation(values.installed).bytes.equals(installation.bytes))
      throw new Error(installationChanged);
    values.profile?.assertCurrent();
    const { checkedAt } = readSelection();
    const receipt = {
      schema: "kodex.update-stage/v1",
      checkedAt,
      ...context,
      candidate,
      manifestSHA256: hash(readback.bytes),
      signatureSHA256: hash(readback.signature),
    };
    const receiptBytes = Buffer.from(JSON.stringify(receipt) + "\n");
    const temporary = join(directory, ".stage-receipt.tmp");
    const receiptPath = join(directory, "stage-receipt.json");
    writeVerifiedFile(temporary, receiptBytes, updateManifestLimit);
    syncDirectory(directory);
    renameSync(temporary, receiptPath);
    syncDirectory(directory);
    syncDirectory(parent);
    if (!readBoundedFile(receiptPath, updateManifestLimit, true).equals(receiptBytes))
      throw new Error("UPDATE_OUTPUT_READBACK_MISMATCH");
    return { status: "UPDATE_CANDIDATE_STAGED", directory, receipt: receiptPath, receiptSHA256: hash(receiptBytes), ...candidate };
  } catch (error) {
    rmSync(directory, { force: true, recursive: true });
    throw error;
  }
}

// Читает три исходных файла из закреплённого каталога оператора.
function readVerifiedReleaseAssets(directory) {
  return Object.fromEntries(Object.entries(updateAssets).map(([key, { name, limit }]) =>
    [key, readBoundedFile(join(directory, name), limit, true)]));
}

// Повторно проверяет сохранённый выбор без сети и передаёт рендереру байты
// подписанного lock. Квитанция и её digest не выдают прав на применение.
function verifyStagedRelease(values) {
  const directory = privateOutputParent(values.directory);
  const receiptBytes = readBoundedFile(join(directory, "stage-receipt.json"), updateManifestLimit, true);
  if (hash(receiptBytes) !== values["stage-sha256"])
    throw new Error("UPDATE_STAGE_RECEIPT_MISMATCH");
  const receipt = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(receiptBytes));
  const installation = readInstallation(values.installed);
  const context = checkContext(values, installation);
  const source = { tag: values["candidate-tag"], sourceSHA: values["candidate-source-sha"] };
  if (context.selectedTag === undefined ? latestUpdateTag([source.tag], context.channel) !== source.tag :
      source.tag !== context.selectedTag)
    throw new Error("UPDATE_CANDIDATE_SELECTION_REJECTED");
  const files = readVerifiedReleaseAssets(directory);
  const candidate = selectedCandidate(values, check(values, source, files, installation.snapshot));
  const checkedAt = receipt?.checkedAt;
  const checkedTime = typeof checkedAt === "string" ? Date.parse(checkedAt) : NaN;
  if (!Number.isFinite(checkedTime) || checkedTime > Date.now() ||
      new Date(checkedTime).toISOString() !== checkedAt ||
      !receiptBytes.equals(Buffer.from(JSON.stringify(receipt) + "\n")) ||
      !isDeepStrictEqual(receipt, {
        schema: "kodex.update-stage/v1",
        checkedAt,
        ...context,
        candidate: { ...source, releaseLockSHA256: candidate.releaseLockSHA256 },
        manifestSHA256: hash(files.bytes),
        signatureSHA256: hash(files.signature),
      }))
    throw new Error("UPDATE_STAGE_RECEIPT_MISMATCH");

  const output = resolve(values["output-lock"]);
  const lockPath = join(privateOutputParent(dirname(output)), basename(output));
  if (!readInstallation(values.installed).bytes.equals(installation.bytes))
    throw new Error(installationChanged);
  values.profile?.assertCurrent();
  writeVerifiedFile(lockPath, files.releaseLock, updateLockLimit);
  syncDirectory(dirname(lockPath));
  return { status: "UPDATE_STAGE_VERIFIED", lock: lockPath, ...candidate };
}

function main([command, ...args]) {
  if (command === "acquire" || command === "review") {
    return acquireRelease(verificationOptions(["tag", "output-parent"], args, ["bundle", "source-profile-sha256"]));
  }
  if (command === "prepare") {
    return prepareRelease(options(["tag", "release-lock", "release-lock-sha256", "private-key", "signer-sha256", "output-parent"], args, ["repository"]));
  }
  if (command === "record")
    return runRecordedCheck(verificationOptions(scheduledOptions, args, ["tag", "bundle"]));
  if (command === "stage") {
    return stageRelease(verificationOptions([
      ...scheduledOptions, "output-parent",
      "candidate-tag", "candidate-source-sha", "candidate-lock-sha256",
    ], args, ["tag", "bundle"]));
  }
  if (command === "verify-stage") {
    return verifyStagedRelease(verificationOptions([
      "channel", "installed", "directory", "stage-sha256", "output-lock",
      "candidate-tag", "candidate-source-sha", "candidate-lock-sha256",
    ], args, ["tag"]));
  }
  if (command === "status") {
    const values = options(scheduledOptions, args, ["tag", "signer-sha256", "source-profile"]);
    const profile = readSourceProfile(values, readBoundedFile);
    if (profile) return readRecordedCheck({ ...values, profile, "signer-sha256": profile.signerSHA256 });
    return readRecordedCheck({ "signer-sha256": publisherKeySHA256, ...values });
  }
  if (command === "discover") {
    const values = options(["channel"], args, ["tag", "source-profile"]);
    return discover(values.channel, values.tag, readSourceProfile(values, readBoundedFile));
  }
  if (command === "poll") return checkPublishedRelease(verificationOptions(["channel", "installed"], args, ["tag", "bundle"]));
  if (command === "select") {
    const values = options(["tags", "channel"], args);
    const tags = JSON.parse(readBoundedFile(values.tags, 1024 * 1024).toString("utf8"));
    return { tag: latestUpdateTag(tags, values.channel) ?? null };
  }
  if (command === "verify") {
    return checkLocalFiles(verificationOptions(["manifest", "signature", "tag", "source-sha", "release-lock", "installed"], args, ["directory", "source-profile-sha256"]));
  }
  throw new Error("UPDATE_COMMAND_REJECTED");
}

try {
  console.log(JSON.stringify(await main(process.argv.slice(2))));
} catch (error) {
  console.error(updateDiagnosticCode(error));
  process.exitCode = 1;
}
