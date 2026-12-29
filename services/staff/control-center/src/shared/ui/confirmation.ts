import { onScopeDispose, reactive, readonly, watch } from "vue";

export type ConfirmationTone = "primary" | "danger";

export interface ConfirmationRequest {
  message: string;
  title?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  tone?: ConfirmationTone;
}

interface ConfirmationState {
  open: boolean;
  message: string;
  title?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  tone: ConfirmationTone;
}

const state = reactive<ConfirmationState>({
  open: false,
  message: "",
  tone: "primary",
});

let settlePending: ((confirmed: boolean) => void) | undefined;

export const confirmationState = readonly(state);

export function requestConfirmation(
  request: string | ConfirmationRequest,
  signal?: AbortSignal,
): Promise<boolean> {
  if (signal?.aborted) return Promise.resolve(false);
  settlePending?.(false);
  const options = typeof request === "string" ? { message: request } : request;
  state.message = options.message;
  state.title = options.title;
  state.confirmLabel = options.confirmLabel;
  state.cancelLabel = options.cancelLabel;
  state.tone = options.tone ?? "primary";
  state.open = true;
  return new Promise<boolean>((resolve) => {
    const cancel = () => resolveConfirmation(false);
    settlePending = (confirmed) => {
      signal?.removeEventListener("abort", cancel);
      resolve(confirmed);
    };
    signal?.addEventListener("abort", cancel, { once: true });
  });
}

export function resolveConfirmation(confirmed: boolean): void {
  if (!state.open) return;
  state.open = false;
  state.message = "";
  state.title = undefined;
  state.confirmLabel = undefined;
  state.cancelLabel = undefined;
  const settle = settlePending;
  settlePending = undefined;
  settle?.(confirmed);
}

// Хост диалогов общий с экраном входа и переживает размонтирование рабочей области.
export function useConfirmationScope(owner: () => string): void {
  const close = () => resolveConfirmation(false);
  watch(owner, close, { flush: "sync" });
  onScopeDispose(close);
}
