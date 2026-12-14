import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import {
  chmodSync,
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";

const exec = promisify(execFile);
const name = "kodex-npm-compat";
const pinnedVersion = "1.0.0";
const cli = process.env.KODEX_TEST_NPM_CLI
  ? resolve(process.env.KODEX_TEST_NPM_CLI)
  : fileURLToPath(new URL("./npm-cli/bin/npm-cli.js", import.meta.url));

function writeJson(file, value) {
  writeFileSync(file, JSON.stringify(value));
}

async function packageFixture(root, version) {
  const directory = join(root, version),
    content = join(directory, "package"),
    file = join(directory, `${name}-${version}.tgz`);
  mkdirSync(join(content, "bin"), { recursive: true });
  const manifest = {
    name,
    version,
    bin: { [name]: "bin/fixture.js" },
    scripts: {
      postinstall:
        "node -e \"require('fs').writeFileSync('postinstall-ran','yes')\"",
    },
  };
  writeJson(join(content, "package.json"), manifest);
  const bin = join(content, "bin/fixture.js");
  writeFileSync(bin, '#!/usr/bin/env node\nconsole.log("fixture-ok");\n');
  chmodSync(bin, 0o755);
  writeFileSync(join(content, "данные.txt"), version);
  writeFileSync(join(content, "sample.dat"), Buffer.alloc(2 * 1024 * 1024));
  await exec("/usr/bin/tar", ["-czf", file, "-C", directory, "package"]);
  const bytes = readFileSync(file);
  return {
    manifest,
    content,
    file,
    bytes,
    integrity: `sha512-${createHash("sha512").update(bytes).digest("base64")}`,
  };
}

test(
  "npm CLI сохраняет нормальную работу с закреплёнными пакетами tar",
  { timeout: 90000 },
  async (t) => {
    const root = mkdtempSync(join(tmpdir(), "kodex-npm-compat-")),
      first = await packageFixture(root, pinnedVersion),
      second = await packageFixture(root, "1.1.0");
    t.after(() => rmSync(root, { force: true, recursive: true }));
    const server = createServer((request, response) => {
      if (request.url === `/${name}`) {
        response.setHeader("Content-Type", "application/json");
        response.end(JSON.stringify(packument));
        return;
      }
      const fixture = [first, second].find(
        ({ manifest }) =>
          request.url === `/${name}/-/${name}-${manifest.version}.tgz`,
      );
      if (!fixture) response.writeHead(404).end();
      else response.end(fixture.bytes);
    });
    t.after(() => server.close());
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    const registry = `http://127.0.0.1:${server.address().port}`;
    const packument = {
      name,
      "dist-tags": { latest: second.manifest.version },
      versions: Object.fromEntries(
        [first, second].map((fixture) => {
          const { version } = fixture.manifest;
          return [
            version,
            {
              ...fixture.manifest,
              dist: {
                tarball: `${registry}/${name}/-/${name}-${version}.tgz`,
                integrity: fixture.integrity,
              },
            },
          ];
        }),
      ),
    };
    const userConfig = join(root, "user.npmrc"),
      globalConfig = join(root, "global.npmrc"),
      toolBin = join(root, "bin"),
      app = join(root, "app"),
      output = join(root, "packs"),
      prefix = join(root, "prefix");
    writeFileSync(userConfig, "");
    writeFileSync(globalConfig, "");
    for (const dir of [app, output, prefix, toolBin]) mkdirSync(dir);
    symlinkSync(process.execPath, join(toolBin, "node"));
    writeJson(join(app, "package.json"), {
      name: "fixture-app",
      version: pinnedVersion,
    });
    const settings = {
      PATH: `${toolBin}:/usr/bin:/bin`,
      npm_config_registry: registry,
      npm_config_userconfig: userConfig,
      npm_config_globalconfig: globalConfig,
      npm_config_cache: join(root, "cache"),
      npm_config_update_notifier: "false",
    };
    function npm(cwd, ...args) {
      return exec(process.execPath, [cli, "--no-audit", "--no-fund", ...args], {
        cwd,
        env: settings,
        timeout: 12000,
      });
    }
    const lock = join(app, "package-lock.json"),
      installed = join(app, "node_modules", name);
    assert.equal((await npm(app, "--version")).stdout.trim(), "12.2.3");
    await t.test("install и запрет postinstall по умолчанию", async () => {
      await npm(app, "install", `${name}@${pinnedVersion}`, "--save-exact");
      assert.equal(
        JSON.parse(readFileSync(join(installed, "package.json"))).version,
        pinnedVersion,
      );
      assert.equal(existsSync(join(installed, "postinstall-ran")), false);
    });
    const validLock = readFileSync(lock);
    await t.test("ci сохраняет lockfile", async () => {
      await npm(app, "ci", "--ignore-scripts");
      assert.deepEqual(readFileSync(lock), validLock);
    });
    await t.test("ci использует тёплый кеш без сети", async () => {
      await npm(app, "ci", "--offline", "--ignore-scripts");
      assert.deepEqual(readFileSync(lock), validLock);
    });
    await t.test("cache verify", async () => {
      await npm(app, "cache", "verify");
    });
    await t.test("diff двух архивов из реестра", async () => {
      const { stdout } = await npm(
        app,
        "diff",
        `--diff=${name}@1.0.0`,
        `--diff=${name}@1.1.0`,
        "--diff-name-only",
      );
      assert.match(stdout, /^package.json$/m);
    });
    await t.test("pack с UTF-8 путём и файлом размером 2 MiB", async () => {
      await npm(
        first.content,
        "pack",
        "--ignore-scripts",
        "--pack-destination",
        output,
      );
      const { stdout } = await exec("/usr/bin/tar", [
        "-tzf",
        join(output, `${name}-${pinnedVersion}.tgz`),
      ]);
      assert.match(stdout, /^package\/данные.txt$/m);
      assert.match(stdout, /^package\/sample.dat$/m);
    });
    await t.test("install локального tarball", async () => {
      const local = join(root, "local");
      mkdirSync(local);
      writeJson(join(local, "package.json"), {
        name: "fixture-local",
        version: pinnedVersion,
      });
      await npm(local, "install", first.file, "--ignore-scripts");
      assert.equal(
        lstatSync(join(local, "node_modules", name, "sample.dat")).size,
        2 * 1024 * 1024,
      );
    });
    await t.test("global bin с --ignore-scripts", async () => {
      await npm(
        app,
        "install",
        "--global",
        "--prefix",
        prefix,
        first.file,
        "--ignore-scripts",
      );
      const { stdout } = await exec(join(prefix, "bin", name), {
        env: settings,
      });
      assert.equal(stdout.trim(), "fixture-ok");
      assert.equal(
        existsSync(
          join(prefix, "lib", "node_modules", name, "postinstall-ran"),
        ),
        false,
      );
    });
    await t.test("workspace install, ci и pack", async () => {
      const ws = join(root, "workspace"),
        member = join(ws, "packages", "member");
      mkdirSync(member, { recursive: true });
      writeJson(join(ws, "package.json"), {
        name: "fixture-workspace",
        private: true,
        workspaces: ["packages/*"],
      });
      writeJson(join(member, "package.json"), {
        name: "fixture-member",
        version: pinnedVersion,
        dependencies: { [name]: pinnedVersion },
      });
      await npm(ws, "install", "--ignore-scripts");
      await npm(ws, "ci", "--ignore-scripts");
      assert.ok(
        lstatSync(join(ws, "node_modules", "fixture-member")).isSymbolicLink(),
      );
      await npm(
        ws,
        "pack",
        "-w",
        "fixture-member",
        "--ignore-scripts",
        "--pack-destination",
        output,
      );
      assert.ok(
        existsSync(join(output, `fixture-member-${pinnedVersion}.tgz`)),
      );
    });
    await t.test(
      "проверка SHA-512 при установке и повтор после восстановления",
      async () => {
        const changed = JSON.parse(validLock);
        changed.packages[`node_modules/${name}`].integrity =
          `sha512-${Buffer.alloc(64).toString("base64")}`;
        writeJson(lock, changed);
        await assert.rejects(
          npm(app, "ci", "--ignore-scripts", "--fetch-retries=0"),
          /EINTEGRITY/,
        );
        writeFileSync(lock, validLock);
        await npm(app, "ci", "--offline", "--ignore-scripts");
      },
    );
  },
);
