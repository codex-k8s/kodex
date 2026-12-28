import {
  defineComponent,
  type Ref,
  ssrContextKey,
  type SetupContext,
  reactive,
} from "vue";
import { afterEach, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import { apiResponse } from "@/test-utils/api-response";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import type {
  ChatRoom,
  ChatRoomMessage,
  SendChatRoomMessageInput,
} from "@/shared/api/generated/openapi/types.gen";
import RoomComposer from "./RoomComposer.vue";
import { readWindow, recipients } from "./model";

vi.mock("@/shared/locale", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/shared/locale")>()),
  currentLocale: () => "ru",
}));
const sdk = vi.hoisted(() => ({
  uploadArtifact: vi.fn<({ body }: { body: File }) => Promise<unknown>>(),
  createAttachmentSetDraft: vi.fn(),
  addAttachmentSetItems: vi.fn(),
  finalizeAttachmentSet: vi.fn(),
  sendChatRoomMessage:
    vi.fn<({ body }: { body: SendChatRoomMessageInput }) => Promise<unknown>>(),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => sdk);
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));

interface Composer {
  body: Ref<string>;
  valid: Ref<boolean>;
  targets: Ref<string[]>;
  imageLimit: Ref<boolean>;
  add(input: File[]): void;
  mention(id: string): void;
  submit(): Promise<void>;
}
let unmount: (() => void) | undefined;
afterEach(() => {
  unmount?.();
  unmount = undefined;
  vi.unstubAllGlobals();
  vi.resetAllMocks();
});
const reply: ChatRoomMessage = {
  ref: "message",
  authorRef: "one",
  fromAgent: true,
  authorName: "Первый",
  text: "Готово",
  occurredAt: "2026-01-01T10:00:00Z",
  replyRef: "",
  mentions: [],
  artifacts: [],
  state: "SUCCEEDED",
};
function mount(reply?: ChatRoomMessage) {
  vi.stubGlobal("document", { cookie: "__Host-kodex-csrf=" + "a".repeat(43) });
  const room = reactive<ChatRoom>({
    ref: "room",
    title: "Беседа",
    projectRef: "project",
    version: 2,
    canManage: false,
    users: [],
    agents: [
      { ref: "one", name: "Первый" },
      { ref: "two", name: "Второй" },
    ],
  });
  let state!: Composer;
  const component = RoomComposer as unknown as {
    setup(props: object, context: SetupContext): Composer;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        state = component.setup({ room, reply }, context);
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.use(i18n);
  app.mount({});
  unmount = () => app.unmount();
  return { state, room };
}
function photos() {
  return Array.from(
    { length: 10 },
    (_, i) => new File(["x"], String(i) + ".png", { type: "image/png" }),
  );
}
it("ограничивает только изображения и отправляет завершённый набор без текста и поручений", async () => {
  const { state } = mount();
  const images = photos();
  state.add(images);
  state.add([new File(["x"], "лишний.JPEG")]);
  expect(state.imageLimit.value).toBe(true);
  state.add([new File(["x"], "справка.pdf")]);
  expect(state.imageLimit.value).toBe(false);
  sdk.uploadArtifact.mockImplementation(({ body }) =>
    apiResponse({
      ref: body.name,
      scanState: "CLEAN",
      lifecycleState: "ACTIVE",
    }),
  );
  const draft = { ref: "set", state: "DRAFT", version: 1 };
  sdk.createAttachmentSetDraft.mockImplementation(() => apiResponse(draft));
  sdk.addAttachmentSetItems.mockImplementation(() =>
    apiResponse({ ...draft, version: 2 }),
  );
  sdk.finalizeAttachmentSet.mockImplementation(() =>
    apiResponse({ ...draft, version: 3, state: "FINALIZED" }),
  );
  sdk.sendChatRoomMessage.mockImplementation(() =>
    apiResponse({ ref: "sent" }),
  );
  await state.submit();
  expect(sdk.uploadArtifact).toHaveBeenCalledTimes(11);
  expect(sdk.createAttachmentSetDraft).toHaveBeenCalledWith(
    expect.objectContaining({
      body: { purpose: "RUN_INPUT" },
      path: { projectRef: "project" },
    }),
  );
  expect(sdk.addAttachmentSetItems).toHaveBeenCalledWith(
    expect.objectContaining({
      body: {
        insertAfterPosition: 0,
        artifactRefs: [...images.map((f) => f.name), "справка.pdf"],
      },
    }),
  );
  expect(sdk.finalizeAttachmentSet).toHaveBeenCalledOnce();
  expect(sdk.sendChatRoomMessage.mock.calls[0]?.[0].body).toEqual({
    text: "",
    mentions: [],
    attachmentSetRef: "set",
  });
  expect(state.valid.value).toBe(false);
});
it("оставляет отклонённое антивирусом вложение в черновике без отправки", async () => {
  const { state } = mount();
  state.body.value = "Обсудим";
  state.add(photos());
  sdk.uploadArtifact.mockImplementation(() =>
    apiResponse({
      ref: "file",
      scanState: "QUARANTINED",
      lifecycleState: "ACTIVE",
    }),
  );
  await state.submit();
  expect(sdk.uploadArtifact).toHaveBeenCalledOnce();
  expect(sdk.sendChatRoomMessage).not.toHaveBeenCalled();
  expect(sdk.createAttachmentSetDraft).not.toHaveBeenCalled();
  expect(state.body.value).toBe("Обсудим");
});
it("учитывает автора ответа только один раз и блокирует отправку удалённому сотруднику", async () => {
  const { state, room } = mount(reply);
  state.add(photos());
  expect(state.valid.value).toBe(false);
  state.body.value = "Сверьте @пер";
  state.mention("one");
  state.mention("two");
  expect(state.body.value).toBe("Сверьте ");
  expect(state.targets.value).toEqual(["one", "two"]);
  expect(recipients([], { ...reply, fromAgent: false })).toEqual([]);
  room.agents.splice(0, 1);
  expect(state.valid.value).toBe(false);
  await state.submit();
  expect(sdk.uploadArtifact).not.toHaveBeenCalled();
  expect(sdk.sendChatRoomMessage).not.toHaveBeenCalled();
});
it("перечитывает все страницы окна и отбрасывает данные отменённого чтения", async () => {
  const task = new AbortController();
  const read = vi.fn((cursor?: string) =>
    Promise.resolve(
      cursor
        ? { items: [{ ref: "old" }], nextCursor: "" }
        : { items: [{ ref: "latest" }], nextCursor: "next" },
    ),
  );
  expect((await readWindow(read, 2, task.signal)).items).toEqual([
    { ref: "latest" },
    { ref: "old" },
  ]);
  read.mockImplementationOnce(() => {
    task.abort();
    return Promise.resolve({ items: [], nextCursor: "" });
  });
  await expect(readWindow(read, 2, task.signal)).rejects.toMatchObject({
    name: "AbortError",
  });
  await expect(
    readWindow(
      () => Promise.resolve({ items: [], nextCursor: "same" }),
      1,
      new AbortController().signal,
    ),
  ).rejects.toThrow("Repeated chat room cursor");
});
