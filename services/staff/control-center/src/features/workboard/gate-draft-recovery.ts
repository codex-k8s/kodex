import {
  computed,
  onBeforeUnmount,
  onMounted,
  ref,
  watch,
  type Ref,
} from "vue";
import { useSessionStore } from "@/features/session/store";
import type {
  BootstrapState,
  OwnerGate,
} from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { asProblem } from "@/shared/api/problem";
import {
  guardProxyNavigation,
  ingressProxyRecoveryCode,
} from "@/shared/api/proxy-session-recovery";
import { supportViewRef } from "@/shared/api/support-context";
import { readAddressedGate } from "./gate-navigation";
import { sameOpenGate } from "./gate-refresh";

const draftLifetimeMs = 5 * 60_000;

type RecoveryState =
  | "idle"
  | "paused"
  | "checking"
  | "login"
  | "unavailable"
  | "discarded"
  | "restored";

function matchesDraft(expected: OwnerGate, current?: OwnerGate) {
  return (
    !!current &&
    sameOpenGate(expected, current) &&
    current.nextActions.includes("RESOLVE_GATE") &&
    current.allowedDecisions.length > 0 &&
    expected.allowedDecisions.length === current.allowedDecisions.length &&
    expected.allowedDecisions.every((choice) =>
      current.allowedDecisions.includes(choice),
    )
  );
}

// Черновик живёт только в замыкании текущего экрана. В общий обработчик
// попадает лишь признак удержания навигации. Решения и вложения не повторяем.
export function useGateDraftRecovery(
  comments: Ref<Record<string, string>>,
  bootstrap: () => BootstrapState | undefined,
  gates: () => OwnerGate[],
  context: () => string,
  pause: () => void,
  access: {
    sources: () => OwnerGate[];
    observe: (gate: OwnerGate) => void;
    restored?: (reference: string) => void;
  },
) {
  const state = ref<RecoveryState>("idle");
  const blocked = computed(
    () => state.value !== "idle" && state.value !== "restored",
  );
  const owner = ownerRequestSignal();
  let pending:
    | {
        controller: AbortController;
        drafts: Map<OwnerGate, string>;
        deadline: number;
        verify: (
          signal: AbortSignal,
          read: () => Promise<boolean>,
        ) => Promise<boolean>;
      }
    | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let unregister: (() => void) | undefined;
  let generation = 0;
  function clear() {
    clearTimeout(timer);
    pending?.drafts.clear();
    pending?.controller.abort();
    pending = undefined;
    if (blocked.value) state.value = "discarded";
  }
  function hold() {
    if (blocked.value) return !!pending;
    if (!Object.values(comments.value).some(Boolean)) return false;
    const user = bootstrap();
    if (owner.aborted || !user || user.supportViewRef || supportViewRef())
      return false;
    const drafts = new Map<OwnerGate, string>();
    for (const gate of gates()) {
      const draft = comments.value[gate.ref];
      if (
        draft &&
        gate.organizationRef === user.organizationRef &&
        matchesDraft(gate, gate)
      )
        drafts.set(
          { ...gate, allowedDecisions: [...gate.allowedDecisions] },
          draft,
        );
    }
    if (!drafts.size) return false;
    generation++;
    state.value = "paused";
    comments.value = {};
    pause();
    const guard = useSessionStore().captureOwnerRead(user);
    const deadline = Math.min(guard.deadline, Date.now() + draftLifetimeMs);
    pending = {
      controller: new AbortController(),
      drafts,
      deadline,
      verify: guard.verify,
    };
    timer = setTimeout(clear, Math.max(0, deadline - Date.now()));
    return true;
  }
  async function check() {
    const current = pending;
    const user = bootstrap();
    if (!current || state.value === "checking") return;
    if (!user || owner.aborted || current.deadline <= Date.now())
      return clear();
    state.value = "checking";
    const signal = current.controller.signal;
    try {
      const confirmed: OwnerGate[] = [];
      const verified = await current.verify(signal, async () => {
        for (const gate of current.drafts.keys()) {
          const fresh = await readAddressedGate(
            gate.ref,
            gate.projectRef,
            signal,
            gate.organizationRef,
          );
          if (!matchesDraft(gate, fresh)) return false;
          confirmed.push(fresh);
        }
        return true;
      });
      if (pending !== current) return;
      if (
        !verified ||
        signal.aborted ||
        current.deadline <= Date.now() ||
        supportViewRef() ||
        confirmed.length !== current.drafts.size
      )
        return clear();
      // После сверки владельца применяем только ограничения. Поздняя
      // квитанция меняет причину даже без смены версии или набора ответов.
      confirmed.forEach(access.observe);
      const visible = gates();
      for (const fresh of confirmed) {
        const card = visible.find((item) => item.ref === fresh.ref);
        if (
          !matchesDraft(fresh, card) ||
          card?.reworkPlan?.blockReason !== fresh.reworkPlan?.blockReason
        )
          return clear();
      }
      const restored: Record<string, string> = {};
      for (const [gate, text] of current.drafts) {
        access.restored?.(gate.ref);
        restored[gate.ref] = text;
      }
      clear();
      comments.value = restored;
      state.value = "restored";
    } catch (error) {
      if (pending !== current) return;
      const problem = asProblem(error);
      if (problem.code === ingressProxyRecoveryCode) state.value = "login";
      else if (problem.kind === "unavailable" || problem.retryable)
        state.value = "unavailable";
      else clear();
    }
  }
  function dispose() {
    generation++;
    unregister?.();
    owner.removeEventListener("abort", dispose);
    clear();
    comments.value = {};
  }
  onMounted(() => {
    if (owner.aborted) return;
    unregister = guardProxyNavigation(hold);
    owner.addEventListener("abort", dispose, { once: true });
  });
  onBeforeUnmount(dispose);
  // Пропуск в странице списка допустим до адресной сверки. Явный
  // отзыв, закрытие или смену версии не отменяет следующий старый ответ.
  watch(
    access.sources,
    (items) => {
      if (!pending) return;
      for (const gate of pending.drafts.keys()) {
        if (
          items.some(
            (item) => item.ref === gate.ref && !matchesDraft(gate, item),
          )
        )
          return clear();
      }
    },
    { flush: "sync" },
  );
  watch(
    [
      context,
      () => bootstrap()?.currentUser.ref,
      () => bootstrap()?.organizationRef,
      () => bootstrap()?.supportViewRef,
    ],
    () => {
      if (pending) clear();
      if (state.value === "restored") state.value = "idle";
    },
    { flush: "sync" },
  );
  return {
    state,
    blocked,
    check,
    generation: () => generation,
    dismiss() {
      if (state.value === "restored") state.value = "idle";
    },
    discard() {
      clear();
      window.location.reload();
    },
  };
}
