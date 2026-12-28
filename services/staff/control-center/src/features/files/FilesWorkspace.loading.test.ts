import { setSupportContext } from "@/shared/api/support-context";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { readFileSync } from "node:fs";
import {
  createSSRApp,
  defineComponent,
  nextTick,
  reactive,
  ref,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { renderToString } from "@vue/server-renderer";
import { createRouter, createMemoryHistory } from "vue-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import FilesWorkspace from "./FilesWorkspace.vue";
import { AppProblem } from "@/shared/api/problem";
import type { UploadQueueItem } from "./model";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";

const api = vi.hoisted(() => ({
  readArtifactPreview: vi.fn(),
  downloadRevisionContent: vi.fn(),
  downloadBlob: vi.fn(),
  loadArtifactPage: vi.fn(),
  loadArtifactImpact: vi.fn(),
  deleteArtifactItem: vi.fn(),
  mutateArtifactsSequentially: vi.fn(),
  loadVfsPage: vi.fn(),
  uploadArtifactItem: vi.fn<typeof import("./api").uploadArtifactItem>(),
}));
const verification = ref(0);
const platform = vi.hoisted(() => ({
  get supportVerification() {
    return verification.value;
  },
  artifacts: {} as Record<string, Artifact>,
  projects: {},
  realtimeSnapshot: vi.fn(),
  readArtifact: vi.fn(),
}));
vi.mock("@/shared/api/artifact-revisions", () => api);
vi.mock("@/shared/ui/download-blob", () => api);
vi.mock("./vfs", () => api);
vi.mock("./api", () => ({
  ...api,
  purgeArtifactItem: vi.fn(),
  restoreArtifactItem: vi.fn(),
}));
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => platform,
}));

const source = readFileSync(
  new URL("./FilesWorkspace.vue", import.meta.url),
  "utf8",
);
const artifact: Artifact = {
  ref: "art_fixture",
  currentRevisionRef: "arv_fixture",
  projectRef: "prj_fixture",
  version: 1,
  revision: 1,
  fileName: "document.md",
  mediaType: "text/markdown",
  sizeBytes: 3,
  digest: `sha256:${"a".repeat(64)}`,
  scanState: "CLEAN",
  source: "CONTROL_CENTER",
  previewAvailable: true,
  lifecycleState: "ACTIVE",
  agentBindings: [],
  nextActions: [],
  createdAt: "2026-10-10T00:00:00Z",
};
const unavailable = new AppProblem({
  status: 503,
  code: "UNAVAILABLE",
  kind: "unavailable",
  retryable: true,
});

type State = {
  openPreview: (file: Artifact) => Promise<void>;
  selectedRefs: Ref<string[]>;
  lifecycleDialog: Ref<{ artifact: Artifact } | undefined>;
  bulkDialog: Ref<{ artifacts: Artifact[] } | undefined>;
  bulkReceipts: Ref<{ artifact: Artifact }[]>;
  openLifecycleDialog: (file: Artifact, action: "DELETE") => Promise<void>;
  openSelectedBulk: (action: "DELETE") => Promise<void>;
  openEmptyTrash: () => Promise<void>;
  confirmBulkOperation: () => Promise<void>;
  confirmLifecycleOperation: () => Promise<void>;
  download: (file: Artifact) => Promise<void>;
  previewOpen: Ref<boolean>;
  previewText: Ref<
    import("@/shared/lib/preview-encoding").PreviewText | undefined
  >;
  uploadQueue: Ref<UploadQueueItem[]>;
  uploadQueueItem: (item: UploadQueueItem) => Promise<void>;
  items: Ref<{ artifact: Artifact }[]>;
  listProblem: Ref<AppProblem | undefined>;
  initialLoading: Ref<boolean>;
  refresh: () => void;
  folders: Ref<{ path: string; name: string }[]>;
  loadMore: () => Promise<void>;
  hasMore: Ref<boolean>;
  scrollRoot: Ref<HTMLElement | undefined>;
  query: Ref<string>;
  selectedRef: Ref<string>;
  fileDetails: Ref<HTMLElement | undefined>;
  selectedArtifact: Ref<Artifact | undefined>;
  operationProblem: Ref<AppProblem | undefined>;
};
const unmounts: (() => void)[] = [];
function mount(
  initialArtifactRef?: string,
  embedded = false,
  folder?: string,
  mode = "ACTIVE",
) {
  let state!: State;
  const renderer = createNoopRenderer();
  const component = FilesWorkspace as unknown as {
    setup(props: unknown, context: SetupContext): State;
  };
  const app = renderer.createApp(
    defineComponent({
      setup(_props, context) {
        state = component.setup(
          reactive({
            projectRef: "prj_fixture",
            mode,
            initialArtifactRef,
            embedded,
            folder,
          }),
          context,
        );
        return () => null;
      },
    }),
  );
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      messages: { ru: {} },
      missingWarn: false,
      fallbackWarn: false,
    }),
  );
  app.provide(ssrContextKey, {});
  app.mount({});
  unmounts.push(() => app.unmount());
  return state;
}
beforeEach(() => {
  platform.artifacts = reactive({});
});
afterEach(() => {
  unmounts.splice(0).forEach((unmount) => unmount());
  platform.artifacts = {};
  setSupportContext("");
  vi.unstubAllGlobals();
  vi.resetAllMocks();
  vi.useRealTimers();
});

describe("Утрата доступа во время подтверждения операции с файлами", () => {
  const file: Artifact = { ...artifact, nextActions: ["DELETE"] };
  const deleted: Artifact = {
    ...artifact,
    lifecycleState: "DELETED",
    nextActions: ["PURGE"],
  };
  const impact = {
    artifactRef: file.ref,
    artifactVersion: file.version,
    action: "DELETE",
    permitted: true,
  };
  function prepare() {
    const snapshot = reactive({
      scopeKey: file.projectRef,
      artifactGeneration: 1,
    });
    platform.artifacts[file.ref] = file;
    platform.realtimeSnapshot.mockReturnValue(snapshot);
    const state = mount();
    state.selectedRefs.value = [file.ref];
    return {
      state,
      revoke: () => {
        delete platform.artifacts.art_fixture;
        snapshot.artifactGeneration++;
      },
    };
  }
  it.each(["проверка", "подтверждение", "массовая операция"])(
    "не показывает имя после прямого отказа сервера — %s",
    async (step) => {
      const { state } = prepare();
      const forbidden = new AppProblem({
        status: 403,
        code: "FORBIDDEN",
        kind: "forbidden",
        retryable: false,
      });
      if (step === "проверка")
        api.loadArtifactImpact.mockRejectedValueOnce(forbidden);
      else api.loadArtifactImpact.mockResolvedValue(impact);
      if (step === "массовая операция") {
        api.mutateArtifactsSequentially.mockResolvedValueOnce([
          { artifact: file, status: "FAILED", problem: forbidden },
        ]);
        await state.openSelectedBulk("DELETE");
        await state.confirmBulkOperation();
      } else {
        await state.openLifecycleDialog(file, "DELETE");
        if (step === "подтверждение") {
          api.deleteArtifactItem.mockRejectedValueOnce(forbidden);
          await state.confirmLifecycleOperation();
        }
      }
      expect(state.lifecycleDialog.value).toBeUndefined();
      expect(state.bulkReceipts.value).toEqual([]);
      expect(state.items.value).toHaveLength(0);
      expect(state.operationProblem.value?.status).toBe(403);
    },
  );
  it("оставляет доступную квитанцию до смены прав", async () => {
    const { state, revoke } = prepare();
    api.loadArtifactImpact.mockResolvedValueOnce(impact);
    api.mutateArtifactsSequentially.mockResolvedValueOnce([
      { artifact: file, status: "FAILED", problem: unavailable },
    ]);
    await state.openSelectedBulk("DELETE");
    await state.confirmBulkOperation();
    expect(state.bulkReceipts.value[0]?.artifact.fileName).toBe(file.fileName);
    revoke();
    expect(state.bulkReceipts.value).toEqual([]);
  });
  it("останавливает следующие команды массовой операции при уходе с экрана", async () => {
    const { state } = prepare();
    api.loadArtifactImpact.mockResolvedValueOnce(impact);
    api.mutateArtifactsSequentially.mockImplementationOnce(
      async (_artifacts, command: (artifact: Artifact) => Promise<void>) => {
        unmounts.pop()?.();
        await expect(command(file)).rejects.toThrow();
        return [];
      },
    );
    await state.openSelectedBulk("DELETE");
    await state.confirmBulkOperation();
    expect(api.deleteArtifactItem).not.toHaveBeenCalled();
  });

  it.each(["один", "выбранные"])(
    "закрывает готовое подтверждение сразу при отзыве — %s",
    async (kind) => {
      const { state, revoke } = prepare();
      api.loadArtifactImpact.mockResolvedValue(impact);
      if (kind === "один") {
        await state.openLifecycleDialog(file, "DELETE");
        expect(state.lifecycleDialog.value?.artifact.fileName).toBe(
          file.fileName,
        );
      } else {
        await state.openSelectedBulk("DELETE");
        expect(state.bulkDialog.value?.artifacts[0]?.fileName).toBe(
          file.fileName,
        );
      }
      revoke();
      expect(state.lifecycleDialog.value).toBeUndefined();
      expect(state.bulkDialog.value).toBeUndefined();
      await state.confirmBulkOperation();
      expect(api.mutateArtifactsSequentially).not.toHaveBeenCalled();
    },
  );
  it.each(["один", "выбранные", "отказ", "выход"])(
    "не открывает окно по запоздалому ответу — %s",
    async (kind) => {
      const { state, revoke } = prepare();
      let resolve!: (value: unknown) => void;
      api.loadArtifactImpact.mockImplementationOnce(
        () =>
          new Promise((done) => {
            resolve = done;
          }),
      );
      const pending =
        kind === "один"
          ? state.openLifecycleDialog(file, "DELETE")
          : state.openSelectedBulk("DELETE");
      if (kind === "выход") unmounts.pop()?.();
      else revoke();
      resolve({ ...impact, permitted: kind !== "отказ" });
      await pending;
      expect(state.lifecycleDialog.value).toBeUndefined();
      expect(state.bulkDialog.value).toBeUndefined();
    },
  );
  it("не возобновляет подготовку всей корзины после отзыва на первой странице", async () => {
    const snapshot = reactive({
      scopeKey: file.projectRef,
      artifactGeneration: 1,
    });
    platform.realtimeSnapshot.mockReturnValue(snapshot);
    const page = {
      items: [{ id: deleted.ref, label: deleted.fileName, artifact: deleted }],
      total: 1,
    };
    api.loadArtifactPage.mockResolvedValue(page);
    const state = mount(undefined, false, undefined, "TRASH");
    await vi.waitFor(() => expect(state.items.value).toHaveLength(1));
    let resolve!: (value: unknown) => void;
    api.loadArtifactPage
      .mockImplementationOnce(
        () =>
          new Promise((done) => {
            resolve = done;
          }),
      )
      .mockResolvedValue({ items: [], total: 0 });
    const pending = state.openEmptyTrash();
    snapshot.artifactGeneration++;
    resolve({ ...page, nextCursor: "later" });
    await pending;
    expect(api.loadArtifactImpact).not.toHaveBeenCalled();
    expect(state.lifecycleDialog.value).toBeUndefined();
    expect(state.bulkDialog.value).toBeUndefined();
    expect(state.items.value).toHaveLength(0);
  });
  it("не возвращает старое имя с опоздавшей квитанцией групповой операции", async () => {
    const { state, revoke } = prepare();
    api.loadArtifactImpact.mockResolvedValue(impact);
    await state.openSelectedBulk("DELETE");
    let resolve!: (value: unknown) => void;
    api.mutateArtifactsSequentially.mockImplementationOnce(
      () =>
        new Promise((done) => {
          resolve = done;
        }),
    );
    const pending = state.confirmBulkOperation();
    revoke();
    resolve([{ artifact: file, status: "FAILED" }]);
    await pending;
    expect(state.bulkReceipts.value).toEqual([]);
  });
});

describe("защищённый просмотр файла", () => {
  function prepare() {
    const file: Artifact = { ...artifact, nextActions: ["DOWNLOAD"] };
    platform.artifacts[file.ref] = file;
    platform.realtimeSnapshot.mockReturnValue({ scopeKey: file.projectRef });
    api.readArtifactPreview.mockResolvedValue(new Blob(["abc"]));
    return { file, state: mount() };
  }

  it("после возврата в режиме участника скрывает открытый оригинал и перепроверяет прямую ссылку", async () => {
    vi.useFakeTimers();
    const tab = Object.assign(new EventTarget(), { hidden: false });
    vi.stubGlobal("document", tab);
    setSupportContext("view_active");
    const file: Artifact = { ...artifact, nextActions: ["DOWNLOAD"] };
    platform.artifacts[file.ref] = file;
    platform.readArtifact
      .mockResolvedValueOnce(file)
      .mockRejectedValueOnce(unavailable);
    api.readArtifactPreview.mockResolvedValue(new Blob(["abc"]));
    api.loadArtifactPage
      .mockResolvedValueOnce({
        items: [{ artifact: file, id: file.ref, label: file.fileName }],
      })
      .mockRejectedValueOnce(unavailable);
    const state = mount(file.ref);
    state.query.value = file.fileName;
    await vi.runAllTimersAsync();
    expect(state.items.value).toHaveLength(1);
    expect(state.selectedArtifact.value?.ref).toBe(file.ref);
    await state.openPreview(file);
    expect(state.previewOpen.value).toBe(true);
    tab.dispatchEvent(new Event("visibilitychange"));
    expect(state.previewOpen.value).toBe(false);
    expect(state.previewText.value).toBeUndefined();
    expect(state.items.value).toHaveLength(0);
    expect(state.selectedArtifact.value).toBeUndefined();
    await vi.runAllTimersAsync();
    expect(state.query.value).toBe(file.fileName);
    expect(platform.readArtifact).toHaveBeenCalledTimes(2);
    expect(state.selectedRef.value).toBe("");
  });

  it("при проверке режима сохраняет доступный предпросмотр и загруженные страницы, затем закрывает отозванный файл", async () => {
    vi.useFakeTimers();
    vi.stubGlobal(
      "document",
      Object.assign(new EventTarget(), { hidden: false }),
    );
    setSupportContext("view_active");
    const file: Artifact = { ...artifact, nextActions: ["DOWNLOAD"] };
    const first = {
      artifact: { ...artifact, ref: "art_first" },
      id: "art_first",
      label: "Первый",
    };
    const second = { artifact: file, id: file.ref, label: file.fileName };
    platform.readArtifact.mockResolvedValue(file);
    api.readArtifactPreview.mockResolvedValue(new Blob(["abc"]));
    api.loadArtifactPage
      .mockResolvedValueOnce({ items: [first], total: 3, nextCursor: "next" })
      .mockResolvedValueOnce({ items: [second], total: 3, nextCursor: "last" })
      .mockResolvedValueOnce({
        items: [first],
        total: 3,
        nextCursor: "new-next",
      })
      .mockResolvedValueOnce({
        items: [second],
        total: 3,
        nextCursor: "new-last",
      });
    const state = mount(file.ref);
    await vi.runAllTimersAsync();
    await state.loadMore();
    await state.openPreview(file);
    const text = state.previewText.value;
    state.scrollRoot.value = { scrollTop: 127 } as HTMLElement;
    verification.value++;
    await nextTick();
    expect(state.items.value).toHaveLength(2);
    expect(state.initialLoading.value).toBe(false);
    await vi.runAllTimersAsync();
    expect(state.items.value).toHaveLength(2);
    expect(state.hasMore.value).toBe(true);
    expect(state.scrollRoot.value.scrollTop).toBe(127);
    expect(state.previewOpen.value).toBe(true);
    expect(state.previewText.value).toBe(text);
    expect(api.readArtifactPreview).toHaveBeenCalledOnce();
    expect(api.loadArtifactPage.mock.calls[3]?.[1]).toMatchObject({
      cursor: "new-next",
    });
    api.loadArtifactPage.mockResolvedValueOnce({ items: [], total: 2 });
    await state.loadMore();
    expect(api.loadArtifactPage.mock.calls[4]?.[1]).toMatchObject({
      cursor: "new-last",
    });
    let resolve!: (page: unknown) => void;
    api.loadArtifactPage.mockImplementationOnce(
      () =>
        new Promise((done) => {
          resolve = done;
        }),
    );
    platform.readArtifact.mockRejectedValueOnce(
      new AppProblem({
        kind: "not-found",
        status: 404,
        code: "NOT_FOUND",
        retryable: false,
      }),
    );
    verification.value++;
    await vi.runAllTimersAsync();
    expect(state.previewOpen.value).toBe(false);
    expect(state.previewText.value).toBeUndefined();
    expect(state.selectedArtifact.value).toBeUndefined();
    resolve({ items: [first, second], total: 2 });
    await vi.runAllTimersAsync();
    expect(state.items.value).toEqual([first]);
  });

  it("сохраняет историю и просмотр доступного файла при сдвиге страницы", async () => {
    vi.useFakeTimers();
    vi.stubGlobal(
      "document",
      Object.assign(new EventTarget(), { hidden: false }),
    );
    setSupportContext("view_active");
    const file = { ...artifact };
    platform.readArtifact
      .mockResolvedValueOnce(file)
      .mockResolvedValueOnce({ ...file });
    api.loadArtifactPage
      .mockResolvedValueOnce({
        items: [{ artifact: file, id: file.ref, label: file.fileName }],
        total: 1,
      })
      .mockResolvedValueOnce({
        items: [
          {
            artifact: { ...artifact, ref: "art_new" },
            id: "art_new",
            label: "Новый",
          },
        ],
        total: 2,
        nextCursor: "later",
      });
    api.readArtifactPreview.mockResolvedValue(new Blob(["abc"]));
    const state = mount(file.ref);
    await vi.runAllTimersAsync();
    await state.openPreview(file);
    const previous = state.selectedArtifact.value;
    verification.value++;
    await vi.runAllTimersAsync();
    expect(state.previewOpen.value).toBe(true);
    expect(state.selectedArtifact.value).toBe(previous);
    expect(state.items.value[0]?.artifact.ref).toBe("art_new");
    expect(api.loadArtifactPage).toHaveBeenCalledTimes(2);
  });

  it("при отзыве содержимого оставляет разрешённую карточку прямой ссылки вне списка", async () => {
    vi.useFakeTimers();
    vi.stubGlobal(
      "document",
      Object.assign(new EventTarget(), { hidden: false }),
    );
    setSupportContext("view_active");
    const file: Artifact = { ...artifact, nextActions: ["DOWNLOAD"] };
    platform.readArtifact.mockResolvedValueOnce(file).mockResolvedValueOnce({
      ...file,
      nextActions: [],
      previewAvailable: false,
    });
    api.loadArtifactPage.mockResolvedValue({ items: [], total: 0 });
    api.readArtifactPreview.mockResolvedValue(new Blob(["abc"]));
    const state = mount(file.ref);
    await vi.runAllTimersAsync();
    await state.openPreview(file);
    verification.value++;
    await vi.runAllTimersAsync();
    expect(state.previewOpen.value).toBe(false);
    expect(state.selectedArtifact.value?.nextActions).toEqual([]);
    expect(state.selectedArtifact.value?.ref).toBe(file.ref);
    expect(api.loadArtifactPage).toHaveBeenCalledOnce();
  });

  it("не очищает подпапки до ответа и не принимает старую выдачу после смены поиска", async () => {
    vi.useFakeTimers();
    vi.stubGlobal(
      "document",
      Object.assign(new EventTarget(), { hidden: false }),
    );
    setSupportContext("view_active");
    const folder = "/projects/prj_fixture/files";
    const dir = {
      path: folder + "/dir:Дело",
      name: "Дело",
      directory: true,
      projectRef: artifact.projectRef,
    };
    const item = { artifact, id: artifact.ref, label: artifact.fileName };
    let resolve!: (page: unknown) => void;
    api.loadArtifactPage
      .mockResolvedValueOnce({ items: [item] })
      .mockImplementationOnce(
        () =>
          new Promise((done) => {
            resolve = done;
          }),
      )
      .mockResolvedValueOnce({ items: [] });
    let refuse!: (error: AppProblem) => void;
    api.loadVfsPage
      .mockResolvedValueOnce({ items: [dir] })
      .mockImplementationOnce(
        () =>
          new Promise((_resolve, reject) => {
            refuse = reject;
          }),
      );
    const state = mount(undefined, false, folder);
    await vi.runAllTimersAsync();
    expect(state.folders.value).toHaveLength(1);
    verification.value++;
    await nextTick();
    expect(state.folders.value).toHaveLength(1);
    refuse(unavailable);
    await vi.runAllTimersAsync();
    expect(state.folders.value).toEqual([]);
    state.query.value = "другая папка";
    await vi.runAllTimersAsync();
    resolve({ items: [item] });
    await vi.runAllTimersAsync();
    expect(state.items.value).toHaveLength(0);
    expect(state.query.value).toBe("другая папка");
  });

  it("скрывает результат поиска и просмотр при отзыве за пределами первой страницы", async () => {
    vi.useFakeTimers();
    const snapshot = reactive({ scopeKey: artifact.projectRef, total: 102 });
    platform.realtimeSnapshot.mockReturnValue(snapshot);
    const file: Artifact = { ...artifact, nextActions: ["DOWNLOAD"] };
    api.readArtifactPreview.mockResolvedValue(new Blob(["abc"]));
    api.loadArtifactPage
      .mockResolvedValueOnce({
        items: [{ artifact: file, id: file.ref, label: file.fileName }],
      })
      .mockRejectedValueOnce(unavailable);
    const state = mount();
    state.query.value = file.fileName;
    await vi.runAllTimersAsync();
    expect(state.items.value).toHaveLength(1);
    await state.openPreview(file);
    expect(state.previewOpen.value).toBe(true);
    snapshot.total--;
    await nextTick();
    expect(state.items.value).toEqual([]);
    expect(state.previewOpen.value).toBe(false);
    expect(state.previewText.value).toBeUndefined();
    await vi.runAllTimersAsync();
    expect(state.listProblem.value).toBe(unavailable);
    expect(state.items.value).toEqual([]);
  });

  it.each([
    { currentRevisionRef: "arv_replaced" },
    { scanState: "QUARANTINED" },
    { previewAvailable: false },
    { nextActions: [] },
  ] satisfies Partial<Artifact>[])(
    "закрывает данные при изменении версии или прав %j",
    async (change) => {
      const { state, file } = prepare();
      await state.openPreview(file);
      expect(state.previewText.value).toEqual({
        bytes: new TextEncoder().encode("abc"),
        encoding: "utf-8",
      });
      platform.artifacts[file.ref] = { ...file };
      expect(state.previewOpen.value).toBe(true);
      platform.artifacts[file.ref] = { ...file, ...change };
      expect(state.previewOpen.value).toBe(false);
      expect(state.previewText.value).toBeUndefined();
    },
  );

  it("закрепляет скачивание за показанной версией и отменяет запоздалый результат", async () => {
    const { state, file } = prepare();
    await state.openPreview(file);
    let resolve!: (body: Blob) => void;
    api.downloadRevisionContent.mockImplementationOnce(
      () =>
        new Promise<Blob>((finish) => {
          resolve = finish;
        }),
    );
    const pending = state.download(file);
    expect(api.downloadRevisionContent).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        artifactRef: file.ref,
        ref: file.currentRevisionRef,
      }),
      "DOWNLOAD",
      expect.any(AbortSignal),
    );
    platform.artifacts[file.ref] = {
      ...file,
      currentRevisionRef: "arv_replaced",
    };
    resolve(new Blob(["abc"]));
    await pending;
    expect(api.downloadBlob).not.toHaveBeenCalled();
  });

  it("при отказе скачивания закрывает ранее показанное содержимое", async () => {
    const { state, file } = prepare();
    await state.openPreview(file);
    api.downloadRevisionContent.mockRejectedValueOnce(
      new AppProblem({
        kind: "forbidden",
        status: 403,
        code: "FORBIDDEN",
        retryable: false,
      }),
    );
    await state.download(file);
    expect(state.previewOpen.value).toBe(false);
    expect(state.previewText.value).toBeUndefined();
    expect(api.downloadBlob).not.toHaveBeenCalled();
    expect(state.operationProblem.value?.status).toBe(403);
  });
});

describe("FilesWorkspace initial loading and retry", () => {
  it.each([
    undefined,
    "/projects/prj_fixture/files",
    "/projects/prj_fixture/files/dir:Тест",
  ])(
    "передаёт общее назначение только при явной загрузке в папку %s",
    async (folder) => {
      platform.realtimeSnapshot.mockReturnValue({ scopeKey: "prj_fixture" });
      const state = mount(undefined, !folder, folder);
      const item: UploadQueueItem = {
        id: "upload_fixture",
        file: new File(["abc"], "document.md", { type: "text/markdown" }),
        state: "QUEUED",
      };
      state.uploadQueue.value = [item];
      api.uploadArtifactItem.mockResolvedValue(artifact);
      await state.uploadQueueItem(item);
      expect(api.uploadArtifactItem).toHaveBeenCalledOnce();
      expect(api.uploadArtifactItem.mock.calls[0]?.[2].folderPath).toBe(folder);
    },
  );

  it.each(["CLEAN", "QUARANTINED", "PENDING", "SCANNING", "FAILED"] as const)(
    "сохраняет серверный результат %s при успешной передаче файла",
    async (scanState) => {
      platform.realtimeSnapshot.mockReturnValue({ scopeKey: "prj_fixture" });
      const state = mount();
      const item: UploadQueueItem = {
        id: "upload_fixture",
        file: new File(["abc"], "document.md", { type: "text/markdown" }),
        state: "QUEUED",
      };
      state.uploadQueue.value = [item];
      api.uploadArtifactItem.mockResolvedValue({ ...artifact, scanState });
      await state.uploadQueueItem(item);
      expect(api.uploadArtifactItem).toHaveBeenCalledOnce();
      expect(state.uploadQueue.value[0]).toMatchObject({
        state: "SUCCEEDED",
        scanState,
      });
      expect(
        source.split('class="upload-queue"')[1]?.split("</section>")[0],
      ).not.toContain('$t("states.CLEAN")');
      expect(source).toContain("$t(`states.${item.scanState}`)");
    },
  );

  it.each([false, true])(
    "показывает карточку даже при пустом списке и включает её в обход по Tab внутри окна чата (embedded=%s)",
    async (embedded) => {
      const result = {
        ...artifact,
        source: "AGENT_RESULT" as const,
        nextActions: ["DOWNLOAD"] as Artifact["nextActions"],
      };
      platform.artifacts[artifact.ref] = result;
      platform.readArtifact.mockResolvedValue(result);
      platform.realtimeSnapshot.mockReturnValue({ scopeKey: "prj_fixture" });
      const app = createSSRApp(FilesWorkspace, {
        projectRef: "prj_fixture",
        mode: "ACTIVE",
        initialArtifactRef: artifact.ref,
        embedded,
      });
      app.use(
        createI18n({
          legacy: false,
          locale: "ru",
          messages: { ru: {} },
          missingWarn: false,
          fallbackWarn: false,
        }),
      );
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: "/:pathMatch(.*)*", component: { render: () => null } },
        ],
      });
      app.use(router);
      await router.push("/projects/prj_fixture/files");
      await router.isReady();
      const html = await renderToString(app);
      expect(html).toMatch(
        new RegExp(
          `<aside[^>]*tabindex="${embedded ? "0" : "-1"}"[^>]*class="file-details"`,
        ),
      );
      expect(html).toContain(result.fileName);
      expect(html).not.toContain("files.emptyTitle");
    },
  );

  it.each([
    { embedded: true, editing: false, expected: 1 },
    { embedded: false, editing: false, expected: 0 },
    { embedded: true, editing: true, expected: 0 },
  ])(
    "переход к вложенному файлу после загрузки без захвата фокуса при обновлениях %j",
    async ({ embedded, editing, expected }) => {
      platform.artifacts[artifact.ref] = artifact;
      platform.readArtifact.mockResolvedValue(artifact);
      platform.realtimeSnapshot.mockReturnValue({
        scopeKey: artifact.projectRef,
      });
      const state = mount(artifact.ref, embedded);
      const focus = vi.fn();
      const scrollIntoView = vi.fn();
      const panel = {
        focus,
        scrollIntoView,
        ownerDocument: {
          activeElement: editing ? { closest: () => ({}) } : null,
        },
      } as unknown as HTMLElement;
      state.fileDetails.value = panel;
      await nextTick();
      expect(focus).toHaveBeenCalledTimes(expected);
      expect(scrollIntoView).toHaveBeenCalledTimes(expected);
      state.fileDetails.value = undefined;
      await nextTick();
      state.fileDetails.value = {
        focus,
        scrollIntoView,
        ownerDocument: { activeElement: null },
      } as unknown as HTMLElement;
      await nextTick();
      expect(focus).toHaveBeenCalledTimes(expected);
      expect(scrollIntoView).toHaveBeenCalledTimes(expected);
    },
  );

  it("сохраняет ссылку до загрузки списка и читает файл отдельно от первой страницы", async () => {
    vi.useFakeTimers();
    platform.realtimeSnapshot.mockReturnValue({ scopeKey: "prj_fixture" });
    const resultArtifact = { ...artifact, source: "AGENT_RESULT" as const };
    platform.readArtifact.mockImplementationOnce(() => {
      platform.artifacts[artifact.ref] = resultArtifact;
      return Promise.resolve(resultArtifact);
    });
    const state = mount(artifact.ref);
    expect(state.selectedRef.value).toBe(artifact.ref);
    await vi.runAllTimersAsync();
    expect(platform.readArtifact).toHaveBeenCalledWith(
      artifact.ref,
      expect.any(AbortSignal),
      "prj_fixture",
    );
    expect(state.items.value).toEqual([]);
    expect(state.selectedArtifact.value).toEqual(resultArtifact);
    expect(state.selectedRef.value).toBe(artifact.ref);
  });

  it("не показывает прежний снимок до подтверждения прямой ссылки и после отзыва", async () => {
    vi.useFakeTimers();
    platform.realtimeSnapshot.mockReturnValue({ scopeKey: "prj_fixture" });
    platform.artifacts[artifact.ref] = artifact;
    platform.readArtifact.mockRejectedValueOnce(
      new AppProblem({
        kind: "not-found",
        status: 404,
        code: "NOT_FOUND",
        retryable: false,
      }),
    );
    const state = mount(artifact.ref);
    expect(state.selectedArtifact.value).toBeUndefined();
    expect(state.items.value).toHaveLength(0);
    await vi.runAllTimersAsync();
    expect(state.selectedArtifact.value).toBeUndefined();
    expect(state.selectedRef.value).toBe("");
    expect(state.items.value).toHaveLength(0);
  });

  it("не показывает чужой проект, удалённый файл и отказ прямого чтения", async () => {
    vi.useFakeTimers();
    platform.realtimeSnapshot.mockReturnValue({ scopeKey: "prj_fixture" });
    for (const candidate of [
      { ...artifact, projectRef: "prj_foreign" },
      { ...artifact, lifecycleState: "DELETED" as const },
    ]) {
      platform.artifacts[artifact.ref] = candidate;
      platform.readArtifact.mockResolvedValueOnce(candidate);
      const state = mount(artifact.ref);
      await vi.runAllTimersAsync();
      expect(state.selectedArtifact.value).toBeUndefined();
      expect(state.selectedRef.value).toBe("");
      expect(state.operationProblem.value).toBeDefined();
      unmounts.pop()?.();
    }
    platform.artifacts = {};
    platform.readArtifact.mockRejectedValueOnce(unavailable);
    const state = mount(artifact.ref);
    await vi.runAllTimersAsync();
    expect(state.selectedArtifact.value).toBeUndefined();
    expect(state.operationProblem.value).toBe(unavailable);
  });

  it("unmount отменяет прямое чтение файла и не принимает поздний результат", async () => {
    vi.useFakeTimers();
    platform.realtimeSnapshot.mockReturnValue({ scopeKey: "prj_fixture" });
    let accept!: (value: Artifact) => void;
    platform.readArtifact.mockImplementationOnce(
      () =>
        new Promise<Artifact>((resolve) => {
          accept = resolve;
        }),
    );
    const state = mount(artifact.ref);
    const signal = platform.readArtifact.mock.calls[0]?.[1] as AbortSignal;
    unmounts.pop()?.();
    expect(signal.aborted).toBe(true);
    accept({ ...artifact, projectRef: "prj_foreign" });
    await vi.runAllTimersAsync();
    expect(state.operationProblem.value).toBeUndefined();
    expect(state.selectedRef.value).toBe(artifact.ref);
  });

  it("без realtime snapshot читает typed list, показывает503 и явно повторяет чтение", async () => {
    vi.useFakeTimers();
    api.loadArtifactPage
      .mockRejectedValueOnce(unavailable)
      .mockResolvedValueOnce({ items: [], total: 0 });
    const state = mount();
    expect(state.initialLoading.value).toBe(true);
    await vi.runAllTimersAsync();
    expect(api.loadArtifactPage).toHaveBeenCalledOnce();
    expect(api.loadArtifactPage).toHaveBeenCalledWith(
      "prj_fixture",
      expect.objectContaining({
        query: "",
        signal: expect.any(AbortSignal) as AbortSignal,
      }),
      { lifecycleState: "ACTIVE", allSources: true },
    );
    expect(state.listProblem.value).toBe(unavailable);
    expect(state.items.value).toEqual([]);
    state.refresh();
    await vi.runAllTimersAsync();
    expect(api.loadArtifactPage).toHaveBeenCalledTimes(2);
    expect(state.listProblem.value).toBeUndefined();
    expect(state.items.value).toEqual([]);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(api.loadArtifactPage).toHaveBeenCalledTimes(2);
  });

  it("при существующем snapshot не запускает list, включая авторитетную пустую страницу", async () => {
    vi.useFakeTimers();
    platform.realtimeSnapshot.mockReturnValue({ scopeKey: "prj_fixture" });
    const state = mount();
    await vi.runAllTimersAsync();
    expect(state.items.value).toEqual([]);
    expect(state.listProblem.value).toBeUndefined();
    expect(state.initialLoading.value).toBe(false);
    expect(api.loadArtifactPage).not.toHaveBeenCalled();
  });

  it("сохраняет загруженный файл при503 refresh и заменяет его после успешного retry", async () => {
    vi.useFakeTimers();
    const item = { artifact, id: artifact.ref, label: artifact.fileName };
    api.loadArtifactPage
      .mockResolvedValueOnce({ items: [item] })
      .mockRejectedValueOnce(unavailable)
      .mockResolvedValueOnce({ items: [] });
    const state = mount();
    await vi.runAllTimersAsync();
    state.refresh();
    expect(state.items.value).toEqual([item]);
    await vi.runAllTimersAsync();
    expect(state.items.value).toEqual([item]);
    expect(state.listProblem.value).toBe(unavailable);
    state.refresh();
    await vi.runAllTimersAsync();
    expect(state.items.value).toEqual([]);
    expect(state.listProblem.value).toBeUndefined();
  });

  it("unmount отменяет initial typed read и отклоняет поздний ACK", async () => {
    vi.useFakeTimers();
    let resolve!: (page: {
      items: { artifact: Artifact; id: string; label: string }[];
    }) => void;
    api.loadArtifactPage.mockImplementationOnce(
      () =>
        new Promise((accept) => {
          resolve = accept;
        }),
    );
    const state = mount();
    await vi.advanceTimersByTimeAsync(0);
    const request = api.loadArtifactPage.mock.calls[0]?.[1] as {
      signal: AbortSignal;
    };
    unmounts.pop()?.();
    expect(request.signal.aborted).toBe(true);
    resolve({
      items: [{ artifact, id: artifact.ref, label: artifact.fileName }],
    });
    await vi.runAllTimersAsync();
    expect(state.items.value).toEqual([]);
  });

  it("отрисовывает error/retry вместо empty и сохраняет видимость загруженных файлов", () => {
    expect(source).toContain(':loading="initialLoading && items.length === 0"');
    expect(source).toContain(
      ':problem="items.length === 0 ? listProblem : undefined"',
    );
    expect(source).toContain('v-if="listProblem && items.length > 0"');
    expect(source).toContain('@retry="refresh"');
  });
});
