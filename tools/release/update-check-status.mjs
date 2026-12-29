import { spawnSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import {
  closeSync,
  constants,
  fstatSync,
  fsyncSync,
  lstatSync,
  openSync,
  readSync,
  realpathSync,
  renameSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { join } from "node:path";
import { isUpdateTag, latestUpdateTag, updateTagKind } from "./update-manifest.mjs";

const statusSchema = "kodex.update-check-status/v1";
const statusFile = "update-check-status.json";
const statusLimit = 8192;
const maximumStatusAgeMs = 2 * 60 * 60 * 1000;
const digestPattern = /^(?!0{64}$)[a-f0-9]{64}$/u;
const sourcePattern = /^(?!0{40}$)[a-f0-9]{40}$/u;
const diagnosticPattern = /^UPDATE_[A-Z0-9_]{1,80}$/u;
const candidateStatuses = new Set([
  "INSTALLED_VERSION_UNKNOWN",
  "NO_NEWER_RELEASE",
  "PROFILE_MISMATCH",
  "SCHEMA_CHANGE_REQUIRES_PLAN",
  "SAME_SCHEMA_CANDIDATE",
]);

function matchesExactly(value, pattern) {
  return typeof value === "string" && value.trim() === value && pattern.test(value);
}

export function updateDiagnosticCode(error) {
  const message = error instanceof Error ? error.message : "";
  return matchesExactly(message, diagnosticPattern) ? message : "UPDATE_INPUT_REJECTED";
}

export function updateCheckContext(channel, signerSHA256, installationBytes, installation, selectedTag) {
  latestUpdateTag([], channel);
  if (selectedTag !== undefined && !validTag(selectedTag, channel))
    throw new Error("UPDATE_RELEASE_TAG_REJECTED");
  if (!matchesExactly(signerSHA256, digestPattern) || !Buffer.isBuffer(installationBytes))
    throw new Error("UPDATE_CHECK_IDENTITY_REJECTED");
  return {
    channel,
    signerSHA256,
    installationSHA256: createHash("sha256").update(installationBytes).digest("hex"),
    currentTag: isUpdateTag(installation?.tag) ? installation.tag : null,
    ...(selectedTag === undefined ? {} : { selectedTag }),
  };
}

function privateDirectory(path) {
  try {
    const directory = lstatSync(path);
    if (!directory.isDirectory() || directory.uid !== process.getuid() ||
        (directory.mode & 0o777) !== 0o700)
      throw new Error("UPDATE_CHECK_DIRECTORY_REJECTED");
    return realpathSync(path);
  } catch {
    throw new Error("UPDATE_CHECK_DIRECTORY_REJECTED");
  }
}

function exactKeys(value, keys) {
  return value !== null && typeof value === "object" && !Array.isArray(value) &&
    Object.keys(value).length === keys.length && keys.every((key) => Object.hasOwn(value, key));
}

function validTag(value, channel = "rc") {
  return isUpdateTag(value) && (channel !== "stable" || updateTagKind(value) === "stable");
}

function candidateSummary(candidate) {
  return {
    tag: candidate.tag,
    sourceSHA: candidate.sourceSHA,
    releaseLockSHA256: candidate.releaseLockSHA256,
  };
}

function validReport(report) {
  const selection = report?.selectedTag;
  const optionalFields = selection === undefined ? [] : ["selectedTag"];
  if (report?.sourceProfileSHA256 !== undefined) {
    if (!matchesExactly(report.sourceProfileSHA256, digestPattern)) return false;
    optionalFields.push("sourceProfileSHA256");
  }
  if (
    !exactKeys(report, ["schema", "checkedAt", "status", "channel", "signerSHA256", "installationSHA256", "currentTag", "candidate", "errorCode", ...optionalFields]) ||
    report.schema !== statusSchema ||
    typeof report.checkedAt !== "string" ||
    !Number.isFinite(Date.parse(report.checkedAt)) ||
    new Date(report.checkedAt).toISOString() !== report.checkedAt ||
    (report.channel !== "stable" && report.channel !== "rc") ||
    !matchesExactly(report.signerSHA256, digestPattern) ||
    !matchesExactly(report.installationSHA256, digestPattern) ||
    (report.currentTag !== null && !isUpdateTag(report.currentTag)) ||
    (selection !== undefined && !validTag(selection, report.channel))
  ) return false;
  if (report.status === "CHECK_FAILED") {
    return report.candidate === null && matchesExactly(report.errorCode, diagnosticPattern);
  }
  if (report.errorCode !== null) return false;
  if (report.status === "NO_RELEASE_TAGS") return report.candidate === null;
  return candidateStatuses.has(report.status) &&
    exactKeys(report.candidate, ["tag", "sourceSHA", "releaseLockSHA256"]) &&
    validTag(report.candidate.tag, report.channel) &&
    (selection === undefined ? latestUpdateTag([report.candidate.tag], report.channel) === report.candidate.tag :
      selection === report.candidate.tag) &&
    matchesExactly(report.candidate.sourceSHA, sourcePattern) &&
    matchesExactly(report.candidate.releaseLockSHA256, digestPattern);
}

function assertOwnedStatusFile(stat) {
  if (!stat.isFile() || stat.uid !== process.getuid() ||
      (stat.mode & 0o777) !== 0o600 || stat.nlink !== 1)
    throw new Error("UPDATE_CHECK_STATUS_REJECTED");
}

function lockCheck(directory) {
  const descriptor = openSync(join(directory, ".update-check.lock"),
    constants.O_RDWR | constants.O_CREAT | constants.O_NOFOLLOW | constants.O_NONBLOCK, 0o600);
  try {
    assertOwnedStatusFile(fstatSync(descriptor));
    // Потомок ставит flock на тот же open file description, который остаётся у процесса проверки.
    const result = spawnSync("flock", ["--exclusive", "--nonblock", "--conflict-exit-code", "73", "3"], {
      stdio: ["ignore", "ignore", "ignore", descriptor],
      timeout: 1000,
    });
    if (result.status === 73) throw new Error("UPDATE_CHECK_ALREADY_RUNNING");
    if (result.status !== 0) throw new Error("UPDATE_CHECK_LOCK_FAILED");
    return descriptor;
  } catch (error) {
    closeSync(descriptor);
    throw error;
  }
}

function publishReport(directory, report) {
  const target = join(directory, statusFile);
  const existing = lstatSync(target, { throwIfNoEntry: false });
  if (existing) assertOwnedStatusFile(existing);
  const temporary = join(directory, ".update-check-" + randomUUID());
  const file = openSync(temporary, "wx", 0o600);
  let renamed = false;
  try {
    try {
      writeFileSync(file, JSON.stringify(report) + "\n");
      fsyncSync(file);
    } finally {
      closeSync(file);
    }
    renameSync(temporary, target);
    renamed = true;
    const directoryFile = openSync(directory, constants.O_RDONLY | constants.O_DIRECTORY);
    try {
      fsyncSync(directoryFile);
    } finally {
      closeSync(directoryFile);
    }
  } finally {
    if (!renamed) unlinkSync(temporary);
  }
}

function readReport(directory) {
  let file;
  try {
    file = openSync(join(directory, statusFile),
      constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
  } catch (error) {
    if (error?.code === "ENOENT") return undefined;
    throw new Error("UPDATE_CHECK_STATUS_REJECTED");
  }
  try {
    const stat = fstatSync(file);
    assertOwnedStatusFile(stat);
    if (stat.size > statusLimit) throw new Error("UPDATE_CHECK_STATUS_REJECTED");

    const bytes = Buffer.alloc(statusLimit + 1);
    let used = 0;
    while (used < bytes.length) {
      const count = readSync(file, bytes, used, bytes.length - used, null);
      if (count === 0) break;
      used += count;
    }
    if (used > statusLimit) throw new Error("UPDATE_CHECK_STATUS_REJECTED");
    const report = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes.subarray(0, used)));
    if (!validReport(report)) throw new Error("UPDATE_CHECK_STATUS_REJECTED");
    return report;
  } catch {
    throw new Error("UPDATE_CHECK_STATUS_REJECTED");
  } finally {
    closeSync(file);
  }
}

// Результат переживает остановку процесса. Ошибка проверки заменяет прежнюю
// индикацию кандидата, сохраняя только безопасный диагностический код.
export async function recordUpdateCheck(path, context, check, now = Date.now) {
  const directory = privateDirectory(path);
  const descriptor = lockCheck(directory);
  try {
    let report;
    try {
      const outcome = await check();
      report = {
        schema: statusSchema,
        checkedAt: new Date(now()).toISOString(),
        ...context,
        status: outcome.status,
        candidate: outcome.candidate ? candidateSummary(outcome.candidate) : null,
        errorCode: null,
      };
      if (!validReport(report)) throw new Error("UPDATE_CHECK_STATUS_REJECTED");
    } catch (error) {
      report = {
        schema: statusSchema,
        checkedAt: new Date(now()).toISOString(),
        ...context,
        status: "CHECK_FAILED",
        candidate: null,
        errorCode: updateDiagnosticCode(error),
      };
    }
    if (!validReport(report)) throw new Error("UPDATE_CHECK_STATUS_REJECTED");
    publishReport(directory, report);
    return report;
  } finally {
    closeSync(descriptor);
  }
}

// Ответ относится к текущему каналу, ключу и байтам установочного снимка.
export function readUpdateCheck(path, context, now = Date.now) {
  const report = readReport(privateDirectory(path));
  if (!report) return { status: "NOT_CHECKED" };
  const lastCheckedAt = report.checkedAt;
  if (report.channel !== context.channel || report.signerSHA256 !== context.signerSHA256 ||
      report.installationSHA256 !== context.installationSHA256 || report.currentTag !== context.currentTag ||
      report.selectedTag !== context.selectedTag || report.sourceProfileSHA256 !== context.sourceProfileSHA256)
    return { status: "CONFIGURATION_CHANGED", lastCheckedAt };
  const age = now() - Date.parse(lastCheckedAt);
  if (age < 0 || age > maximumStatusAgeMs) return { status: "STALE_CHECK", lastCheckedAt };
  return report;
}
