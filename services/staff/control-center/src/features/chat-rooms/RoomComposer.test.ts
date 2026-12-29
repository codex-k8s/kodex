import {
  computed,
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
import { createDeferred } from "@/test-utils/create-deferred";
import { apiResponse } from "@/test-utils/api-response";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import type {
  ChatRoom,
  ChatRoomMessage,
  SendChatRoomMessageInput,
} from "@/shared/api/generated/openapi/types.gen";
import ChatRooms from "./ChatRooms.vue";
import RoomComposer from "./RoomComposer.vue";
import RoomEditor from "./RoomEditor.vue";
import { readWindow, recipients } from "./model";

vi.mock("vue-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("vue-router")>()),
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ replace: vi.fn() }),
}));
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
  readChatRoom: vi.fn(),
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
  problem: Ref<{ status: number } | undefined>;
  files: Ref<{ file: File; ref?: string }[]>;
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
function testRoom() {
  return reactive<ChatRoom>({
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
}
function mount(reply?: ChatRoomMessage) {
  const room = testRoom();
  const props = reactive({ room, reply, replyRef: reply?.ref ?? "" });
  const state = mountForm(RoomComposer, props) as Composer;
  return { state, room, props };
}
function mountForm(
  form: unknown,
  props: object,
  listeners: Record<string, () => void> = {},
) {
  const prior = unmount;
  if (!prior) {
    vi.stubGlobal(
      "window",
      Object.assign(new EventTarget(), {
        location: { origin: "https://chat.example.invalid" },
      }),
    );
    vi.stubGlobal(
      "document",
      Object.assign(new EventTarget(), {
        cookie: "__Host-kodex-csrf=" + "a".repeat(43),
        hidden: false,
      }),
    );
  }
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
    listeners,
  );
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.use(i18n);
  app.mount({});
  unmount = () => {
    app.unmount();
    prior?.();
  };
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
  cleanUpload();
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

function cleanUpload() {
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
}

it("не превращает отказанный выбор по @ в обычную отправку и сохраняет старый режим при отсутствии списка", async () => {
  const { state, room } = mount();
  state.body.value = "Проверьте @пер";
  room.launchableAgentRefs = [];
  state.mention("one");
  await state.submit();
  expect(state.targets.value).toEqual([]);
  expect(state.body.value).toBe("Проверьте @пер");
  expect(sdk.sendChatRoomMessage).not.toHaveBeenCalled();
  delete room.launchableAgentRefs;
  state.mention("one");
  expect(state.targets.value).toEqual(["one"]);
  expect(state.valid.value).toBe(true);
});

it("блокирует выбранное упоминание при отзыве во время загрузки вложения", async () => {
  const { state, room } = mount();
  room.launchableAgentRefs = ["one", "two"];
  state.body.value = "Проверьте документ";
  state.mention("two");
  state.add([new File(["x"], "документ.pdf")]);
  cleanUpload();
  const upload = createDeferred<unknown>();
  sdk.uploadArtifact.mockImplementationOnce(() => upload.promise);
  const sending = state.submit();
  expect(sdk.uploadArtifact).toHaveBeenCalledOnce();
  room.launchableAgentRefs = ["one"];
  upload.resolve(
    apiResponse({ ref: "file", scanState: "CLEAN", lifecycleState: "ACTIVE" }),
  );
  await sending;
  expect(state.body.value).toBe("Проверьте документ");
  expect(state.targets.value).toEqual(["two"]);
  expect(state.valid.value).toBe(false);
  await state.submit();
  expect(sdk.sendChatRoomMessage).not.toHaveBeenCalled();
  room.launchableAgentRefs = ["two"];
  sdk.sendChatRoomMessage.mockImplementation(() =>
    apiResponse({ ref: "sent" }),
  );
  await state.submit();
  expect(sentRequest(0).body.mentions).toEqual(["two"]);
  expect(sentRequest(0).body.attachmentSetRef).toBe("set");
  expect(sdk.uploadArtifact).toHaveBeenCalledOnce();
});

it("не разрешает ранее выбранный ответ сотруднику без запуска, разрешает ответ человеку и текст с @", async () => {
  const { state, props, room } = mount(reply);
  state.body.value = "Обсудим @Первый";
  room.launchableAgentRefs = [];
  expect(state.valid.value).toBe(false);
  await state.submit();
  expect(sdk.sendChatRoomMessage).not.toHaveBeenCalled();
  props.reply = { ...reply, ref: "human", fromAgent: false };
  props.replyRef = "human";
  sdk.sendChatRoomMessage.mockImplementation(() =>
    apiResponse({ ref: "sent" }),
  );
  await state.submit();
  expect(sentRequest(0).body).toMatchObject({
    text: "Обсудим @Первый",
    replyRef: "human",
    mentions: [],
  });
});

it("сохраняет в выборе прежний состав и исключает новых неготовых сотрудников после обновления", async () => {
  const room = testRoom();
  const candidate = { ref: "new", enabled: true, state: "READY" };
  const items = [
    { ...room.agents[0], enabled: false, state: "DISABLED" },
    { ...room.agents[1], enabled: true, state: "DRAFT" },
    candidate,
    { ref: "unready", enabled: true, state: "RUNNING" },
    { ref: "draft", enabled: true, state: "DRAFT" },
    { ref: "disabled", enabled: false, state: "READY" },
    { ref: "system", enabled: true, state: "READY", system: true },
  ];
  sdk.listChatRooms.mockImplementation(() => apiResponse({ users: [] }));
  sdk.listAgents.mockImplementation(() => apiResponse({ items }));
  const state = mountForm(RoomEditor, { room, userRef: "self" }) as {
    agents: Ref<ChatRoom["agents"]>;
    selected: Ref<string[]>;
    ready: Ref<boolean>;
    readDirectory(): Promise<void>;
  };
  await vi.waitFor(() => expect(state.ready.value).toBe(true));
  expect(state.agents.value.map((a) => a.ref)).toEqual(["one", "two", "new"]);
  state.selected.value = ["two", "new"];
  candidate.state = "DISABLED";
  await state.readDirectory();
  expect(state.agents.value.map((a) => a.ref)).toEqual(["one", "two"]);
  expect(state.selected.value).toEqual(["two"]);
});

async function openThread() {
  const room = testRoom();
  room.launchableAgentRefs = ["one"];
  const page = { room, items: [reply], nextCursor: "" };
  sdk.readChatRoom.mockImplementationOnce(() => apiResponse(page));
  const group = mountForm(ChatRooms, { target: room.ref, userRef: "self" }) as {
    room: Ref<ChatRoom | undefined>;
    messages: Ref<ChatRoomMessage[]>;
    suspended: Ref<boolean>;
    issue: Ref<{ status: number } | undefined>;
    reply: Ref<string>;
    byRef: Ref<Map<string, ChatRoomMessage>>;
    replyDisabled(message: ChatRoomMessage): boolean;
    respond(message: ChatRoomMessage): void;
    deniedSend(): void;
    load(): Promise<void>;
  };
  await vi.waitFor(() => expect(group.room.value?.ref).toBe(room.ref));
  group.respond(reply);
  expect(group.reply.value).toBe(reply.ref);
  const props = reactive({
    room: group.room,
    replyRef: group.reply,
    suspended: group.suspended,
    reply: computed(() =>
      group.suspended.value
        ? undefined
        : group.byRef.value.get(group.reply.value),
    ),
  });
  const state = mountForm(RoomComposer, props, {
    onDenied: () => group.deniedSend(),
  }) as Composer;
  state.body.value = "Проверьте приложение";
  return { state, group, page };
}

function refused(status: number) {
  return { response: new Response(null, { status }) };
}

it.each([403, 404])(
  "при отказе отправки %i скрывает историю до сверки и сохраняет черновик с вложением при доступной беседе",
  async (status) => {
    const { state, group, page } = await openThread();
    const pending = createDeferred<unknown>();
    sdk.readChatRoom.mockImplementationOnce(() => pending.promise);
    sdk.sendChatRoomMessage.mockResolvedValueOnce(refused(status));
    cleanUpload();
    state.add([new File(["x"], "приложение.pdf")]);
    state.mention("one");
    await state.submit();
    expect(group.suspended.value).toBe(true);
    expect(state.valid.value).toBe(false);
    expect(group.replyDisabled(reply)).toBe(true);
    expect(sdk.readChatRoom).toHaveBeenCalledTimes(2);
    const fresh = { ...page, room: { ...page.room, launchableAgentRefs: [] } };
    pending.resolve(apiResponse(fresh));
    await vi.waitFor(() => expect(group.suspended.value).toBe(false));
    expect(group.messages.value).toEqual([reply]);
    expect(state.body.value).toBe("Проверьте приложение");
    expect(state.problem.value?.status).toBe(status);
    expect(state.files.value[0]?.file.name).toBe("приложение.pdf");
    expect(state.targets.value).toEqual(["one"]);
    expect(group.replyDisabled(reply)).toBe(true);
    expect(group.replyDisabled({ ...reply, fromAgent: false })).toBe(false);
    await state.submit();
    expect(sdk.sendChatRoomMessage).toHaveBeenCalledOnce();
    sdk.readChatRoom.mockImplementationOnce(() => apiResponse(page));
    await group.load();
    expect(state.valid.value).toBe(true);
    sdk.sendChatRoomMessage.mockImplementationOnce(() =>
      apiResponse({ ref: "sent" }),
    );
    await state.submit();
    expect(sentRequest(1)).toMatchObject({
      headers: sentRequest(0).headers,
      body: sentRequest(0).body,
    });
    expect(sdk.uploadArtifact).toHaveBeenCalledOnce();
    expect(sdk.finalizeAttachmentSet).toHaveBeenCalledOnce();
  },
);

it.each([403, 404])(
  "после ошибки связи скрывает историю до подтверждения отказа %i и отбрасывает запоздалое чтение",
  async (status) => {
    const { state, group, page } = await openThread();
    const late = createDeferred<unknown>();
    sdk.readChatRoom.mockImplementationOnce(() => late.promise);
    const before = group.load();
    sdk.readChatRoom.mockResolvedValueOnce(refused(503));
    sdk.sendChatRoomMessage.mockResolvedValueOnce(refused(status));
    await state.submit();
    await vi.waitFor(() => expect(group.issue.value?.status).toBe(503));
    expect(group.suspended.value).toBe(true);
    expect(state.valid.value).toBe(false);
    sdk.readChatRoom.mockResolvedValueOnce(refused(status));
    await group.load();
    expect(group.issue.value?.status).toBe(status);
    late.resolve(apiResponse(page));
    await before;
    expect(group.room.value).toBeUndefined();
    expect(group.messages.value).toEqual([]);
    expect(group.reply.value).toBe("");
    expect(sdk.sendChatRoomMessage).toHaveBeenCalledOnce();
  },
);

it("прерывает автоматический повтор при отзыве запуска и сохраняет исходный ключ для явного повтора", async () => {
  const { state, room } = mount(reply);
  room.launchableAgentRefs = ["one"];
  state.body.value = "Проверьте поручение";
  sdk.sendChatRoomMessage.mockImplementationOnce(() => {
    room.launchableAgentRefs = [];
    return Promise.resolve(refused(503));
  });
  await state.submit();
  expect(sdk.sendChatRoomMessage).toHaveBeenCalledOnce();
  expect(state.body.value).toBe("Проверьте поручение");
  expect(state.valid.value).toBe(false);
  room.launchableAgentRefs = ["one"];
  room.version++;
  sdk.sendChatRoomMessage.mockImplementationOnce(() =>
    apiResponse({ ref: "sent" }),
  );
  await state.submit();
  expect(sentRequest(1)).toMatchObject({
    headers: sentRequest(0).headers,
    body: sentRequest(0).body,
  });
});
