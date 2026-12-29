import {
  nextTick,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { afterEach, expect, it, vi } from "vitest";
import { createI18n } from "vue-i18n";
import { createDeferred } from "@/test-utils/create-deferred";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import RoomFiles from "./RoomFiles.vue";
import { createRoomGallery } from "./model";

const preview = vi.hoisted(() => vi.fn<() => Promise<Blob>>());
vi.mock("@/shared/api/artifact-preview", () => ({
  readArtifactPreview: preview,
}));
vi.mock("@/shared/api/artifact-revisions", () => ({
  readProjectArtifact: (projectRef: string, ref: string) =>
    Promise.resolve({
      projectRef,
      ref,
      fileName: ref + ".png",
      currentRevisionRef: "rev_" + ref,
      previewAvailable: true,
      nextActions: ["DOWNLOAD"],
      mediaType: ref === "report" ? "application/pdf" : "image/png",
    }),
}));

type Item = { file?: { ref: string }; preview?: string; missing?: boolean };
interface Gallery {
  items: Ref<Item[]>;
  images: Ref<Item[]>;
  current: Ref<Item | undefined>;
  openImage(item: Item): Promise<void>;
}
let unmount: (() => void) | undefined;
afterEach(() => {
  unmount?.();
  vi.unstubAllGlobals();
  preview.mockReset();
});

async function gallery() {
  const shared = createRoomGallery();
  const props = reactive({
    gallery: shared,
    refs: ["one", "two", "three"],
    revisions: {
      one: "rev_one",
      two: "rev_two",
      three: "rev_three",
      other: "rev_other",
    },
    projectRef: "project",
  });
  let id = 0;
  const revoke = vi.fn();
  vi.stubGlobal("URL", {
    createObjectURL: () => "blob:fixture-" + String(++id),
    revokeObjectURL: revoke,
  });
  vi.stubGlobal("document", {
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  });
  preview.mockResolvedValue(new Blob(["image"]));
  let state!: Gallery;
  let other!: Gallery;
  const renderer = createNoopRenderer();
  const mount = (input: typeof props, capture: (item: Gallery) => void) => {
    const app = renderer.createApp({
      setup(_, context) {
        const component = RoomFiles as unknown as {
          setup(props: object, context: SetupContext): Gallery;
        };
        capture(component.setup(input, context));
        return () => null;
      },
    });
    app.provide(ssrContextKey, {});
    app.use(createI18n({ legacy: false, locale: "ru" }));
    app.mount({});
    return app;
  };
  const firstMessage = mount(props, (item) => {
    state = item;
  });
  const secondMessage = mount({ ...props, refs: ["other"] }, (item) => {
    other = item;
  });
  unmount = () => {
    secondMessage.unmount();
    firstMessage.unmount();
  };
  await vi.waitFor(() => expect(state.images.value).toHaveLength(3));
  const [first, second, third] = state.images.value;
  if (!first || !second || !third) throw new Error("Missing gallery fixture");
  await state.openImage(first);
  const pending = createDeferred<Blob>();
  preview.mockReturnValueOnce(pending.promise);
  const delayed = state.openImage(second);
  return { state, other, props, second, third, pending, delayed, revoke };
}

it.each([401, 403, 404])(
  "после перехода к третьему снимку удаляет миниатюру второго при позднем отказе %i",
  async (status) => {
    const { state, props, second, third, pending, delayed, revoke } =
      await gallery();
    const old = second.preview;
    await state.openImage(third);
    pending.reject({ status, code: "DENIED" });
    await delayed;
    expect(state.current.value).toBe(third);
    expect(state.images.value.map((item) => item.file?.ref)).toEqual([
      "one",
      "three",
    ]);
    expect(revoke).toHaveBeenCalledWith(old);
    expect(second).toMatchObject({
      missing: true,
      file: undefined,
      preview: undefined,
    });
    // Следующее чтение истории исключает уже отозванные ссылки.
    const current = third.preview;
    props.refs = ["one"];
    await nextTick();
    expect(state.current.value).toBeUndefined();
    expect(revoke).toHaveBeenCalledWith(current);
  },
);

it("не переносит старый отказ на новое успешное открытие того же файла", async () => {
  const { state, second, pending, delayed, revoke } = await gallery();
  await state.openImage(second);
  const current = second.preview;
  pending.reject({ status: 404, code: "NOT_FOUND" });
  await delayed;
  expect(state.current.value).toBe(second);
  expect(revoke).not.toHaveBeenCalledWith(current);
});

it("после смены выбора не принимает временную ошибку за отзыв доступа", async () => {
  const { state, second, third, pending, delayed, revoke } = await gallery();
  const old = second.preview;
  await state.openImage(third);
  pending.reject({ status: 503, code: "UNAVAILABLE" });
  await delayed;
  expect(state.current.value).toBe(third);
  expect(second.preview).toBe(old);
  expect(revoke).not.toHaveBeenCalledWith(old);
});

it("поздняя проверка из предыдущего сообщения не открывает второе окно", async () => {
  const { state, other, pending, delayed } = await gallery();
  const next = other.images.value[0];
  if (!next) throw new Error("Missing other image");
  await other.openImage(next);
  pending.resolve(new Blob(["previous"]));
  await delayed;
  expect(other.current.value).toBe(next);
  expect(state.current.value).toBeUndefined();
});

it("очистка старого сообщения не сбрасывает выбор нового", async () => {
  const { state, other, props, pending, delayed } = await gallery();
  const next = other.images.value[0];
  if (!next) throw new Error("Missing other image");
  await other.openImage(next);
  props.refs = [];
  await nextTick();
  pending.reject({ status: 403, code: "DENIED" });
  await delayed;
  expect(state.current.value).toBeUndefined();
  expect(other.current.value).toBe(next);
});

it("показывает десять снимков ответа, оставляя документ и остальные файлы для скачивания", async () => {
  const { state, props, pending, delayed } = await gallery();
  pending.resolve(new Blob(["previous"]));
  await delayed;
  preview.mockClear();
  const files = Array.from({ length: 11 }, (_, i) => "image-" + String(i));
  props.refs = ["report", ...files];
  Object.assign(
    props.revisions,
    Object.fromEntries(props.refs.map((ref) => [ref, "rev_" + ref])),
  );
  await vi.waitFor(() =>
    expect(state.items.value.at(-1)?.file?.ref).toBe("image-10"),
  );
  expect(state.images.value.map((item) => item.file?.ref)).toEqual(
    files.slice(0, 10),
  );
  expect(preview).toHaveBeenCalledTimes(10);
  expect(
    state.items.value
      .filter((item) => !item.preview)
      .map((item) => item.file?.ref),
  ).toEqual(["report", "image-10"]);
});

it("не показывает новую редакцию вместо отправленной и освобождает старый адрес", async () => {
  const { state, props, second, pending, delayed, revoke } = await gallery();
  const old = second.preview;
  props.revisions.two = "pinned_earlier_version";
  pending.resolve(new Blob(["previous"]));
  await delayed;
  await vi.waitFor(() => expect(state.images.value).toHaveLength(2));
  expect(state.items.value[1]).toMatchObject({ missing: true });
  expect(state.items.value[1]?.file).toBeUndefined();
  expect(state.current.value).toBeUndefined();
  expect(revoke).toHaveBeenCalledWith(old);
  expect(state.images.value.map((item) => item.file?.ref)).toEqual([
    "one",
    "three",
  ]);
});
