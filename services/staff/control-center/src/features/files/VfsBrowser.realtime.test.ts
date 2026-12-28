import { setSupportContext } from "@/shared/api/support-context";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import {
  defineComponent,
  ssrContextKey,
  nextTick,
  reactive,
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
import VfsBrowser from "./VfsBrowser.vue";

const loadPage = vi.hoisted(() => vi.fn());
const platform = vi.hoisted(() => ({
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
  query: Ref<string>;
  nodes: Ref<VfsNode[]>;
  selected: Ref<VfsNode | undefined>;
  checked: Ref<VfsNode[]>;
  uploadingTo: Ref<unknown>;
  openFolderUpload: () => void;
  open: (node: VfsNode) => void;
  toggle: (node: VfsNode) => void;
};
let unmount: (() => void) | undefined;
async function mount(projectRef?: string, query = "") {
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
    total: 1,
    nextPageToken: "",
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
  setSupportContext("");
  vi.unstubAllGlobals();
  vi.resetAllMocks();
  vi.useRealTimers();
});

describe("Обновление доступа в структуре файлов", () => {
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
