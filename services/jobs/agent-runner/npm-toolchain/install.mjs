import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { gunzipSync } from "node:zlib";
import {
  chmodSync,
  readFileSync,
  readdirSync,
  lstatSync,
  mkdirSync,
  writeFileSync,
  realpathSync,
  symlinkSync,
  unlinkSync,
} from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const MAX_ARCHIVE = 8 * 1024 * 1024;
const MAX_EXPANDED = 32 * 1024 * 1024;
const VERSION = /^\d+\.\d+\.\d+(?:-[a-zA-Z0-9.-]+)?$/;
const pnpmVersion = "12.28.0";
// Контрольные суммы ELF получены из платформенных архивов с integrity из lockfile.
const pnpmNativePackages = {
  arm64: {
    name: "@pnpm/exe.linux-arm64",
    sha256: "9719bf23169dd15e11209d0e8bdc6de90543c500ad7bda2a2fc2210659b187c8",
  },
  x64: {
    name: "@pnpm/exe.linux-x64",
    sha256: "e6259a7850e549e2b2c0bc8bdb9893dc569a7180fecb5ec2c18bf7f8eb636d73",
  },
};
const pnpmNativeDependencies = Object.fromEntries(
  Object.values(pnpmNativePackages).map(({ name }) => [name, pnpmVersion]),
);
export const securityFloors = {
  axios: "1.21.0",
  "brace-expansion": "5.0.11",
  "cross-spawn": "7.1.1",
  "ip-address": "10.3.1",
  "js-yaml": "4.3.3",
  tar: "8.0.0",
  undici: "6.29.1",
  vite: "8.1.7",
  vue: "3.5.42",
  "@vue/server-renderer": "3.5.42",
  joi: "18.3.1",
  "follow-redirects": "1.16.2",
  ws: "8.23.4",
};
// Разные поддержанные major одного пакета проверяются независимо.
const majorSecurityFloors = { undici: { 8: "8.12.2" } };
export const commands = {
  tsc: "typescript",
  tsserver: "typescript",
  "create-vue": "create-vue",
  vite: "vite",
  "vue-tsc": "vue-tsc",
  vitest: "vitest",
  eslint: "eslint",
  prettier: "prettier",
  pnpm: "pnpm",
  pnpx: "pnpm",
  pn: "pnpm",
  pnx: "pnpm",
  "openapi-ts": "@hey-api/openapi-ts",
  wscat: "wscat",
  playwright: "playwright",
  "playwright-mcp": "@playwright/mcp",
  "wait-on": "wait-on",
  yarn: "yarn",
  yarnpkg: "yarn",
};
const requiredPackages = [
  ...new Set([...Object.values(commands), "vue", "@playwright/test"]),
]
  .filter((name) => name !== "pnpm")
  .sort();
function fail(code) {
  throw new Error(code);
}
function json(path) {
  return JSON.parse(readFileSync(path, "utf8"));
}
function entries(value) {
  return JSON.stringify(Object.entries(value ?? {}).sort());
}
export function checkVersion(name, version) {
  if (!VERSION.test(version ?? "")) fail("NPM_VERSION_INVALID");
  const floor =
    majorSecurityFloors[name]?.[version.split(".")[0]] ?? securityFloors[name];
  if (!floor) return;
  const actual = version.split(".").map(Number),
    minimum = floor.split(".").map(Number);
  if (name === "tar" && actual[0] < minimum[0])
    fail("NPM_SECURITY_VERSION_REJECTED");
  if (actual[0] !== minimum[0]) return;
  for (let index = 0; index < 3; index++) {
    if (actual[index] < minimum[index]) fail("NPM_SECURITY_VERSION_REJECTED");
    if (actual[index] > minimum[index]) return;
  }
  if (version.includes("-")) fail("NPM_SECURITY_VERSION_REJECTED");
}
export function verifyLock(root, sourceNpm = false) {
  const manifest = json(join(root, "package.json")),
    lock = json(join(root, "package-lock.json"));
  if (
    lock.lockfileVersion !== 3 ||
    !lock.packages ||
    !manifest.private ||
    entries(lock.packages[""].dependencies) !== entries(manifest.dependencies)
  )
    fail("NPM_LOCK_MISMATCH");
  if (
    !sourceNpm &&
    (JSON.stringify(Object.keys(manifest.dependencies).sort()) !==
      JSON.stringify(requiredPackages) ||
      entries(manifest.optionalDependencies) !==
        entries(pnpmNativeDependencies) ||
      entries(lock.packages[""].optionalDependencies) !==
        entries(pnpmNativeDependencies))
  )
    fail("NPM_TOOLCHAIN_PACKAGE_SET_INVALID");
  if (
    sourceNpm &&
    (manifest.name !== "npm" ||
      manifest.version !== npmSourceVersion ||
      manifest.bundleDependencies ||
      manifest.bundledDependencies)
  )
    fail("NPM_SOURCE_MANIFEST_INVALID");
  for (const [path, entry] of Object.entries(lock.packages)) {
    if (!path) continue;
    if (
      !/^node_modules\/(?:[a-zA-Z0-9@_.+-]+\/)*[a-zA-Z0-9_.+-]+$/.test(path) ||
      entry.inBundle ||
      entry.link ||
      !/^https:\/\/registry\.npmjs\.org\//.test(entry.resolved ?? "") ||
      !/^sha512-[a-zA-Z0-9+/]+={0,2}$/.test(entry.integrity ?? "")
    )
      fail("NPM_LOCK_SOURCE_INVALID");
    const name = path.split("node_modules/").at(-1);
    if (!sourceNpm && name === "pnpm") fail("NPM_PNPM_WRAPPER_REJECTED");
    if (
      sourceNpm &&
      Object.hasOwn(npmSourceDependencies, name) &&
      (path !== `node_modules/${name}` ||
        entry.version !== npmSourceDependencies[name])
    )
      fail("NPM_SOURCE_DEPENDENCIES_MISMATCH");
    checkVersion(name, entry.version);
  }
  if (!sourceNpm) {
    for (const [arch, { name }] of Object.entries(pnpmNativePackages)) {
      const entry = lock.packages[`node_modules/${name}`];
      if (
        entry?.version !== pnpmVersion ||
        entry.resolved !==
          `https://registry.npmjs.org/${name}/-/exe.linux-${arch}-${pnpmVersion}.tgz` ||
        !entry.optional ||
        JSON.stringify(entry.os) !== JSON.stringify(["linux"]) ||
        JSON.stringify(entry.cpu) !== JSON.stringify([arch]) ||
        JSON.stringify(entry.libc) !== JSON.stringify(["glibc"]) ||
        entry.hasInstallScript ||
        entries(entry.dependencies) !== "[]" ||
        entries(entry.optionalDependencies) !== "[]"
      )
        fail("NPM_NATIVE_PNPM_LOCK_INVALID");
    }
  }
  for (const [name, version] of Object.entries(manifest.dependencies)) {
    if (!sourceNpm && !VERSION.test(version))
      fail("NPM_DIRECT_VERSION_NOT_PINNED");
    if (!lock.packages[`node_modules/${name}`])
      fail("NPM_LOCK_DEPENDENCY_MISSING");
  }
  return manifest;
}
const npmSourceVersion = "12.2.3";
const npmSourceURL = `https://registry.npmjs.org/npm/-/npm-${npmSourceVersion}.tgz`;
const npmSourceDependencies = {
  tar: "8.1.7",
  "node-gyp": "13.2.0",
  pacote: "22.0.2",
  libnpmdiff: "9.0.5",
};
const npmPatchPaths = [
  "lib/commands/stage/download.js",
  "lib/utils/tar.js",
  "node_modules/libnpmdiff/lib/tarball.js",
  "node_modules/libnpmdiff/lib/untar.js",
  "node_modules/libnpmdiff/package.json",
  "node_modules/pacote/lib/dir.js",
  "node_modules/pacote/lib/fetcher.js",
  "node_modules/pacote/lib/util/tar-create-options.js",
  "node_modules/pacote/package.json",
];
const sha256Pattern = /^[a-f0-9]{64}$/;

function npmPatchDescriptor(source) {
  const patch = source.patch;
  if (
    !patch ||
    !sha256Pattern.test(patch.sha256) ||
    JSON.stringify(Object.keys(patch.files ?? {}).sort()) !==
      JSON.stringify([...npmPatchPaths].sort())
  )
    fail("NPM_PATCH_DESCRIPTOR_INVALID");
  return patch;
}

function verifyNpmPatchedFiles(root, patch, stage) {
  for (const path of npmPatchPaths) {
    const expected = patch.files[path];
    if (
      !sha256Pattern.test(expected?.before) ||
      !sha256Pattern.test(expected?.after) ||
      expected.before === expected.after
    )
      fail("NPM_PATCH_DESCRIPTOR_INVALID");
    const target = resolve(root, path);
    const stat = lstatSync(target);
    if (!stat.isFile() || stat.nlink !== 1 || realpathSync(target) !== target)
      fail("NPM_PATCH_FILE_INVALID");
    if (
      createHash("sha256").update(readFileSync(target)).digest("hex") !==
      expected[stage]
    )
      fail("NPM_PATCH_FILE_MISMATCH");
  }
}

export function applyNpmPatches(root, contents, source) {
  const patch = npmPatchDescriptor(source);
  if (
    contents.length > 32 * 1024 ||
    createHash("sha256").update(contents).digest("hex") !== patch.sha256
  )
    fail("NPM_PATCH_INTEGRITY_MISMATCH");
  verifyNpmPatchedFiles(root, patch, "before");
  const args = ["apply", "--no-index", "--unidiff-zero", "--whitespace=nowarn"];
  const options = {
    cwd: root,
    env: {
      PATH: "/usr/bin:/bin",
      GIT_CONFIG_NOSYSTEM: "1",
      GIT_CONFIG_GLOBAL: "/dev/null",
    },
    input: contents,
    encoding: "utf8",
    timeout: 5000,
    maxBuffer: 32 * 1024,
  };
  const paths = execFileSync("git", [...args, "--numstat", "-z", "-"], options)
    .split("\0")
    .filter(Boolean)
    .map((field) => field.split("\t")[2])
    .sort();
  if (JSON.stringify(paths) !== JSON.stringify([...npmPatchPaths].sort()))
    fail("NPM_PATCH_PATHS_INVALID");
  execFileSync("git", [...args, "-"], options);
  verifyNpmPatchedFiles(root, patch, "after");
}
function tarString(buffer) {
  return buffer.toString("utf8").replace(/\0.*$/s, "");
}
function octal(buffer) {
  const text = tarString(buffer).trim();
  if (!/^[0-7]+$/.test(text)) fail("NPM_ARCHIVE_HEADER_INVALID");
  return Number.parseInt(text, 8);
}
export function npmSourceEntries(archive, integrity) {
  if (
    archive.length > MAX_ARCHIVE ||
    createHash("sha512").update(archive).digest("base64") !==
      integrity.replace(/^sha512-/, "")
  )
    fail("NPM_SOURCE_INTEGRITY_MISMATCH");
  const tar = gunzipSync(archive, { maxOutputLength: MAX_EXPANDED });
  const files = [],
    seen = new Set();
  let pendingPath;
  for (let offset = 0; offset + 512 <= tar.length; ) {
    const header = tar.subarray(offset, offset + 512);
    offset += 512;
    if (header.every((byte) => byte === 0)) break;
    const checksum = octal(header.subarray(148, 156));
    const actualChecksum = header.reduce(
      (sum, byte, index) => sum + (index >= 148 && index < 156 ? 32 : byte),
      0,
    );
    const size = octal(header.subarray(124, 136)),
      mode = octal(header.subarray(100, 108)),
      type = String.fromCharCode(header[156]);
    if (checksum !== actualChecksum || offset + size > tar.length)
      fail("NPM_ARCHIVE_HEADER_INVALID");
    const body = tar.subarray(offset, offset + size);
    offset += Math.ceil(size / 512) * 512;
    const prefix = tarString(header.subarray(345, 500));
    let name =
      pendingPath ??
      [prefix, tarString(header.subarray(0, 100))].filter(Boolean).join("/");
    pendingPath = undefined;
    if (type === "L") {
      pendingPath = tarString(body).replace(/\n$/, "");
      continue;
    }
    if (type === "x") {
      let cursor = 0;
      while (cursor < body.length) {
        const separator = body.indexOf(32, cursor),
          length = Number(body.subarray(cursor, separator).toString());
        if (
          separator < cursor ||
          !Number.isSafeInteger(length) ||
          length < 4 ||
          cursor + length > body.length ||
          body[cursor + length - 1] !== 10
        )
          fail("NPM_ARCHIVE_HEADER_INVALID");
        const record = body
          .subarray(separator + 1, cursor + length - 1)
          .toString("utf8");
        if (record.startsWith("path=")) pendingPath = record.slice(5);
        if (record.startsWith("linkpath=")) fail("NPM_ARCHIVE_LINK_REJECTED");
        cursor += length;
      }
      continue;
    }
    name = name.replace(/\/$/, "");
    if (name === "package" && type === "5") continue;
    if (
      !name.startsWith("package/") ||
      name.includes("\\") ||
      name.includes("\0") ||
      name.split("/").some((part) => !part || part === ".." || part === ".")
    )
      fail("NPM_ARCHIVE_PATH_REJECTED");
    const path = name.slice(8);
    if (path === "node_modules" || path.startsWith("node_modules/")) continue;
    if (type !== "0" && type !== "\0" && type !== "5")
      fail("NPM_ARCHIVE_LINK_REJECTED");
    if (type === "5") continue;
    if (seen.has(path)) fail("NPM_ARCHIVE_DUPLICATE_REJECTED");
    seen.add(path);
    files.push({ path, body, mode: mode & 0o111 ? 0o755 : 0o644 });
  }
  if (
    !files.some((file) => file.path === "bin/npm-cli.js") ||
    !files.some((file) => file.path === "lib/cli.js")
  )
    fail("NPM_SOURCE_INCOMPLETE");
  return files;
}
export function extractNpmSource(root, archive, source) {
  if (
    source.name !== "npm" ||
    source.version !== npmSourceVersion ||
    source.url !== npmSourceURL ||
    !/^sha512-[a-zA-Z0-9+/]{86}==$/.test(source.integrity)
  )
    fail("NPM_SOURCE_DESCRIPTOR_INVALID");
  if (
    lstatSync(root).isSymbolicLink() ||
    readdirSync(root).some(
      (name) => !["package.json", "package-lock.json"].includes(name),
    )
  )
    fail("NPM_SOURCE_DESTINATION_NOT_FRESH");
  const manifest = verifyLock(root, true),
    files = npmSourceEntries(archive, source.integrity);
  const upstream = JSON.parse(
    files.find((file) => file.path === "package.json")?.body.toString("utf8") ??
      "null",
  );
  if (
    upstream?.name !== source.name ||
    upstream?.version !== source.version ||
    entries(upstream.engines) !== entries(manifest.engines)
  )
    fail("NPM_SOURCE_VERSION_MISMATCH");
  const dependencies = { ...upstream.dependencies, ...npmSourceDependencies };
  if (
    JSON.stringify(Object.entries(dependencies).sort()) !==
    JSON.stringify(Object.entries(manifest.dependencies).sort())
  )
    fail("NPM_SOURCE_DEPENDENCIES_MISMATCH");
  for (const file of files) {
    if (
      ["package.json", "package-lock.json", "npm-shrinkwrap.json"].includes(
        file.path,
      )
    )
      continue;
    const destination = join(root, file.path);
    mkdirSync(dirname(destination), { recursive: true });
    writeFileSync(destination, file.body, { flag: "wx", mode: file.mode });
  }
}
export function verifyInstalled(root, sourceNpm = false) {
  const manifest = verifyLock(root, sourceNpm),
    versions = {};
  let visited = 0;
  function walk(directory) {
    if (!lstatSync(directory).isDirectory())
      fail("NPM_INSTALLED_LINK_REJECTED");
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      if (entry.name.startsWith(".")) continue;
      const path = join(directory, entry.name);
      if (!entry.isDirectory() || entry.isSymbolicLink())
        fail("NPM_INSTALLED_LINK_REJECTED");
      if (entry.name.startsWith("@")) {
        walk(path);
        continue;
      }
      if (++visited > 2000) fail("NPM_INSTALLED_TREE_EXCEEDS_BOUND");
      const pkg = json(join(path, "package.json"));
      if (!sourceNpm && pkg.name === "pnpm") fail("NPM_PNPM_WRAPPER_REJECTED");
      if (
        sourceNpm &&
        Object.hasOwn(npmSourceDependencies, pkg.name) &&
        (path !== join(root, "node_modules", pkg.name) ||
          pkg.version !== npmSourceDependencies[pkg.name])
      )
        fail("NPM_SOURCE_DEPENDENCIES_MISMATCH");
      checkVersion(pkg.name, pkg.version);
      if (securityFloors[pkg.name])
        (versions[pkg.name] ??= new Set()).add(pkg.version);
      if (readdirSync(path).includes("node_modules"))
        walk(join(path, "node_modules"));
    }
  }
  walk(join(root, "node_modules"));
  for (const [name, requested] of Object.entries(manifest.dependencies)) {
    const installed = json(join(root, "node_modules", name, "package.json"));
    const locked = json(join(root, "package-lock.json")).packages[
      `node_modules/${name}`
    ].version;
    if (
      installed.version !== locked ||
      (!sourceNpm && installed.version !== requested)
    )
      fail("NPM_INSTALLED_VERSION_MISMATCH");
  }
  if (sourceNpm) {
    const source = json(
      fileURLToPath(new URL("./npm-source.json", import.meta.url)),
    );
    verifyNpmPatchedFiles(root, npmPatchDescriptor(source), "after");
  }
  return Object.fromEntries(
    Object.entries(versions).map(([name, list]) => [name, [...list].sort()]),
  );
}
// Сверяет фактически установленный ELF перед публикацией команд.
export function verifyNativePnpm(root) {
  const specification = pnpmNativePackages[process.arch];
  if (process.platform !== "linux" || !specification)
    fail("NPM_NATIVE_PNPM_PLATFORM_INVALID");
  const directory = join(root, "node_modules", specification.name);
  if (!lstatSync(directory).isDirectory()) fail("NPM_INSTALLED_LINK_REJECTED");
  const pkg = json(join(directory, "package.json"));
  const binary = join(directory, "pnpm");
  const file = lstatSync(binary);
  if (
    pkg.name !== specification.name ||
    pkg.version !== pnpmVersion ||
    !file.isFile() ||
    (file.mode & 0o005) !== 0o005 ||
    (file.mode & 0o6002) !== 0 ||
    file.size < 64 ||
    file.size > 128 * 1024 * 1024 ||
    createHash("sha256").update(readFileSync(binary)).digest("hex") !==
      specification.sha256
  )
    fail("NPM_NATIVE_PNPM_BINARY_INVALID");
  return binary;
}

// Нативный бинарник не выбирает dlx по имени ссылки; обе команды делят одну обёртку.
function publishPnpmDlx(root) {
  const path = join(root, "pnpm-dlx");
  const script = '#!/bin/sh\nexec "$(dirname -- "$0")/pnpm" dlx "$@"\n';
  try {
    writeFileSync(path, script, { flag: "wx", mode: 0o555 });
  } catch (error) {
    if (error.code !== "EEXIST") throw error;
    const file = lstatSync(path);
    if (
      !file.isFile() ||
      file.size !== Buffer.byteLength(script) ||
      readFileSync(path, "utf8") !== script
    )
      fail("NPM_PUBLISH_COLLISION");
  }
  chmodSync(path, 0o555);
  return path;
}

function link(target, destination) {
  mkdirSync(dirname(destination), { recursive: true });
  try {
    if (!lstatSync(destination).isSymbolicLink()) fail("NPM_PUBLISH_COLLISION");
    unlinkSync(destination);
  } catch (error) {
    if (error.code !== "ENOENT") throw error;
  }
  symlinkSync(relative(dirname(destination), target), destination);
}
function binTarget(root, name, command) {
  const directory = join(root, "node_modules", name),
    pkg = json(join(directory, "package.json"));
  const path = typeof pkg.bin === "string" ? pkg.bin : pkg.bin?.[command];
  if (
    typeof path !== "string" ||
    path.startsWith("/") ||
    path.split("/").includes("..")
  )
    fail("NPM_BIN_TARGET_INVALID");
  const target = realpathSync(join(directory, path));
  if (!target.startsWith(realpathSync(directory) + "/"))
    fail("NPM_BIN_TARGET_INVALID");
  return target;
}
export function publishLinks(
  root,
  globalModules,
  globalBin,
  npmRoot = join(root, "npm-cli"),
) {
  const manifest = verifyLock(root);
  verifyInstalled(root);
  verifyInstalled(npmRoot, true);
  const nativePnpm = verifyNativePnpm(root);
  const pnpmDlx = publishPnpmDlx(root);
  chmodSync(nativePnpm, 0o555);
  for (const name of Object.keys(manifest.dependencies))
    link(join(root, "node_modules", name), join(globalModules, name));
  link(npmRoot, join(globalModules, "npm"));
  for (const [command, name] of Object.entries(commands)) {
    const target =
      name !== "pnpm"
        ? binTarget(root, name, command)
        : command === "pnpm" || command === "pn"
          ? nativePnpm
          : pnpmDlx;
    link(target, join(globalBin, command));
  }
  for (const command of ["npm", "npx"])
    link(join(npmRoot, "bin", `${command}-cli.js`), join(globalBin, command));
}
async function main() {
  const root = dirname(fileURLToPath(import.meta.url)),
    action = process.argv[2];
  if (process.argv.length !== 3 || root !== "/opt/kodex/npm-toolchain")
    fail("NPM_INSTALL_ARGUMENTS_INVALID");
  if (action === "prepare-npm") {
    verifyLock(root);
    verifyLock(join(root, "npm-cli"), true);
    const source = json(join(root, "npm-source.json"));
    if (source.url !== npmSourceURL) fail("NPM_SOURCE_DESCRIPTOR_INVALID");
    const response = await fetch(source.url, {
      redirect: "error",
      signal: AbortSignal.timeout(120000),
    });
    if (!response.ok) fail("NPM_SOURCE_FETCH_FAILED");
    const parts = [];
    let size = 0;
    for await (const part of response.body) {
      size += part.length;
      if (size > MAX_ARCHIVE) fail("NPM_SOURCE_EXCEEDS_BOUND");
      parts.push(part);
    }
    extractNpmSource(join(root, "npm-cli"), Buffer.concat(parts), source);
  } else if (action === "apply-npm-patches") {
    applyNpmPatches(
      join(root, "npm-cli"),
      readFileSync(join(root, "npm-tar8.patch")),
      json(join(root, "npm-source.json")),
    );
  } else if (action === "verify") {
    verifyNativePnpm(root);
    console.log(
      JSON.stringify({
        tools: { ...verifyInstalled(root), pnpm: [pnpmVersion] },
        npm: verifyInstalled(join(root, "npm-cli"), true),
      }),
    );
  } else if (action === "publish-links")
    publishLinks(root, "/usr/local/lib/node_modules", "/usr/local/bin");
  else fail("NPM_INSTALL_ARGUMENTS_INVALID");
}
if (
  process.argv[1] &&
  resolve(process.argv[1]) === fileURLToPath(import.meta.url)
)
  main().catch(() => {
    console.error("NPM_TOOLCHAIN_INSTALL_FAILED");
    process.exitCode = 1;
  });
