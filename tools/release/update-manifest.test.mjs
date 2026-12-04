import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash, generateKeyPairSync, sign } from "node:crypto";
import { chmodSync, linkSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import { assessUpdate, latestUpdateTag, readUpdateTagSnapshot, updateManifestSchema, verifyUpdateManifest } from "./update-manifest.mjs";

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
  assert.equal(assessUpdate(candidate, { ...installed, tag: "v1.7.0" }), "NO_NEWER_RELEASE");
  assert.equal(assessUpdate(candidate, { ...installed, tag: undefined }), "INSTALLED_VERSION_UNKNOWN");
  assert.equal(assessUpdate(candidate, { ...installed, profile: "web-with-mattermost" }), "PROFILE_MISMATCH");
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

  const firstBundles = readdirSync(output).sort();
  const repeated = prepare();
  assert.equal(repeated.status, 0, repeated.stderr);
  const completed = readdirSync(output).sort();
  assert.equal(completed.length, 3);
  assert.ok(firstBundles.every((name) => completed.includes(name)));
  function rejected(result, code) {
    assert.equal(result.status, 1, result.stderr);
    assert.equal(result.stderr.trim(), code);
    assert.equal(result.stdout, "");
    assert.deepEqual(readdirSync(output).sort(), completed);
  }
  rejected(prepare({ tag: "v1.07.0" }), "UPDATE_RELEASE_TAG_REJECTED");
  rejected(prepare({ tag: "v1.8.0" }), "UPDATE_LOCAL_TAG_REJECTED");
  rejected(prepare({}, Buffer.concat([lock, Buffer.from(" ")])), "UPDATE_LOCK_DIGEST_MISMATCH");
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
