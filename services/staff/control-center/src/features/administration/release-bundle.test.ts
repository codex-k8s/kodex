import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { createI18n } from "vue-i18n";
import ReleaseUpdatePanelEvidence from "./ReleaseUpdatePanelEvidence.vue";
import { spawnSync } from "node:child_process";
import {
  createHash,
  createPublicKey,
  generateKeyPairSync,
  sign,
} from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { describe, expect, it, vi } from "vitest";
import { reportCandidate, verifyReleaseBundle } from "./release-bundle";
import { publisher, components } from "./release-bundle-policy";

const release = resolve("../../../tools/release");
const cli = join(release, "check-update.mjs");
const source = "a".repeat(40);
const tag = "v1.2.3";
const profile = "web-only";
const heads = {
  "control-plane": 10,
  "internal-rpc-authority": 2,
  "email-bridge": 3,
};
const digest = "sha256:" + "b".repeat(64);
const prefix = "kodex";
const pull = "registry.invalid";

function sha(bytes: string | Uint8Array) {
  return createHash("sha256").update(bytes).digest("hex");
}

// Закрытая часть одноразовой пары не покидает память теста.
// В приложении нет подмены издателя по параметрам вызова или из файла.
vi.mock("./release-bundle-policy", async (load) => {
  const policy = await load<typeof import("./release-bundle-policy")>();
  return { ...policy, publisher: { ...policy.publisher } };
});
const { privateKey, publicKey } = generateKeyPairSync("ed25519");
const der = publicKey.export({ format: "der", type: "spki" });
Object.assign(publisher, { spki: der.toString("base64"), sha256: sha(der) });

function imageLock() {
  const role = prefix + "/role-image-inputs";
  return {
    schema_version: 2,
    source_sha: source,
    profile,
    schema_heads: { ...heads },
    build_run_id: "local",
    registry: { push: pull, node_pull: pull, repository_prefix: prefix },
    role_base_runtime_engine: "opencode",
    images: components.map((component) => ({
      component,
      repository: prefix + "/" + component,
      digest,
      pull_ref: pull + "/" + prefix + "/" + component + "@" + digest,
    })),
    external_images: [
      {
        component: "admission-tools",
        digest,
        pull_ref: pull + "/tools@" + digest,
      },
    ],
    role_image_input: {
      repository: role,
      manifest_digest: digest,
      payload_sha256: "d".repeat(64),
      source_sha256: "e".repeat(64),
      pull_ref: pull + "/" + role + "@" + digest,
    },
  };
}

function bundle(lock: unknown = imageLock(), change = (text: string) => text) {
  const lockText = typeof lock === "string" ? lock : JSON.stringify(lock);
  const manifest = change(
    JSON.stringify({
      schema: "kodex.update-manifest/v1",
      repository: "codex-k8s/kodex",
      tag,
      sourceSHA: source,
      profile,
      schemaHeads: heads,
      releaseLockSHA256: sha(lockText),
    }),
  );
  const signature = sign(null, Buffer.from(manifest), privateKey);
  return [
    new File([lockText], "release-lock.json"),
    new File([manifest], "release-manifest.json"),
    new File([new Uint8Array(signature)], "release-manifest.sig"),
  ] as const;
}

async function cliVerify(files: readonly File[]) {
  const directory = mkdtempSync(join(tmpdir(), "kodex-bundle-check-"));
  function write(name: string, bytes: string | Uint8Array) {
    const path = join(directory, name);
    writeFileSync(path, bytes, { mode: 0o600, flag: "wx" });
    return path;
  }
  try {
    for (const file of files)
      write(file.name, new Uint8Array(await file.arrayBuffer()));
    return spawnSync(
      process.execPath,
      [
        cli,
        "verify",
        "--tag",
        tag,
        "--source-sha",
        source,
        "--manifest",
        join(directory, "release-manifest.json"),
        "--signature",
        join(directory, "release-manifest.sig"),
        "--release-lock",
        join(directory, "release-lock.json"),
        "--installed",
        write(
          "installation.json",
          JSON.stringify({ tag: "v1.2.2", profile, schemaHeads: heads }),
        ),
        "--public-key",
        write("test.pem", publicKey.export({ format: "pem", type: "spki" })),
        "--signer-sha256",
        publisher.sha256,
      ],
      { env: { PATH: process.env.PATH }, encoding: "utf8", timeout: 8000 },
    );
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}

describe("проверка комплекта релиза", () => {
  it("закрепляет тот же открытый ключ и состав, что и CLI", async () => {
    const policy = await vi.importActual<
      typeof import("./release-bundle-policy")
    >("./release-bundle-policy");
    const official = createPublicKey(
      readFileSync(join(release, "publisher-key.pem")),
    );
    const bytes = official.export({ format: "der", type: "spki" });
    expect(official.asymmetricKeyType).toBe("ed25519");
    expect(policy.publisher.spki === bytes.toString("base64")).toBe(true);
    expect(policy.publisher.sha256 === sha(bytes)).toBe(true);
    expect(
      readFileSync(cli, "utf8").includes(
        'const publisherKeySHA256 = "' + sha(bytes) + '"',
      ),
    ).toBe(true);
    const images = JSON.parse(
      readFileSync(join(release, "images.json"), "utf8"),
    ) as { schema_version: number; images: { component: string }[] };
    expect(images.schema_version).toBe(2);
    expect(components).toEqual(images.images.map((image) => image.component));
    expect(new Set(components).size).toBe(components.length);
  });
  it("сверяет с CLI один подписанный набор и его точные контрольные суммы", async () => {
    const files = bundle(imageLock(), (text) => text + "\n");
    const checked = await verifyReleaseBundle(files, tag, source);
    const cliResult = await cliVerify(files);
    expect(cliResult.status, cliResult.stderr).toBe(0);
    const output = JSON.parse(cliResult.stdout) as {
      candidate: unknown;
      status: string;
    };
    expect(output.status).toBe("SAME_SCHEMA_CANDIDATE");
    expect(checked).toEqual({
      ok: true,
      manifest: output.candidate,
      manifestSHA256: sha(await files[1].text()),
      signatureSHA256: sha(new Uint8Array(await files[2].arrayBuffer())),
    });
  });
  it("выводит проверенный комплект для оператора на обоих языках и сохраняет ограничение отчёта", async () => {
    const files = bundle();
    const result = await verifyReleaseBundle(files, tag, source);
    if (!result.ok) throw new Error("Rejected test fixture");
    for (const locale of ["ru", "en"] as const) {
      const status = locale === "ru" ? "PROFILE_MISMATCH" : undefined;
      const app = createSSRApp({
        render: () =>
          h(ReleaseUpdatePanelEvidence, { result, reportStatus: status }),
      });
      app.use(createI18n({ legacy: false, locale }));
      const html = await renderToString(app);
      expect(html).toContain(result.manifest.tag);
      expect(html).toContain(result.manifest.sourceSHA);
      expect(html).toContain(result.manifest.profile);
      expect(html).toContain(
        [
          result.manifestSHA256 + "  release-manifest.json",
          result.signatureSHA256 + "  release-manifest.sig",
          result.manifest.releaseLockSHA256 + "  release-lock.json",
        ].join("\n"),
      );
      if (locale === "ru") {
        expect(html).toContain("Тег совпал с отчётом");
        expect(html).toContain("не снимает ограничений из отчёта");
      } else expect(html).toContain("No comparison with a report was made.");
    }
  });
  it("проверяет рецепт сборки и профиль с Mattermost по тем же правилам CLI", async () => {
    const recipe = {
      schema: "kodex.build-recipe/v1",
      source_sha: "d".repeat(40),
      application_source_sha: source,
      files: [
        {
          path: "services/jobs/agent-runner/Dockerfile",
          sha256: "e".repeat(64),
        },
      ],
    };
    const lock = {
      ...imageLock(),
      profile: "web-with-mattermost",
      build_recipe: recipe,
    };
    const files = bundle(lock, (text) => text.replace(profile, lock.profile));
    const cliResult = await cliVerify(files);
    expect(cliResult.status, cliResult.stderr).toBe(0);
    expect(JSON.parse(cliResult.stdout) as unknown).toMatchObject({
      status: "PROFILE_MISMATCH",
    });
    expect(await verifyReleaseBundle(files, tag, source)).toMatchObject({
      ok: true,
      manifest: { profile: lock.profile },
    });
    const invalid = bundle(
      { ...lock, build_recipe: { ...recipe, files: [] } },
      (text) => text.replace(profile, lock.profile),
    );
    expect(await verifyReleaseBundle(invalid, tag, source)).toEqual({
      ok: false,
      reason: "lock",
    });
  });
  it("вместе с CLI отклоняет подписанную ссылку на посторонний образ", async () => {
    const lock = imageLock();
    const [image] = lock.images;
    if (!image) throw new Error("Missing test image");
    image.pull_ref = "other.invalid/" + image.repository + "@" + digest;
    const files = bundle(lock);
    expect(await verifyReleaseBundle(files, tag, source)).toEqual({
      ok: false,
      reason: "lock",
    });
    expect((await cliVerify(files)).stderr).toContain(
      "UPDATE_RELEASE_LOCK_REJECTED",
    );
  });
  it("закрывает проверку при отсутствии Ed25519 или изменении доверенного отпечатка", async () => {
    const original = publisher.sha256;
    const files = bundle();
    try {
      Object.assign(publisher, { sha256: "0".repeat(64) });
      expect(await verifyReleaseBundle(files, tag, source)).toEqual({
        ok: false,
        reason: "signer",
      });
    } finally {
      Object.assign(publisher, { sha256: original });
    }
    const unsupported = vi
      .spyOn(crypto.subtle, "importKey")
      .mockRejectedValueOnce(new Error("unsupported"));
    try {
      expect(await verifyReleaseBundle(files, tag, source)).toEqual({
        ok: false,
        reason: "crypto",
      });
    } finally {
      unsupported.mockRestore();
    }
  });
  it("проверяет точные байты, происхождение, тег и SHA", async () => {
    const [lock, manifest, signature] = bundle();
    const other = generateKeyPairSync("ed25519");
    const foreign = sign(
      null,
      Buffer.from(await manifest.text()),
      other.privateKey,
    );
    for (const [files, expectedTag, expectedSource, reason] of [
      [
        [lock, new File([manifest, "\n"], manifest.name), signature],
        tag,
        source,
        "signature",
      ],
      [
        [lock, manifest, new File([new Uint8Array(foreign)], signature.name)],
        tag,
        source,
        "signature",
      ],
      [
        [new File([lock, "\n"], lock.name), manifest, signature],
        tag,
        source,
        "digest",
      ],
      [[lock, manifest, signature], "v1.2.4", source, "mismatch"],
      [[lock, manifest, signature], tag, "f".repeat(40), "mismatch"],
      [[lock, manifest, signature], tag, "0".repeat(40), "source"],
      [[lock, manifest, signature], "../bad", source, "source"],
    ] as const)
      expect(
        await verifyReleaseBundle(files, expectedTag, expectedSource),
      ).toEqual({ ok: false, reason });
  });
  it("допускает отступы и пробелы в строках lock, исключает повтор ключа как при подготовке выпуска", async () => {
    const pretty =
      JSON.stringify({ ...imageLock(), note: 'a  "b c"  d' }, null, 2) + "\n";
    const files = bundle(pretty);
    expect(await verifyReleaseBundle(files, tag, source)).toMatchObject({
      ok: true,
    });
    const cliResult = await cliVerify(files);
    expect(cliResult.status, cliResult.stderr).toBe(0);
    const duplicate = pretty.replace("{", '{"profile":"web-only",');
    expect(await verifyReleaseBundle(bundle(duplicate), tag, source)).toEqual({
      ok: false,
      reason: "lock",
    });
  });
  it("не разбирает неоднозначный манифест даже с верной подписью", async () => {
    for (const prefix of [" ", "\uFEFF", '{"tag":"v1.2.3",', '{"extra":1,']) {
      const files = bundle(
        imageLock(),
        (text) => prefix + (prefix.startsWith("{") ? text.slice(1) : text),
      );
      expect(await verifyReleaseBundle(files, tag, source)).toEqual({
        ok: false,
        reason: "manifest",
      });
    }
  });
  it("отвергает расхождения профиля, схем, образов и сборки даже с верным хешем", async () => {
    const lock = imageLock();
    for (const change of [
      { source_sha: "d".repeat(40) },
      { profile: "web-with-mattermost" },
      { schema_heads: { ...heads, "control-plane": 11 } },
      { schema_heads: { ...heads, extra: 1 } },
      { images: lock.images.slice(1) },
      { images: [...lock.images].reverse() },
      { external_images: [] },
      {
        role_image_input: {
          ...lock.role_image_input,
          payload_sha256: "0".repeat(64),
        },
      },
      { registry: { ...lock.registry, push: "localhost" } },
      { build_recipe: {} },
      { role_base_runtime_engine: "other" },
    ])
      expect(
        await verifyReleaseBundle(bundle({ ...lock, ...change }), tag, source),
      ).toEqual({ ok: false, reason: "lock" });
  });
  it("отвергает лишние файлы, дубликаты и неверные размеры до чтения", async () => {
    const [lock, manifest, signature] = bundle();
    const read = vi.spyOn(manifest, "arrayBuffer");
    for (const files of [
      [manifest, signature],
      [lock, manifest, signature, new File(["extra"], "extra.json")],
      [manifest, manifest, signature],
      [new File([new Uint8Array(262145)], lock.name), manifest, signature],
      [lock, new File([new Uint8Array(8193)], manifest.name), signature],
      [lock, manifest, new File(["short"], signature.name)],
    ])
      expect(await verifyReleaseBundle(files, tag, source)).toEqual({
        ok: false,
        reason: "files",
      });
    expect(read).not.toHaveBeenCalled();
    read.mockRejectedValueOnce(new Error("read failure"));
    expect(
      await verifyReleaseBundle([lock, manifest, signature], tag, source),
    ).toEqual({ ok: false, reason: "read" });
  });
  it("использует тег только из свежего отчёта о кандидате", () => {
    const now = Date.now();
    const report = {
      status: "SAME_SCHEMA_CANDIDATE",
      channel: "stable",
      currentTag: "v1.2.2",
      checkedAt: new Date(now).toISOString(),
      candidateTag: tag,
    } as const;
    expect(reportCandidate(report, now)?.tag).toBe(tag);
    expect(
      reportCandidate({ ...report, status: "PROFILE_MISMATCH" }, now)?.tag,
    ).toBe(tag);
    expect(
      reportCandidate({ ...report, candidateTag: "v1.2.3-rc.1" }, now),
    ).toBeUndefined();
    expect(
      reportCandidate({ ...report, checkedAt: "2026-01-01" }, now),
    ).toBeUndefined();
    expect(
      reportCandidate({ ...report, currentTag: tag }, now),
    ).toBeUndefined();
    expect(reportCandidate(report, now + 7200000)?.tag).toBe(tag);
    expect(reportCandidate(report, now - 1)).toBeUndefined();
    expect(reportCandidate(report, now + 7200001)).toBeUndefined();
    expect(
      reportCandidate({ ...report, status: "STALE_CHECK" }, now),
    ).toBeUndefined();
  });
});
