import {
  defineComponent,
  nextTick,
  type Ref,
  ssrContextKey,
  type SetupContext,
  reactive,
} from "vue";
import { afterEach, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type { MutationHeaders } from "@/shared/api/mutation";
import { apiResponse } from "@/test-utils/api-response";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import type {
  ChatRoom,
  ChatRoomMessage,
  SendChatRoomMessageInput,
} from "@/shared/api/generated/openapi/types.gen";
import RoomComposer from "./RoomComposer.vue";
import RoomEditor from "./RoomEditor.vue";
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
  listChatRooms: vi.fn(),
  listAgents: vi.fn(),
  createChatRoom:
    vi.fn<(request: { headers: MutationHeaders }) => Promise<unknown>>(),
  sendChatRoomMessage:
    vi.fn<
      (request: {
        body: SendChatRoomMessageInput;
        headers: Required<MutationHeaders>;
      }) => Promise<unknown>
    >(),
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
  const props = reactive({ room, reply, replyRef: reply?.ref ?? "" });
  const state = mountForm(RoomComposer, props) as Composer;
  return { state, room, props };
}
function mountForm(form: unknown, props: object) {
  vi.stubGlobal("window", new EventTarget());
  vi.stubGlobal(
    "document",
    Object.assign(new EventTarget(), {
      cookie: "__Host-kodex-csrf=" + "a".repeat(43),
      hidden: false,
    }),
  );
  let state: unknown;
  const component = form as {
    setup(props: object, context: SetupContext): unknown;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        state = component.setup(props, context);
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.use(i18n);
  app.mount({});
  unmount = () => app.unmount();
  return state;
}
function sentRequest(index: number) {
  const request = sdk.sendChatRoomMessage.mock.calls.at(index)?.[0];
  if (!request) throw new Error("Missing message request");
  return request;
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
it("не создаёт новое поручение после потери ответа и вытеснения цитаты за границу страницы", async () => {
  const { state, props, room } = mount(reply);
  state.body.value = "Сверьте итог";
  const accepted = new Set<string>();
  sdk.sendChatRoomMessage.mockImplementation(({ headers }) => {
    accepted.add(headers["Idempotency-Key"]);
    return Promise.reject(new Error("Response lost"));
  });
  await state.submit();
  const sent = sentRequest(0);
  expect(sent.body.replyRef).toBe(reply.ref);
  expect(sent.headers["If-Match"]).toBe('"2"');
  const read = (cursor?: string) =>
    Promise.resolve(
      cursor
        ? { items: [reply], nextCursor: "" }
        : {
            items: Array.from({ length: 30 }, (_, i) => ({
              ...reply,
              ref: "new" + String(i),
            })),
            nextCursor: "older",
          },
    );
  const signal = new AbortController().signal;
  const refresh = async (minimum: number) => {
    const page = await readWindow(read, minimum, signal);
    props.reply = page.items.find((item) => item.ref === props.replyRef);
  };
  await refresh(30);
  const canSendWithoutQuote = state.valid.value;
  room.version++;
  await refresh(31);
  sdk.sendChatRoomMessage.mockImplementation(({ headers }) => {
    accepted.add(headers["Idempotency-Key"]);
    return apiResponse({ ref: "sent" });
  });
  await state.submit();
  expect(accepted.size).toBe(1);
  expect(canSendWithoutQuote).toBe(false);
  const retried = sentRequest(-1);
  expect(retried.headers).toEqual(sent.headers);
  expect(retried.body).toEqual(sent.body);
  expect(state.body.value).toBe("");
});

it("при явной отмене пропавшей цитаты создаёт отдельную команду без ответа сотруднику", async () => {
  const { state, props } = mount(reply);
  state.body.value = "Обсудим";
  sdk.sendChatRoomMessage.mockRejectedValue(new Error("Response lost"));
  await state.submit();
  const first = sentRequest(0);
  props.reply = undefined;
  expect(state.valid.value).toBe(false);
  props.replyRef = "";
  sdk.sendChatRoomMessage.mockImplementation(() =>
    apiResponse({ ref: "sent" }),
  );
  await state.submit();
  const next = sentRequest(-1);
  expect(next.headers["Idempotency-Key"]).not.toBe(
    first.headers["Idempotency-Key"],
  );
  expect(next.body.replyRef).toBeUndefined();
  expect(next.body.mentions).toEqual([]);
  expect(state.body.value).toBe("");
});

it("при повторе создания после обновления списка участников сохраняет ключ до изменения состава", async () => {
  sdk.listChatRooms.mockImplementation(() =>
    apiResponse({ users: [{ ref: "other", name: "Коллега" }] }),
  );
  sdk.listAgents.mockImplementation(() => apiResponse({ items: [] }));
  const keys = new Set<string>();
  sdk.createChatRoom.mockImplementation(({ headers }) => {
    keys.add(headers["Idempotency-Key"]);
    return Promise.reject(new Error("Response lost"));
  });
  const state = mountForm(RoomEditor, {
    projectRef: "project",
    userRef: "self",
  }) as {
    title: Ref<string>;
    users: Ref<string[]>;
    people: Ref<{ ref: string }[]>;
    ready: Ref<boolean>;
    save(): Promise<void>;
  };
  await vi.waitFor(() => expect(state.ready.value).toBe(true));
  state.title.value = "Отчёты";
  state.users.value = ["other"];
  await nextTick();
  await state.save();
  expect(keys.size).toBe(1);
  const attempts = sdk.createChatRoom.mock.calls.length;
  window.dispatchEvent(new Event("pagehide"));
  expect(state.ready.value).toBe(false);
  expect(state.people.value).toEqual([]);
  await state.save();
  expect(sdk.createChatRoom).toHaveBeenCalledTimes(attempts);
  window.dispatchEvent(new Event("pageshow"));
  await vi.waitFor(() => expect(state.ready.value).toBe(true));
  expect(state.users.value).toEqual(["other"]);
  await state.save();
  expect(sdk.createChatRoom.mock.calls.length).toBeGreaterThan(attempts);
  expect(keys.size).toBe(1);
  state.users.value = [];
  await nextTick();
  sdk.createChatRoom.mockImplementation(({ headers }) => {
    keys.add(headers["Idempotency-Key"]);
    return apiResponse({ ref: "room" });
  });
  await state.save();
  expect(keys.size).toBe(2);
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
