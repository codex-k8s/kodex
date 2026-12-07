import assert from "node:assert/strict";
import { spawnSync, execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { chmodSync, copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import test from "node:test";

const root = fileURLToPath(new URL("../../", import.meta.url));
const inventory = JSON.parse(readFileSync(join(root, "tools/release/images.json"), "utf8"));
const digest = `sha256:${"1".repeat(64)}`;

// Синтетический repository проверяет публичный entrypoint целиком; BuildKit и
// publisher заменены только на границах, без Docker, registry и credentials.
function runRelease(mutate = () => {}, { authority = false, mismatch = false, nodePull = "registry.example.invalid" } = {}) {
  const directory = mkdtempSync(join(tmpdir(), "kodex-release-inventory-"));
  const fixture = join(directory, "repository");
  const bin = join(directory, "bin");
  const trace = join(directory, "builds.jsonl");
  const output = join(directory, "release-lock.json");
  const authorityDirectory = join(directory, "authority");
  function write(path, content, executable = false) {
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, content);
    if (executable) chmodSync(path, 0o755);
  }
  try {
    mkdirSync(fixture);
    mkdirSync(bin);
    writeFileSync(trace, "");
    for (const path of ["tools/release/build-release.sh", "tools/release/validate-image-dockerfile-path.sh",
      "tools/release/schema-heads.py", "tools/release/shims/docker", "scripts/build-agent-runner-image.sh",
      "tools/dev/verify-platform-image-archive.py"]) {
      mkdirSync(dirname(join(fixture, path)), { recursive: true });
      copyFileSync(join(root, path), join(fixture, path));
      chmodSync(join(fixture, path), 0o755);
    }
    const manifest = structuredClone(inventory);
    mutate(manifest);
    write(join(fixture, "tools/release/images.json"), JSON.stringify(manifest));
    for (const image of manifest.images) write(join(fixture, image.dockerfile), "FROM scratch\n");
    write(join(fixture, "infra/admission-tools/Dockerfile"), "FROM scratch\n");
    write(join(fixture, "scripts/tests/go-toolchain-contract-test.sh"), "#!/bin/sh\nexit 0\n", true);
    for (const [component, head] of Object.entries({ "control-plane": 1, "internal-rpc-authority": 2, "email-bridge": 3 })) {
      write(join(fixture, "services/internal", component, "cmd/cli/migrations", String(head) + "_fixture.sql"), "-- fixture\n");
    }
    mkdirSync(join(fixture, "tools/release/role-image-input-publisher"), { recursive: true });
    write(join(bin, "go"), `#!/bin/sh\nprintf '%s\\n' '{"manifestDigest":"${digest}","payloadSha256":"${"2".repeat(64)}","sourceSha256":"${"3".repeat(64)}"}'\n`, true);
    write(join(bin, "buildctl"), `#!/usr/bin/python3
import hashlib, io, json, os, pathlib, sys, tarfile
args = sys.argv[1:]
with open(os.environ["TRACE"], "a") as stream:
    stream.write(json.dumps(args) + "\\n")
digest = "${digest}"
oci = next((arg for arg in args if arg.startswith("type=oci,")), None)
if oci:
    options = dict(field.split("=", 1) for field in oci.split(",")[1:])
    blobs = {}
    def blob(content, media_type):
        checksum = hashlib.sha256(content).hexdigest()
        blobs["blobs/sha256/" + checksum] = content
        return {"digest": "sha256:" + checksum, "size": len(content), "mediaType": media_type}
    def encoded(value):
        return json.dumps(value).encode()
    layer = blob(b"synthetic immutable layer", "application/vnd.oci.image.layer.v1.tar")
    config = blob(encoded({
        "os": "linux",
        "architecture": "amd64",
        "config": {"Entrypoint": ["/usr/local/bin/internal-rpc-authority-verifier"], "User": "65532:65532"},
        "rootfs": {"type": "layers", "diff_ids": [layer["digest"]]}
    }), "application/vnd.oci.image.config.v1+json")
    manifest = blob(encoded({"schemaVersion": 2, "config": config, "layers": [layer]}),
                    "application/vnd.oci.image.manifest.v1+json")
    if os.environ["AUTHORITY_ARCHIVE_MISMATCH"] == "0":
        digest = manifest["digest"]
    manifest["annotations"] = {"org.opencontainers.image.ref.name": options["name"].rsplit(":", 1)[1],
                               "io.containerd.image.name": options["name"]}
    with tarfile.open(options["dest"], "w") as archive:
        for name, content in {
            **blobs,
            "oci-layout": encoded({"imageLayoutVersion": "1.0.0"}),
            "index.json": encoded({"schemaVersion": 2, "manifests": [manifest]})
        }.items():
            entry = tarfile.TarInfo(name)
            entry.size = len(content)
            archive.addfile(entry, io.BytesIO(content))
pathlib.Path(args[args.index("--metadata-file") + 1]).write_text(json.dumps({"containerimage.digest": digest}))
`, true);
    const git = (args) => execFileSync("git", ["-C", fixture, ...args], { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
    git(["init", "--quiet"]);
    git(["add", "."]);
    git(["-c", "user.name=Synthetic", "-c", "user.email=test@example.invalid", "commit", "--quiet", "-m", "fixture"]);
    const sha = git(["rev-parse", "HEAD"]).trim();
    write(join(fixture, "services/internal/control-plane/cmd/cli/migrations/99999999999999_untracked.sql"), "-- untracked fixture\n");
    const result = spawnSync(join(fixture, "tools/release/build-release.sh"), ["--source-sha", sha,
      "--output", output, "--registry-push", "registry.example.invalid", "--node-pull", nodePull,
      "--parallelism", "2", ...(authority ? ["--authority-build-directory", authorityDirectory] : [])], { cwd: fixture, encoding: "utf8", timeout: 20000,
      env: { PATH: `${bin}:/usr/bin:/bin`, HOME: directory, TRACE: trace, AUTHORITY_ARCHIVE_MISMATCH: mismatch ? "1" : "0",
        BUILDCTL_PATH: join(bin, "buildctl"), BUILDKIT_HOST: "unix:///synthetic/buildkit.sock" } });
    const builds = readFileSync(trace, "utf8").trim().split("\n").filter(Boolean).map(JSON.parse);
    const lock = existsSync(output) ? JSON.parse(readFileSync(output, "utf8")) : undefined;
    let authorityBuild;
    if (existsSync(authorityDirectory)) {
      const receipt = JSON.parse(readFileSync(join(authorityDirectory, "build.json"), "utf8"));
      const archive = readFileSync(join(authorityDirectory, "internal-rpc-authority.oci.tar"));
      const context = execFileSync("git", ["-C", fixture, "archive", sha]);
      authorityBuild = {
        receipt,
        archiveSHA256: createHash("sha256").update(archive).digest("hex"),
        sourceArchiveSHA256: createHash("sha256").update(context).digest("hex"),
      };
    }
    return { result, builds, lock, sha, authorityBuild };
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}

test("complete release inventory reaches BuildKit with exact targets and runner/base dependency", () => {
  const { result, builds, lock, sha } = runRelease();
  assert.equal(result.status, 0, result.stderr);
  assert.equal(builds.length, inventory.images.length + 1);
  for (const image of inventory.images) {
    const matches = builds.filter(args => args.includes(`type=image,name=registry.example.invalid/kodex/${image.component}:${sha},push=true`));
    assert.equal(matches.length, 1, image.component);
    const args = matches[0];
    const target = args.filter(value => value.startsWith("target="));
    assert.deepEqual(target, image.target ? [`target=${image.target}`] : [], image.component);
    if (image.component === "role-base-documents") {
      assert.ok(args.includes(`build-arg:AGENT_RUNNER_IMAGE=registry.example.invalid/kodex/agent-runner@${digest}`));
    }
  }
  assert.equal(lock.source_sha, sha);
  assert.deepEqual(lock.schema_heads, { "control-plane": 1, "internal-rpc-authority": 2, "email-bridge": 3 });
  assert.equal(lock.images.length, inventory.images.length);
});

test("unsupported target fails closed and never reaches BuildKit", () => {
  const { result, builds, lock } = runRelease(manifest => {
    manifest.images[0].target = "unexpected-target";
  });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /unexpected Dockerfile target/);
  assert.equal(lock, undefined);
  assert.equal(builds.some(args => args.includes("target=unexpected-target")), false);
});

test("authority archive and its receipt are pinned to the same image as the release lock", () => {
  const nodePull = "registry.local.kodex";
  const { result, builds, lock, sha, authorityBuild } = runRelease(undefined, { authority: true, nodePull });
  assert.equal(result.status, 0, result.stderr);
  const publisher = lock.images.find(image => image.component === "internal-rpc-authority");
  const { receipt, archiveSHA256, sourceArchiveSHA256 } = authorityBuild;
  assert.equal(receipt.imageDigest, publisher.digest);
  assert.notEqual(publisher.digest, digest);
  assert.equal(receipt.archiveSHA256, archiveSHA256);
  assert.equal(receipt.contextSHA256, sourceArchiveSHA256);
  assert.equal(receipt.sourceSHA, sha);
  assert.equal(publisher.pull_ref, `${nodePull}/kodex/internal-rpc-authority@${publisher.digest}`);
  const exporters = builds.filter(args => args.some(value => value.startsWith("type=oci,")));
  assert.equal(exporters.length, 1);
  assert.ok(exporters[0].includes(
    `type=image,name=registry.example.invalid/kodex/internal-rpc-authority:${sha},push=true,oci-mediatypes=true`,
  ));
});

test("inconsistent authority archive and registry build digest reject the release lock", () => {
  const { result, lock, authorityBuild } = runRelease(undefined, {
    authority: true,
    mismatch: true,
    nodePull: "kodex-image-registry-pull.kodex-system.svc.cluster.local",
  });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /authority archive does not match the release image/);
  assert.equal(lock, undefined);
  assert.equal(authorityBuild, undefined);
});

test("authority archive export rejects a pull registry outside the qualified publisher procedure", () => {
  const { result, builds, lock, authorityBuild } = runRelease(undefined, { authority: true });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /authority publisher requires a supported immutable pull registry/);
  assert.deepEqual(builds, []);
  assert.equal(lock, undefined);
  assert.equal(authorityBuild, undefined);
});
