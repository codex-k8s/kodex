import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { strToU8, zipSync, type Zippable } from "fflate";
import { describe, expect, it, vi } from "vitest";
import {
  defineComponent,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import {
  openGitPackageArchive,
  type GitPackageArchive,
} from "./git-package-archive";
import { parseConfigurationDocument } from "./document";
import { previewPackageFile, type PackageFilePreview } from "./package-file";
import ImportPanel from "./PackageFileImport.vue";

const template = parseConfigurationDocument(
  readFileSync(
    new URL(
      "../../../../../../contracts/integrations/v1/definitions/openapi-mcp.yaml",
      import.meta.url,
    ),
    "utf8",
  ),
  "YAML",
);
const source = JSON.stringify(template).replace('"SHIPPED"', '"GIT"');
function file(content = source) {
  return new File([content], "package.json");
}

interface State {
  choose(file: File, fromArchive?: boolean): Promise<void>;
  archive: Ref<GitPackageArchive | undefined>;
  archiveError: Ref<string>;
  path: Ref<string>;
  entryPath: Ref<string>;
  catalog: Ref<{ path: string; version: string }[] | undefined>;
  commit: Ref<string>;
  ready: Ref<boolean>;
  verify(): Promise<void>;
  preview: Ref<PackageFilePreview | undefined>;
  expected: Ref<string>;
  failed: Ref<boolean>;
  apply(): void;
  clear(): void;
}
function setup() {
  const props = reactive({ disabled: false, occupied: false });
  const emitted = vi.fn();
  const original = (
    ImportPanel as unknown as {
      setup: (props: object, context: SetupContext) => State;
    }
  ).setup;
  let state: State | undefined;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        state = original(props, { ...context, emit: emitted });
        return () => null;
      },
    }),
  );
  app.use(createI18n({ legacy: false, locale: "ru" }));
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.mount({});
  if (!state) throw new Error("Missing package import fixture");
  return { state, props, emitted, app };
}

describe("импорт пакета интеграции с устройства", () => {
  it("вычисляет сумму исходных байтов до декодирования и меняет только происхождение", async () => {
    const raw = "\ufeff" + source + "\r\n";
    const preview = await previewPackageFile(file(raw));
    expect(preview.sha256).toBe(createHash("sha256").update(raw).digest("hex"));
    expect(preview.metadata.origin).toBe("GIT");
    expect(JSON.parse(preview.content)).toEqual({
      ...template,
      metadata: { ...preview.metadata, origin: "UI" },
    });
    expect(preview.spec.capabilities[0]?.openapi?.method).toBe("GET");
  });

  it("отклоняет чужую схему, неполное чтение, повторные ключи, реквизиты и повреждённые байты", async () => {
    const incomplete = file();
    vi.spyOn(incomplete, "arrayBuffer").mockResolvedValue(new ArrayBuffer(0));
    const large = file(" ".repeat(256 * 1024 + 1));
    const read = vi.spyOn(large, "arrayBuffer");
    for (const invalid of [
      incomplete,
      large,
      file(""),
      file("{}"),
      file(source + "!"),
      file(source.replace('"origin":', '"\\u006frigin":"UI","origin":')),
      file(source.replace('"inputSchema":{', '"inputSchema":{"__proto__":{},')),
      file(
        source.replace(
          '"spec":{',
          '"spec":{"credential":{"kind":"TOKEN","secretKey":"token","value":"forbidden"},',
        ),
      ),
      file(
        source.replace(
          '"operationId":',
          '"serverOrigin":"https://user@example.com","operationId":',
        ),
      ),
      new File([new Uint8Array([0xff]), source], "package.json"),
      new File([source], "package.yaml"),
    ])
      await expect(previewPackageFile(invalid)).rejects.toThrow();
    expect(read).not.toHaveBeenCalled();
  });

  it("несовпадение блокирует применение, правильная сумма разрешает один явный перенос", async () => {
    const { state, emitted, app } = setup();
    try {
      await state.choose(file());
      expect(emitted).not.toHaveBeenCalled();
      const preview = state.preview.value;
      if (!preview) throw new Error("Missing package preview");
      state.expected.value = "a".repeat(64);
      state.apply();
      expect(emitted).not.toHaveBeenCalled();
      state.expected.value = preview.sha256.toUpperCase();
      state.apply();
      state.apply();
      expect(emitted).toHaveBeenCalledExactlyOnceWith(
        "apply",
        preview.spec.name,
        preview.content,
      );
      expect(state.preview.value).toBeUndefined();
    } finally {
      app.unmount();
    }
  });

  it("позднее чтение не подменяет новый выбор и не восстанавливает превью после ошибки", async () => {
    const { state, emitted, app } = setup();
    try {
      const first = file();
      let finish: (bytes: ArrayBuffer) => void = () => {
        throw new Error("Missing pending read");
      };
      const delayed = new Promise<ArrayBuffer>((resolve) => {
        finish = resolve;
      });
      vi.spyOn(first, "arrayBuffer").mockReturnValue(delayed);
      const pending = state.choose(first);
      await state.choose(file(source.replace("OpenAPI / MCP", "Новый пакет")));
      finish(await file().arrayBuffer());
      await pending;
      expect(state.preview.value?.spec.name).toBe("Новый пакет");
      await state.choose(file("{}"));
      expect(state.preview.value).toBeUndefined();
      expect(state.failed.value).toBe(true);
      state.apply();
      expect(emitted).not.toHaveBeenCalled();
    } finally {
      app.unmount();
    }
  });
  it("сбрасывает выбор при редактировании, закрытии, смене владельца и уходе со страницы", async () => {
    const { state, props, emitted, app } = setup();
    await state.choose(file());
    props.occupied = true;
    props.occupied = false;
    state.apply();
    await state.choose(file());
    state.clear();
    state.apply();
    await state.choose(file());
    resetOwnerRequests();
    state.apply();
    await state.choose(file());
    props.disabled = true;
    props.disabled = false;
    state.apply();
    const pending = state.choose(file());
    app.unmount();
    await pending;
    state.apply();
    expect(state.preview.value).toBeUndefined();
    expect(emitted).not.toHaveBeenCalled();
  });
});

const revision = "a".repeat(40);
const packageDigest = createHash("sha256").update(source).digest("hex");

// git archive записывает ID коммита в комментарий всего ZIP.
function gitZip(entries: Zippable, commit = revision) {
  const zip = zipSync(entries);
  const bytes = new Uint8Array(zip.length + commit.length);
  bytes.set(zip);
  bytes.set(strToU8(commit), zip.length);
  new DataView(bytes.buffer).setUint16(zip.length - 2, commit.length, true);
  return bytes;
}
function archiveFile(bytes: Uint8Array<ArrayBuffer>) {
  return new File([bytes], "snapshot.zip");
}

describe("импорт из закреплённого ZIP Git", () => {
  it("выбирает нужный JSON, проверяет обе суммы и переносит лишь подтверждённую копию", async () => {
    const { state, emitted, app } = setup();
    const first = "third-party/first/package.json";
    const second = "third-party/second/package.json";
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockRejectedValue(new Error("Unexpected request"));
    try {
      await state.choose(
        archiveFile(
          gitZip({
            [first]: strToU8(source.replace("OpenAPI / MCP", "Другой пакет")),
            [second]: strToU8(source),
            "deploy/setup.sh": strToU8("ignored"),
          }),
        ),
      );
      expect(state.archive.value?.paths).toEqual([first, second]);
      expect(state.path.value).toBe("");
      state.path.value = first;
      state.expected.value = packageDigest;
      for (const sha of ["", "main", revision.slice(0, 7), "b".repeat(40)]) {
        state.commit.value = sha;
        expect(state.ready.value).toBe(false);
        await state.verify();
        expect(state.preview.value).toBeUndefined();
      }
      state.commit.value = revision;
      await state.verify();
      expect(state.archiveError.value).toBe("gitSource.digestMismatch");
      state.apply();
      expect(emitted).not.toHaveBeenCalled();
      state.path.value = second;
      expect(state.expected.value).toBe("");
      expect(state.ready.value).toBe(false);
      state.expected.value = packageDigest.toUpperCase();
      await state.verify();
      expect(state.preview.value?.sha256).toBe(packageDigest);
      expect(emitted).not.toHaveBeenCalled();
      state.commit.value = "";
      state.apply();
      expect(emitted).not.toHaveBeenCalled();
      state.commit.value = revision;
      await state.verify();
      state.apply();
      state.apply();
      expect(emitted).toHaveBeenCalledOnce();
      const content: unknown = emitted.mock.calls[0]?.[2];
      if (typeof content !== "string") throw new Error("Missing package body");
      expect(JSON.parse(content)).toEqual({
        ...template,
        metadata: { ...(template.metadata as object), origin: "UI" },
      });
      expect(state.archive.value).toBeUndefined();
      expect(fetch).not.toHaveBeenCalled();
    } finally {
      app.unmount();
      fetch.mockRestore();
    }
  });
  it("поддерживает несжатый пакет и длинный идентификатор Git, проверяет схему даже при совпадающем хеше", async () => {
    const sha = "d".repeat(64);
    const archive = await openGitPackageArchive(
      archiveFile(
        gitZip(
          {
            "пакеты/test.json": [strToU8(source), { level: 0 }],
            "invalid.json": strToU8("{}"),
          },
          sha,
        ),
      ),
    );
    await expect(
      archive.preview("пакеты/test.json", sha, packageDigest),
    ).resolves.toMatchObject({ sha256: packageDigest });
    await expect(
      archive.preview("пакеты/test.json", revision, packageDigest),
    ).rejects.toThrow();
    await expect(
      archive.preview("test.json", sha, packageDigest),
    ).rejects.toThrow();
    await expect(
      archive.preview(
        "invalid.json",
        sha,
        createHash("sha256").update("{}").digest("hex"),
      ),
    ).rejects.toThrow();
  });
  it("отвергает некорректный архив, повтор, подмену пути, ссылку и неверные границы", async () => {
    const item = { "package.json": strToU8(source) };
    const renamed = gitZip(item);
    renamed[30] = "x".charCodeAt(0);
    const large = archiveFile(new Uint8Array(8 * 1024 * 1024 + 1));
    const read = vi.spyOn(large, "arrayBuffer");
    const truncated = gitZip(item).slice(0, -1);
    const forged = gitZip(item);
    const view = new DataView(forged.buffer);
    const directory = view.getUint32(forged.length - 62 + 16, true);
    view.setUint32(directory + 42, directory, true);
    for (const invalid of [
      large,
      archiveFile(renamed),
      archiveFile(forged),
      archiveFile(truncated),
      archiveFile(zipSync(item)),
      archiveFile(gitZip(item, "z".repeat(40))),
      archiveFile(gitZip({ "package.json": new Uint8Array(256 * 1024 + 1) })),
      archiveFile(gitZip({ ...item, "PACKAGE.JSON": strToU8(source) })),
      archiveFile(
        gitZip({
          "package.json": [strToU8(source), { os: 3, attrs: 0xa1ff << 16 }],
        }),
      ),
      ...[
        "../file.json",
        "/file.json",
        "x/./file.json",
        "C:/file.json",
        "x\\file.json",
        "x/\u202efile.json",
      ].map((path) =>
        archiveFile(gitZip({ ...item, [path]: strToU8(source) })),
      ),
    ])
      await expect(openGitPackageArchive(invalid)).rejects.toThrow();
    expect(read).not.toHaveBeenCalled();
  });
  it("не выдаёт предварительный просмотр после смены полномочий, отмены или повторного выбора", async () => {
    const { state, emitted, props, app } = setup();
    try {
      const fileZip = archiveFile(gitZip({ "package.json": strToU8(source) }));
      for (const cancel of [
        () => state.clear(),
        () => resetOwnerRequests(),
        () => {
          props.occupied = true;
          props.occupied = false;
        },
        () => state.choose(fileZip),
      ]) {
        await state.choose(fileZip);
        state.commit.value = revision;
        state.expected.value = packageDigest;
        expect(state.ready.value).toBe(true);
        const pending = state.verify();
        await Promise.resolve(cancel());
        await pending;
        expect(state.preview.value).toBeUndefined();
        state.apply();
      }
      await state.choose(file(), true);
      expect(state.failed.value).toBe(true);
      expect(emitted).not.toHaveBeenCalled();
    } finally {
      app.unmount();
    }
  });
});

describe("выбор пакета из проверенного каталога ZIP", () => {
  const metadata = template.metadata as { key: string; version: string };
  const entry = {
    key: metadata.key,
    version: metadata.version,
    path: "api/package.json",
    sha256: packageDigest,
  };
  const other = { ...entry, path: "api/other.json", version: "98.0.0" };
  const index = JSON.stringify({
    schema: "kodex.integration-catalog/v1",
    entries: [entry, other],
  });
  const indexDigest = createHash("sha256").update(index).digest("hex");
  const path = "snapshot/kodex-catalog.v1.json";
  const archive = (raw = index) =>
    archiveFile(
      gitZip({
        [path]: strToU8(raw),
        ["snapshot/" + entry.path]: strToU8(source),
        ["snapshot/" + other.path]: strToU8(source),
      }),
    );
  it("проверяет независимую сумму индекса, версию и файл перед переносом в редактор", async () => {
    const { state, emitted, app } = setup();
    try {
      await state.choose(archive());
      expect(state.path.value).toBe(path);
      state.commit.value = revision;
      state.expected.value = packageDigest;
      await state.verify();
      expect(state.catalog.value).toBeUndefined();
      expect(state.archiveError.value).toBe("gitSource.digestMismatch");
      state.expected.value = indexDigest;
      await state.verify();
      expect(state.catalog.value?.map((row) => row.version)).toEqual([
        entry.version,
        other.version,
      ]);
      expect(state.ready.value).toBe(false);
      state.entryPath.value = "snapshot/" + other.path;
      await state.verify();
      expect(state.preview.value).toBeUndefined();
      state.apply();
      expect(emitted).not.toHaveBeenCalled();
      state.entryPath.value = "snapshot/" + entry.path;
      await state.verify();
      expect(state.preview.value?.sha256).toBe(packageDigest);
      state.apply();
      expect(emitted).toHaveBeenCalledOnce();
    } finally {
      app.unmount();
    }
  });
  it("отбрасывает недопустимый снимок целиком даже с верной суммой", async () => {
    for (const raw of [
      index.replace("api/other", "../other"),
      index.replace("api/other", "api/absent"),
      index.replace(other.version, entry.version),
      index.replace('"entries":', '"entries":[],"entries":'),
      index.replace('"key":', '"key":"other","key":'),
      index.replace("/v1", "/v2"),
      "\ufeff" + index,
    ]) {
      const zip = await openGitPackageArchive(archive(raw));
      await expect(
        zip.readIndex(
          path,
          revision,
          createHash("sha256").update(raw).digest("hex"),
        ),
      ).rejects.toThrow();
    }
  });
});
