import { setSupportContext } from "@/shared/api/support-context";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import {
  defineComponent,
  ssrContextKey,
  nextTick,
  reactive,
  ref,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { afterEach, describe, expect, it, vi } from "vitest";
import type {
  Artifact,
  VfsNode,
  VfsUploadTarget,
} from "@/shared/api/generated/openapi/types.gen";
import {
  confirmationState,
  resolveConfirmation,
} from "@/shared/ui/confirmation";
import { bindArtifactToVfsFolder } from "./api";
import VfsBrowser from "./VfsBrowser.vue";

vi.mock("./api", async (original) => ({
  ...(await original<typeof import("./api")>()),
  bindArtifactToVfsFolder: vi.fn(),
}));

const loadPage = vi.hoisted(() => vi.fn());
const verification = ref(0);
const platform = vi.hoisted(() => ({
  get supportVerification() {
    return verification.value;
  },
  artifacts: {} as Record<string, Artifact>,
  realtimeSnapshot: vi.fn(),
}));
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => platform,
}));
vi.mock("./vfs", () => ({
  loadVfsPage: loadPage,
  vfsEntityRoute: () => undefined,
}));
vi.mock("vue-router", () => ({
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ replace: vi.fn() }),
}));

const target: VfsUploadTarget = {
  path: "/projects/project_one/files",
  projectRef: "project_one",
  kind: "PROJECT",
  name: "Открытый проект",
  targetRef: "project_one",
  targetVersion: 1,
};
const node = {
  ref: "node_file",
  entityRef: "art_file",
  resourceKind: "ARTIFACT",
  name: "Частный файл",
  projectRef: target.projectRef,
  version: 1,
  revisionRef: "revision_file",
  selectable: true,
};
type State = {
  actionBusy: Ref<boolean>;
  uploadTarget: Ref<VfsUploadTarget | undefined>;
  revokeFolderAccess: () => Promise<void>;
  query: Ref<string>;
  load: (more?: boolean) => Promise<void>;
  loading: Ref<boolean>;
  nextPageToken: Ref<string>;
  nodes: Ref<VfsNode[]>;
  selected: Ref<VfsNode | undefined>;
  checked: Ref<VfsNode[]>;
  uploadingTo: Ref<unknown>;
  openFolderUpload: () => void;
  open: (node: VfsNode) => void;
  toggle: (node: VfsNode) => void;
};
let unmount: (() => void) | undefined;
async function mount(projectRef?: string, query = "", nextPageToken = "") {
  vi.useFakeTimers();
  const snapshot = reactive({
    scopeKey: projectRef ?? "",
    total: 115,
    artifactGeneration: 1,
  });
  platform.artifacts = reactive({});
  platform.realtimeSnapshot.mockReturnValue(snapshot);
  loadPage.mockResolvedValueOnce({
    items: [node],
    total: nextPageToken ? 3 : 1,
    nextPageToken,
    uploadTarget: query ? undefined : target,
  });
  let state!: State;
  const component = VfsBrowser as unknown as {
    setup(props: unknown, context: SetupContext): State;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_props, context) {
        state = component.setup(
          reactive({
            projectRef,
            embeddedLocation: {
              vfsQuery: query,
              trail: [{ path: target.path, name: "files" }],
            },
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
  unmount = () => app.unmount();
  await vi.runAllTimersAsync();
  const first = state.nodes.value[0];
  if (!first) throw new Error("Missing VFS fixture");
  return { state, snapshot, first };
}

afterEach(() => {
  unmount?.();
  resolveConfirmation(false);
  setSupportContext("");
  vi.unstubAllGlobals();
  vi.resetAllMocks();
  vi.useRealTimers();
});

describe("Обновление доступа в структуре файлов", () => {
  async function openRevoke() {
    const { state, snapshot, first } = await mount(target.projectRef);
    state.uploadTarget.value = {
      ...target,
      kind: "AGENT",
      targetRef: "agt_test",
    };
    state.open({ ...first, parentPath: target.path, nextActions: ["BIND"] });
    const pending = state.revokeFolderAccess();
    expect(confirmationState.message).toContain(first.name);
    return { state, snapshot, pending };
  }

  it.each([
    "отзыв",
    "выбор",
    "папка",
    "выход",
    "выход сразу после подтверждения",
  ])(
    "не оставляет имя и не применяет старое подтверждение при смене контекста — %s",
    async (change) => {
      const { state, snapshot, pending } = await openRevoke();
      if (change === "отзыв") {
        loadPage.mockImplementationOnce(() => new Promise(() => {}));
        snapshot.artifactGeneration++;
        await nextTick();
      } else if (change === "выбор") state.selected.value = undefined;
      else if (change === "папка") state.uploadTarget.value = undefined;
      else {
        if (change === "выход сразу после подтверждения")
          resolveConfirmation(true);
        unmount?.();
        unmount = undefined;
      }
      expect(confirmationState.open).toBe(false);
      expect(confirmationState.message).toBe("");
      await pending;
      expect(bindArtifactToVfsFolder).not.toHaveBeenCalled();
    },
  );

  it("оставляет доступным явное подтверждение для действующей папки", async () => {
    const { state, pending } = await openRevoke();
    const current = state.uploadTarget.value;
    loadPage.mockResolvedValueOnce({ items: [], total: 0, nextPageToken: "" });
    resolveConfirmation(true);
    await pending;
    expect(bindArtifactToVfsFolder).toHaveBeenCalledExactlyOnceWith(
      { ref: node.entityRef, version: node.version },
      current,
      false,
      expect.any(AbortSignal),
    );
  });
  it.each([undefined, target.projectRef])(
    "прячет отозванный файл до ответа и сохраняет поиск (%s)",
    async (projectRef) => {
      const { snapshot, state, first } = await mount(projectRef, "отчёт");
      state.open(first);
      state.toggle(first);
      loadPage.mockRejectedValueOnce(new Error("Service unavailable"));
      snapshot.total--;
      await nextTick();
      expect(state.nodes.value).toHaveLength(0);
      expect(state.selected.value).toBeUndefined();
      expect(state.checked.value).toHaveLength(0);
      await vi.runAllTimersAsync();
      expect(state.query.value).toBe("отчёт");
      expect(loadPage).toHaveBeenLastCalledWith(
        expect.objectContaining({
          projectRef,
          path: target.path,
          query: "отчёт",
        }),
      );
      expect(state.nodes.value).toHaveLength(0);
    },
  );
  it("в режиме просмотра перечитывает текущий поиск при возврате на вкладку", async () => {
    const tab = Object.assign(new EventTarget(), { hidden: false });
    vi.stubGlobal("document", tab);
    setSupportContext("view_active");
    const { state, first } = await mount(target.projectRef, "договор");
    state.open(first);
    tab.hidden = true;
    tab.dispatchEvent(new Event("visibilitychange"));
    expect(loadPage).toHaveBeenCalledOnce();
    loadPage.mockResolvedValueOnce({ items: [], total: 0, nextPageToken: "" });
    tab.hidden = false;
    tab.dispatchEvent(new Event("visibilitychange"));
    expect(state.nodes.value).toEqual([]);
    expect(state.selected.value).toBeUndefined();
    await vi.runAllTimersAsync();
    expect(state.query.value).toBe("договор");
    expect(loadPage).toHaveBeenCalledTimes(2);
    unmount?.();
    unmount = undefined;
    tab.dispatchEvent(new Event("visibilitychange"));
    expect(loadPage).toHaveBeenCalledTimes(2);
  });
  it("проверяет только загруженные страницы без сброса выбора и заменяет продолжение списка", async () => {
    const tab = Object.assign(new EventTarget(), { hidden: false });
    vi.stubGlobal("document", tab);
    setSupportContext("view_active");
    const { state } = await mount(target.projectRef, "документ", "next");
    const second = { ...node, ref: "node_second", entityRef: "art_second" };
    loadPage.mockResolvedValueOnce({
      items: [second],
      total: 3,
      nextPageToken: "last",
    });
    await state.load(true);
    const selected = state.nodes.value[1];
    if (!selected) throw new Error("Missing VFS second page");
    state.open(selected);
    let resolve!: (page: unknown) => void;
    loadPage
      .mockResolvedValueOnce({
        items: [node],
        total: 3,
        nextPageToken: "new-next",
      })
      .mockImplementationOnce(
        () =>
          new Promise((done) => {
            resolve = done;
          }),
      );
    verification.value++;
    await vi.runAllTimersAsync();
    expect(state.nodes.value).toHaveLength(2);
    expect(state.loading.value).toBe(false);
    expect(state.selected.value?.ref).toBe(second.ref);
    verification.value++;
    await vi.runAllTimersAsync();
    expect(loadPage).toHaveBeenCalledTimes(4);
    expect(loadPage.mock.calls[3]?.[0]).toMatchObject({
      pageToken: "new-next",
      query: "документ",
    });
    resolve({ items: [second], total: 3, nextPageToken: "new-last" });
    await vi.runAllTimersAsync();
    expect(state.nodes.value).toHaveLength(2);
    expect(state.nextPageToken.value).toBe("new-last");
    expect(state.selected.value?.ref).toBe(second.ref);
    loadPage.mockResolvedValueOnce({
      items: [node],
      total: 1,
      nextPageToken: "",
    });
    verification.value++;
    await vi.runAllTimersAsync();
    expect(state.nodes.value).toHaveLength(1);
    expect(state.selected.value).toBeUndefined();
    expect(state.nextPageToken.value).toBe("");
  });

  it("отбрасывает запоздалый результат проверки после смены поиска", async () => {
    const tab = Object.assign(new EventTarget(), { hidden: true });
    vi.stubGlobal("document", tab);
    setSupportContext("view_active");
    const { state } = await mount(target.projectRef);
    verification.value++;
    await vi.runAllTimersAsync();
    expect(loadPage).toHaveBeenCalledOnce();
    tab.hidden = false;
    let resolve!: (page: unknown) => void;
    loadPage
      .mockImplementationOnce(
        () =>
          new Promise((done) => {
            resolve = done;
          }),
      )
      .mockResolvedValueOnce({ items: [], total: 0, nextPageToken: "" });
    verification.value++;
    await vi.runAllTimersAsync();
    state.query.value = "новый";
    await vi.runAllTimersAsync();
    resolve({ items: [node], total: 1, nextPageToken: "" });
    await vi.runAllTimersAsync();
    expect(state.nodes.value).toEqual([]);
    expect(state.query.value).toBe("новый");
    expect(loadPage).toHaveBeenCalledTimes(3);
  });

  it("перечитывает поиск после переподключения при совпадении первой страницы и количества файлов", async () => {
    const { state, snapshot, first } = await mount(
      target.projectRef,
      "документ",
    );
    state.open(first);
    loadPage.mockResolvedValueOnce({ items: [], total: 0, nextPageToken: "" });
    snapshot.artifactGeneration++;
    await vi.runAllTimersAsync();
    expect(loadPage).toHaveBeenCalledTimes(2);
    expect(state.query.value).toBe("документ");
    expect(state.nodes.value).toHaveLength(0);
    expect(state.selected.value).toBeUndefined();
  });
  it("перечитывает один раз после завершения начатой операции", async () => {
    const { state, snapshot } = await mount(target.projectRef);
    state.actionBusy.value = true;
    snapshot.total--;
    await nextTick();
    snapshot.total--;
    await nextTick();
    expect(state.actionBusy.value).toBe(true);
    expect(loadPage).toHaveBeenCalledOnce();
    loadPage.mockResolvedValueOnce({ items: [], total: 0, nextPageToken: "" });
    state.actionBusy.value = false;
    await vi.runAllTimersAsync();
    expect(loadPage).toHaveBeenCalledTimes(2);
    expect(state.nodes.value).toHaveLength(0);
  });
  it("сохраняет очередь загрузки и подтверждённый выбор при изменении другого файла", async () => {
    const { snapshot, state, first } = await mount(target.projectRef);
    state.openFolderUpload();
    const draft = state.uploadingTo.value;
    expect(draft).toBeDefined();
    state.toggle(first);
    platform.artifacts.art_other = {
      ref: "art_other",
      projectRef: "project_two",
      version: 1,
    } as Artifact;
    await nextTick();
    expect(loadPage).toHaveBeenCalledOnce();
    loadPage.mockResolvedValueOnce({
      items: [node],
      total: 1,
      nextPageToken: "",
      uploadTarget: target,
    });
    snapshot.total++;
    await vi.runAllTimersAsync();
    expect(loadPage).toHaveBeenCalledTimes(2);
    expect(state.uploadingTo.value).toBe(draft);
    expect(state.checked.value).toHaveLength(1);
    loadPage.mockResolvedValueOnce({ items: [], total: 0, nextPageToken: "" });
    snapshot.total--;
    await vi.runAllTimersAsync();
    expect(state.uploadingTo.value).toBeUndefined();
    expect(state.checked.value).toHaveLength(0);
  });
});
