#!/usr/bin/env node

import { spawnSync } from "node:child_process";
import { closeSync, constants, fstatSync, mkdtempSync, openSync, readSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import {
  assertUpdateInstallation, assessUpdate, latestUpdateTag, readUpdateTagSnapshot, updateLockLimit, updateManifestLimit,
  updateRepository, verifyUpdateManifest,
} from "./update-manifest.mjs";

import { readPublishedUpdate } from "./update-release-source.mjs";
import { publishUpdateStatus, updateStatusTarget } from "./update-status-projection.mjs";
import {
  readUpdateCheck,
  recordUpdateCheck,
  updateCheckContext,
  updateDiagnosticCode,
} from "./update-check-status.mjs";

const validator = fileURLToPath(new URL("./validate-release-lock.sh", import.meta.url));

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

function options(names, args) {
  const { values, tokens } = parseArgs({
    args,
    tokens: true,
    options: Object.fromEntries(names.map((name) => [name, { type: "string" }])),
  });
  if (Object.keys(values).length !== names.length || tokens.length !== names.length) throw new Error("UPDATE_INPUT_REQUIRED");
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

function check(values, source, files, installation) {
  const { releaseLock } = files;
  const manifest = verifyUpdateManifest({
    ...files,
    publicKeyPEM: readBoundedFile(values["public-key"], 4096),
    expectedKeySHA256: values["signer-sha256"],
    observedTag: source.tag,
    observedSourceSHA: source.sourceSHA,
  });
  const installed = installation ?? readInstallation(values.installed).snapshot;
  validateReleaseLock(releaseLock, manifest);
  const status = assessUpdate(manifest, installed);
  const currentTag = status === "INSTALLED_VERSION_UNKNOWN" ? null : installed.tag;
  return { status, currentTag, candidate: manifest };
}

function checkLocalFiles(values) {
  return check(values, { tag: values.tag, sourceSHA: values["source-sha"] }, {
    bytes: readBoundedFile(values.manifest, updateManifestLimit),
    signature: readBoundedFile(values.signature, 64),
    releaseLock: readBoundedFile(values["release-lock"], updateLockLimit),
  });
}

async function checkPublishedRelease(values, installation) {
  const source = discover(values.channel);
  if (source.status === "NO_RELEASE_TAGS") return source;
  const files = await readPublishedUpdate(source.tag);
  // Повторное чтение обнаруживает изменение тега или новый релиз во время загрузки.
  const current = discover(values.channel);
  if (current.tag !== source.tag || current.sourceSHA !== source.sourceSHA) throw new Error("UPDATE_TAG_CHANGED");
  return check(values, source, files, installation);
}

// Источник определён платформой. Системные и пользовательские git-настройки,
// redirects и интерактивный ввод исключены из проверки публичного репозитория.
function discover(channel) {
  latestUpdateTag([], channel);
  const directory = mkdtempSync(join(tmpdir(), "kodex-update-tags-"));
  try {
    const result = spawnSync("git", [
      "-c", "http.sslVerify=true", "-c", "http.followRedirects=false",
      "-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
      "ls-remote", "--tags", "https://github.com/" + updateRepository + ".git",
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
    const observed = readUpdateTagSnapshot(result.stdout, channel);
    return observed ? { status: "TAG_DISCOVERED", ...observed } : { status: "NO_RELEASE_TAGS" };
  } finally {
    rmSync(directory, { force: true, recursive: true });
  }
}

const scheduledOptions = ["channel", "signer-sha256", "installed", "state-dir"];
const installationChanged = "UPDATE_INSTALLATION_CHANGED";

function checkContext(values, installation) {
  return updateCheckContext(
    values.channel, values["signer-sha256"], installation.bytes, installation.snapshot,
  );
}

async function runRecordedCheck(values) {
  const targetFile = process.env.KODEX_UPDATE_STATUS_TARGET;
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

function main([command, ...args]) {
  if (command === "record")
    return runRecordedCheck(options([...scheduledOptions, "public-key"], args));
  if (command === "status") return readRecordedCheck(options(scheduledOptions, args));
  if (command === "discover") return discover(options(["channel"], args).channel);
  if (command === "poll") return checkPublishedRelease(options(["channel", "public-key", "signer-sha256", "installed"], args));
  if (command === "select") {
    const values = options(["tags", "channel"], args);
    const tags = JSON.parse(readBoundedFile(values.tags, 1024 * 1024).toString("utf8"));
    return { tag: latestUpdateTag(tags, values.channel) ?? null };
  }
  if (command === "verify") {
    return checkLocalFiles(options(["manifest", "signature", "public-key", "signer-sha256", "tag", "source-sha", "release-lock", "installed"], args));
  }
  throw new Error("UPDATE_COMMAND_REJECTED");
}

try {
  console.log(JSON.stringify(await main(process.argv.slice(2))));
} catch (error) {
  console.error(updateDiagnosticCode(error));
  process.exitCode = 1;
}
