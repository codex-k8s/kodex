import {
  checkInstallation,
  type Channel,
} from "./ReleaseUpdatePanelComparison";
import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { createI18n } from "vue-i18n";
import { i18n } from "@/app/i18n";
import ReleaseUpdatePanelImages from "./ReleaseUpdatePanelImages.vue";
import ReleaseUpdatePanelHandoff from "./ReleaseUpdatePanelHandoff.vue";
import {
  compareImages,
  verifyOutputLock,
  verifyPreviousRelease,
} from "./ReleaseUpdatePanelHandoff";
import ReleaseUpdatePanelComparisonResult from "./ReleaseUpdatePanelComparisonResult.vue";
import ReleaseUpdatePanelInstallation from "./ReleaseUpdatePanelInstallation.vue";
import ReleaseUpdatePanelEvidence from "./ReleaseUpdatePanelEvidence.vue";
import { spawnSync } from "node:child_process";
import {
  createHash,
  createPublicKey,
  generateKeyPairSync,
  sign,
} from "node:crypto";
import {
  existsSync,
  statSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { describe, expect, it, vi } from "vitest";
import { reportCandidate, verifyReleaseBundle } from "./release-bundle";
import { publisher, components } from "./release-bundle-policy";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

function panelI18n(locale: "ru" | "en") {
  return createI18n({
    legacy: false,
    locale,
    messages: { [locale]: i18n.global.getLocaleMessage(locale) },
  });
}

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

type StageOptions = {
  file: File;
  channel: Channel;
  exact: boolean;
  candidateTag: string;
  receiptSHA256: string;
  lockSHA256: string;
};
async function cliVerify(
  files: readonly File[],
  installed = JSON.stringify({ tag: "v1.2.2", profile, schemaHeads: heads }),
  stage?: StageOptions,
  expectedTag = tag,
) {
  const directory = mkdtempSync(join(tmpdir(), "kodex-bundle-check-"));
  function write(name: string, bytes: string | Uint8Array) {
    const path = join(directory, name);
    writeFileSync(path, bytes, { mode: 0o600, flag: "wx" });
    return path;
  }
  try {
    for (const file of files)
      write(file.name, new Uint8Array(await file.arrayBuffer()));
    if (stage)
      write(
        "stage-receipt.json",
        new Uint8Array(await stage.file.arrayBuffer()),
      );
    const args = stage
      ? [
          "verify-stage",
          "--directory",
          directory,
          "--stage-sha256",
          stage.receiptSHA256,
          "--channel",
          stage.channel,
          ...(stage.exact ? ["--tag", stage.candidateTag] : []),
          "--candidate-tag",
          stage.candidateTag,
          "--candidate-source-sha",
          source,
          "--candidate-lock-sha256",
          stage.lockSHA256,
          "--output-lock",
          join(directory, "verified-lock.json"),
        ]
      : [
          "verify",
          "--tag",
          expectedTag,
          "--source-sha",
          source,
          "--manifest",
          join(directory, "release-manifest.json"),
          "--signature",
          join(directory, "release-manifest.sig"),
          "--release-lock",
          join(directory, "release-lock.json"),
        ];
    const response = spawnSync(
      process.execPath,
      [
        cli,
        ...args,
        "--installed",
        write("installation-release.json", installed),
        "--public-key",
        write("test.pem", publicKey.export({ format: "pem", type: "spki" })),
        "--signer-sha256",
        publisher.sha256,
      ],
      { env: { PATH: process.env.PATH }, encoding: "utf8", timeout: 8000 },
    );
    if (stage) {
      const output = join(directory, "verified-lock.json");
      if (response.status === 0) {
        expect(statSync(output).mode & 0o777).toBe(0o600);
        const artifact = new File(
          [new Uint8Array(readFileSync(output))],
          "operator-output.lock",
        );
        expect(await verifyOutputLock(artifact, stage.lockSHA256)).toBe(
          "matched",
        );
        expect(readFileSync(output)).toEqual(
          readFileSync(join(directory, "release-lock.json")),
        );
      } else expect(existsSync(output)).toBe(false);
    }
    return response;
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
    if (!checked.ok) throw new Error("Rejected signed fixture");
    const { images, ...details } = checked;
    expect(images.map((image) => image.component)).toEqual([
      ...components,
      "admission-tools",
      "role-image-inputs",
    ]);
    expect(details).toEqual({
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
      app.use(panelI18n(locale));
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
  it("проверяет рецепт сборки по тем же правилам CLI", async () => {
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
    const lock = { ...imageLock(), build_recipe: recipe };
    const files = bundle(lock);
    const cliResult = await cliVerify(files);
    expect(cliResult.status, cliResult.stderr).toBe(0);
    expect(await verifyReleaseBundle(files, tag, source)).toMatchObject({
      ok: true,
      manifest: { profile },
    });
    const invalid = bundle({ ...lock, build_recipe: { ...recipe, files: [] } });
    expect(await verifyReleaseBundle(invalid, tag, source)).toEqual({
      ok: false,
      reason: "lock",
    });
  });
  it("отклоняет снятый профиль в подписанном выпуске и установленном снимке вместе с CLI", async () => {
    const retired = "web-with-mattermost";
    const files = bundle({ ...imageLock(), profile: retired }, (text) =>
      text.replace(profile, retired),
    );
    expect((await cliVerify(files)).stderr).toContain(
      "UPDATE_MANIFEST_REJECTED",
    );
    expect(await verifyReleaseBundle(files, tag, source)).toEqual({
      ok: false,
      reason: "manifest",
    });
    const installed = JSON.stringify({
      tag: "v1.2.2",
      profile: retired,
      schemaHeads: heads,
    });
    expect((await cliVerify(bundle(), installed)).stderr).toContain(
      "UPDATE_INSTALLATION_PINS_REJECTED",
    );
    expect(
      await checkInstallation({ ...selection, file: snapshot(installed) }),
    ).toEqual({
      ok: false,
      reason: "snapshot",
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

const installationName = "installation-release.json";
const receiptName = "stage-receipt.json";
const snapshot = (text: string) => new File([text], installationName);
const selection = { channel: "stable", exact: false } as const;

async function stageFixture(
  candidateTag = tag,
  channel: Channel = "stable",
  exact = false,
) {
  const files = bundle(imageLock(), (text) => text.replace(tag, candidateTag));
  const signed = await verifyReleaseBundle(files, candidateTag, source);
  if (!signed.ok) throw new Error("Rejected signed fixture");
  const checkedAt = new Date(Date.now() - 10000).toISOString();
  const installed =
    JSON.stringify({ tag: "v1.2.2", profile, schemaHeads: heads }, null, 2) +
    "\n";
  const lockSHA256 = signed.manifest.releaseLockSHA256;
  const receipt = {
    schema: "kodex.update-stage/v1",
    checkedAt,
    channel,
    signerSHA256: publisher.sha256,
    installationSHA256: sha(installed),
    currentTag: "v1.2.2",
    ...(exact ? { selectedTag: candidateTag } : {}),
    candidate: {
      tag: candidateTag,
      sourceSHA: source,
      releaseLockSHA256: lockSHA256,
    },
    manifestSHA256: signed.manifestSHA256,
    signatureSHA256: signed.signatureSHA256,
  };
  const makeStage = (raw: string) => ({
    file: new File([raw], receiptName),
    receiptSHA256: sha(raw),
    lockSHA256,
  });
  const report = {
    checkedAt,
    status: "SAME_SCHEMA_CANDIDATE",
    channel,
    currentTag: receipt.currentTag,
    candidateTag,
  } as const;
  const request = {
    channel,
    exact,
    file: snapshot(installed),
    bundle: signed,
    report,
    stage: makeStage(JSON.stringify(receipt) + "\n"),
  };
  return { installed, files, receipt, request, makeStage };
}

describe("сверка со снимком установки и квитанцией подготовки", () => {
  it("предлагает сверку квитанции только после проверки подписи, на обоих языках", async () => {
    const { request } = await stageFixture();
    for (const locale of ["ru", "en"] as const) {
      for (const signed of [false, true]) {
        const app = createSSRApp({
          render: () =>
            h(ReleaseUpdatePanelInstallation, {
              bundle: signed ? request.bundle : undefined,
              report: request.report,
            }),
        });
        app.use(panelI18n(locale));
        const html = await renderToString(app);
        expect(html).toContain("installation-release.json");
        expect(html).toContain(
          locale === "ru"
            ? "Сверить снимок установки"
            : "Check installation snapshot",
        );
        const title =
          locale === "ru"
            ? "Сверить квитанцию подготовки"
            : "Check staging receipt";
        expect(html.includes(title)).toBe(signed);
        if (signed) expect(html).toMatch(/<select[^>]*disabled/u);
      }
    }
  });
  it("сверяет независимый хеш снимка и показывает границы совпадения квитанции", async () => {
    const { request, installed, receipt } = await stageFixture();
    for (const expectedSHA256 of [" ", "d".repeat(64), sha(installed + "\n")])
      expect(await checkInstallation({ ...request, expectedSHA256 })).toEqual({
        ok: false,
        reason: "digest",
      });
    const result = await checkInstallation({
      ...request,
      expectedSHA256: sha(installed),
    });
    if (!result.ok) throw new Error("Rejected staged fixture");
    for (const locale of ["ru", "en"] as const) {
      const app = createSSRApp({
        render: () =>
          h(ReleaseUpdatePanelComparisonResult, {
            bundle: request.bundle,
            report: request.report,
            result,
          }),
      });
      app.use(panelI18n(locale));
      const html = await renderToString(app);
      expect(html).toContain(request.bundle.manifest.tag);
      expect(html).toContain(receipt.currentTag);
      expect(html).toContain(receipt.checkedAt);
      expect(html).toContain(receipt.installationSHA256);
      expect(html).toContain(
        locale === "ru"
          ? "SHA-256 снимка совпал"
          : "The snapshot SHA-256 matches",
      );
      expect(html).toContain(
        locale === "ru"
          ? "Профиль и версии трёх схем совпадают"
          : "The profile and all three schema versions match",
      );
      expect(html).toContain(
        locale === "ru" ? "не выдаёт допуск" : "does not authorize an upgrade",
      );
      expect(html).toContain("verify-stage");
    }
  });
  it.each([
    ["v0.1.0-prealpha.10", "NO_NEWER_RELEASE"],
    ["v1.2.3-beta.1", "SAME_SCHEMA_CANDIDATE"],
    ["v1.2.3-beta.01", "INSTALLED_VERSION_UNKNOWN"],
  ] as const)(
    "сверяет %s как verify без канала и исключает допуск по квитанции",
    async (candidate, outcome) => {
      const { files, installed, request } = await stageFixture(
        candidate,
        "rc",
        true,
      );
      const result = await cliVerify(files, installed, undefined, candidate);
      expect(result.status, result.stderr).toBe(0);
      expect(JSON.parse(result.stdout) as unknown).toMatchObject({
        status: outcome,
      });
      const standalone = {
        file: request.file,
        bundle: request.bundle,
        ...selection,
        offline: true,
      };
      expect(await checkInstallation(standalone)).toMatchObject({
        ok: true,
        outcome,
      });
      expect(
        await checkInstallation({ ...request, exact: false }),
      ).toMatchObject({
        ok: false,
        reason: "channel",
      });
      for (const extra of [
        { stage: request.stage },
        { exact: true },
        { report: request.report },
      ]) {
        expect(
          await checkInstallation({ ...standalone, ...extra }),
        ).toMatchObject({ ok: false });
      }
    },
  );
  it("повторяет все исходы сравнения CLI verify", async () => {
    const files = bundle();
    const verified = await verifyReleaseBundle(files, tag, source);
    if (!verified.ok) throw new Error("Rejected signed fixture");
    const current = { tag: "v1.2.2", profile, schemaHeads: heads };
    for (const [changes, status] of [
      [{ tag: null }, "INSTALLED_VERSION_UNKNOWN"],
      [{ tag: "v1.2.3-rc.11111111111111111111111" }, "SAME_SCHEMA_CANDIDATE"],
      [{ tag: "v999999999999999999999999.0.0" }, "NO_NEWER_RELEASE"],
      [{ tag }, "NO_NEWER_RELEASE"],
      [
        { schemaHeads: { ...heads, "control-plane": 9 } },
        "SCHEMA_CHANGE_REQUIRES_PLAN",
      ],
    ] as const) {
      const installed = JSON.stringify({ ...current, ...changes });
      const local = await checkInstallation({
        ...selection,
        file: snapshot(installed),
        bundle: verified,
      });
      const result = await cliVerify(files, installed);
      expect(result.status, result.stderr).toBe(0);
      expect(JSON.parse(result.stdout) as unknown).toMatchObject({ status });
      expect(local).toMatchObject({
        ok: true,
        outcome: status,
        snapshotSHA256: sha(installed),
      });
    }
  });
  it.each([
    [tag, "stable", false],
    ["v1.2.4-rc.1", "rc", false],
    ["v1.2.4-beta.1", "rc", true],
    ["release/test", "rc", true],
    ["v1.2.1", "stable", true],
  ] as const)(
    "сравнивает квитанцию %s со штатным verify-stage",
    async (candidateTag, channel, exact) => {
      const { files, installed, request, receipt } = await stageFixture(
        candidateTag,
        channel,
        exact,
      );
      const result = await cliVerify(files, installed, {
        candidateTag,
        channel,
        exact,
        ...request.stage,
      });
      expect(result.status, result.stderr).toBe(0);
      expect(JSON.parse(result.stdout) as unknown).toMatchObject({
        status: "UPDATE_STAGE_VERIFIED",
        tag: candidateTag,
      });
      expect(await checkInstallation(request)).toMatchObject({
        ok: true,
        stagedAt: receipt.checkedAt,
        outcome: "SAME_SCHEMA_CANDIDATE",
      });
    },
  );
  it("не принимает чужую квитанцию даже с заново рассчитанным хешем", async () => {
    const { files, installed, receipt, request, makeStage } =
      await stageFixture();
    for (const delta of [
      { channel: "rc" },
      { candidate: { ...receipt.candidate, sourceSHA: "e".repeat(40) } },
      { manifestSHA256: "c".repeat(64) },
      { signatureSHA256: "e".repeat(64) },
      { currentTag: "v1.2.1" },
      { selectedTag: tag },
      { signerSHA256: "d".repeat(64) },
      { installationSHA256: "f".repeat(64) },
      { extra: true },
      { checkedAt: new Date(Date.now() + 3600000).toISOString() },
    ]) {
      const stage = makeStage(JSON.stringify({ ...receipt, ...delta }) + "\n");
      expect(await checkInstallation({ ...request, stage })).toEqual({
        ok: false,
        reason: "receipt",
      });
    }
    const differentSnapshot = installed + "\n";
    const cliResult = await cliVerify(files, differentSnapshot, {
      candidateTag: tag,
      ...selection,
      ...request.stage,
    });
    expect(cliResult.status).toBe(1);
    expect(cliResult.stderr).toContain("UPDATE_STAGE_RECEIPT_MISMATCH");
    expect(
      await checkInstallation({
        ...request,
        file: snapshot(differentSnapshot),
      }),
    ).toEqual({ ok: false, reason: "receipt" });
    const duplicate =
      JSON.stringify(receipt).replace("{", '{"channel":"stable",') + "\n";
    for (const raw of [duplicate, JSON.stringify(receipt)])
      expect(
        await checkInstallation({ ...request, stage: makeStage(raw) }),
      ).toEqual({ ok: false, reason: "receipt" });
  });
  it("привязывает контрольные суммы, отчёт, канал и повторное чтение файла", async () => {
    const { request, installed } = await stageFixture();
    const { stage, report } = request;
    for (const [change, reason] of [
      [{ stage: { ...stage, lockSHA256: "d".repeat(64) } }, "lock"],
      [{ stage: { ...stage, receiptSHA256: "d".repeat(64) } }, "receipt"],
      [{ report: { ...report, currentTag: "v1.2.1" } }, "report"],
      [
        {
          report: {
            ...report,
            checkedAt: new Date(Date.now() - 5000).toISOString(),
          },
        },
        "report",
      ],
      [{ report: { ...report, status: "PROFILE_MISMATCH" } }, "report"],
      [
        {
          report: {
            ...report,
            checkedAt: new Date(Date.now() - 7200001).toISOString(),
          },
        },
        "report",
      ],
      [{ bundle: undefined }, "selection"],
    ] as const)
      expect(await checkInstallation({ ...request, ...change })).toEqual({
        ok: false,
        reason,
      });
    const rc = await stageFixture("v1.2.4-rc.1", "rc");
    expect(
      await checkInstallation({
        ...rc.request,
        channel: "stable",
        report: undefined,
      }),
    ).toEqual({ ok: false, reason: "channel" });
    vi.spyOn(request.file, "arrayBuffer")
      .mockResolvedValueOnce(await snapshot(installed).arrayBuffer())
      .mockResolvedValueOnce(await snapshot(installed + "\n").arrayBuffer());
    expect(await checkInstallation(request)).toEqual({
      ok: false,
      reason: "changed",
    });
  });
  it("повторяет проверку срока отчёта после последнего чтения снимка", async () => {
    const { request } = await stageFixture();
    const original = await request.file.arrayBuffer();
    const late = Date.parse(request.report.checkedAt) + 7200001;
    const time = vi.spyOn(Date, "now");
    try {
      vi.spyOn(request.file, "arrayBuffer")
        .mockResolvedValueOnce(original)
        .mockImplementationOnce(() => {
          time.mockReturnValue(late);
          return Promise.resolve(original);
        });
      expect(await checkInstallation(request)).toEqual({
        ok: false,
        reason: "report",
      });
    } finally {
      time.mockRestore();
    }
  });
  it("до чтения отсекает посторонние и слишком большие файлы", async () => {
    const raw = JSON.stringify({ profile, schemaHeads: heads });
    const valid = snapshot(raw);
    expect(
      await checkInstallation({ ...selection, file: valid }),
    ).toMatchObject({ ok: true, snapshot: { tag: null } });
    for (const file of [
      new File([raw], "other.json"),
      snapshot(" ".repeat(8193)),
      snapshot(""),
    ]) {
      const read = vi.spyOn(file, "arrayBuffer");
      expect(await checkInstallation({ ...selection, file })).toEqual({
        ok: false,
        reason: "snapshot",
      });
      expect(read).not.toHaveBeenCalled();
    }
    for (const text of [
      raw.replace("{", '{"profile":"web-only",'),
      raw.replace("{", '{"extra":true,'),
      raw.replace('"control-plane":10', '"control-plane":0'),
    ]) {
      expect(
        await checkInstallation({ ...selection, file: snapshot(text) }),
      ).toEqual({ ok: false, reason: "snapshot" });
    }
  });
});

describe("сравнение подписанных выпусков и файла для рендера", () => {
  async function previousFixture(lock: unknown = imageLock()) {
    const current = await stageFixture();
    const inspected = await checkInstallation(current.request);
    if (!inspected.ok) throw new Error("Rejected installation fixture");
    const files = bundle(lock, (text) =>
      text.replace(tag, current.receipt.currentTag),
    );
    const input = {
      candidate: current.request.bundle,
      snapshot: inspected.snapshot,
      files: [...files],
      sourceSHA: source,
      lockSHA256: sha(await files[0].text()),
    };
    return { current, inspected, input };
  }

  it("использует тот же подписанный набор, что и CLI, без отображения дополнительных полей", async () => {
    const lock = imageLock();
    const nextDigest = "sha256:" + "4".repeat(64);
    const changed = lock.images.find(
      (item) => item.component === "control-plane",
    );
    if (!changed) throw new Error("Missing image");
    changed.digest = nextDigest;
    changed.pull_ref = changed.pull_ref.replace(digest, nextDigest);
    const tools = lock.external_images[0];
    if (!tools) throw new Error("Missing tools");
    tools.pull_ref = "second.invalid/tools@" + digest;
    lock.role_image_input.payload_sha256 = "b".repeat(64);
    const { input, current } = await previousFixture({
      ...lock,
      metadata: "unverified-field",
    });
    const verified = await verifyPreviousRelease(input);
    if (!verified.ok) throw new Error("Rejected previous fixture");
    expect(JSON.stringify(verified)).not.toContain("unverified-field");
    const result = await cliVerify(
      input.files,
      current.installed,
      undefined,
      current.receipt.currentTag,
    );
    expect(result.status, result.stderr).toBe(0);
    expect(JSON.parse(result.stdout) as unknown).toMatchObject({
      candidate: { releaseLockSHA256: input.lockSHA256 },
      status: "NO_NEWER_RELEASE",
    });
    const delta = compareImages(input.candidate.images, verified.images);
    expect(
      delta
        .filter((row) => row.change !== "unchanged")
        .map((row) => [row.release.component, row.change]),
    ).toEqual([
      ["control-plane", "digestChanged"],
      ["admission-tools", "refChanged"],
      ["role-image-inputs", "inputsChanged"],
    ]);
    for (const locale of ["ru", "en"] as const) {
      const app = createSSRApp({
        render: () =>
          h(ReleaseUpdatePanelImages, {
            release: input.candidate,
            previous: verified,
          }),
      });
      app.use(panelI18n(locale));
      const html = await renderToString(app);
      expect(html).toContain(
        locale === "ru"
          ? "Различия между выпусками (3 из 26)"
          : "Differences between releases (3 of 26)",
      );
      expect(html).toContain(changed.pull_ref);
      expect(html).toContain(
        input.candidate.images.find(
          (image) => image.component === "control-plane",
        )?.pullRef,
      );
      expect(html).toContain("role-image-inputs");
      expect(html).toContain(lock.role_image_input.payload_sha256);
      expect(html).toContain("second.invalid");
      expect(html).not.toContain("agent-runner");
    }
  });

  it("отклоняет чужую подпись, подмену предыдущего тега, коммита, lock и схем", async () => {
    const { input } = await previousFixture();
    const [lock, manifest] = input.files;
    if (!lock || !manifest) throw new Error("Missing test bundle");
    for (const [delta, reason] of [
      [{ snapshot: { ...input.snapshot, tag: null } }, "previousSnapshot"],
      [{ snapshot: { ...input.snapshot, tag: "v1.1.1" } }, "mismatch"],
      [
        {
          files: [
            lock,
            manifest,
            new File([new Uint8Array(64)], "release-manifest.sig"),
          ],
        },
        "signature",
      ],
      [{ sourceSHA: "9".repeat(40) }, "mismatch"],
      [{ lockSHA256: "8".repeat(64) }, "previousPin"],
      [
        {
          snapshot: {
            ...input.snapshot,
            schemaHeads: { ...heads, "control-plane": 11 },
          },
        },
        "previousSnapshot",
      ],
    ] as const) {
      expect(await verifyPreviousRelease({ ...input, ...delta })).toEqual({
        ok: false,
        reason,
      });
    }
    const changed = await previousFixture({
      ...imageLock(),
      build_run_id: "13",
    });
    const candidate = await verifyReleaseBundle(bundle(), tag, source);
    if (!candidate.ok) throw new Error("Rejected signed fixture");
    const changedFiles = bundle({ ...imageLock(), build_run_id: "13" });
    expect(
      await verifyPreviousRelease({
        ...changed.input,
        files: [...changedFiles],
        snapshot: { ...changed.input.snapshot, tag },
        candidate,
      }),
    ).toEqual({ ok: false, reason: "sameTag" });
  });

  it("показывает переход к сверке выхода только после совпадения квитанции", async () => {
    const { input, inspected } = await previousFixture();
    for (const stagedAt of [undefined, inspected.stagedAt]) {
      const app = createSSRApp({
        render: () =>
          h(ReleaseUpdatePanelHandoff, {
            checked: { ...inspected, stagedAt },
            release: input.candidate,
          }),
      });
      app.use(panelI18n("ru"));
      const html = await renderToString(app);
      expect(html).toContain("Сравнить образы с предыдущим выпуском");
      expect(html).toContain(input.snapshot.tag);
      expect(html.includes("Сверить файл для рендера")).toBe(Boolean(stagedAt));
    }
  });

  it("сверяет точные байты lock при произвольном имени выходного файла", async () => {
    const { request, files } = await stageFixture();
    const digest = request.bundle.manifest.releaseLockSHA256;
    const raw = await files[0].text();
    expect(await verifyOutputLock(new File([raw], "custom.lock"), digest)).toBe(
      "matched",
    );
    expect(
      await verifyOutputLock(
        new File([raw + "\n"], "verified-lock.json"),
        digest,
      ),
    ).toBe("outputMismatch");
    const large = new File([new Uint8Array(262145)], "oversize");
    const read = vi.spyOn(large, "arrayBuffer");
    expect(await verifyOutputLock(large, digest)).toBe("outputSize");
    expect(read).not.toHaveBeenCalled();
    const inaccessible = new File([raw], "unavailable");
    vi.spyOn(inaccessible, "arrayBuffer").mockRejectedValue(
      new Error("Denied"),
    );
    expect(await verifyOutputLock(inaccessible, digest)).toBe("read");
  });
});
