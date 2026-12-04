import { strict as assert } from "node:assert";
import { spawnSync } from "node:child_process";
import { createHash, generateKeyPairSync } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import { readUpdateCheck, recordUpdateCheck, updateCheckContext } from "./update-check-status.mjs";

const checkedAt = "2026-12-03T10:00:00.000Z";
const clock = () => Date.parse(checkedAt);
const installation = {
  tag: "v1.2.0",
  profile: "web-only",
  schemaHeads: { "control-plane": 11, "internal-rpc-authority": 12, "email-bridge": 13 },
};
const signer = "a".repeat(64);
const context = updateCheckContext("stable", signer, Buffer.from(JSON.stringify(installation)), installation);
const newer = {
  status: "SAME_SCHEMA_CANDIDATE",
  candidate: { tag: "v1.3.0", sourceSHA: "b".repeat(40), releaseLockSHA256: "c".repeat(64) },
};

function stateDirectory(testContext) {
  const directory = mkdtempSync(join(tmpdir(), "kodex-update-check-test-"));
  testContext.after(() => rmSync(directory, { recursive: true, force: true }));
  return directory;
}

test("фиксирует результат проверки и читает его после завершения проверки", async (t) => {
  const directory = stateDirectory(t);
  assert.deepEqual(readUpdateCheck(directory, context, clock), { status: "NOT_CHECKED" });
  const result = await recordUpdateCheck(directory, context, async () => newer, clock);
  assert.equal(result.checkedAt, checkedAt);
  assert.equal(result.currentTag, installation.tag);
  assert.equal(result.status, "SAME_SCHEMA_CANDIDATE");
  assert.deepEqual(result.candidate, newer.candidate);
  assert.deepEqual(readUpdateCheck(directory, context, clock), result);
  const stateFile = join(directory, "update-check-status.json");
  assert.equal(statSync(stateFile).mode & 0o777, 0o600);
  assert.deepEqual(JSON.parse(readFileSync(stateFile, "utf8")), result);
});

test("скрывает кандидата при смене канала, ключа, байтов установки или при устаревании", async (t) => {
  const directory = stateDirectory(t);
  await recordUpdateCheck(directory, context, async () => newer, clock);
  const changed = { status: "CONFIGURATION_CHANGED", lastCheckedAt: checkedAt };
  for (const different of [
    { ...context, channel: "rc" },
    { ...context, signerSHA256: "b".repeat(64) },
    updateCheckContext("stable", signer, Buffer.from(JSON.stringify(installation) + "\n"), installation),
  ]) {
    assert.deepEqual(readUpdateCheck(directory, different, clock), changed);
  }
  for (const invalidClock of [() => clock() + 7200001, () => clock() - 1]) {
    assert.deepEqual(readUpdateCheck(directory, context, invalidClock), {
      status: "STALE_CHECK",
      lastCheckedAt: checkedAt,
    });
  }
});

test("ошибка проверки снимает индикацию кандидата и сохраняет безопасный код", async (t) => {
  const directory = stateDirectory(t);
  await recordUpdateCheck(directory, context, async () => newer, clock);
  const report = await recordUpdateCheck(directory, context, async () => {
    throw new Error("transport details are not part of an update status");
  }, clock);
  assert.equal(report.status, "CHECK_FAILED");
  assert.equal(report.candidate, null);
  assert.equal(report.errorCode, "UPDATE_INPUT_REJECTED");
  assert.deepEqual(readUpdateCheck(directory, context, clock), report);
});

test("параллельная проверка не запускает второе чтение и не повреждает статус", async (t) => {
  const directory = stateDirectory(t);
  const pending = Promise.withResolvers();
  const first = recordUpdateCheck(directory, context, () => pending.promise, clock);
  try {
    await assert.rejects(recordUpdateCheck(directory, context, () => {
      assert.fail("конкурирующая проверка не должна обращаться к источнику");
    }, clock), /UPDATE_CHECK_ALREADY_RUNNING/);
    assert.deepEqual(readUpdateCheck(directory, context, clock), { status: "NOT_CHECKED" });
  } finally {
    pending.resolve(newer);
    await first;
  }
  assert.equal(readUpdateCheck(directory, context, clock).status, "SAME_SCHEMA_CANDIDATE");
  await recordUpdateCheck(directory, context, async () => ({ status: "NO_RELEASE_TAGS" }), clock);
  assert.equal(readUpdateCheck(directory, context, clock).status, "NO_RELEASE_TAGS");
});

test("закрывает чтение и замену для ссылки вместо файла статуса", async (t) => {
  const directory = stateDirectory(t);
  const unrelated = join(directory, "different.json");
  writeFileSync(unrelated, "outside the status record", { mode: 0o600 });
  const stateFile = join(directory, "update-check-status.json");
  symlinkSync(unrelated, stateFile);
  assert.throws(() => readUpdateCheck(directory, context, clock), /UPDATE_CHECK_STATUS_REJECTED/);
  await assert.rejects(recordUpdateCheck(directory, context, async () => newer, clock), /UPDATE_CHECK_STATUS_REJECTED/);
  assert.equal(readFileSync(unrelated, "utf8"), "outside the status record");
});

test("периодическая команда сохраняет и возвращает состояние в новом процессе", (t) => {
  const directory = stateDirectory(t);
  const installedPath = join(directory, "installation-release.json");
  const keyPath = join(directory, "release-key.pem");
  const git = join(directory, "git");
  const { publicKey } = generateKeyPairSync("ed25519");
  const keyDigest = createHash("sha256").update(publicKey.export({ type: "spki", format: "der" })).digest("hex");
  writeFileSync(installedPath, JSON.stringify(installation), { mode: 0o600 });
  writeFileSync(keyPath, publicKey.export({ type: "spki", format: "pem" }), { mode: 0o600 });
  writeFileSync(git, "#!/bin/sh\nexit 0\n", { mode: 0o700 });
  const script = fileURLToPath(new URL("./check-update.mjs", import.meta.url));
  const args = ["--channel", "stable", "--installed", installedPath, "--signer-sha256", keyDigest, "--state-dir", directory];
  const run = (command, extra = []) => spawnSync(process.execPath, [script, command, ...args, ...extra], {
    encoding: "utf8",
    env: { ...process.env, PATH: directory + ":" + process.env.PATH, KODEX_UPDATE_STATUS_TARGET: "" },
  });
  const recorded = run("record", ["--public-key", keyPath]);
  assert.equal(recorded.status, 0, recorded.stderr);
  assert.equal(JSON.parse(recorded.stdout).status, "NO_RELEASE_TAGS");
  assert.equal(run("status").stdout, recorded.stdout);

  writeFileSync(git, "#!/bin/sh\nexit 12\n");
  const failed = run("record", ["--public-key", keyPath]);
  assert.equal(failed.status, 1, failed.stderr);
  assert.equal(JSON.parse(failed.stdout).errorCode, "UPDATE_GIT_READ_FAILED");
  assert.equal(run("status").stdout, failed.stdout);

  writeFileSync(git, `#!${process.execPath}\nrequire("node:fs").appendFileSync(${JSON.stringify(installedPath)}, "\\n");\n`);
  const changed = run("record", ["--public-key", keyPath]);
  assert.equal(changed.status, 1, changed.stderr);
  assert.equal(JSON.parse(changed.stdout).errorCode, "UPDATE_INSTALLATION_CHANGED");
  assert.equal(JSON.parse(run("status").stdout).status, "CONFIGURATION_CHANGED");
});
