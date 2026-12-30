import {
  createSSRApp,
  defineComponent,
  h,
  nextTick,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import { afterEach, expect, it, vi } from "vitest";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { memoryStorage } from "@/test-utils/memory-storage";
import { createDeferred } from "@/test-utils/create-deferred";
import * as existing from "../api/attachment-artifacts";
import * as access from "../api/attachment-document";
import * as sets from "../api/attachment-sets";
import type {
  Artifact,
  AttachmentSet,
} from "../api/generated/openapi/types.gen";
import AttachmentComposer from "./AttachmentComposer.vue";
import SafeMarkdown from "./SafeMarkdown.vue";
import {
  stageAttachments,
  type AttachmentComposerState,
  type AttachmentUploadQueueItem,
} from "./attachment-composer";
import {
  folderAttachmentMap,
  folderFileDigest,
  folderMatchesSet,
  folderRunTitle,
  messageWithFolder,
} from "./attachment-folder";

function local(path: string, text = "a", name = path.split("/").at(-1) ?? "") {
  const file = new File([text], name, { type: "text/plain", lastModified: 1 });
  Object.defineProperty(file, "webkitRelativePath", { value: path });
  return file;
}

const files = () => [
  local("Выбор/А/отчёт.txt"),
  local("Выбор/Б/отчёт.txt", "b"),
];
function mapFor(...files: File[]) {
  return folderAttachmentMap(stageAttachments([], files, true), "Данные");
}

it("сохраняет одинаковые имена, порядок и разные пути даже при совпадении всех метаданных", () => {
  const selected = files();
  const map = mapFor(...selected) ?? "";
  expect(map).toBe("Данные\n1. Выбор/А/отчёт.txt\n2. Выбор/Б/отчёт.txt");
  selected.shift();
  expect(mapFor(...selected)).toContain("1. Выбор/Б/отчёт.txt");
  expect(messageWithFolder("  мой текст  ", map)).toBe(
    "~~~\n" + map + "\n~~~\n\nмой текст",
  );
  expect(messageWithFolder("  мой текст  ")).toBe("мой текст");
  expect(folderRunTitle("  мой\nтекст  ")).toBe("мой текст");
  expect(folderRunTitle("📁".repeat(160))).toBe("📁".repeat(60));
});

it("показывает в истории нумерованные пути как данные без разметки и выхода из блока", async () => {
  const path = 'Сводка/\x60\x60\x60~~~~<img>&"/[текст](url).txt';
  const map = mapFor(local(path)) ?? "";
  const content = messageWithFolder("Задание", map);
  expect(content).toBe("~~~~~\nДанные\n1. " + path + "\n~~~~~\n\nЗадание");
  const app = createSSRApp({
    render: () => h(SafeMarkdown, { content, literal: true }),
  });
  app.use(createI18n({ legacy: false, locale: "ru" }));
  const html = await renderToString(app);
  expect(html).toMatch(/<code\b[^>]*>Данные\n1\. Сводка\//u);
  expect(html).toContain("&lt;img&gt;");
  expect(html).toContain("[текст](url).txt</code>");
  expect(html).not.toMatch(/<img|<a\b/u);
  expect(html).toMatch(/<\/pre>.*<p\b.*>Задание<.*<\/p>/u);
});

it("отказывает при неверном источнике, совпадении пути, подмене или обходе", () => {
  for (const path of [
    "",
    "a.txt",
    "C:/a.txt",
    "/abc/a.txt",
    "abc//a.txt",
    "abc/../a.txt",
    "abc/.\u202e/a.txt",
    "abc/\na.txt",
    "abc/a\\b.txt",
  ]) {
    expect(mapFor(local(path))).toBeUndefined();
  }
  expect(mapFor(local("one/a.txt", "a", "b.txt"))).toBeUndefined();
  expect(mapFor(local("one/a.txt"), local("two/a.txt"))).toBeUndefined();
  expect(mapFor(local("one/a.txt"), local("one/a.txt"))).toBeUndefined();
  expect(mapFor(local("one/a.txt"), local("one/a.txt/b.txt"))).toBeUndefined();
  expect(
    folderAttachmentMap(stageAttachments([], files()), "Данные"),
  ).toBeUndefined();
});

function finalized(artifacts: Artifact[]): AttachmentSet {
  return {
    projectRef: "project_1",
    ref: "aset",
    state: "FINALIZED",
    source: "CONTROL_CENTER",
    purpose: "RUN_INPUT",
    itemCount: artifacts.length,
    totalSizeBytes: artifacts.reduce((sum, file) => sum + file.sizeBytes, 0),
    manifestDigest: "a".repeat(64),
    superseded: false,
    items: artifacts.map((file, i) => ({
      position: i + 1,
      artifactRef: file.ref,
      artifactVersion: file.version,
      artifactRevision: file.revision,
      digest: file.digest,
      displayName: file.fileName,
      sizeBytes: file.sizeBytes,
    })),
  } as AttachmentSet;
}

async function artifact(file: File, ref: string) {
  return {
    projectRef: "project_1",
    ref,
    version: 4,
    revision: 2,
    sizeBytes: file.size,
    fileName: file.name,
    digest: await folderFileDigest(file),
    scanState: "CLEAN",
  } as Artifact;
}

it("отклоняет чужую область, неполный набор и перестановку даже для одноимённых файлов", async () => {
  const selected = files();
  const artifacts = await Promise.all(
    selected.map((file, i) => artifact(file, "ref_" + String(i))),
  );
  const pins = new WeakMap<File, Artifact>();
  const items = stageAttachments([], selected, true);
  items.forEach((item, i) => {
    const pin = artifacts[i];
    if (!pin) throw new Error("Missing fixture");
    item.state = "UPLOADED";
    item.artifactRef = pin.ref;
    pins.set(item.file, pin);
  });
  const matches = (set: AttachmentSet) =>
    folderMatchesSet(items, pins, set, "project_1", "aset");
  const set = finalized(artifacts);
  expect(matches(set)).toBe(true);
  for (const field of [
    { projectRef: "other" },
    { ref: "other" },
    { manifestDigest: "" },
    { itemCount: 1 },
    { items: set.items.slice(1) },
    { superseded: true },
  ]) {
    expect(matches({ ...set, ...field })).toBe(false);
  }
  expect(matches(finalized([...artifacts].reverse()))).toBe(false);
  for (const change of [
    { position: 2 },
    { artifactVersion: 3 },
    { artifactRevision: 1 },
    { artifactRef: "ref_1" },
    { displayName: "other.txt" },
    { digest: "changed" },
    { sizeBytes: 2 },
  ]) {
    expect(
      matches({
        ...set,
        items: set.items.map((item, i) =>
          i === 0 ? { ...item, ...change } : item,
        ),
      }),
    ).toBe(false);
  }
});

interface Composer {
  enqueue(files: File[]): void;
  updateExistingRefs(refs: string[]): void;
  retrySync(): void;
  rememberExisting(item: existing.AttachmentArtifactPickerItem): void;
  handleFolder(event: Event): void;
  approveFolder(): void;
  removalLabel(item: AttachmentUploadQueueItem): string;
  clear(): void;
  state: Ref<AttachmentComposerState>;
  folderMissing: Ref<boolean>;
  folderProblem: Ref<string>;
  queue: { remove(key: string): void; retry(key: string): void };
  items: Ref<AttachmentUploadQueueItem[]>;
  finalize(map?: string): Promise<string | undefined>;
}
function fixture(purpose = "RUN_INPUT", draftTurn?: string) {
  let ui!: Composer;
  const props = reactive({
    projectRef: "project_1",
    purpose,
    externalSelections: [],
    reservedBytes: 0,
    draftOwner: "owner",
    draftContext: "new",
    draftTurn,
    folderTask: "Задание",
  });
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        ui = (
          AttachmentComposer as unknown as {
            setup(props: object, context: SetupContext): Composer;
          }
        ).setup(props, context);
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      missingWarn: false,
      fallbackWarn: false,
    }),
  );
  app.mount({});
  const pick = (files: File[]) =>
    ui.handleFolder({ target: { files } } as unknown as Event);
  return { app, props, ui, pick };
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it("показывает выбор папки только для первого сообщения с поддержкой каталогов", async () => {
  async function render(
    purpose: "RUN_INPUT" | "SESSION_TURN",
    folderTask?: string,
  ) {
    const app = createSSRApp({
      render: () =>
        h(AttachmentComposer, { projectRef: "project_1", purpose, folderTask }),
    });
    app.use(
      createI18n({
        legacy: false,
        locale: "ru",
        missingWarn: false,
        fallbackWarn: false,
      }),
    );
    return renderToString(app);
  }
  vi.stubGlobal("HTMLInputElement", { prototype: {} });
  expect(await render("RUN_INPUT", "")).not.toContain("webkitdirectory");
  vi.stubGlobal("HTMLInputElement", { prototype: { webkitdirectory: false } });
  const enabled = await render("RUN_INPUT", "");
  expect(enabled).toContain("webkitdirectory");
  expect(enabled).toContain("Выбрать папку на устройстве");
  expect(await render("SESSION_TURN", "")).not.toContain("webkitdirectory");
  expect(await render("RUN_INPUT")).not.toContain("webkitdirectory");
});

it("до согласия ничего не загружает, после удаления обновляет карту и не восстанавливает голые ссылки", async () => {
  const storage = memoryStorage();
  vi.stubGlobal("window", { sessionStorage: storage });
  vi.spyOn(access, "assertDocumentUploadAccess").mockResolvedValue(undefined);
  const uploaded: Artifact[] = [];
  const upload = vi
    .spyOn(sets, "uploadCleanAttachmentArtifact")
    .mockImplementation(async (_project, _purpose, file) => {
      const value = await artifact(file, "original");
      uploaded.push(value);
      return value;
    });
  vi.spyOn(sets, "createAttachmentDraft").mockResolvedValue({
    state: "DRAFT",
  } as AttachmentSet);
  vi.spyOn(sets, "addAttachmentItems").mockResolvedValue({
    state: "DRAFT",
  } as AttachmentSet);
  const finalize = vi
    .spyOn(sets, "finalizeAttachmentDraft")
    .mockImplementation(() => Promise.resolve(finalized(uploaded)));
  const { app, props, ui, pick } = fixture();
  try {
    pick(files());
    await nextTick();
    expect(ui.items.value.map((item) => ui.removalLabel(item))).toEqual([
      "Убрать «Выбор/А/отчёт.txt» из вложений",
      "Убрать «Выбор/Б/отчёт.txt» из вложений",
    ]);
    expect(ui.state.value.ready).toBe(false);
    expect(upload).not.toHaveBeenCalled();
    props.folderTask = "я".repeat(32768);
    ui.approveFolder();
    expect(ui.folderProblem.value).toContain("32 768");
    expect(upload).not.toHaveBeenCalled();
    props.folderTask = "Задание";
    const previous = ui.state.value.folderMap;
    ui.queue.remove(ui.items.value[0]?.key ?? "");
    ui.approveFolder();
    await vi.waitFor(() => expect(ui.state.value.ready).toBe(true));
    expect(upload).toHaveBeenCalledOnce();
    expect(ui.state.value.folderMap).toContain("1. Выбор/Б/отчёт.txt");
    await expect(ui.finalize(previous)).rejects.toThrow();
    expect(finalize).not.toHaveBeenCalled();
    await expect(ui.finalize(ui.state.value.folderMap)).resolves.toBe("aset");
  } finally {
    app.unmount();
  }
  const restored = fixture();
  try {
    await nextTick();
    expect(restored.ui.folderMissing.value).toBe(true);
    expect(restored.ui.state.value.ready).toBe(false);
    expect(restored.ui.state.value.count).toBe(0);
    restored.ui.clear();
    await vi.waitFor(() => expect(restored.ui.state.value.ready).toBe(true));
  } finally {
    restored.app.unmount();
  }
});

it("блокирует загрузку при превышении квоты или запрещённом типе", async () => {
  const upload = vi
    .spyOn(access, "assertDocumentUploadAccess")
    .mockResolvedValue(undefined);
  const { app, ui, pick } = fixture();
  try {
    pick([local("A/secret.exe")]);
    ui.approveFolder();
    expect(ui.state.value.hasErrors).toBe(true);
    ui.clear();
    const file = local("A/large.pdf");
    Object.defineProperty(file, "size", { value: 512 * 1024 * 1024 + 1 });
    pick([file]);
    ui.approveFolder();
    await nextTick();
    expect(ui.state.value.overLimit).toBe(true);
    expect(upload).not.toHaveBeenCalled();
  } finally {
    app.unmount();
  }
});

it("повторяет только отклонённую загрузку и не выдаёт изменённый набор за исходный", async () => {
  vi.spyOn(access, "assertDocumentUploadAccess").mockResolvedValue(undefined);
  const selected = files();
  const pins = await Promise.all(
    selected.map((file, i) => artifact(file, "ref_" + String(i))),
  );
  let retry = false;
  const upload = vi
    .spyOn(sets, "uploadCleanAttachmentArtifact")
    .mockImplementation((_project, _purpose, file) => {
      const pin = pins[selected.indexOf(file)];
      if (!pin) throw new Error("Missing file");
      return Promise.resolve(
        file === selected[0] && !retry ? { ...pin, digest: "incorrect" } : pin,
      );
    });
  const draft = { state: "DRAFT" } as AttachmentSet;
  vi.spyOn(sets, "createAttachmentDraft").mockResolvedValue(draft);
  const remove = vi
    .spyOn(sets, "removeAttachmentItems")
    .mockResolvedValue(draft);
  const add = vi.spyOn(sets, "addAttachmentItems").mockResolvedValue(draft);
  const finalize = vi
    .spyOn(sets, "finalizeAttachmentDraft")
    .mockResolvedValue(finalized([...pins].reverse()));
  const { ui, pick, app } = fixture();
  try {
    pick(selected);
    ui.approveFolder();
    await vi.waitFor(() => expect(ui.state.value.hasErrors).toBe(true));
    await vi.waitFor(() => expect(ui.state.value.busy).toBe(false));
    expect(add).not.toHaveBeenCalled();
    await expect(ui.finalize(ui.state.value.folderMap)).rejects.toThrow();
    expect(finalize).not.toHaveBeenCalled();
    retry = true;
    ui.queue.retry(ui.items.value[0]?.key ?? "");
    await vi.waitFor(() => expect(ui.state.value.ready).toBe(true));
    expect(upload).toHaveBeenCalledTimes(3);
    expect(remove).not.toHaveBeenCalled();
    expect(add.mock.calls[0]?.[1]).toEqual(["ref_0", "ref_1"]);
    await expect(ui.finalize(ui.state.value.folderMap)).rejects.toThrow();
    expect(ui.state.value.ready).toBe(false);
  } finally {
    app.unmount();
  }
});

it("показывает ошибку при одной ссылке на два разных оригинала", async () => {
  vi.spyOn(access, "assertDocumentUploadAccess").mockResolvedValue(undefined);
  vi.spyOn(sets, "uploadCleanAttachmentArtifact").mockImplementation(
    (_project, _purpose, file) => artifact(file, "shared"),
  );
  const draft = { state: "DRAFT" } as AttachmentSet;
  vi.spyOn(sets, "createAttachmentDraft").mockResolvedValue(draft);
  vi.spyOn(sets, "addAttachmentItems").mockResolvedValue(draft);
  const finalize = vi.spyOn(sets, "finalizeAttachmentDraft");
  const { ui, pick, app } = fixture();
  try {
    pick(files());
    ui.approveFolder();
    await vi.waitFor(() => expect(ui.state.value.uploadedCount).toBe(2));
    expect(ui.state.value.ready).toBe(false);
    expect(ui.folderProblem.value).toContain("Набор вложений изменился");
    await expect(ui.finalize(ui.state.value.folderMap)).rejects.toThrow();
    expect(finalize).not.toHaveBeenCalled();
  } finally {
    app.unmount();
  }
});

it("не смешивает папку с ручным выбором, ждёт первый файл и после отправки очищает карту", async () => {
  vi.stubGlobal("window", { sessionStorage: memoryStorage() });
  vi.spyOn(access, "assertDocumentUploadAccess").mockResolvedValue(undefined);
  const old = local("отчёт.txt");
  const selected = files();
  const pins = await Promise.all(
    selected.map((file, i) => artifact(file, "ref_" + String(i))),
  );
  const delayed = createDeferred<Artifact>();
  const first = createDeferred<Artifact>();
  const upload = vi
    .spyOn(sets, "uploadCleanAttachmentArtifact")
    .mockImplementation((_project, _purpose, file) => {
      if (file === old) return delayed.promise;
      if (file === selected[0]) return first.promise;
      return artifact(file, "ref_1");
    });
  const draft = { state: "DRAFT" } as AttachmentSet;
  vi.spyOn(sets, "createAttachmentDraft").mockResolvedValue(draft);
  const add = vi.spyOn(sets, "addAttachmentItems").mockResolvedValue(draft);
  vi.spyOn(sets, "finalizeAttachmentDraft").mockResolvedValue(finalized(pins));
  const { ui, pick, app } = fixture();
  try {
    ui.enqueue([old]);
    await vi.waitFor(() => expect(upload).toHaveBeenCalledOnce());
    pick(selected);
    expect(ui.state.value.folderMap).toBeUndefined();
    expect(ui.items.value).toHaveLength(1);
    ui.queue.remove(ui.items.value[0]?.key ?? "");
    pick(selected);
    ui.enqueue([old]);
    expect(ui.items.value).toHaveLength(2);
    ui.approveFolder();
    delayed.resolve(await artifact(old, "ref_old"));
    await vi.waitFor(() => expect(ui.state.value.uploadedCount).toBe(1));
    expect(ui.items.value.map((item) => item.state)).toEqual([
      "UPLOADING",
      "UPLOADED",
    ]);
    expect(ui.state.value.folderMap).toContain(
      "1. Выбор/А/отчёт.txt\n2. Выбор/Б/отчёт.txt",
    );
    expect(ui.state.value.ready).toBe(false);
    expect(add).not.toHaveBeenCalled();
    first.resolve(await artifact(selected[0] ?? old, "ref_0"));
    await vi.waitFor(() => expect(ui.state.value.ready).toBe(true));
    expect(add).toHaveBeenCalledOnce();
    expect(add.mock.calls[0]?.[1]).toEqual(["ref_0", "ref_1"]);
    await expect(ui.finalize(ui.state.value.folderMap)).resolves.toBe("aset");
    ui.clear();
  } finally {
    app.unmount();
  }
  const after = fixture();
  try {
    await vi.waitFor(() => expect(after.ui.state.value.ready).toBe(true));
    expect(after.ui.state.value.folderMap).toBeUndefined();
    expect(after.ui.folderMissing.value).toBe(false);
    expect(after.ui.items.value).toHaveLength(0);
  } finally {
    after.app.unmount();
  }
});

it("не подмешивает поздний ответ восстановления или подборщика в заново выбранную папку", async () => {
  const storage = memoryStorage();
  vi.stubGlobal("window", { sessionStorage: storage });
  const context = JSON.stringify(["project_1", "RUN_INPUT", "new"]);
  storage.setItem(
    "kodex.tab." + JSON.stringify(["owner", context, "attachment-draft"]),
    JSON.stringify({ refs: ["ref_old"], incomplete: false }),
  );
  const pending = createDeferred<existing.AttachmentArtifactPickerItem>();
  const create = vi
    .spyOn(sets, "createAttachmentDraft")
    .mockRejectedValue(new Error("Unexpected draft"));
  const read = vi
    .spyOn(existing, "restoreAttachmentArtifact")
    .mockReturnValueOnce(pending.promise);
  const item = {
    id: "ref_old",
    label: "отчёт.txt",
    artifact: await artifact(local("отчёт.txt"), "ref_old"),
  };
  const { app, ui, pick } = fixture();
  try {
    expect(read).toHaveBeenCalledOnce();
    ui.clear();
    pick(files());
    pending.resolve(item);
    await pending.promise;
    await nextTick();
    ui.rememberExisting(item);
    ui.updateExistingRefs([item.id]);
    expect(ui.state.value.count).toBe(2);
    expect(ui.state.value.fileRefs).toEqual([]);
    expect(ui.folderProblem.value).toBe("");
    expect(create).not.toHaveBeenCalled();
  } finally {
    app.unmount();
  }
});

it.each(["RUN_INPUT", "SESSION_TURN"] as const)(
  "восстанавливает тот же набор %s после потери ответа и снимает привязку после подтверждения",
  async (purpose) => {
    vi.stubGlobal("window", { sessionStorage: memoryStorage() });
    const file = await artifact(local("report.txt"), "ref_report");
    const item = { id: file.ref, label: file.fileName, artifact: file };
    const set = { ...finalized([file]), purpose };
    const draft = { state: "DRAFT" } as AttachmentSet;
    const create = vi
      .spyOn(sets, "createAttachmentDraft")
      .mockResolvedValue(draft);
    vi.spyOn(sets, "addAttachmentItems").mockResolvedValue(draft);
    const seal = vi
      .spyOn(sets, "finalizeAttachmentDraft")
      .mockResolvedValue(set);
    vi.spyOn(existing, "restoreAttachmentArtifact").mockResolvedValue(item);
    const read = vi.spyOn(sets, "readAttachmentSet").mockResolvedValue(set);
    const target = purpose === "SESSION_TURN" ? "session/run-1" : undefined;
    const first = fixture(purpose, target);
    try {
      first.ui.rememberExisting(item);
      first.ui.updateExistingRefs([file.ref]);
      await vi.waitFor(() => expect(first.ui.state.value.ready).toBe(true));
      await expect(first.ui.finalize()).resolves.toBe(set.ref);
    } finally {
      first.app.unmount();
    }
    const second = fixture(purpose, target);
    try {
      await vi.waitFor(() => expect(second.ui.state.value.ready).toBe(true));
      expect(read).toHaveBeenCalledWith(set.ref, expect.any(AbortSignal));
      await expect(second.ui.finalize()).resolves.toBe(set.ref);
      expect(create).toHaveBeenCalledOnce();
      expect(seal).toHaveBeenCalledOnce();
      if (target) {
        second.props.draftTurn = "session/run-2";
        await nextTick();
        await vi.waitFor(() => expect(second.ui.state.value.ready).toBe(true));
        expect(second.ui.state.value.count).toBe(0);
        await expect(second.ui.finalize()).resolves.toBeUndefined();
      } else second.ui.clear();
    } finally {
      second.app.unmount();
    }
    const last = fixture(purpose);
    try {
      await vi.waitFor(() => expect(last.ui.state.value.ready).toBe(true));
      expect(last.ui.state.value.count).toBe(0);
      await expect(last.ui.finalize()).resolves.toBeUndefined();
      expect(read).toHaveBeenCalledOnce();
    } finally {
      last.app.unmount();
    }
  },
);

it("проверяет неизменность набора при повторе и не создаёт замену при ошибке", async () => {
  const storage = memoryStorage();
  vi.stubGlobal("window", { sessionStorage: storage });
  const file = await artifact(local("report.txt"), "ref_report");
  const set = finalized([file]);
  const context = JSON.stringify(["project_1", "RUN_INPUT", "new"]);
  const key =
    "kodex.tab." + JSON.stringify(["owner", context, "attachment-draft"]);
  storage.setItem(
    key,
    JSON.stringify({ refs: [file.ref], finalizedRef: set.ref }),
  );
  const create = vi
    .spyOn(sets, "createAttachmentDraft")
    .mockRejectedValue(new Error("Unexpected draft"));
  vi.spyOn(existing, "restoreAttachmentArtifact").mockResolvedValue({
    id: file.ref,
    label: file.fileName,
    artifact: file,
  });
  const read = vi
    .spyOn(sets, "readAttachmentSet")
    .mockRejectedValueOnce(new Error("Unavailable"));
  const { ui, app, props } = fixture();
  try {
    await vi.waitFor(() => expect(ui.state.value.hasErrors).toBe(true));
    for (const mismatch of [
      { projectRef: "other" },
      { ref: "other" },
      { purpose: "SESSION_TURN" as const },
      { superseded: true },
      {
        items: set.items.map((item) => ({
          ...item,
          artifactRevision: item.artifactRevision + 1,
        })),
      },
    ]) {
      read.mockResolvedValueOnce({ ...set, ...mismatch });
      ui.retrySync();
      await vi.waitFor(() => expect(ui.state.value.busy).toBe(false));
      expect(ui.state.value.ready).toBe(false);
      await expect(ui.finalize()).rejects.toThrow();
    }
    const pending = createDeferred<AttachmentSet>();
    read.mockReturnValueOnce(pending.promise);
    ui.retrySync();
    await vi.waitFor(() => expect(read).toHaveBeenCalledTimes(7));
    props.draftContext = "other-chat";
    await nextTick();
    pending.resolve(set);
    await vi.waitFor(() => expect(ui.state.value.ready).toBe(true));
    expect(ui.state.value.count).toBe(0);
    await expect(ui.finalize()).resolves.toBeUndefined();
    expect(create).not.toHaveBeenCalled();
    props.draftContext = "new";
    read.mockResolvedValueOnce(set);
    await vi.waitFor(() =>
      expect(ui.state.value.attachmentSetRef).toBe(set.ref),
    );
    expect(create).not.toHaveBeenCalled();
  } finally {
    app.unmount();
  }
});
