import { onMounted, onBeforeUnmount, shallowRef, ref, watch } from "vue";

// Личная настройка дерева. Содержимое и доступность работ всегда приходят
// с сервера. Новое исполнение возвращает диалог в основной список.
export function archiveKey(owner: string, scope: string) {
  return owner ? "kodex.chat.archive." + JSON.stringify([owner, scope]) : "";
}
export function archiveRecords(raw: string | null): Map<string, string> {
  if (!raw) return new Map();
  try {
    const rows: unknown = JSON.parse(raw);
    if (Array.isArray(rows))
      return new Map(
        rows.filter(
          (item): item is [string, string] =>
            Array.isArray(item) &&
            item.length === 2 &&
            item.every(
              (v) => typeof v === "string" && v.length > 0 && v.length <= 256,
            ),
        ),
      );
  } catch {
    /* Повреждённая настройка не должна скрывать переписку. */
  }
  return new Map();
}
export function useChatArchive(owner: () => string, scope: () => string) {
  const key = () => archiveKey(owner(), scope());
  const entries = shallowRef(new Map<string, string>());
  const problem = ref(false);
  function load() {
    entries.value = new Map();
    problem.value = false;
    if (!key() || typeof window === "undefined") return;
    try {
      entries.value = archiveRecords(localStorage.getItem(key()));
    } catch {
      problem.value = true;
    }
  }
  watch(key, load, { immediate: true, flush: "sync" });
  function changed(event: StorageEvent) {
    if (event.key === null || event.key === key()) load();
  }
  onMounted(() => window.addEventListener("storage", changed));
  onBeforeUnmount(() => window.removeEventListener("storage", changed));
  function update(id: string, revision: string, restore: boolean) {
    if (!key() || !id || !revision) return;
    try {
      const next = archiveRecords(localStorage.getItem(key()));
      if (restore) next.delete(id);
      else next.set(id, revision);
      if (next.size) localStorage.setItem(key(), JSON.stringify([...next]));
      else localStorage.removeItem(key());
      entries.value = next;
      problem.value = false;
    } catch {
      problem.value = true;
    }
  }
  return {
    problem,
    update,
    archived: (id: string, revision: string) =>
      entries.value.get(id) === revision,
  };
}
