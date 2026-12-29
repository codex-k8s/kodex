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
const { card, content, save } = vi.hoisted(() => ({
  card: vi.fn((projectRef: string, ref: string) =>
    Promise.resolve({
      projectRef,
      ref,
      fileName: ref + ".png",
      currentRevisionRef: "rev_" + ref,
      previewAvailable: true,
      nextActions: ["DOWNLOAD"],
      mediaType: ref === "report" ? "application/pdf" : "image/png",
    }),
  ),
  content: vi.fn<() => Promise<Blob>>(),
  save: vi.fn(),
}));
vi.mock("@/shared/api/artifact-revisions", () => ({
  readProjectArtifact: card,
  readArtifactRevision: (ref: string, revision: string) =>
    Promise.resolve({ artifactRef: ref, ref: revision }),
  downloadRevisionContent: content,
}));
vi.mock("@/shared/ui/download-blob", () => ({ downloadBlob: save }));

type Item = {
  file?: { ref: string };
  preview?: string;
  missing?: boolean;
  retryRevision?: string;
};
interface Gallery {
  items: Ref<Item[]>;
  images: Ref<Item[]>;
  current: Ref<Item | undefined>;
  openImage(item: Item): Promise<void>;
  download(item: Item): Promise<void>;
  retry(item: Item, index: number): Promise<void>;
}
let unmount: (() => void) | undefined;
afterEach(() => {
  unmount?.();
  vi.unstubAllGlobals();
  preview.mockReset();
  card.mockReset();
  content.mockReset();
  save.mockReset();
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

it("после сбоя оригинала возвращает миниатюру только по просьбе пользователя и без открытия окна", async () => {
  const { state, second, pending, delayed, props, revoke } = await gallery();
  const old = second.preview;
  card.mockClear();
  preview.mockClear();
  pending.reject({ status: 503, code: "UNAVAILABLE" });
  await delayed;
  expect(state.current.value).toBeUndefined();
  expect(revoke).toHaveBeenCalledWith(old);
  expect(second).toMatchObject({
    retryRevision: "rev_two",
    file: undefined,
    preview: undefined,
  });
  props.refs = [...props.refs];
  await nextTick();
  expect(card).not.toHaveBeenCalled();
  await Promise.all([state.retry(second, 1), state.retry(second, 1)]);
  expect(card).toHaveBeenCalledExactlyOnceWith(
    "project",
    "two",
    expect.any(AbortSignal),
  );
  expect(preview).toHaveBeenCalledTimes(1);
  expect(second.preview).toMatch(/^blob:/);
  expect(second.preview).not.toBe(old);
  expect(state.current.value).toBeUndefined();
  expect(content).not.toHaveBeenCalled();
  expect(save).not.toHaveBeenCalled();
});

it("проверка после сбоя скачивания не повторяет загрузку и сохранение", async () => {
  const { state, second, pending, delayed } = await gallery();
  pending.resolve(new Blob(["image"]));
  await delayed;
  content.mockRejectedValueOnce({ status: 503, code: "UNAVAILABLE" });
  card.mockClear();
  await state.download(second);
  expect(second.retryRevision).toBe("rev_two");
  expect(state.current.value).toBeUndefined();
  await state.retry(second, 1);
  expect(card).toHaveBeenCalledTimes(1);
  expect(second.file?.ref).toBe("two");
  expect(content).toHaveBeenCalledTimes(1);
  expect(save).not.toHaveBeenCalled();
});

it("при сбое чтения карточки предлагает повтор, после отказа в доступе убирает его", async () => {
  const { state, pending, delayed, props } = await gallery();
  pending.resolve(new Blob(["image"]));
  await delayed;
  card.mockRejectedValueOnce({ status: 503, code: "UNAVAILABLE" });
  props.refs = ["two"];
  await vi.waitFor(() =>
    expect(state.items.value[0]?.retryRevision).toBe("rev_two"),
  );
  const item = state.items.value[0];
  if (!item) throw new Error("Missing failed card");
  card.mockClear().mockRejectedValueOnce({ status: 403, code: "DENIED" });
  await state.retry(item, 0);
  expect(item.file).toBeUndefined();
  expect(item.retryRevision).toBeUndefined();
  expect(item.missing).toBe(true);
  await state.retry(item, 0);
  expect(card).toHaveBeenCalledTimes(1);
});

it.each(["changed", "revoked", "removed"])(
  "не возвращает содержимое при изменении прав или редакции в ходе повтора — %s",
  async (mode) => {
    const { state, second, pending, delayed, props } = await gallery();
    pending.reject({ status: 503, code: "UNAVAILABLE" });
    await delayed;
    expect(second.retryRevision).toBe("rev_two");
    preview.mockClear();
    const metadata = await card("project", "two");
    const check = createDeferred<typeof metadata>();
    card.mockReturnValueOnce(check.promise);
    const retry = state.retry(second, 1);
    if (mode === "removed") {
      props.refs = [];
      await nextTick();
    }
    check.resolve({
      ...metadata,
      currentRevisionRef: mode === "changed" ? "new_version" : "rev_two",
      nextActions: mode === "revoked" ? [] : ["DOWNLOAD"],
    });
    await retry;
    expect(second.file).toBeUndefined();
    expect(second.preview).toBeUndefined();
    expect(second.retryRevision).toBeUndefined();
    expect(preview).not.toHaveBeenCalled();
  },
);

it("повторный сбой миниатюры сохраняет возможность проверки и отдельное скачивание по свежей карточке", async () => {
  const { state, second, pending, delayed } = await gallery();
  pending.reject({ status: 503, code: "UNAVAILABLE" });
  await delayed;
  preview.mockRejectedValueOnce({ status: 503, code: "UNAVAILABLE" });
  await state.retry(second, 1);
  expect(second.file?.ref).toBe("two");
  expect(second.preview).toBeUndefined();
  expect(second.retryRevision).toBe("rev_two");
  preview.mockRejectedValueOnce({ status: 403, code: "DENIED" });
  await state.retry(second, 1);
  expect(second.file).toBeUndefined();
  expect(second.preview).toBeUndefined();
  expect(second.retryRevision).toBeUndefined();
  expect(content).not.toHaveBeenCalled();
});

it("при ручной проверке сохраняет предел в десять миниатюр на сообщение", async () => {
  const { state, props, pending, delayed } = await gallery();
  pending.resolve(new Blob(["previous"]));
  await delayed;
  preview.mockClear();
  card.mockRejectedValueOnce({ status: 503, code: "UNAVAILABLE" });
  props.refs = [
    "one",
    ...Array.from({ length: 10 }, (_, i) => "image-" + String(i)),
  ];
  Object.assign(
    props.revisions,
    Object.fromEntries(props.refs.map((ref) => [ref, "rev_" + ref])),
  );
  await vi.waitFor(() => expect(state.images.value).toHaveLength(10));
  const failed = state.items.value[0];
  if (!failed) throw new Error("Missing failed card");
  expect(failed.retryRevision).toBe("rev_one");
  await state.retry(failed, 0);
  expect(failed.file?.ref).toBe("one");
  expect(failed.preview).toBeUndefined();
  expect(failed.retryRevision).toBeUndefined();
  expect(state.images.value).toHaveLength(10);
  expect(preview).toHaveBeenCalledTimes(10);
});

it("не сохраняет опоздавшие данные скачивания после отказа в доступе", async () => {
  const { state, second, pending, delayed } = await gallery();
  const response = createDeferred<Blob>();
  content.mockReturnValueOnce(response.promise);
  const saving = state.download(second);
  await vi.waitFor(() => expect(content).toHaveBeenCalledTimes(1));
  pending.reject({ status: 403, code: "DENIED" });
  await delayed;
  response.resolve(new Blob(["previous"]));
  await saving;
  expect(save).not.toHaveBeenCalled();
  expect(second.file).toBeUndefined();
  expect(second.retryRevision).toBeUndefined();
});
