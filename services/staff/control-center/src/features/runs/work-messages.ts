import { computed, onScopeDispose, ref, shallowRef, watch } from "vue";

import {
  cancelWorkMessage,
  listWorkMessages,
  preflightWorkMessageAttachments,
  sendWorkMessage,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  WorkMessage,
  WorkMessageMode,
  WorkMessageRecipient,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { mutateWithRetry } from "@/shared/api/mutation";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { asProblem, unwrap, type AppProblem } from "@/shared/api/problem";

const pageSize = 200;
// Ждём квитанции чаще, чем проверяем возможные сообщения с другого устройства.
const pendingIntervalMs = 4000;
const activeIntervalMs = 30000;
const modes = new Set<string>([
  "STEER",
  "QUEUE",
  "INTERRUPT",
  "STOP",
  "RESUME",
]);

export function isExecutionControl(mode: WorkMessageMode): boolean {
  return mode === "STOP" || mode === "RESUME";
}

// В preflight отказы вложения возникают только после допуска той же сессии к тексту.
export function workMessageTextAllowed(
  recipient: WorkMessageRecipient,
): boolean {
  return (
    recipient.state === "ACCEPTED" ||
    (recipient.state === "FAILED" &&
      (recipient.reason === "ATTACHMENT_ACCESS_DENIED" ||
        recipient.reason === "FILE_SIZE_LIMIT_EXCEEDED" ||
        recipient.reason === "ATTACHMENT_FORMAT_UNSUPPORTED" ||
        recipient.reason === "ATTACHMENT_SESSION_UNAVAILABLE"))
  );
}

export interface WorkMessageAttempt {
  input: string;
  key: string;
  mode?: WorkMessageMode;
  sessionRefs: string[];
  attachmentSetRef?: string;
}

export function decodeWorkMessageAttempt(value: unknown): WorkMessageAttempt {
  if (
    value &&
    typeof value === "object" &&
    "input" in value &&
    typeof value.input === "string" &&
    "key" in value &&
    typeof value.key === "string" &&
    "mode" in value &&
    typeof value.mode === "string" &&
    modes.has(value.mode) &&
    "sessionRefs" in value &&
    Array.isArray(value.sessionRefs)
  ) {
    const sessionRefs = value.sessionRefs.filter(
      (ref): ref is string => typeof ref === "string",
    );
    if (
      sessionRefs.length &&
      sessionRefs.length <= 50 &&
      new Set(sessionRefs).size === sessionRefs.length
    )
      return {
        input: value.input,
        key: value.key,
        mode: value.mode as WorkMessageMode,
        sessionRefs,
        ...("attachmentSetRef" in value &&
        typeof value.attachmentSetRef === "string"
          ? { attachmentSetRef: value.attachmentSetRef }
          : {}),
      };
  }
  return { input: "", key: "", sessionRefs: [] };
}

export function freezeWorkMessageAttempt(
  previous: WorkMessageAttempt,
  input: string,
  mode: WorkMessageMode,
  sessionRefs: string[],
  createKey: () => string,
  attachmentSetRef?: string,
): WorkMessageAttempt {
  if (
    previous.input === input &&
    previous.key &&
    previous.mode === mode &&
    previous.sessionRefs.length
  )
    return previous;
  return {
    input,
    key: createKey(),
    mode,
    sessionRefs: [...sessionRefs],
    ...(attachmentSetRef ? { attachmentSetRef } : {}),
  };
}

interface WorkMessageContext {
  owner: string;
  rootRunRef: string;
}

export function pendingMessage(message: WorkMessage): boolean {
  return message.recipients.some((recipient) =>
    ["ACCEPTED", "WAIT_STEP", "WAIT_TASK", "CANCEL_PENDING"].includes(
      recipient.state,
    ),
  );
}

function assertMessage(message: WorkMessage, workRef: string): void {
  if (
    message.rootRunRef !== workRef ||
    !message.ref ||
    !Number.isSafeInteger(message.sequence) ||
    message.sequence < 1 ||
    !Number.isSafeInteger(message.version) ||
    message.version < 1 ||
    new Set(message.recipients.map((entry) => entry.sessionRef)).size !==
      message.recipients.length
  )
    throw new Error("Work message scope is invalid");
}

export function useWorkMessages(
  context: () => WorkMessageContext | undefined,
  activeWork: () => boolean,
) {
  const items = shallowRef<WorkMessage[]>([]);
  const readProblem = shallowRef<AppProblem>();
  const writeProblem = shallowRef<AppProblem>();
  const problem = computed(() => writeProblem.value ?? readProblem.value);
  const busy = ref(false);
  const key = () => {
    const value = context();
    return value ? JSON.stringify(value) : "";
  };
  let reading: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let disposed = false;
  let forbidden = false;
  let retryAt = 0;
  let unchangedPolls = 0;
  let generation = 0;
  const isCurrent = (expected: string, observed: number, signal: AbortSignal) =>
    !disposed &&
    !signal.aborted &&
    generation === observed &&
    key() === expected;

  function schedule(): void {
    clearTimeout(timer);
    const pending = items.value.some(pendingMessage);
    if (
      disposed ||
      forbidden ||
      !key() ||
      !(activeWork() || pending || retryAt)
    )
      return;
    const interval =
      pending || readProblem.value
        ? Math.min(
            activeIntervalMs,
            pendingIntervalMs * 2 ** Math.floor(unchangedPolls / 3),
          )
        : activeIntervalMs;
    timer = setTimeout(
      () => {
        timer = undefined;
        if (
          typeof document !== "undefined" &&
          document.visibilityState === "hidden"
        )
          schedule();
        else void refresh();
      },
      Math.max(interval, retryAt - Date.now()),
    );
  }

  async function refresh(): Promise<void> {
    const scope = context();
    const expected = key();
    if (!scope || reading || disposed) return;
    if (Date.now() < retryAt) {
      if (timer === undefined) schedule();
      return;
    }
    retryAt = 0;
    const request = new AbortController();
    reading = request;
    const signal = AbortSignal.any([request.signal, ownerRequestSignal()]);
    try {
      const readback: WorkMessage[] = [];
      const refs = new Set<string>();
      let afterSequence = 0;
      let page: WorkMessage[];
      do {
        const { data } = await unwrap(
          listWorkMessages({
            path: { runRef: scope.rootRunRef },
            query: { afterSequence, limit: pageSize },
            signal: requestSignal(signal),
          }),
        );
        page = data.items;
        if (page.length > pageSize)
          throw new Error("Work message page exceeds its limit");
        for (const message of page) {
          assertMessage(message, scope.rootRunRef);
          if (message.sequence <= afterSequence || refs.has(message.ref))
            throw new Error("Work message history is out of order");
          afterSequence = message.sequence;
          refs.add(message.ref);
          readback.push(message);
        }
      } while (page.length === pageSize && !signal.aborted);
      if (!signal.aborted && key() === expected) {
        // После нескольких одинаковых квитанций увеличиваем паузу. В том числе
        // если работа остановилась, но получатель ещё ожидает завершения.
        const unchanged =
          readback.length === items.value.length &&
          readback.every((message, index) => {
            const previous = items.value[index];
            return (
              previous?.ref === message.ref &&
              previous.version === message.version
            );
          });
        unchangedPolls =
          unchanged && readback.some(pendingMessage)
            ? Math.min(9, unchangedPolls + 1)
            : 0;
        items.value = readback;
        readProblem.value = undefined;
        forbidden = false;
      }
    } catch (error) {
      if (signal.aborted || key() !== expected) return;
      const failure = asProblem(error);
      if (failure.status === 429) {
        retryAt = Date.now() + (failure.retryAfterSeconds ?? 30) * 1000;
      }
      if ([401, 403, 404].includes(failure.status)) {
        items.value = [];
        forbidden = true;
      }
      readProblem.value = failure;
    } finally {
      if (reading === request) {
        reading = undefined;
        if (!signal.aborted && key() === expected) schedule();
      }
    }
  }

  async function write(
    action: (workRef: string) => Promise<WorkMessage>,
  ): Promise<WorkMessage | undefined> {
    const scope = context();
    const expected = key();
    if (!scope || busy.value || disposed) return undefined;
    const ownerSignal = ownerRequestSignal();
    const observed = generation;
    busy.value = true;
    writeProblem.value = undefined;
    try {
      const message = await action(scope.rootRunRef);
      if (!isCurrent(expected, observed, ownerSignal)) return undefined;
      assertMessage(message, scope.rootRunRef);
      reading?.abort();
      reading = undefined;
      unchangedPolls = 0;
      const messages = new Map(items.value.map((entry) => [entry.ref, entry]));
      if (message.version >= (messages.get(message.ref)?.version ?? 0))
        messages.set(message.ref, message);
      items.value = [...messages.values()].sort(
        (first, second) => first.sequence - second.sequence,
      );
      void refresh();
      return message;
    } catch (error) {
      if (isCurrent(expected, observed, ownerSignal))
        writeProblem.value = asProblem(error);
      return undefined;
    } finally {
      if (isCurrent(expected, observed, ownerSignal)) busy.value = false;
    }
  }

  function send(
    mode: WorkMessageMode,
    text: string,
    sessionRefs: string[],
    idempotencyKey: string,
    attachmentSetRef?: string,
  ) {
    return write(
      async (workRef) =>
        (
          await mutateWithRetry(
            (headers) =>
              sendWorkMessage({
                path: { runRef: workRef },
                body: {
                  mode,
                  text,
                  sessionRefs,
                  ...(attachmentSetRef ? { attachmentSetRef } : {}),
                },
                headers: { ...headers },
                signal: requestSignal(),
              }),
            undefined,
            idempotencyKey,
          )
        ).data,
    );
  }

  async function preflight(
    mode: WorkMessageMode,
    sessionRefs: string[],
    signal: AbortSignal,
    attachmentSetRef?: string,
  ) {
    const scope = context();
    if (!scope) throw new Error("Work attachment scope is unavailable");
    const { data } = await mutateWithRetry((headers) =>
      preflightWorkMessageAttachments({
        path: { runRef: scope.rootRunRef },
        body: {
          mode,
          sessionRefs,
          ...(attachmentSetRef ? { attachmentSetRef } : {}),
        },
        headers: { ...headers },
        signal: requestSignal(signal),
      }),
    );
    signal.throwIfAborted();
    const admitted = new Set(
      data.recipients.map((recipient) => recipient.sessionRef),
    );
    if (
      !data.reason &&
      (admitted.size !== data.recipients.length ||
        admitted.size > 50 ||
        (sessionRefs.length > 0 &&
          (admitted.size !== sessionRefs.length ||
            sessionRefs.some((ref) => !admitted.has(ref)))))
    )
      throw new Error("Work attachment preflight recipients changed");
    return data;
  }

  function cancel(message: WorkMessage) {
    if (message.rootRunRef !== context()?.rootRunRef || !message.mine)
      return Promise.resolve(undefined);
    return write(
      async (workRef) =>
        (
          await mutateWithRetry((headers) => {
            const version = headers["If-Match"];
            if (!version) throw new Error("Work message version is required");
            return cancelWorkMessage({
              path: { runRef: workRef, messageRef: message.ref },
              headers: { ...headers, "If-Match": version },
              signal: requestSignal(),
            });
          }, message.version)
        ).data,
    );
  }

  watch(
    key,
    () => {
      generation++;
      retryAt = 0;
      unchangedPolls = 0;
      reading?.abort();
      reading = undefined;
      clearTimeout(timer);
      items.value = [];
      readProblem.value = undefined;
      writeProblem.value = undefined;
      busy.value = false;
      forbidden = false;
      void refresh();
    },
    { immediate: true, flush: "sync" },
  );
  watch(activeWork, (active, previous) => {
    unchangedPolls = 0;
    if (previous && !active) void refresh();
    else schedule();
  });
  const focus = () => {
    if (
      typeof document === "undefined" ||
      document.visibilityState !== "hidden"
    )
      void refresh();
  };
  if (typeof document !== "undefined")
    document.addEventListener("visibilitychange", focus);
  if (typeof window !== "undefined") window.addEventListener("focus", focus);
  onScopeDispose(() => {
    disposed = true;
    if (typeof document !== "undefined")
      document.removeEventListener("visibilitychange", focus);
    reading?.abort();
    clearTimeout(timer);
    if (typeof window !== "undefined")
      window.removeEventListener("focus", focus);
  });
  return { items, problem, busy, refresh, send, cancel, preflight };
}
