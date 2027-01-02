import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { refreshDelay } from "./history";
import { setSnapshotValue } from "@/shared/lib/snapshot-equality";
import { usePlatformStore } from "@/features/platform/store";
import type {
  AutomationRule,
  AutomationReceiver,
  AutomationRevision,
  AutomationEvent,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { events, listReceivers, listRules, readRule, revisions } from "./api";

type Page<T> = { items: T[]; nextPageToken: string };

// Загружаем все разрешённые варианты получателя. Неполная страница не
// доказывает, что выбранная редакция подключения была отозвана.
export async function receiverCatalog(projectRef: string, signal: AbortSignal) {
  const found: AutomationReceiver[] = [];
  const seen = new Set<string>();
  let cursor = "";
  do {
    signal.throwIfAborted();
    if (seen.has(cursor))
      throw new Error("Repeated automation receiver cursor");
    seen.add(cursor);
    const page = await listReceivers(projectRef, cursor, signal);
    found.push(...page.items);
    cursor = page.nextPageToken;
  } while (cursor);
  if (new Set(found.map((item) => item.ref)).size !== found.length)
    throw new Error("Duplicate automation receiver");
  return found;
}

function empty<T>(): Page<T> {
  return { items: [], nextPageToken: "" };
}

export function useEventCatalog(
  scope: () => string,
  initialRule: () => string,
  run: () => string,
  showingHistory: () => boolean = () => false,
  historyBlocked: () => boolean = () => false,
) {
  const platform = usePlatformStore();
  const project = computed(() => platform.projects[scope()]);
  const canCreate = computed(
    () => !!project.value?.nextActions.includes("CREATE_SCHEDULE"),
  );
  const canManageReceivers = computed(
    () =>
      canCreate.value &&
      !!project.value?.nextActions.includes("MANAGE_INTEGRATIONS"),
  );
  const owner = computed(() => {
    const user = platform.bootstrap?.currentUser.ref;
    const organization = platform.bootstrap?.organizationRef;
    return user &&
      organization &&
      project.value?.ref === scope() &&
      !platform.problems.project &&
      canCreate.value
      ? JSON.stringify([user, organization, scope(), canManageReceivers.value])
      : "";
  });
  const selectedRef = ref(initialRule());
  const selected = ref<AutomationRule>();
  const rules = ref<Page<AutomationRule>>(empty());
  const receivers = ref<AutomationReceiver[]>([]);
  const versions = ref<Page<AutomationRevision>>(empty());
  const history = ref<Page<AutomationEvent>>(empty());
  const loading = ref(false);
  const problem = ref<AppProblem>();
  let request: AbortController | undefined;
  let active = false;
  function clear() {
    selected.value = undefined;
    rules.value = empty();
    receivers.value = [];
    versions.value = empty();
    history.value = empty();
  }

  async function load(
    kind: "refresh" | "select" | "rules" | "history" | "versions" = "refresh",
  ) {
    if (!active || !owner.value) return;
    const projectRef = scope();
    const ref = selectedRef.value;
    const abort = new AbortController();
    request?.abort();
    request = abort;
    const signal = abort.signal;
    if (kind === "select") {
      selected.value = undefined;
      versions.value = empty();
      history.value = empty();
    }
    loading.value = true;
    problem.value = undefined;
    try {
      if (kind === "refresh" || kind === "select") {
        const [page, recipients, rule, list, log] = await Promise.all([
          kind === "refresh" ? listRules(projectRef, "", signal) : rules.value,
          kind === "refresh" && canManageReceivers.value
            ? receiverCatalog(projectRef, signal)
            : receivers.value,
          ref ? readRule(projectRef, ref, signal) : undefined,
          ref
            ? revisions(projectRef, ref, "", signal)
            : empty<AutomationRevision>(),
          events(projectRef, ref, run(), "", signal),
        ]);
        if (signal.aborted) return;
        rules.value = page;
        receivers.value = recipients;
        selected.value = rule;
        versions.value = list;
        history.value = log;
        return;
      }
      if (kind === "rules" && rules.value.nextPageToken) {
        const next = await listRules(
          projectRef,
          rules.value.nextPageToken,
          signal,
        );
        if (!signal.aborted)
          rules.value = extend(rules.value, next, (item) => item.ref);
      } else if (kind === "history" && history.value.nextPageToken) {
        const next = await events(
          projectRef,
          ref,
          run(),
          history.value.nextPageToken,
          signal,
        );
        if (!signal.aborted)
          history.value = extend(history.value, next, (item) => item.ref);
      } else if (kind === "versions" && versions.value.nextPageToken && ref) {
        const next = await revisions(
          projectRef,
          ref,
          versions.value.nextPageToken,
          signal,
        );
        if (!signal.aborted)
          versions.value = extend(versions.value, next, (item) =>
            String(item.revision),
          );
      }
    } catch (error) {
      if (signal.aborted) return;
      clear();
      problem.value = asProblem(error);
    } finally {
      if (!signal.aborted) loading.value = false;
    }
  }
  function select(ref: string) {
    selectedRef.value = ref;
    return load("select");
  }
  function refresh() {
    return load("refresh");
  }
  watch(initialRule, (value) => {
    if (value !== selectedRef.value) void select(value);
  });
  watch(run, () => void refresh());
  watch(
    owner,
    () => {
      request?.abort();
      clear();
      loading.value = false;
      void refresh();
    },
    { flush: "sync" },
  );
  // Читаем только открытый журнал. Тихое обновление не блокирует кнопки,
  // не закрывает диалог и не сворачивает уже раскрытые страницы.
  const visible = ref(false);
  watch(
    [
      showingHistory,
      () =>
        visible.value &&
        owner.value &&
        !historyBlocked() &&
        !loading.value &&
        !problem.value
          ? history.value
          : undefined,
    ],
    ([showing, page], [wasShowing], onCleanup) => {
      if (!showing || !page) return;
      // При входе перечитываем даже пустой журнал. Завершение команды
      // или начальной загрузки не считается новым входом во вкладку.
      const delay = refreshDelay(page.items);
      if (wasShowing && !delay) return;
      const abort = new AbortController();
      const { signal } = abort;
      const count = page.items.length;
      const projectRef = scope();
      const ruleRef = selectedRef.value;
      const runRef = run();
      let timer: ReturnType<typeof setTimeout> | undefined;
      onCleanup(() => {
        clearTimeout(timer);
        abort.abort();
      });
      if (wasShowing) timer = setTimeout(() => void poll(), delay);
      else void poll();
      async function poll() {
        try {
          const read = (token: string) =>
            events(projectRef, ruleRef, runRef, token, signal);
          let next = await read("");
          const cursors = new Set<string>();
          while (
            !signal.aborted &&
            next.nextPageToken &&
            next.items.length < count
          ) {
            if (cursors.size >= count || cursors.has(next.nextPageToken))
              throw new Error("Repeated automation cursor");
            cursors.add(next.nextPageToken);
            next = extend(
              next,
              await read(next.nextPageToken),
              (item) => item.ref,
            );
          }
          if (signal.aborted) return;
          // При замене снимка наблюдатель сам выберет интервал или остановится.
          if (!setSnapshotValue(history, next) && delay)
            timer = setTimeout(() => void poll(), delay);
        } catch (error) {
          if (signal.aborted) return;
          problem.value = asProblem(error);
          clear();
        }
      }
    },
    { flush: "sync" },
  );
  function refreshWhenVisible() {
    visible.value = document.visibilityState === "visible";
    if (!loading.value && visible.value) void refresh();
  }
  onMounted(() => {
    active = true;
    visible.value = document.visibilityState === "visible";
    void refresh();
    window.addEventListener("online", refreshWhenVisible);
    document.addEventListener("visibilitychange", refreshWhenVisible);
  });
  onBeforeUnmount(() => {
    active = false;
    visible.value = false;
    request?.abort();
    window.removeEventListener("online", refreshWhenVisible);
    document.removeEventListener("visibilitychange", refreshWhenVisible);
    clear();
  });
  return {
    canCreate,
    canManageReceivers,
    owner,
    rules,
    history,
    versions,
    receivers,
    selectedRef,
    selected,
    loading,
    problem,
    load,
    select,
    refresh,
  };
}
function extend<T>(
  current: Page<T>,
  next: Page<T>,
  key: (item: T) => string,
): Page<T> {
  if (current.nextPageToken && next.nextPageToken === current.nextPageToken)
    throw new Error("Repeated automation cursor");
  const items = new Map(current.items.map((item) => [key(item), item]));
  for (const item of next.items) items.set(key(item), item);
  return {
    items: Array.from(items.values()),
    nextPageToken: next.nextPageToken,
  };
}
