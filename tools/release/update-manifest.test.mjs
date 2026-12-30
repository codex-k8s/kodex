import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash, generateKeyPairSync, sign } from "node:crypto";
import { chmodSync, linkSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import { assessUpdate, isUpdateTag, latestUpdateTag, readUpdateTagSnapshot, updateManifestSchema, updateTagKind, verifyUpdateManifest } from "./update-manifest.mjs";
import { recordUpdateCheck, updateCheckContext } from "./update-check-status.mjs";
import { updateAssets } from "./update-release-source.mjs";

const { publicKey, privateKey } = generateKeyPairSync("ed25519");
const profile = "web-only";
const tag = "v1.7.0-rc.2";
const sourceSHA = "a".repeat(40);
const schemaHeads = { "control-plane": 20261203000100, "internal-rpc-authority": 20261115000200, "email-bridge": 20261112000100 };
const installed = { tag: "v1.6.1", profile, schemaHeads };

function releaseLock(source = sourceSHA, changes = {}) {
  const { images } = JSON.parse(readFileSync(new URL("./images.json", import.meta.url), "utf8"));
  const digest = "sha256:" + "b".repeat(64);
  const registry = {
    push: "push.example.invalid",
    node_pull: "registry.example.invalid",
    repository_prefix: "kodex",
  };
  return Buffer.from(JSON.stringify({
    schema_version: 2,
    profile,
    source_sha: source,
    build_run_id: "local",
    schema_heads: schemaHeads,
    registry,
    images: images.map(({ component }) => ({
      component, repository: "kodex/" + component, digest,
      pull_ref: registry.node_pull + "/kodex/" + component + "@" + digest,
    })),
    external_images: [{ component: "admission-tools", digest, pull_ref: registry.node_pull + "/kodex/admission-tools@" + digest }],
    role_image_input: {
      repository: "kodex/role-image-inputs",
      manifest_digest: digest,
      payload_sha256: "c".repeat(64),
      source_sha256: "d".repeat(64),
      pull_ref: registry.node_pull + "/kodex/role-image-inputs@" + digest,
    },
    ...changes,
  }));
}

function fixture(lock = releaseLock(), changes = {}, encode = JSON.stringify) {
  const manifest = {
    schema: updateManifestSchema,
    repository: "codex-k8s/kodex",
    tag,
    sourceSHA,
    profile,
    schemaHeads,
    releaseLockSHA256: createHash("sha256").update(lock).digest("hex"),
    ...changes,
  };
  const bytes = Buffer.from(encode(manifest));
  return {
    bytes,
    signature: sign(null, bytes, privateKey),
    publicKeyPEM: Buffer.from(publicKey.export({ type: "spki", format: "pem" })),
    expectedKeySHA256: createHash("sha256").update(publicKey.export({ type: "spki", format: "der" })).digest("hex"),
    observedTag: tag,
    observedSourceSHA: sourceSHA,
    releaseLock: lock,
  };
}

test("stable и RC выбирают старший допустимый тег независимо от порядка", () => {
  const tags = ["v1.8.0-rc.10", "v1.9.0-beta.2", "v1.7.0", "v1.8.0-rc.2", "v1.6.10", "v1.07.0", "ignored"];
  assert.equal(latestUpdateTag(tags, "stable"), "v1.7.0");
  assert.equal(latestUpdateTag(tags, "rc"), "v1.8.0-rc.10");
  assert.equal(latestUpdateTag([...tags, "v1.8.0"], "rc"), "v1.8.0");
  assert.equal(latestUpdateTag(["v1.8.0-rc.10"], "stable"), undefined);
  assert.throws(() => latestUpdateTag(["v1.7.0", "v1.7.0"], "stable"), /UPDATE_TAG_LIST_REPEATED/);
  assert.throws(() => latestUpdateTag([], "latest"), /UPDATE_CHANNEL_REJECTED/);
});

test("порядок стадий не расширяет каналы стабильных версий и RC", () => {
  const versions = ["v0.0.99", "v0.1.0-prealpha.11", "v0.1.0-beta.1", "v0.1.0-beta.10",
    "v0.1.0-beta.9007199254740992", "v0.1.0-beta.9007199254740993", "v0.1.0-rc.1", "v0.1.0"];
  for (const [index, name] of versions.entries()) {
    const input = { ...fixture(undefined, { tag: name }), observedTag: name };
    const manifest = verifyUpdateManifest(input);
    for (const [current, previous] of versions.entries())
      assert.equal(assessUpdate(manifest, { ...installed, tag: previous }),
        index > current ? "SAME_SCHEMA_CANDIDATE" : "NO_NEWER_RELEASE", previous + " -> " + name);
  }
  for (const name of ["v0.1.0-beta.0", "v0.1.0-beta.01", "v0.1.0-beta", "v0.1.0-beta.1.1"])
    assert.equal(assessUpdate({ ...installed, tag: name }, installed), "INSTALLED_VERSION_UNKNOWN");
  for (const channel of ["stable", "rc"])
    assert.equal(latestUpdateTag(versions.slice(1, 6), channel), undefined);
  const beta = "v0.1.0-beta.1";
  assert.equal(updateTagKind(beta), "candidate");
  assert.deepEqual(readUpdateTagSnapshot(sourceSHA + "\trefs/tags/" + beta + "\n", "rc", beta), { tag: beta, sourceSHA });
});

test("выбор точного тега сохраняет Git ref и не меняет порядок каналов", () => {
  const name = "preview/team#12";
  const [shaA, shaB, shaC] = ["a", "b", "c"].map((digit) => digit.repeat(40));
  const snapshot = shaA + "\trefs/tags/v1.6.1\n" +
    shaB + "\trefs/tags/" + name + "\n" +
    shaC + "\trefs/tags/" + name + "^{}\n";
  assert.deepEqual(readUpdateTagSnapshot(snapshot, "rc", name), { tag: name, sourceSHA: shaC });
  assert.equal(readUpdateTagSnapshot(snapshot, "rc", "missing"), null);
  assert.deepEqual(readUpdateTagSnapshot(snapshot, "rc"), { tag: "v1.6.1", sourceSHA: shaA });
  assert.equal(updateTagKind(name), "candidate");
  assert.equal(updateTagKind("v1.6.1-prealpha.1"), "candidate");
  assert.equal(updateTagKind("v1.6.1-rc.2"), "candidate");
  assert.equal(updateTagKind("v1.6.1"), "stable");
  for (const invalid of ["../preview", "preview//team", "preview/.git", "bad\nref", "preview.lock", "x*"]) {
    assert.equal(isUpdateTag(invalid), false);
    assert.throws(() => readUpdateTagSnapshot(snapshot, "rc", invalid), /UPDATE_RELEASE_TAG_REJECTED/);
  }
  assert.equal(verifyUpdateManifest({ ...fixture(undefined, { tag: name }), observedTag: name }).tag, name);
});

test("снимок Git различает аннотированный тег и commit и отвергает неполные строки", () => {
  const shaA = "1".repeat(40);
  const shaB = "2".repeat(40);
  const shaC = "3".repeat(40);
  const stable = shaA + "\trefs/tags/v1.6.1\n";
  const annotated = shaB + "\trefs/tags/v1.7.0-rc.2\n";
  const detached = shaC + "\trefs/tags/v1.7.0-rc.2^{}\n";
  assert.deepEqual(readUpdateTagSnapshot(stable + annotated + detached, "rc"), { tag, sourceSHA: shaC });
  assert.deepEqual(readUpdateTagSnapshot(stable + annotated + detached, "stable"), { tag: "v1.6.1", sourceSHA: shaA });
  assert.equal(readUpdateTagSnapshot("", "rc"), null);
  assert.throws(() => readUpdateTagSnapshot(detached, "rc"), /UPDATE_GIT_REFS_REJECTED/);
  assert.throws(() => readUpdateTagSnapshot(stable.slice(0, -1), "stable"), /UPDATE_GIT_REFS_REJECTED/);
  assert.throws(() => readUpdateTagSnapshot(stable + stable, "stable"), /UPDATE_GIT_REFS_REJECTED/);
});

test("подпись связывает точные байты, tag, commit и release-lock", () => {
  const input = fixture();
  assert.equal(verifyUpdateManifest(input).tag, tag);
  assert.equal(verifyUpdateManifest(fixture(undefined, {}, (manifest) => JSON.stringify(manifest) + "\n")).sourceSHA, sourceSHA);
  assert.throws(() => verifyUpdateManifest({ ...input, bytes: Buffer.concat([input.bytes, Buffer.from("\n")]) }), /UPDATE_SIGNATURE_REJECTED/);
  assert.throws(() => verifyUpdateManifest({ ...input, observedTag: "v1.7.0-rc.3" }), /UPDATE_TAG_SOURCE_MISMATCH/);
  assert.throws(() => verifyUpdateManifest({ ...input, observedSourceSHA: "e".repeat(40) }), /UPDATE_TAG_SOURCE_MISMATCH/);
  assert.throws(() => verifyUpdateManifest({ ...input, releaseLock: releaseLock("e".repeat(40)) }), /UPDATE_LOCK_DIGEST_MISMATCH/);
  assert.throws(() => verifyUpdateManifest(fixture(releaseLock("e".repeat(40)))), /UPDATE_LOCK_PINS_MISMATCH/);
  assert.throws(() => verifyUpdateManifest(fixture(releaseLock(sourceSHA, {
    schema_heads: { ...schemaHeads, "control-plane": 20261202000100 },
  }))), /UPDATE_LOCK_PINS_MISMATCH/);
});

test("чужой ключ, неоднозначные поля и неподдержанные профили закрываются", () => {
  const input = fixture();
  const signer = generateKeyPairSync("ed25519");
  const foreign = Buffer.from(signer.publicKey.export({ type: "spki", format: "pem" }));
  assert.throws(() => verifyUpdateManifest({ ...input, publicKeyPEM: foreign }), /UPDATE_SIGNER_REJECTED/);
  assert.throws(() => verifyUpdateManifest(fixture(undefined, { repository: "other/kodex" })), /UPDATE_MANIFEST_REJECTED/);
  assert.throws(() => verifyUpdateManifest(fixture(undefined, { profile: "other" })), /UPDATE_MANIFEST_REJECTED/);
  assert.throws(() => verifyUpdateManifest(fixture(undefined, {}, (manifest) =>
    JSON.stringify(manifest).replace('"profile":', '"profile":"web-only","profile":'))), /UPDATE_MANIFEST_ENCODING_REJECTED/);
  assert.throws(() => verifyUpdateManifest(fixture(undefined, { schemaHeads: { ...schemaHeads, extra: 1 } })), /UPDATE_MANIFEST_REJECTED/);
});

test("оценка версии различает downgrade, прежнюю установку, профиль и смену схемы", () => {
  const candidate = verifyUpdateManifest(fixture());
  assert.equal(assessUpdate(candidate, installed), "SAME_SCHEMA_CANDIDATE");
  assert.throws(() => assessUpdate({ ...candidate, profile: "web-with-mattermost" }, installed), /UPDATE_MANIFEST_REJECTED/);
  assert.equal(assessUpdate(candidate, { ...installed, tag: "v1.7.0" }), "NO_NEWER_RELEASE");
  assert.equal(assessUpdate(candidate, { ...installed, tag: undefined }), "INSTALLED_VERSION_UNKNOWN");
  assert.throws(() => assessUpdate(candidate, { ...installed, profile: "web-with-mattermost" }), /UPDATE_INSTALLATION_PINS_REJECTED/);
  assert.equal(assessUpdate(candidate, { ...installed, schemaHeads: { ...schemaHeads, "control-plane": 20261202000100 } }), "SCHEMA_CHANGE_REQUIRES_PLAN");
});

test("штатная команда проверяет release-lock и печатает только результат чтения", (t) => {
  const directory = mkdtempSync(join(tmpdir(), "kodex-update-test-"));
  t.after(() => rmSync(directory, { force: true, recursive: true }));
  const cli = fileURLToPath(new URL("./check-update.mjs", import.meta.url));
  function run(lock) {
    const input = fixture(lock);
    const files = {
      manifest: input.bytes, signature: input.signature, "public-key": input.publicKeyPEM,
      "release-lock": input.releaseLock, installed: JSON.stringify(installed),
    };
    const args = ["verify", "--tag", tag, "--source-sha", sourceSHA, "--signer-sha256", input.expectedKeySHA256];
    for (const [name, content] of Object.entries(files)) {
      const file = join(directory, name);
      writeFileSync(file, content, { mode: 0o600 });
      args.push("--" + name, file);
    }
    return spawnSync(process.execPath, [cli, ...args], { encoding: "utf8", timeout: 10000 });
  }
  const verified = run(releaseLock());
  assert.equal(verified.status, 0, verified.stderr);
  assert.equal(JSON.parse(verified.stdout).status, "SAME_SCHEMA_CANDIDATE");
  assert.equal(JSON.parse(verified.stdout).currentTag, installed.tag);
  const wrongLock = run(releaseLock(sourceSHA, { images: [] }));
  assert.equal(wrongLock.status, 1);
  assert.equal(wrongLock.stdout, "");
  assert.equal(wrongLock.stderr.trim(), "UPDATE_RELEASE_LOCK_REJECTED");

  const tags = join(directory, "tags.json");
  const alias = join(directory, "alias.json");
  writeFileSync(tags, JSON.stringify(["v1.7.0", tag]), { mode: 0o600 });
  symlinkSync(tags, alias);
  const selected = spawnSync(process.execPath, [cli, "select", "--tags", tags, "--channel", "stable"], { encoding: "utf8", timeout: 10000 });
  assert.equal(selected.status, 0, selected.stderr);
  assert.deepEqual(JSON.parse(selected.stdout), { tag: "v1.7.0" });
  const linked = spawnSync(process.execPath, [cli, "select", "--tags", alias, "--channel", "stable"], { encoding: "utf8", timeout: 10000 });
  assert.equal(linked.status, 1);
  assert.equal(linked.stdout, "");
});

function stageFixture(t, channel, candidateTag, input, behavior = "", explicit = false) {
  const directory = mkdtempSync(join(tmpdir(), "kodex-update-stage-test-"));
  t.after(() => rmSync(directory, { force: true, recursive: true }));
  const output = join(directory, "output");
  const state = join(directory, "state");
  for (const path of [output, state]) mkdirSync(path, { mode: 0o700 });
  const git = join(directory, "git");
  const tags = join(directory, "tags");
  const installedPath = join(directory, "installed");
  const keyPath = join(directory, "public-key");
  const installBytes = Buffer.from(JSON.stringify(installed));
  const context = updateCheckContext(channel, input.expectedKeySHA256, installBytes, installed, explicit ? candidateTag : undefined);
  const candidate = {
    tag: candidateTag,
    sourceSHA,
    releaseLockSHA256: createHash("sha256").update(input.releaseLock).digest("hex"),
  };
  writeFileSync(installedPath, installBytes, { mode: 0o600 });
  writeFileSync(keyPath, input.publicKeyPEM, { mode: 0o600 });
  writeFileSync(tags, sourceSHA + "\trefs/tags/" + candidateTag + "\n");
  writeFileSync(git, `#!${process.execPath}\nprocess.stdout.write(require("node:fs").readFileSync(${JSON.stringify(tags)}));\n`, { mode: 0o700 });
  for (const [key, { name }] of Object.entries(updateAssets)) {
    writeFileSync(join(directory, name), input[key], { mode: 0o600 });
  }
  const preload = join(directory, "stub-fetch.mjs");
  writeFileSync(preload, `
    import { appendFileSync, readFileSync, writeFileSync } from "node:fs";
    import { join } from "node:path";
    const origin = ${JSON.stringify("https://github.com/codex-k8s/kodex/releases/download/" + candidateTag + "/")};
    globalThis.fetch = async (url) => {
      const name = url.href.slice(origin.length);
      if (!url.href.startsWith(origin) || !["release-manifest.json", "release-manifest.sig", "release-lock.json"].includes(name))
        throw new Error("Unexpected fixture URL");
      if (name === "release-manifest.json") {
        switch (${JSON.stringify(behavior)}) {
          case "moved":
            writeFileSync(${JSON.stringify(tags)}, ${JSON.stringify("e".repeat(40) + "\trefs/tags/" + candidateTag + "\n")});
            break;
          case "installed-changed":
            appendFileSync(${JSON.stringify(installedPath)}, "\\n");
            break;
        }
      }
      return new Response(readFileSync(join(${JSON.stringify(directory)}, name)));
    };
  `);
  const cli = fileURLToPath(new URL("./check-update.mjs", import.meta.url));
  const verification = {
    ...(explicit ? { tag: candidateTag } : {}),
    channel, installed: installedPath,
    "public-key": keyPath, "signer-sha256": input.expectedKeySHA256,
    "candidate-tag": candidate.tag, "candidate-source-sha": candidate.sourceSHA,
    "candidate-lock-sha256": candidate.releaseLockSHA256,
  };
  return {
    output, context, candidate, installedPath, directory,
    acquire: (changes = {}, useDefaultTrust = false, command = "acquire") => spawnSync(process.execPath, [
      "--import", preload, cli, command,
      ...Object.entries({ tag: candidateTag, "output-parent": output,
        ...useDefaultTrust ? {} : { "public-key": keyPath, "signer-sha256": input.expectedKeySHA256 }, ...changes })
        .flatMap(([name, value]) => ["--" + name, value]),
    ], { env: { ...process.env, PATH: directory + ":" + process.env.PATH }, encoding: "utf8", timeout: 10000 }),
    scheduled: (command, selectedChannel = channel) => spawnSync(process.execPath, [
      "--import", preload, cli, command,
      "--channel", selectedChannel, "--installed", installedPath, "--state-dir", state,
      "--signer-sha256", input.expectedKeySHA256,
      ...(command === "record" ? ["--public-key", keyPath] : []),
    ], { env: { ...process.env, PATH: directory + ":" + process.env.PATH }, encoding: "utf8", timeout: 10000 }),
    record: (now = Date.now, status = "SAME_SCHEMA_CANDIDATE") =>
      recordUpdateCheck(state, context, async () => ({ status, candidate }), now),
    run: (changes = {}) => spawnSync(process.execPath, [
      "--import", preload, cli, "stage",
      ...Object.entries({ ...verification, "state-dir": state, "output-parent": output, ...changes })
        .flatMap(([name, value]) => ["--" + name, value]),
    ], { env: { ...process.env, PATH: directory + ":" + process.env.PATH }, encoding: "utf8", timeout: 10000 }),
    verify: (staged, outputLock, changes = {}) => spawnSync(process.execPath, [
      cli, "verify-stage",
      ...Object.entries({
        ...verification,
        directory: staged.directory, "stage-sha256": staged.receiptSHA256, "output-lock": outputLock,
        ...changes,
      }).flatMap(([name, value]) => ["--" + name, value]),
    ], { encoding: "utf8", timeout: 10000 }),
  };
}

test("оператор сохраняет точные проверенные артефакты и квитанцию stable и RC", async (t) => {
  for (const [channel, candidateTag] of [["stable", "v1.7.0"], ["rc", tag]]) {
    const input = fixture(undefined, { tag: candidateTag });
    const scenario = stageFixture(t, channel, candidateTag, input);
    const recorded = scenario.scheduled("record");
    assert.equal(recorded.status, 0, recorded.stderr);
    const report = JSON.parse(recorded.stdout);
    assert.equal(report.status, "SAME_SCHEMA_CANDIDATE");
    assert.equal(report.candidate.tag, candidateTag);
    assert.deepEqual(readdirSync(scenario.output), []);
    const readback = scenario.scheduled("status");
    assert.equal(readback.status, 0, readback.stderr);
    assert.deepEqual(JSON.parse(readback.stdout), report);
    const other = scenario.scheduled("status", channel === "stable" ? "rc" : "stable");
    assert.equal(other.status, 0, other.stderr);
    assert.equal(JSON.parse(other.stdout).status, "CONFIGURATION_CHANGED");
    const first = scenario.run();
    assert.equal(first.status, 0, first.stderr);
    const result = JSON.parse(first.stdout);
    assert.equal(result.status, "UPDATE_CANDIDATE_STAGED");
    assert.equal(result.tag, candidateTag);
    assert.equal(result.receipt, join(result.directory, "stage-receipt.json"));
    assert.equal(statSync(result.directory).mode & 0o777, 0o700);
    assert.deepEqual(readdirSync(result.directory).sort(), [
      "release-lock.json", "release-manifest.json", "release-manifest.sig", "stage-receipt.json",
    ]);
    for (const [key, { name }] of Object.entries(updateAssets)) {
      const path = join(result.directory, name);
      assert.deepEqual(readFileSync(path), input[key]);
      assert.equal(statSync(path).mode & 0o777, 0o600);
    }
    const receiptBytes = readFileSync(result.receipt);
    assert.equal(result.receiptSHA256, createHash("sha256").update(receiptBytes).digest("hex"));
    assert.equal(statSync(result.receipt).mode & 0o777, 0o600);
    assert.deepEqual(JSON.parse(receiptBytes), {
      schema: "kodex.update-stage/v1", checkedAt: report.checkedAt, ...scenario.context,
      candidate: scenario.candidate,
      manifestSHA256: createHash("sha256").update(input.bytes).digest("hex"),
      signatureSHA256: createHash("sha256").update(input.signature).digest("hex"),
    });
    const sealed = join(scenario.output, "verified-lock.json");
    const verified = scenario.verify(result, sealed);
    assert.equal(verified.status, 0, verified.stderr);
    assert.equal(JSON.parse(verified.stdout).status, "UPDATE_STAGE_VERIFIED");
    assert.deepEqual(readFileSync(sealed), input.releaseLock);
    assert.equal(statSync(sealed).mode & 0o777, 0o600);
    assert.equal(scenario.verify(result, sealed).status, 1);
    assert.deepEqual(readFileSync(sealed), input.releaseLock);
    const retry = scenario.run();
    assert.equal(retry.status, 0, retry.stderr);
    assert.notEqual(JSON.parse(retry.stdout).directory, result.directory);
    assert.deepEqual(readFileSync(result.receipt), receiptBytes);
  }
});

test("выбранный prealpha проходит stage из локального подписанного комплекта", async (t) => {
  const name = "v0.1.0-prealpha.1";
  const input = { ...fixture(undefined, { tag: name }), observedTag: name };
  const manifest = verifyUpdateManifest(input);
  assert.equal(assessUpdate(manifest, { ...installed, tag: null }, { explicit: true }), "SAME_SCHEMA_CANDIDATE");
  assert.throws(() => assessUpdate(manifest, { ...installed, profile: "web-with-mattermost" }, { explicit: true }), /UPDATE_INSTALLATION_PINS_REJECTED/);
  const scenario = stageFixture(t, "rc", name, input, "", true);
  await scenario.record();
  const stagedProcess = scenario.run({ bundle: scenario.directory });
  assert.equal(stagedProcess.status, 0, stagedProcess.stderr);
  const staged = JSON.parse(stagedProcess.stdout);
  assert.equal(staged.tag, name);
  const verifiedLock = join(scenario.output, "verified.json");
  const verified = scenario.verify(staged, verifiedLock);
  assert.equal(verified.status, 0, verified.stderr);
  assert.deepEqual(readFileSync(verifiedLock), input.releaseLock);
  assert.equal(scenario.run({ tag: "different" }).status, 1);
});

test("новая установка получает подписанные файлы без прежнего установочного снимка", (t) => {
  const name = "v0.1.0-prealpha.1";
  const input = fixture(undefined, { tag: name });
  const scenario = stageFixture(t, "rc", name, input);
  const wrongPublisher = scenario.acquire({}, true);
  assert.equal(wrongPublisher.status, 1);
  assert.equal(wrongPublisher.stderr.trim(), "UPDATE_SIGNATURE_REJECTED");
  assert.deepEqual(readdirSync(scenario.output), []);
  const selected = scenario.acquire({ bundle: scenario.directory });
  assert.equal(selected.status, 0, selected.stderr);
  const receipt = JSON.parse(selected.stdout);
  assert.equal(receipt.status, "RELEASE_ACQUIRED");
  assert.equal(receipt.tag, name);
  assert.equal(receipt.sourceSHA, sourceSHA);
  assert.equal(statSync(receipt.directory).mode & 0o777, 0o700);
  for (const [key, { name: asset }] of Object.entries(updateAssets)) {
    assert.deepEqual(readFileSync(join(receipt.directory, asset)), input[key]);
  }
  const moved = stageFixture(t, "rc", tag, fixture(), "moved");
  const changedTag = moved.acquire();
  assert.equal(changedTag.status, 1);
  assert.equal(changedTag.stderr.trim(), "UPDATE_TAG_CHANGED");
  assert.deepEqual(readdirSync(moved.output), []);
});

test("проверка и получение отклоняют снятый профиль даже с верной подписью", (t) => {
  const legacy = { profile: "web-with-mattermost" };
  const input = fixture(releaseLock(sourceSHA, legacy), legacy);
  const scenario = stageFixture(t, "rc", tag, input);
  const report = scenario.scheduled("record");
  assert.equal(report.status, 1);
  assert.equal(JSON.parse(report.stdout).status, "CHECK_FAILED");
  assert.equal(JSON.parse(report.stdout).errorCode, "UPDATE_MANIFEST_REJECTED");
  assert.equal(scenario.run().status, 1);
  for (const options of [{}, { bundle: scenario.directory }]) {
    const untrusted = scenario.acquire(options, true, "review");
    assert.equal(untrusted.status, 1);
    assert.equal(untrusted.stderr.trim(), "UPDATE_SIGNATURE_REJECTED");
    for (const mode of ["review", "acquire"]) {
      const result = scenario.acquire(options, false, mode);
      assert.equal(result.status, 1);
      assert.equal(result.stderr.trim(), "UPDATE_MANIFEST_REJECTED");
      assert.equal(result.stdout, "");
    }
  }
  assert.deepEqual(readdirSync(scenario.output), []);
  for (const [key, { name }] of Object.entries(updateAssets)) {
    assert.deepEqual(readFileSync(join(scenario.directory, name)), input[key]);
  }
});

test("передача рендереру отклоняет drift снимка, квитанции и подписи до записи lock", async (t) => {
  const input = fixture();
  const scenario = stageFixture(t, "rc", tag, input);
  await scenario.record();
  const result = scenario.run();
  assert.equal(result.status, 0, result.stderr);
  const staged = JSON.parse(result.stdout);
  const output = join(scenario.output, "verified-lock.json");
  function reject(code, changes) {
    const attempt = scenario.verify(staged, output, changes);
    assert.equal(attempt.status, 1, attempt.stderr);
    assert.equal(attempt.stdout, "");
    assert.equal(attempt.stderr.trim(), code);
    assert(!readdirSync(scenario.output).includes("verified-lock.json"));
  }
  reject("UPDATE_STAGE_RECEIPT_MISMATCH", { "stage-sha256": "e".repeat(64) });
  reject("UPDATE_CANDIDATE_SELECTION_REJECTED", { channel: "stable" });
  reject("UPDATE_CANDIDATE_SELECTION_REJECTED", { "candidate-lock-sha256": "e".repeat(64) });
  const original = readFileSync(scenario.installedPath);
  writeFileSync(scenario.installedPath, Buffer.concat([original, Buffer.from("\n")]));
  reject("UPDATE_STAGE_RECEIPT_MISMATCH");
  writeFileSync(scenario.installedPath, original);

  const receipt = JSON.parse(readFileSync(staged.receipt));
  receipt.candidate.sourceSHA = "e".repeat(40);
  const tampered = Buffer.from(JSON.stringify(receipt) + "\n");
  writeFileSync(staged.receipt, tampered);
  reject("UPDATE_STAGE_RECEIPT_MISMATCH", {
    "stage-sha256": createHash("sha256").update(tampered).digest("hex"),
  });
  writeFileSync(staged.receipt, JSON.stringify({
    ...receipt, candidate: scenario.candidate,
  }) + "\n");

  const signature = join(staged.directory, "release-manifest.sig");
  writeFileSync(signature, Buffer.alloc(64));
  reject("UPDATE_SIGNATURE_REJECTED");
  writeFileSync(signature, input.signature);
  chmodSync(signature, 0o644);
  reject("UPDATE_STATUS_TARGET_REJECTED");
});

test("подготовка отклоняет несовпадающий выбор, устаревший отчёт и смену условий", async (t) => {
  const input = fixture();
  const scenario = stageFixture(t, "rc", tag, input);
  function reject(target, code, changes) {
    const result = target.run(changes);
    assert.equal(result.status, 1, result.stderr);
    assert.equal(result.stdout, "");
    assert.equal(result.stderr.trim(), code);
    assert.deepEqual(readdirSync(target.output), []);
  }
  await scenario.record(() => Date.now() - 3 * 60 * 60 * 1000);
  reject(scenario, "UPDATE_CANDIDATE_SELECTION_REJECTED");
  await scenario.record(Date.now, "SCHEMA_CHANGE_REQUIRES_PLAN");
  reject(scenario, "UPDATE_CANDIDATE_SELECTION_REJECTED");
  await scenario.record();
  reject(scenario, "UPDATE_CANDIDATE_SELECTION_REJECTED", { "candidate-lock-sha256": "e".repeat(64) });
  reject(scenario, "UPDATE_CANDIDATE_SELECTION_REJECTED", { channel: "stable" });
  chmodSync(scenario.output, 0o755);
  reject(scenario, "UPDATE_OUTPUT_PARENT_REJECTED");

  for (const [behavior, expected] of [
    ["moved", "UPDATE_TAG_CHANGED"], ["installed-changed", "UPDATE_INSTALLATION_CHANGED"],
  ]) {
    const changed = stageFixture(t, "rc", tag, input, behavior);
    await changed.record();
    reject(changed, expected);
  }
  const modified = stageFixture(t, "rc", tag, { ...input, signature: Buffer.alloc(64) });
  await modified.record();
  reject(modified, "UPDATE_SIGNATURE_REJECTED");
  const invalidLock = stageFixture(t, "rc", tag, fixture(releaseLock(sourceSHA, { images: [] })));
  await invalidLock.record();
  reject(invalidLock, "UPDATE_RELEASE_LOCK_REJECTED");
});

test("издатель готовит stable и RC с точными байтами lock и подписью для текущего читателя", (t) => {
  const directory = mkdtempSync(join(tmpdir(), "kodex-update-prepare-test-"));
  t.after(() => rmSync(directory, { force: true, recursive: true }));
  const gitEnv = {
    PATH: process.env.PATH ?? "/usr/bin:/bin",
    LC_ALL: "C",
    GIT_CONFIG_GLOBAL: "/dev/null",
    GIT_CONFIG_NOSYSTEM: "1",
    GIT_TERMINAL_PROMPT: "0",
  };
  function git(...args) {
    const result = spawnSync("git", [
      "-c", "user.name=Kodex test", "-c", "user.email=synthetic@example.invalid", ...args,
    ], { cwd: directory, env: gitEnv, encoding: "utf8", timeout: 5000 });
    assert.equal(result.status, 0, result.stderr);
    return result.stdout.trim();
  }
  git("init", "--quiet");
  for (const [component, head] of Object.entries(schemaHeads)) {
    const migrations = join(directory, "services/internal", component, "cmd/cli/migrations");
    mkdirSync(migrations, { recursive: true });
    writeFileSync(join(migrations, String(head) + "_fixture.sql"), "-- fixture\n", { mode: 0o600 });
  }
  git("add", "services");
  git("commit", "--quiet", "-m", "synthetic release");
  const commit = git("rev-parse", "HEAD");
  const stable = "v1.7.0";
  git("tag", stable);
  git("tag", "-a", tag, "-m", "synthetic RC");
  assert.notEqual(git("rev-parse", "refs/tags/" + tag), commit);
  writeFileSync(join(directory, "services/internal/control-plane/cmd/cli/migrations/99999999999999_untracked.sql"),
    "-- untracked fixture\n", { mode: 0o600 });

  const output = mkdtempSync(join(directory, "output-"));
  const privatePath = join(directory, "issuer.pem");
  const publicPath = join(directory, "reader.pem");
  const lockPath = join(directory, "source-lock.json");
  const installedPath = join(directory, "installed.json");
  const privatePEM = privateKey.export({ type: "pkcs8", format: "pem" });
  const publicPEM = publicKey.export({ type: "spki", format: "pem" });
  const signerSHA256 = fixture().expectedKeySHA256;
  writeFileSync(privatePath, privatePEM, { mode: 0o600 });
  writeFileSync(publicPath, publicPEM, { mode: 0o600 });
  writeFileSync(installedPath, JSON.stringify(installed), { mode: 0o600 });
  const lock = Buffer.from(JSON.stringify(JSON.parse(releaseLock(commit)), null, 2) + "\n");
  const digest = (bytes) => createHash("sha256").update(bytes).digest("hex");
  const lockSHA256 = digest(lock);

  const cli = fileURLToPath(new URL("./check-update.mjs", import.meta.url));
  function run(command, inputs) {
    const args = Object.entries(inputs).flatMap(([name, value]) => ["--" + name, value]);
    return spawnSync(process.execPath, [cli, command, ...args], {
      cwd: directory, env: gitEnv, encoding: "utf8", timeout: 10000,
    });
  }
  function prepare(overrides = {}, bytes = lock) {
    writeFileSync(lockPath, bytes, { mode: 0o600 });
    return run("prepare", {
      tag: stable, "release-lock": lockPath, "release-lock-sha256": lockSHA256,
      "private-key": privatePath, "signer-sha256": signerSHA256, "output-parent": output,
      ...overrides,
    });
  }
  for (const candidate of [stable, tag]) {
    const prepared = prepare({ tag: candidate });
    assert.equal(prepared.status, 0, prepared.stderr);
    const result = JSON.parse(prepared.stdout);
    const bundle = result.directory;
    assert.deepEqual(result, {
      status: "RELEASE_ASSETS_PREPARED", directory: bundle, tag: candidate,
      sourceSHA: commit, releaseLockSHA256: lockSHA256,
    });
    assert.equal(statSync(bundle).mode & 0o777, 0o700);
    assert.deepEqual(readdirSync(bundle).sort(), ["release-lock.json", "release-manifest.json", "release-manifest.sig"]);
    for (const file of readdirSync(bundle)) assert.equal(statSync(join(bundle, file)).mode & 0o777, 0o600);
    assert.deepEqual(readFileSync(join(bundle, "release-lock.json")), lock);
    const verified = run("verify", {
      tag: candidate, "source-sha": commit, "signer-sha256": signerSHA256,
      "public-key": publicPath, installed: installedPath,
      manifest: join(bundle, "release-manifest.json"),
      signature: join(bundle, "release-manifest.sig"),
      "release-lock": join(bundle, "release-lock.json"),
    });
    assert.equal(verified.status, 0, verified.stderr);
    assert.equal(JSON.parse(verified.stdout).status, "SAME_SCHEMA_CANDIDATE");
    assert.equal(JSON.parse(verified.stdout).candidate.tag, candidate);
  }

  const fork = prepare({ repository: "example-org/kodex-fork" });
  assert.equal(fork.status, 0, fork.stderr);
  const forkManifest = join(JSON.parse(fork.stdout).directory, "release-manifest.json");
  assert.equal(JSON.parse(readFileSync(forkManifest)).repository, "example-org/kodex-fork");
  const firstBundles = readdirSync(output).sort();
  const repeated = prepare();
  assert.equal(repeated.status, 0, repeated.stderr);
  const completed = readdirSync(output).sort();
  assert.equal(completed.length, 4);
  assert.ok(firstBundles.every((name) => completed.includes(name)));
  function rejected(result, code) {
    assert.equal(result.status, 1, result.stderr);
    assert.equal(result.stderr.trim(), code);
    assert.equal(result.stdout, "");
    assert.deepEqual(readdirSync(output).sort(), completed);
  }
  rejected(prepare({ repository: "org/../kodex" }), "UPDATE_SOURCE_PROFILE_REJECTED");
  rejected(prepare({ tag: "preview/../invalid" }), "UPDATE_RELEASE_TAG_REJECTED");
  rejected(prepare({ tag: "v1.07.0" }), "UPDATE_LOCAL_TAG_REJECTED");
  rejected(prepare({ tag: "v1.8.0" }), "UPDATE_LOCAL_TAG_REJECTED");
  rejected(prepare({}, Buffer.concat([lock, Buffer.from(" ")])), "UPDATE_LOCK_DIGEST_MISMATCH");
  const retired = releaseLock(commit, { profile: "web-with-mattermost" });
  rejected(prepare({ "release-lock-sha256": digest(retired) }, retired), "UPDATE_RELEASE_PROFILE_REJECTED");
  const ambiguous = Buffer.from(lock.toString("utf8").replace('"profile":', '"profile": "invalid", "profile":'));
  rejected(prepare({ "release-lock-sha256": digest(ambiguous) }, ambiguous), "UPDATE_RELEASE_LOCK_REJECTED");
  const incomplete = releaseLock(commit, { images: [] });
  rejected(prepare({ "release-lock-sha256": digest(incomplete) }, incomplete), "UPDATE_RELEASE_LOCK_REJECTED");
  const wrongSchema = releaseLock(commit, { schema_heads: { ...schemaHeads, "control-plane": 99999999999999 } });
  rejected(prepare({ "release-lock-sha256": digest(wrongSchema) }, wrongSchema), "UPDATE_LOCK_SCHEMA_SOURCE_MISMATCH");
  rejected(prepare({ "signer-sha256": "e".repeat(64) }), "UPDATE_SIGNER_REJECTED");
  const linkedKey = join(directory, "linked-key.pem");
  symlinkSync(privatePath, linkedKey);
  rejected(prepare({ "private-key": linkedKey }), "UPDATE_SIGNER_REJECTED");
  chmodSync(privatePath, 0o644);
  rejected(prepare(), "UPDATE_SIGNER_REJECTED");
  chmodSync(privatePath, 0o600);
  linkSync(privatePath, join(directory, "hard-linked-key.pem"));
  rejected(prepare(), "UPDATE_SIGNER_REJECTED");
  rmSync(join(directory, "hard-linked-key.pem"));
  const publicOutput = join(directory, "public-output");
  symlinkSync(output, publicOutput);
  rejected(prepare({ "output-parent": publicOutput }), "UPDATE_OUTPUT_PARENT_REJECTED");

  git("commit", "--quiet", "--allow-empty", "-m", "another source");
  git("tag", "-f", stable);
  rejected(prepare(), "UPDATE_TAG_SOURCE_MISMATCH");
});

test("приватный форк проходит чтение, подготовку и проверку только с доверенным профилем", (t) => {
  const directory = mkdtempSync(join(tmpdir(), "kodex-update-fork-"));
  t.after(() => rmSync(directory, { force: true, recursive: true }));
  const cli = fileURLToPath(new URL("./check-update.mjs", import.meta.url));
  const repository = "example-org/kodex-fork";
  const beta = "v1.7.0-beta.1";
  const input = fixture(undefined, { repository, tag: beta });
  const put = (name, bytes) => {
    const path = join(directory, name);
    writeFileSync(path, bytes, { mode: 0o600 });
    return path;
  };
  const config = {
    schema: "kodex.update-source/v1", repository, channel: "rc",
    publicKey: put("reader.pem", input.publicKeyPEM), signerSHA256: input.expectedKeySHA256,
    sourceRegistry: "push.example.invalid", nodePull: "registry.example.invalid", repositoryPrefix: "kodex",
    gitTokenFile: put("read-only", "fixture-read"),
  };
  const configure = (changes = {}) => put("source.json", JSON.stringify({ ...config, ...changes }));
  const profilePath = configure();
  const installedPath = put("installed.json", JSON.stringify(installed));
  for (const [key, { name }] of Object.entries(updateAssets)) put(name, input[key]);
  const preload = put("offline.mjs", `
    import { readFileSync } from "node:fs";
    const tag = ${JSON.stringify(beta)}, sha = ${JSON.stringify(sourceSHA)};
    const names = ["release-manifest.json", "release-manifest.sig", "release-lock.json"];
    let reads = 0;
    globalThis.fetch = async (url, options) => {
      if (options.redirect !== "manual") throw new Error("Unexpected redirect policy");
      if (url.origin === "https://release-assets.githubusercontent.com") {
        if (options.headers) throw new Error("Credential forwarded");
        return new Response(readFileSync(new URL("." + url.pathname, import.meta.url)));
      }
      const base = "https://api.github.com/repos/example-org/kodex-fork/";
      if (!url.href.startsWith(base) || options.headers.authorization !== "Bearer fixture-read")
        throw new Error("Unexpected private request");
      const path = url.href.slice(base.length);
      const object = "b".repeat(40);
      if (path === "git/ref/tags/" + tag)
        return Response.json({ ref: "refs/tags/" + tag, object: { type: "tag", sha: object } });
      if (path === "git/tags/" + object)
        return Response.json({ sha: object, tag, object: { type: "commit", sha:
          ++reads > 1 && process.env.FIXTURE_MOVED ? "c".repeat(40) : sha } });
      if (path === "releases/tags/" + tag) return Response.json({
        tag_name: tag, draft: false, assets: names.map((name, i) => ({ name, id: i + 1 })),
      });
      if (path.startsWith("releases/assets/") && options.headers.accept === "application/octet-stream") {
        const name = names[Number(path.split("/").pop()) - 1];
        return Response.redirect("https://release-assets.githubusercontent.com/" + name);
      }
      throw new Error("Unexpected API path");
    };
  `);
  const run = (command, inputs, extra = {}) => {
    const args = Object.entries(inputs).flatMap(([name, value]) => ["--" + name, value]);
    const result = spawnSync(process.execPath, ["--import", preload, cli, command, "--source-profile", profilePath, ...args],
      { env: { PATH: process.env.PATH, ...extra }, encoding: "utf8", timeout: 10000 });
    assert.ok(!(result.stdout + result.stderr).includes("fixture-read"));
    return result;
  };
  const success = (result) => {
    assert.equal(result.status, 0, result.stderr);
    return JSON.parse(result.stdout);
  };
  const selection = { channel: "rc", tag: beta, installed: installedPath };
  const scheduled = { ...selection, "state-dir": directory };
  const acquire = { tag: beta, "output-parent": directory };
  assert.equal(run("acquire", { ...acquire, bundle: directory }).stderr.trim(), "UPDATE_SOURCE_PROFILE_REJECTED");
  assert.equal(run("acquire", acquire, { NODE_TLS_REJECT_UNAUTHORIZED: "0" }).stderr.trim(), "UPDATE_SOURCE_TLS_REJECTED");
  assert.equal(run("acquire", { ...acquire, "public-key": config.publicKey }).status, 1);
  put("source.json", JSON.stringify(config).replace('{"schema":', '{"channel":"stable","schema":'));
  assert.equal(run("acquire", acquire).stderr.trim(), "UPDATE_SOURCE_PROFILE_REJECTED");
  configure();
  chmodSync(config.gitTokenFile, 0o644);
  assert.equal(run("acquire", acquire).status, 1);
  chmodSync(config.gitTokenFile, 0o600);
  const pinned = { ...acquire, "source-profile-sha256": createHash("sha256").update(readFileSync(profilePath)).digest("hex") };
  const acquired = success(run("acquire", pinned));
  assert.equal(acquired.repository, repository);
  const report = success(run("record", scheduled));
  assert.equal(report.status, "SAME_SCHEMA_CANDIDATE");
  const candidate = { "candidate-tag": beta, "candidate-source-sha": sourceSHA,
    "candidate-lock-sha256": acquired.releaseLockSHA256 };
  const stage = { ...scheduled, ...candidate, "output-parent": directory };
  const staged = success(run("stage", stage));
  const fromStage = { ...acquire, bundle: staged.directory };
  assert.equal(success(run("acquire", fromStage)).sourceSHA, sourceSHA);
  const verify = { ...selection, ...candidate, directory: staged.directory, "stage-sha256": staged.receiptSHA256,
    "output-lock": join(directory, "verified.json") };
  assert.equal(success(run("verify-stage", verify)).status, "UPDATE_STAGE_VERIFIED");
  assert.deepEqual(readFileSync(verify["output-lock"]), input.releaseLock);
  verify["output-lock"] = join(directory, "rejected.json");
  assert.equal(run("stage", stage, { FIXTURE_MOVED: "yes" }).stderr.trim(), "UPDATE_TAG_CHANGED");
  for (const sourceRegistry of [undefined, "another.example.invalid"]) {
    configure({ sourceRegistry });
    assert.equal(run("acquire", acquire).stderr.trim(), "UPDATE_SOURCE_REGISTRY_REJECTED");
    assert.equal(run("verify-stage", verify).stderr.trim(), "UPDATE_SOURCE_REGISTRY_REJECTED");
  }
  configure({ nodePull: "another.example.invalid" });
  assert.equal(success(run("status", scheduled)).status, "CONFIGURATION_CHANGED");
  assert.equal(run("stage", stage).status, 1);
  assert.equal(run("verify-stage", verify).stderr.trim(), "UPDATE_SOURCE_REGISTRY_REJECTED");
  configure({ repository: "other-org/kodex-fork" });
  assert.equal(success(run("status", scheduled)).status, "CONFIGURATION_CHANGED");
  assert.equal(run("verify-stage", verify).stderr.trim(), "UPDATE_MANIFEST_REJECTED");
  configure({ gitTokenFile: put("new-read-only", "fixture-read") });
  assert.equal(run("acquire", pinned).stderr.trim(), "UPDATE_SOURCE_CHANGED");
  assert.equal(run("acquire", fromStage).stderr.trim(), "UPDATE_STAGE_RECEIPT_MISMATCH");
  assert.equal(success(run("acquire", { ...acquire, bundle: acquired.directory })).sourceSHA, sourceSHA);
  assert.equal(run("verify-stage", verify).stderr.trim(), "UPDATE_STAGE_RECEIPT_MISMATCH");
  configure({ signerSHA256: "a".repeat(64) });
  assert.equal(run("stage", stage).stderr.trim(), "UPDATE_SIGNER_REJECTED");
  configure({ channel: "stable" });
  assert.equal(run("stage", stage).status, 1);
  configure();
  put("release-manifest.sig", Buffer.alloc(64));
  assert.equal(run("stage", stage).stderr.trim(), "UPDATE_SIGNATURE_REJECTED");
  assert.ok(!readdirSync(directory).includes("rejected.json"));
  chmodSync(profilePath, 0o644);
  assert.equal(run("stage", stage).status, 1);
});
