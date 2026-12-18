import { computed, onScopeDispose, ref, watch } from "vue";
import type {
  InteractionDeliveryView,
  TelegramSubscription,
  TelegramSubscriptionInput,
} from "@/shared/api/generated/openapi/types.gen";
import {
  ownerInvalidationSignal,
  ownerRequestSignal,
} from "@/shared/api/owner-lifetime";
import { asProblem, AppProblem } from "@/shared/api/problem";
import { setSnapshotValue } from "@/shared/lib/snapshot-equality";
import {
  enableProposal,
  type NotificationAudience,
  type NotificationEvent,
  type ConnectionChoice,
} from "./model";
import * as api from "./api";

export type TelegramNotificationsAPI = typeof api;

// Состояние области сохраняет черновик при переключении и сверяет версию по сигналу потока.
export function useTelegramNotifications(
  project: () => string,
  port: TelegramNotificationsAPI = api,
  audience: () => NotificationAudience = () => "PROJECT",
  personalConnection: () => ConnectionChoice | undefined = () => undefined,
  visible: () => boolean = () => true,
) {
  const subscription = ref<TelegramSubscription>();
  const baseline = ref<number>();
  const ready = ref(false);
  const canManage = ref(false);
  const busy = ref(false);
  const saving = ref(false);
  const problem = ref<AppProblem>();
  const refreshRequired = ref(false);
  const saved = ref(false);
  const connections = ref<ConnectionChoice[]>([]);
  const connectionPage = ref<string>();
  const deliveries = ref<InteractionDeliveryView[]>([]);
  const deliveryPage = ref<string>();
  const deliveryFailure = ref(false);
  const deliveryCursors = new Set<string>();
  const connectionRef = ref("");
  const hours = ref<number | "">("");
  const maxEffects = ref<number | "">("");
  const events = ref<NotificationEvent[]>(["FINISHED", "FAILED", "HUMAN_GATE"]);
  const owner = ownerInvalidationSignal();
  let active = !owner.aborted;
  let generation = 0;
  let request: AbortController | undefined;
  let loadingDeliveries = false;
  let reconcilePending = false;
  let draftInitialized = false;
  const stale = computed(
    () => ready.value && baseline.value !== subscription.value?.version,
  );
  const mayWrite = computed(
    () =>
      active &&
      visible() &&
      ready.value &&
      canManage.value &&
      !busy.value &&
      !refreshRequired.value &&
      !stale.value,
  );
  const valid = computed(() => {
    try {
      enableProposal(
        connectionRef.value,
        events.value,
        hours.value,
        maxEffects.value,
      );
      return (
        personalConnection()?.ref === connectionRef.value ||
        connections.value.some((item) => item.ref === connectionRef.value)
      );
    } catch {
      return false;
    }
  });

  function closeHistory() {
    if (loadingDeliveries) {
      const queued = reconcilePending;
      stopReading();
      if (queued) reconcile();
    }
  }
  function stopReading() {
    loadingDeliveries = false;
    generation++;
    request?.abort();
    request = undefined;
    reconcilePending = false;
    busy.value = false;
    saving.value = false;
  }
  function clear() {
    stopReading();
    draftInitialized = false;
    subscription.value = undefined;
    baseline.value = undefined;
    ready.value = false;
    canManage.value = false;
    problem.value = undefined;
    refreshRequired.value = false;
    saved.value = false;
    connections.value = [];
    deliveries.value = [];
    connectionPage.value = undefined;
    deliveryPage.value = undefined;
    deliveryFailure.value = false;
    deliveryCursors.clear();
    connectionRef.value = "";
    hours.value = "";
    maxEffects.value = "";
    events.value = ["FINISHED", "FAILED", "HUMAN_GATE"];
  }
  function invalidate() {
    active = false;
    clear();
  }
  owner.addEventListener("abort", invalidate, { once: true });
  onScopeDispose(() => {
    owner.removeEventListener("abort", invalidate);
    invalidate();
  });

  function begin(interactive = true) {
    request?.abort();
    const controller = new AbortController();
    request = controller;
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    const ticket = ++generation;
    if (interactive) busy.value = true;
    return {
      signal,
      current: () =>
        active && visible() && !signal.aborted && ticket === generation,
      finish: () => {
        if (ticket === generation) {
          request = undefined;
          if (interactive) busy.value = false;
          if (reconcilePending) reconcile();
        }
      },
    };
  }
  function failed(error: unknown, history = false) {
    const failure = asProblem(error);
    const denied = ["forbidden", "unauthorized", "not-found"].includes(
      failure.kind,
    );
    if (history && !denied) {
      deliveryFailure.value = true;
      return;
    }
    problem.value = failure;
    if (denied) {
      canManage.value = false;
      subscription.value = undefined;
      baseline.value = undefined;
      deliveries.value = [];
      deliveryPage.value = undefined;
      deliveryCursors.clear();
      deliveryFailure.value = false;
      connections.value = [];
      ready.value = false;
    }
  }
  async function refresh(explicit = true) {
    if (
      !active ||
      !visible() ||
      busy.value ||
      (!explicit && request) ||
      !project() ||
      ownerRequestSignal().aborted
    )
      return;
    const scope = project();
    const operation = begin(explicit);
    if (explicit) {
      problem.value = undefined;
      saved.value = false;
    }
    try {
      const value = await port.readSubscription(
        scope,
        operation.signal,
        audience(),
      );
      if (!operation.current() || scope !== project()) return;
      const [history, choices] = await Promise.all([
        port.readDeliveries(scope, undefined, operation.signal, audience()),
        (explicit || !canManage.value) && value.canManage
          ? port.readConnections(undefined, operation.signal)
          : Promise.resolve(undefined),
      ]);
      if (!operation.current() || scope !== project()) return;
      const retainPages =
        !explicit &&
        deliveryCursors.size > 0 &&
        subscription.value?.ref === value.subscription?.ref &&
        subscription.value?.scopeDigest === value.subscription?.scopeDigest &&
        canManage.value === value.canManage;
      setSnapshotValue(subscription, value.subscription);
      if (!refreshRequired.value) problem.value = undefined;
      canManage.value = value.canManage;
      if (retainPages) {
        const merged = new Map(history.items.map((item) => [item.ref, item]));
        for (const item of deliveries.value)
          if (!merged.has(item.ref)) merged.set(item.ref, item);
        setSnapshotValue(deliveries, [...merged.values()]);
      } else {
        deliveryCursors.clear();
        deliveryFailure.value = false;
        setSnapshotValue(deliveries, history.items);
        deliveryPage.value = history.nextPageToken;
      }
      if (choices || !canManage.value) {
        connections.value = choices?.items ?? [];
        connectionPage.value = choices?.nextPageToken;
      }
      if (explicit) {
        draftInitialized = true;
        baseline.value = value.subscription?.version;
        connectionRef.value =
          value.subscription?.connectionRef ?? personalConnection()?.ref ?? "";
        events.value = value.subscription
          ? [...value.subscription.eventTypes]
          : ["FINISHED", "FAILED", "HUMAN_GATE"];
        hours.value = "";
        maxEffects.value = value.subscription?.maxEffects ?? "";
        refreshRequired.value = false;
      }
      ready.value = true;
    } catch (error) {
      if (operation.current()) failed(error);
    } finally {
      operation.finish();
    }
  }
  function reconcile() {
    if (!active || !visible() || !project() || ownerRequestSignal().aborted)
      return;
    reconcilePending = !!request;
    if (!reconcilePending) void refresh(!draftInitialized);
  }
  function reportWatchFailure(forbidden: boolean) {
    if (!active || !visible()) return;
    if (forbidden) stopReading();
    failed(
      new AppProblem({
        status: forbidden ? 403 : 503,
        code: forbidden ? "FORBIDDEN" : "UNAVAILABLE",
        kind: forbidden ? "forbidden" : "unavailable",
        retryable: !forbidden,
      }),
    );
  }
  async function save(enabled: boolean) {
    if (
      !mayWrite.value ||
      (enabled && !valid.value) ||
      (!enabled && !subscription.value?.enabled)
    )
      return;
    const scope = project();
    const input: TelegramSubscriptionInput = enabled
      ? enableProposal(
          connectionRef.value,
          events.value,
          hours.value,
          maxEffects.value,
        )
      : { enabled: false };
    const operation = begin();
    saving.value = true;
    refreshRequired.value = true;
    problem.value = undefined;
    saved.value = false;
    try {
      const value = await port.saveSubscription(
        scope,
        input,
        baseline.value,
        operation.signal,
        audience(),
      );
      if (!operation.current() || scope !== project()) return;
      subscription.value = value;
      baseline.value = value.version;
      canManage.value = value.canManage;
      refreshRequired.value = false;
      saved.value = true;
    } catch (error) {
      if (operation.current()) failed(error);
    } finally {
      if (operation.current()) saving.value = false;
      operation.finish();
    }
  }
  async function more(kind: "connections" | "deliveries") {
    const token =
      kind === "connections" ? connectionPage.value : deliveryPage.value;
    if (
      !active ||
      !visible() ||
      busy.value ||
      !ready.value ||
      !token ||
      ownerRequestSignal().aborted
    )
      return;
    const operation = begin();
    loadingDeliveries = kind === "deliveries";
    const scope = project();
    try {
      if (kind === "connections") {
        const page = await port.readConnections(token, operation.signal);
        if (!operation.current() || scope !== project()) return;
        if (page.nextPageToken === token)
          throw new Error("Telegram connection cursor did not advance");
        const merged = new Map(
          connections.value.map((item) => [item.ref, item]),
        );
        for (const item of page.items) merged.set(item.ref, item);
        connections.value = [...merged.values()];
        connectionPage.value = page.nextPageToken;
      } else {
        const page = await port.readDeliveries(
          scope,
          token,
          operation.signal,
          audience(),
        );
        if (!operation.current() || scope !== project()) return;
        if (
          page.nextPageToken &&
          (page.nextPageToken === token ||
            deliveryCursors.has(page.nextPageToken))
        )
          throw new Error("Interaction delivery cursor did not advance");
        deliveryCursors.add(token);
        deliveryFailure.value = false;
        const merged = new Map(
          deliveries.value.map((item) => [item.ref, item]),
        );
        for (const item of page.items) merged.set(item.ref, item);
        deliveries.value = [...merged.values()];
        deliveryPage.value = page.nextPageToken;
      }
    } catch (error) {
      if (operation.current()) failed(error, kind === "deliveries");
    } finally {
      if (operation.current()) loadingDeliveries = false;
      operation.finish();
    }
  }
  function chooseConnection(choice: ConnectionChoice) {
    if (!mayWrite.value) return;
    if (choice.ref !== personalConnection()?.ref) {
      connections.value = [
        ...connections.value.filter(({ ref }) => ref !== choice.ref),
        choice,
      ];
    }
    connectionRef.value = choice.ref;
  }
  async function loadConnectionOptions(
    query: string,
    cursor: string | undefined,
    signal: AbortSignal,
  ) {
    const page = await port.readConnections(cursor, signal, query);
    const personal = personalConnection();
    const available =
      personal &&
      !cursor &&
      personal.name.toLowerCase().includes(query.trim().toLowerCase())
        ? [personal, ...page.items]
        : page.items;
    return {
      items: available.map(({ ref, name }) => ({ ref, title: name })),
      nextPageToken: page.nextPageToken,
    };
  }
  watch(
    [project, audience, visible],
    ([projectRef, audienceKind, showing], previous) => {
      if (projectRef !== previous[0] || audienceKind !== previous[1]) clear();
      if (showing) reconcile();
      else stopReading();
    },
    { immediate: true, flush: "sync" },
  );
  return {
    subscription,
    ready,
    canManage,
    busy,
    saving,
    problem,
    refreshRequired,
    saved,
    stale,
    mayWrite,
    valid,
    connections,
    connectionPage,
    deliveries,
    deliveryPage,
    deliveryFailure,
    connectionRef,
    hours,
    maxEffects,
    events,
    refresh,
    reconcile,
    reportWatchFailure,
    save,
    more,
    closeHistory,
    chooseConnection,
    loadConnectionOptions,
  };
}
