import { shallowRef, watch, type ShallowRef } from "vue";

export interface TabOwner {
  organizationRef: string;
  userRef: string;
}

// Составные ключи изолируют проект и пользователя, даже если ссылки содержат разделители.
export function tabOwnerKey(
  organizationRef?: string,
  userRef?: string,
): string {
  return organizationRef && userRef
    ? JSON.stringify([organizationRef, userRef])
    : "";
}

export function useTabValue<T>(
  owner: () => string,
  context: () => string,
  name: string,
  initial: T,
  decode: (value: unknown) => T,
  getStorage: () => Pick<Storage, "getItem" | "setItem"> = () =>
    window.sessionStorage,
): ShallowRef<T> {
  const key = () => {
    const scope = owner();
    return scope
      ? `kodex.tab.${JSON.stringify([scope, context(), name])}`
      : undefined;
  };
  const state = shallowRef(initial);
  let restoring = false;
  watch(
    key,
    (currentKey) => {
      let restored = initial;
      if (currentKey) {
        try {
          const stored = getStorage().getItem(currentKey);
          if (stored !== null) restored = decode(JSON.parse(stored));
        } catch {
          // Вкладка продолжает работать с состоянием в памяти.
        }
      }
      restoring = true;
      state.value = restored;
      restoring = false;
    },
    { immediate: true, flush: "sync" },
  );
  watch(
    state,
    (value) => {
      const currentKey = key();
      if (restoring || !currentKey) return;
      try {
        getStorage().setItem(currentKey, JSON.stringify(value));
      } catch {
        // Вкладка продолжает работать с состоянием в памяти.
      }
    },
    { flush: "sync" },
  );
  return state;
}

export function tabString(value: unknown): string {
  return typeof value === "string" ? value : "";
}

export function tabNumberRecord(value: unknown): Record<string, number> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  return Object.fromEntries(
    Object.entries(value).filter(
      ([, number]) => typeof number === "number" && Number.isFinite(number),
    ),
  );
}

export function tabBooleanRecord(value: unknown): Record<string, boolean> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  return Object.fromEntries(
    Object.entries(value).filter(([, boolean]) => typeof boolean === "boolean"),
  );
}
