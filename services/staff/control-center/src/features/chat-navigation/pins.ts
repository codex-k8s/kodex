import { onScopeDispose, ref, shallowRef, watch } from "vue";
import {
  listChatPins,
  replaceChatPins,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  ChatPin,
  ChatPinIdentity,
  ChatPinPage,
  LogicalWork,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { mutateWithRetry } from "@/shared/api/mutation";
import { asProblem, unwrap, type AppProblem } from "@/shared/api/problem";
import { versionedMutationHeaders } from "@/shared/api/versioned-mutation-headers";
import { chatNodeKey } from "./model";
import type { ChatReadRecovery } from "./read-recovery";

export function pinKey(identity: ChatPinIdentity): string {
  return chatNodeKey(identity.kind, identity.ref, identity.workRef);
}

// В дереве личная переписка представлена одной строкой. Закрепление
// сохраняет адрес сессии, но называется так же, как исходный разговор.
export function pinnedConversation(
  pin: ChatPin,
  work?: Pick<
    LogicalWork,
    "projectRef" | "rootRunRef" | "target" | "sessions" | "title"
  >,
) {
  if (
    pin.kind !== "SESSION" ||
    !work ||
    !pin.projectRef ||
    work.projectRef !== pin.projectRef ||
    work.rootRunRef !== pin.workRef ||
    work.target.type !== "AGENT" ||
    work.sessions.length !== 1 ||
    work.sessions[0]?.sessionRef !== pin.ref
  )
    return;
  return { title: work.title, subject: work.target.displayName };
}

function pinIdentity(pin: ChatPin): ChatPinIdentity {
  return {
    kind: pin.kind,
    ref: pin.ref,
    projectRef: pin.projectRef,
    workRef: pin.workRef,
  };
}

// BroadcastChannel передаёт только сигнал перечитать сервер. Выбранные чаты, проекты и черновики остаются в своей вкладке.
export function useChatPins(owner: () => string, recover?: ChatReadRecovery) {
  const page = shallowRef<ChatPinPage>();
  const problem = shallowRef<AppProblem>();
  const loading = ref(false);
  const saving = ref(false);
  let readRequest: AbortController | undefined;
  let channel: BroadcastChannel | undefined;
  let scopeGeneration = 0;
  let pendingRefresh = false;

  async function load(keepIssue = false, initial = false): Promise<void> {
    const requestOwner = owner();
    if (!requestOwner) return;
    if (saving.value) {
      pendingRefresh = true;
      return;
    }
    pendingRefresh = false;
    readRequest?.abort();
    const controller = new AbortController();
    readRequest = controller;
    const generation = scopeGeneration;
    const active = () =>
      !controller.signal.aborted &&
      owner() === requestOwner &&
      generation === scopeGeneration;
    loading.value = true;
    if (!keepIssue) problem.value = undefined;
    try {
      const response = await unwrap(
        listChatPins({ signal: requestSignal(controller.signal) }),
      );
      if (active()) page.value = response.data;
    } catch (error) {
      if (!active()) return;
      const issue = asProblem(error);
      if (issue.kind === "forbidden" || issue.kind === "unauthorized")
        page.value = undefined;
      problem.value = issue;
      if (initial)
        recover?.(issue, controller.signal, async () => {
          if (active()) await load();
        });
    } finally {
      if (active()) loading.value = false;
    }
  }

  async function save(values: ChatPinIdentity[]): Promise<void> {
    const requestOwner = owner();
    const current = page.value;
    if (!current || !requestOwner || saving.value) return;
    const generation = scopeGeneration;
    const active = () =>
      owner() === requestOwner && generation === scopeGeneration;
    readRequest?.abort();
    loading.value = false;
    saving.value = true;
    problem.value = undefined;
    try {
      const response = await mutateWithRetry(
        (headers) =>
          replaceChatPins({
            body: { items: values },
            headers: versionedMutationHeaders(headers),
            signal: requestSignal(),
          }),
        current.version,
      );
      if (!active()) return;
      page.value = response.data;
      channel?.postMessage("changed");
    } catch (error) {
      if (!active()) return;
      problem.value = asProblem(error);
      pendingRefresh = true;
    } finally {
      if (active()) {
        saving.value = false;
        if (pendingRefresh) void load(Boolean(problem.value));
      }
    }
  }

  async function toggle(identity: ChatPinIdentity): Promise<void> {
    if (!page.value) return;
    const items = page.value.items.map(pinIdentity);
    const key = pinKey(identity);
    await save(
      items.some((item) => pinKey(item) === key)
        ? items.filter((item) => pinKey(item) !== key)
        : [...items, identity],
    );
  }

  async function reorder(
    sourceKey: string,
    anchorKey: string,
    after: boolean,
  ): Promise<void> {
    if (!page.value || sourceKey === anchorKey) return;
    const items = page.value.items.map(pinIdentity);
    const from = items.findIndex((item) => pinKey(item) === sourceKey);
    const anchor = items.findIndex((item) => pinKey(item) === anchorKey);
    if (from < 0 || anchor < 0) return;
    const boundary = anchor + (after ? 1 : 0);
    const to = boundary - (from < boundary ? 1 : 0);
    const selected = items[from];
    if (!selected || from === to) return;
    items.splice(from, 1);
    items.splice(to, 0, selected);
    await save(items);
  }

  async function move(
    identity: ChatPinIdentity,
    direction: -1 | 1,
  ): Promise<void> {
    const source = pinKey(identity);
    const items = page.value?.items ?? [];
    const from = items.findIndex((item) => pinKey(item) === source);
    if (from < 0) return;
    const neighbor = items[from + direction];
    if (neighbor) await reorder(source, pinKey(neighbor), direction === 1);
  }

  const focus = () => {
    void load();
  };
  watch(
    owner,
    (currentOwner) => {
      scopeGeneration += 1;
      readRequest?.abort();
      channel?.close();
      channel = undefined;
      page.value = undefined;
      problem.value = undefined;
      saving.value = false;
      loading.value = false;
      pendingRefresh = false;
      if (!currentOwner) return;
      if (typeof BroadcastChannel !== "undefined") {
        channel = new BroadcastChannel(`kodex.chat.pins.${currentOwner}`);
        channel.onmessage = focus;
      }
      void load(false, true);
    },
    { immediate: true },
  );
  if (typeof window !== "undefined") window.addEventListener("focus", focus);
  onScopeDispose(() => {
    scopeGeneration += 1;
    readRequest?.abort();
    channel?.close();
    if (typeof window !== "undefined")
      window.removeEventListener("focus", focus);
  });

  return {
    page,
    problem,
    loading,
    saving,
    toggle,
    move,
    reorder,
    reload: () => load(),
  };
}
