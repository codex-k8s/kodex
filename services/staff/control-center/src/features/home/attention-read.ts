import { onBeforeUnmount, onMounted, ref } from "vue";

import type {
  OwnerGate,
  ProviderAccount,
  Run,
} from "@/shared/api/generated/openapi/types.gen";

export interface HomeAttentionScope {
  organizationRef: string;
  userRef: string;
}

export function gateAttentionId(gate: OwnerGate): string {
  return JSON.stringify(["gate", gate.ref]);
}

export function runAttentionId(run: Run): string {
  return JSON.stringify(["run", run.ref, run.attempt]);
}

export function providerAttentionId(account: ProviderAccount): string {
  return JSON.stringify(["provider", account.ref, account.authorization?.ref]);
}

export function homeAttentionStoragePrefix(scope?: HomeAttentionScope): string {
  if (!scope?.organizationRef || !scope.userRef) return "";
  return `kodex.homeAttention.v1:${JSON.stringify([scope.organizationRef, scope.userRef])}:`;
}

export function useHomeAttentionReadState(
  scope: () => HomeAttentionScope | undefined,
) {
  const revision = ref(0);

  function onStorage(event: StorageEvent): void {
    const prefix = homeAttentionStoragePrefix(scope());
    if (prefix && (event.key === null || event.key.startsWith(prefix)))
      revision.value += 1;
  }

  onMounted(() => window.addEventListener("storage", onStorage));
  onBeforeUnmount(() => window.removeEventListener("storage", onStorage));

  function isRead(id: string): boolean {
    const prefix = homeAttentionStoragePrefix(scope());
    if (!prefix) return false;
    // Уведомления разных вкладок обновляют отдельные ключи без общей перезаписи.
    void revision.value;
    try {
      return window.localStorage.getItem(prefix + id) === "1";
    } catch {
      return false;
    }
  }

  function markRead(id: string): boolean {
    const prefix = homeAttentionStoragePrefix(scope());
    if (!prefix) return false;
    try {
      window.localStorage.setItem(prefix + id, "1");
      revision.value += 1;
      return true;
    } catch {
      return false;
    }
  }

  return { isRead, markRead };
}
