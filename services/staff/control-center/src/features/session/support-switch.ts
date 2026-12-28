import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import type { BootstrapState } from "@/shared/api/generated/openapi/types.gen";

const pendingKey = "kodex.support.pending";
export const transitionKey = "kodex.support.transition";
const lifetime = 300_000;

export function rememberSupportTarget(
  storage: Storage,
  actor: Pick<BootstrapState, "currentUser" | "organizationRef">,
  subjectRef: string,
) {
  storage.setItem(
    pendingKey,
    JSON.stringify({
      actor: actor.currentUser.ref,
      organization: actor.organizationRef,
      subjectRef,
      expires: Date.now() + lifetime,
    }),
  );
}

export function takeSupportTarget(
  storage: Storage,
  actor: Pick<BootstrapState, "currentUser" | "organizationRef">,
  subjectRef: string,
) {
  const raw = storage.getItem(pendingKey);
  if (!raw) return false;
  try {
    const candidate: unknown = JSON.parse(raw);
    if (
      candidate &&
      typeof candidate === "object" &&
      "expires" in candidate &&
      typeof candidate.expires === "number" &&
      candidate.expires > Date.now() &&
      candidate.expires <= Date.now() + lifetime &&
      "actor" in candidate &&
      candidate.actor === actor.currentUser.ref &&
      "organization" in candidate &&
      candidate.organization === actor.organizationRef &&
      "subjectRef" in candidate
    ) {
      if (candidate.subjectRef !== subjectRef) return false;
      storage.removeItem(pendingKey);
      return true;
    }
  } catch {
    /* Повреждённая подсказка входа не даёт прав. */
  }
  storage.removeItem(pendingKey);
  return false;
}

export function switchSupportContext(notify = false) {
  document.documentElement.dataset.supportSwitch = "true";
  resetOwnerRequests();
  if (notify) {
    try {
      localStorage.setItem(transitionKey, crypto.randomUUID());
    } catch {
      /* Проверка сеанса продолжится на сервере. */
    }
  }
  window.location.replace(import.meta.env.BASE_URL);
}
