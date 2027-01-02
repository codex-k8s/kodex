import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { gzipSync } from "node:zlib";
import {
  mkdtempSync,
  mkdirSync,
  readFileSync,
  writeFileSync,
  rmSync,
  existsSync,
  symlinkSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import {
  applyNpmPatches,
  checkVersion,
  commands,
  extractNpmSource,
  npmSourceEntries,
  securityFloors,
  verifyLock,
  verifyInstalled,
  verifyNativePnpm,
} from "./install.mjs";

const root = fileURLToPath(new URL("./", import.meta.url));
const npmSource = JSON.parse(readFileSync(join(root, "npm-source.json")));
const dockerfile = readFileSync(
  new URL("../Dockerfile", import.meta.url),
  "utf8",
);

function assertNonRootNpmPublication(source) {
  const publication = source.indexOf(
    "RUN chmod 0444 /opt/kodex/npm-toolchain/package.json",
  );
  const finalUser = source.lastIndexOf("USER 10001:10001");
  assert.ok(
    publication >
      source.lastIndexOf(
        'RUN ["/kodex-go-toolchain-guard", "install", "services", "/usr/local/go/bin/go"]',
      ),
  );
  assert.ok(finalUser > publication);
  const statement = source
    .slice(publication, finalUser)
    .replace(/\\\n\s*/g, " ")
    .replace(/\s+/g, " ");
  assert.match(
    statement,
    /RUN chmod 0444 \/opt\/kodex\/npm-toolchain\/package\.json \/opt\/kodex\/npm-toolchain\/package-lock\.json \/opt\/kodex\/npm-toolchain\/npm-cli\/package\.json \/opt\/kodex\/npm-toolchain\/npm-cli\/package-lock\.json\s+&&/,
  );
  assert.match(
    statement,
    /runuser -u kodex -- env -i PATH=\/usr\/local\/bin:\/usr\/bin:\/bin HOME=\/nonexistent\s+NPM_CONFIG_LOGS_MAX=0 NPM_CONFIG_UPDATE_NOTIFIER=false npm --version/,
  );
  assert.match(
    statement,
    /node -p 'require\("\/opt\/kodex\/npm-toolchain\/npm-cli\/package\.json"\)\.version'/,
  );
  assert.match(statement, /npm --version\)" = "\$\(node -p/);
  assert.doesNotMatch(
    statement,
    /chmod\s+-R|chown|\/run\/secrets|\|\|\s*(true|:)/,
  );
}

test("публикует публичные npm manifest/lock как read-only и проверяет actual non-root version", () => {
  assertNonRootNpmPublication(dockerfile);
});

test("закрыто обнаруживает потерю mode, non-root identity и version equality", () => {
  for (const [before, after] of [
    [
      "RUN chmod 0444 /opt/kodex/npm-toolchain/package.json",
      "RUN chmod 0600 /opt/kodex/npm-toolchain/package.json",
    ],
    [
      "RUN chmod 0444 /opt/kodex/npm-toolchain/package.json",
      "RUN chmod 0777 /opt/kodex/npm-toolchain/package.json",
    ],
    ['&& test "$(runuser -u kodex -- env -i', '&& test "$(env -i'],
    ["NPM_CONFIG_LOGS_MAX=0", "NPM_CONFIG_LOGS_MAX=10"],
    [
      'NPM_CONFIG_UPDATE_NOTIFIER=false npm --version)" =',
      'NPM_CONFIG_UPDATE_NOTIFIER=false npm --version)" !=',
    ],
    [
      'require("/opt/kodex/npm-toolchain/npm-cli/package.json").version',
      '"12.2.0"',
    ],
  ]) {
    assert.notEqual(dockerfile.replace(before, after), dockerfile);
    assert.throws(() =>
      assertNonRootNpmPublication(dockerfile.replace(before, after)),
    );
  }
});

function archive(entries) {
  const parts = [];
  for (const [name, body, type = "0"] of entries) {
    const bytes = Buffer.from(body),
      header = Buffer.alloc(512);
    header.write(name, 0, 100);
    header.write("0000644\0", 100, 8);
    header.write(`${bytes.length.toString(8).padStart(11, "0")}\0`, 124, 12);
    header.fill(32, 148, 156);
    header.write(type, 156, 1);
    header.write("ustar\0", 257, 6);
    header.write(
      `${header
        .reduce((sum, byte) => sum + byte, 0)
        .toString(8)
        .padStart(6, "0")}\0 `,
      148,
      8,
    );
    parts.push(header, bytes, Buffer.alloc((512 - (bytes.length % 512)) % 512));
  }
  const bytes = gzipSync(Buffer.concat([...parts, Buffer.alloc(1024)]));
  return {
    bytes,
    integrity: `sha512-${createHash("sha512").update(bytes).digest("base64")}`,
  };
}
const base = [
  ["package/bin/npm-cli.js", "upstream npm CLI"],
  ["package/lib/cli.js", "upstream npm library"],
];
function temporary(action) {
  const directory = mkdtempSync(join(tmpdir(), "kodex-npm-unit-"));
  try {
    return action(directory);
  } finally {
    rmSync(directory, { recursive: true });
  }
}
for (const [name, floor] of [
  ...Object.entries(securityFloors),
  ["undici", "8.12.2"],
]) {
  test(`принимает exact fix ${name}, закрыто отклоняет прежнюю версию`, () => {
    const old = floor.split(".").map(Number);
    if (old[2] > 0) old[2]--;
    else if (old[1] > 0) old[1]--;
    else old[0]--;
    assert.throws(
      () => checkVersion(name, old.join(".")),
      /NPM_SECURITY_VERSION_REJECTED/,
    );
    assert.throws(
      () => checkVersion(name, `${floor}-rc.1`),
      /NPM_SECURITY_VERSION_REJECTED/,
    );
    assert.doesNotThrow(() => checkVersion(name, floor));
  });
}
test("сохраняет инструменты роли без встроенного Codex CLI", () => {
  assert.doesNotThrow(() => verifyLock(root));
  assert.equal(commands.codex, undefined);
  assert.doesNotThrow(() => verifyLock(join(root, "npm-cli"), true));
  for (const command of [
    "tsc",
    "vite",
    "vue-tsc",
    "vitest",
    "eslint",
    "prettier",
    "pnpm",
    "pn",
    "pnpx",
    "pnx",
    "yarn",
    "openapi-ts",
    "wscat",
    "playwright",
    "playwright-mcp",
    "wait-on",
  ])
    assert.ok(commands[command]);
});

function installedFixture(directory) {
  const manifest = JSON.parse(readFileSync(join(root, "package.json")));
  for (const file of ["package.json", "package-lock.json"])
    writeFileSync(join(directory, file), readFileSync(join(root, file)));
  for (const [name, version] of Object.entries(manifest.dependencies)) {
    const path = join(directory, "node_modules", name);
    mkdirSync(path, { recursive: true });
    writeFileSync(
      join(path, "package.json"),
      JSON.stringify({ name, version }),
    );
  }
  const nested = join(directory, "node_modules/wscat/node_modules");
  for (const [name, version] of [
    ["tar", "8.1.7"],
    ["undici", "6.29.1"],
  ]) {
    mkdirSync(join(nested, name), { recursive: true });
    writeFileSync(
      join(nested, name, "package.json"),
      JSON.stringify({ name, version }),
    );
  }
  return nested;
}

test("проверяет версии фактически установленных вложенных зависимостей", () =>
  temporary((directory) => {
    installedFixture(directory);
    const versions = verifyInstalled(directory);
    assert.deepEqual(versions.tar, ["8.1.7"]);
    assert.deepEqual(versions.undici, ["6.29.1"]);
  }));

for (const [name, version] of [
  ["axios", "1.20.0"],
  ["cross-spawn", "7.1.0"],
  ["js-yaml", "4.3.2"],
  ["tar", "7.5.22"],
  ["undici", "6.27.0"],
  ["vite", "8.1.6"],
  ["ws", "8.23.0"],
]) {
  test(`отклоняет уязвимый вложенный ${name} ${version} при исправном root lock`, () =>
    temporary((directory) => {
      const nested = installedFixture(directory);
      mkdirSync(join(nested, name), { recursive: true });
      writeFileSync(
        join(nested, name, "package.json"),
        JSON.stringify({ name, version }),
      );
      assert.throws(
        () => verifyInstalled(directory),
        /NPM_SECURITY_VERSION_REJECTED/,
      );
    }));
}

for (const suffix of ["node_modules", "node_modules/tar"]) {
  test(`отклоняет symlink вместо вложенного каталога ${suffix}`, () =>
    temporary((directory) => {
      installedFixture(directory);
      const path = join(directory, "node_modules/wscat", suffix);
      rmSync(path, { recursive: true });
      symlinkSync(directory, path);
      assert.throws(
        () => verifyInstalled(directory),
        /NPM_INSTALLED_LINK_REJECTED/,
      );
    }));
}

test("закрепляет нативные платформенные пакеты pnpm и отклоняет старую JS-обёртку", () =>
  temporary((directory) => {
    installedFixture(directory);
    const lockPath = join(directory, "package-lock.json");
    const lock = JSON.parse(readFileSync(lockPath));
    const key = "node_modules/@pnpm/exe.linux-x64";
    assert.equal(lock.packages[key].version, "12.28.0");
    lock.packages[key].cpu = ["arm64"];
    writeFileSync(lockPath, JSON.stringify(lock));
    assert.throws(() => verifyLock(directory), /NPM_NATIVE_PNPM_LOCK_INVALID/);
    writeFileSync(lockPath, readFileSync(join(root, "package-lock.json")));
    const wrapper = join(directory, "node_modules/pnpm");
    mkdirSync(wrapper);
    writeFileSync(
      join(wrapper, "package.json"),
      '{"name":"pnpm","version":"11.28.11"}',
    );
    assert.throws(
      () => verifyInstalled(directory),
      /NPM_PNPM_WRAPPER_REJECTED/,
    );
  }));

test(
  "отклоняет подмену установленного исполняемого файла pnpm",
  {
    skip:
      process.platform !== "linux" || !["x64", "arm64"].includes(process.arch),
  },
  () =>
    temporary((directory) => {
      const name = `@pnpm/exe.linux-${process.arch}`;
      const binary = join(directory, "node_modules", name, "pnpm");
      mkdirSync(join(directory, "node_modules", name), { recursive: true });
      writeFileSync(
        join(directory, "node_modules", name, "package.json"),
        JSON.stringify({ name, version: "12.28.0" }),
      );
      writeFileSync(binary, Buffer.alloc(128), { mode: 0o755 });
      assert.throws(
        () => verifyNativePnpm(directory),
        /NPM_NATIVE_PNPM_BINARY_INVALID/,
      );
      rmSync(binary);
      symlinkSync(
        join(directory, "node_modules", name, "package.json"),
        binary,
      );
      assert.throws(
        () => verifyNativePnpm(directory),
        /NPM_NATIVE_PNPM_BINARY_INVALID/,
      );
    }),
);
test("проверяет digest до использования source", () => {
  const { bytes } = archive(base);
  assert.throws(
    () => npmSourceEntries(bytes, `sha512-${"A".repeat(86)}==`),
    /NPM_SOURCE_INTEGRITY_MISMATCH/,
  );
});
test("проверяет зафиксированный diff и применяет его после npm ci до запуска CLI", () => {
  const patch = readFileSync(join(root, "npm-tar8.patch"));
  assert.equal(sha256(patch), npmSource.patch.sha256);
  const install = dockerfile.indexOf(
    "npm ci --prefix /opt/kodex/npm-toolchain/npm-cli ",
  );
  const apply = dockerfile.indexOf(
    "node /opt/kodex/npm-toolchain/install.mjs apply-npm-patches",
  );
  assert.ok(install > 0 && apply > install);
  assert.ok(
    dockerfile.indexOf(
      "node /opt/kodex/npm-toolchain/npm-cli/bin/npm-cli.js uninstall",
    ) > apply,
  );
});
test("отклоняет tar 7 в закреплённом дереве зависимостей npm CLI", () =>
  temporary((directory) => {
    for (const file of ["package.json", "package-lock.json"])
      writeFileSync(
        join(directory, file),
        readFileSync(join(root, "npm-cli", file)),
      );
    const lockPath = join(directory, "package-lock.json");
    const lock = JSON.parse(readFileSync(lockPath));
    lock.packages["node_modules/pacote/node_modules/tar"] = {
      ...lock.packages["node_modules/tar"],
      version: "7.5.22",
    };
    writeFileSync(lockPath, JSON.stringify(lock));
    assert.throws(
      () => verifyLock(directory, true),
      /NPM_SOURCE_DEPENDENCIES_MISMATCH/,
    );
  }));
function sha256(body) {
  return createHash("sha256").update(body).digest("hex");
}
function patchFixture(directory) {
  const paths = Object.keys(npmSource.patch.files);
  const files = Object.fromEntries(
    paths.map((path) => {
      mkdirSync(join(directory, path, ".."), { recursive: true });
      writeFileSync(join(directory, path), "original\n");
      return [
        path,
        { before: sha256("original\n"), after: sha256("ported\n") },
      ];
    }),
  );
  const contents = Buffer.from(
    paths
      .map(
        (path) =>
          `diff --git a/${path} b/${path}\n--- a/${path}\n+++ b/${path}\n@@ -1 +1 @@\n-original\n+ported\n`,
      )
      .join(""),
  );
  return {
    paths,
    contents,
    source: { patch: { files, sha256: sha256(contents) } },
  };
}
test("сверяет все исходные и итоговые байты при применении diff", () =>
  temporary((directory) => {
    const { paths, contents, source } = patchFixture(directory);
    applyNpmPatches(directory, contents, source);
    for (const path of paths)
      assert.equal(readFileSync(join(directory, path), "utf8"), "ported\n");
    assert.throws(
      () => applyNpmPatches(directory, contents, source),
      /NPM_PATCH_FILE_MISMATCH/,
    );
  }));
test("отклоняет чужой digest, путь и файл до записи", () =>
  temporary((directory) => {
    const { paths, contents, source } = patchFixture(directory);
    const altered = Buffer.from(
      contents.toString("utf8").replaceAll(paths[0], "outside.js"),
    );
    assert.throws(
      () => applyNpmPatches(directory, altered, source),
      /NPM_PATCH_INTEGRITY_MISMATCH/,
    );
    assert.throws(
      () =>
        applyNpmPatches(directory, altered, {
          patch: { ...source.patch, sha256: sha256(altered) },
        }),
      /NPM_PATCH_PATHS_INVALID/,
    );
    const target = join(directory, paths[0]);
    rmSync(target);
    symlinkSync(join(directory, paths[1]), target);
    assert.throws(
      () => applyNpmPatches(directory, contents, source),
      /NPM_PATCH_FILE_INVALID/,
    );
    assert.equal(readFileSync(join(directory, paths[1]), "utf8"), "original\n");
    assert.equal(existsSync(join(directory, "outside.js")), false);
  }));
for (const path of [
  "package/../outside",
  "/outside",
  "package/a/../../outside",
  "package/a\\outside",
  "package//outside",
]) {
  test(`отклоняет traversal ${path} до файлового эффекта`, () => {
    const { bytes, integrity } = archive([...base, [path, "unsafe"]]);
    assert.throws(
      () => npmSourceEntries(bytes, integrity),
      /NPM_ARCHIVE_PATH_REJECTED/,
    );
  });
}
for (const type of ["1", "2"]) {
  test(`не материализует source link type ${type}`, () => {
    const { bytes, integrity } = archive([
      ...base,
      ["package/evil", "unsafe", type],
    ]);
    assert.throws(
      () => npmSourceEntries(bytes, integrity),
      /NPM_ARCHIVE_LINK_REJECTED/,
    );
  });
}
test("не переносит bundled node_modules и upstream shrinkwrap в новый source project", () =>
  temporary((directory) => {
    const manifest = JSON.parse(
      readFileSync(join(root, "npm-cli/package.json")),
    );
    for (const file of ["package.json", "package-lock.json"])
      writeFileSync(
        join(directory, file),
        readFileSync(join(root, "npm-cli", file)),
      );
    const upstream = {
      ...manifest,
      dependencies: { ...manifest.dependencies, tar: "^7.5.22" },
    };
    const { bytes, integrity } = archive([
      ...base,
      ["package/package.json", JSON.stringify(upstream)],
      ["package/npm-shrinkwrap.json", "unpatched lock"],
      ["package/node_modules/brace-expansion/package.json", "unpatched bundle"],
    ]);
    extractNpmSource(directory, bytes, {
      ...npmSource,
      integrity,
    });
    assert.equal(
      readFileSync(join(directory, "bin/npm-cli.js"), "utf8"),
      "upstream npm CLI",
    );
    assert.equal(existsSync(join(directory, "node_modules")), false);
    assert.equal(existsSync(join(directory, "npm-shrinkwrap.json")), false);
    assert.deepEqual(
      JSON.parse(readFileSync(join(directory, "package.json"))),
      manifest,
    );
  }));
test("отклоняет другую версию upstream до записи source", () =>
  temporary((directory) => {
    const manifest = JSON.parse(
      readFileSync(join(root, "npm-cli/package.json")),
    );
    for (const file of ["package.json", "package-lock.json"])
      writeFileSync(
        join(directory, file),
        readFileSync(join(root, "npm-cli", file)),
      );
    const upstream = { ...manifest, version: "11.21.0" };
    const { bytes, integrity } = archive([
      ...base,
      ["package/package.json", JSON.stringify(upstream)],
    ]);
    assert.throws(
      () =>
        extractNpmSource(directory, bytes, {
          ...npmSource,
          integrity,
        }),
      /NPM_SOURCE_VERSION_MISMATCH/,
    );
    assert.equal(existsSync(join(directory, "bin")), false);
  }));

test("отклоняет stale lock и новый source в symlink destination", () =>
  temporary((directory) => {
    for (const file of ["package.json", "package-lock.json"])
      writeFileSync(
        join(directory, file),
        readFileSync(join(root, "npm-cli", file)),
      );
    const lock = JSON.parse(readFileSync(join(directory, "package-lock.json")));
    lock.packages[""].dependencies.tar = "7.5.16";
    writeFileSync(join(directory, "package-lock.json"), JSON.stringify(lock));
    assert.throws(() => verifyLock(directory, true), /NPM_LOCK_MISMATCH/);
    const alias = `${directory}-link`;
    symlinkSync(directory, alias);
    try {
      assert.throws(
        () =>
          extractNpmSource(
            alias,
            Buffer.alloc(0),
            JSON.parse(readFileSync(join(root, "npm-source.json"))),
          ),
        /NPM_SOURCE_DESTINATION_NOT_FRESH/,
      );
    } finally {
      rmSync(alias);
    }
  }));
