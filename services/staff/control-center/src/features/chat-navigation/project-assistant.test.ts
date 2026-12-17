import { effectScope, ref } from "vue";
import { createPinia, defineStore } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { AppProblem } from "@/shared/api/problem";
import { readProjectAssistant } from "@/features/assistant/api";
import { loadProject } from "@/features/projects/api";
import type {
  Project,
  ProjectAssistantProfile,
} from "@/shared/api/generated/openapi/types.gen";
import type { usePlatformStore } from "@/features/platform/store";
import {
  readChatAssistant,
  useAssistantCardRevision,
  useChatAssistantPage,
} from "./project-assistant";

vi.mock("@/features/assistant/api", () => ({ readProjectAssistant: vi.fn() }));
vi.mock("@/features/projects/api", () => ({ loadProject: vi.fn() }));

const card = {
  ref: "project1",
  lifecycle: "ACTIVE",
  nextActions: ["CREATE_PROJECT_ASSISTANT"],
} as const;
const available = { ...card, nextActions: ["OPEN"] } as Project;
const missing = { ...card, nextActions: [...card.nextActions] } as Project;
const active = {
  projectRef: "project1",
  agentRef: "agent1",
  ref: "assistant1",
  state: "ACTIVE",
  name: "Помощник",
  version: 1,
  createdAt: "",
  updatedAt: "",
} satisfies ProjectAssistantProfile;
const signal = new AbortController().signal;

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(readProjectAssistant).mockResolvedValue(active);
  vi.mocked(loadProject).mockResolvedValue(missing);
});
describe("Проверка помощника в дереве чатов", () => {
  it("при доступном создании не запрашивает профиль и повторно не читает свежую карточку", async () => {
    expect(await readChatAssistant("project1", missing, signal)).toEqual({
      items: [],
    });
    expect(loadProject).not.toHaveBeenCalled();
    expect(readProjectAssistant).not.toHaveBeenCalled();
  });
  it("без действия создания проверяет профиль даже при пустом каталоге сотрудников", async () => {
    expect(
      await readChatAssistant(
        "project1",
        { ...available, nextActions: [] },
        signal,
      ),
    ).toEqual({ items: [active] });
    expect(readProjectAssistant).toHaveBeenCalledWith("project1", signal);
  });
  it("после события сотрудника или прав проверяет свежие действия без опоры на версию проекта", async () => {
    const store = defineStore("chat-assistant-fixture", {
      actions: {
        applyPlatformSnapshot(kind: string) {
          return kind;
        },
        reloadPlatformKind(kind: string) {
          return kind;
        },
        applyRealtimeAvailability() {
          return true;
        },
      },
    })(createPinia());
    const scope = effectScope();
    const revision =
      scope.run(() =>
        useAssistantCardRevision(
          store as unknown as ReturnType<typeof usePlatformStore>,
        ),
      ) ?? ref(-1);
    const branch = scope.run(() =>
      useChatAssistantPage(
        () => "owner:project1",
        () => "project1",
        () => ({
          revision: revision.value,
          card: revision.value === 0 ? missing : undefined,
        }),
      ),
    );
    await vi.waitFor(() => expect(branch?.loading.value).toBe(false));
    expect(revision.value).toBe(0);
    store.applyPlatformSnapshot("RUN");
    expect(revision.value).toBe(0);
    expect(loadProject).not.toHaveBeenCalled();
    expect(readProjectAssistant).not.toHaveBeenCalled();
    store.applyPlatformSnapshot("MEMBERSHIP");
    await vi.waitFor(() => expect(loadProject).toHaveBeenCalledTimes(1));
    expect(readProjectAssistant).not.toHaveBeenCalled();
    vi.mocked(loadProject).mockResolvedValue(available);
    store.applyPlatformSnapshot("AGENT");
    await vi.waitFor(() => expect(branch?.items.value).toEqual([active]));
    expect(loadProject).toHaveBeenCalledTimes(2);
    expect(readProjectAssistant).toHaveBeenCalledTimes(1);
    store.reloadPlatformKind("PLATFORM_MEMBERSHIP");
    store.applyRealtimeAvailability();
    expect(revision.value).toBe(4);
    scope.stop();
    store.applyPlatformSnapshot("AGENT");
    expect(revision.value).toBe(4);
  });
  it("не принимает чужую карточку или просроченный ответ за отсутствие помощника", async () => {
    await expect(
      readChatAssistant("other", missing, signal),
    ).rejects.toMatchObject({ status: 502 });
    const cancelled = new AbortController();
    const read = readChatAssistant("project1", undefined, cancelled.signal);
    cancelled.abort();
    await expect(read).rejects.toMatchObject({ name: "AbortError" });
    expect(readProjectAssistant).not.toHaveBeenCalled();
  });
  it("скрывает неактивный профиль и сохраняет ошибки доступа и сервера", async () => {
    vi.mocked(readProjectAssistant).mockResolvedValueOnce({
      ...active,
      state: "DISABLED",
    });
    expect(await readChatAssistant("project1", available, signal)).toEqual({
      items: [],
    });
    const denied = new AppProblem({
      status: 403,
      code: "FORBIDDEN",
      kind: "forbidden",
      retryable: false,
    });
    vi.mocked(readProjectAssistant).mockRejectedValueOnce(denied);
    await expect(readChatAssistant("project1", available, signal)).rejects.toBe(
      denied,
    );
    const broken = new Error("Read failed");
    vi.mocked(loadProject).mockRejectedValueOnce(broken);
    await expect(readChatAssistant("project1", undefined, signal)).rejects.toBe(
      broken,
    );
  });
  it("различает отсутствие профиля и недоступность проекта", async () => {
    const gone = new AppProblem({
      status: 404,
      code: "NOT_FOUND",
      kind: "not-found",
      retryable: false,
    });
    vi.mocked(readProjectAssistant).mockRejectedValueOnce(gone);
    expect(await readChatAssistant("project1", available, signal)).toEqual({
      items: [],
    });
    vi.mocked(loadProject).mockRejectedValueOnce(gone);
    await expect(readChatAssistant("project1", undefined, signal)).rejects.toBe(
      gone,
    );
  });
});
