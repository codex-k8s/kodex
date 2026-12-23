import { asProblem, type AppProblem } from "@/shared/api/problem";
import { assertOwnerRequest, ownerRequestSignal } from "./owner-lifetime";

const readRetryDelaysMs = [0, 200, 600, 1_500, 3_000, 5_000] as const;

export async function readWithRetry<T>(
  request: () => Promise<T>,
  delaysMs: readonly number[] = readRetryDelaysMs,
  signal?: AbortSignal,
): Promise<T> {
  let lastProblem: AppProblem | undefined;
  const scope = ownerRequestSignal();
  let skippedMs = 0;
  for (const [index, delayMs] of delaysMs.entries()) {
    signal?.throwIfAborted();
    // Пропускаем слишком ранние повторы после 429. Не удлиняем суммарное
    // ожидание и не удерживаем экран до конца длинного окна ограничения.
    const minimumMs =
      lastProblem?.status === 429 && lastProblem.code === "RATE_LIMITED"
        ? (lastProblem.retryAfterSeconds ?? 0) * 1000
        : 0;
    const waitMs = skippedMs + delayMs;
    if (waitMs < minimumMs) {
      skippedMs = waitMs;
      continue;
    }
    skippedMs = 0;
    if (waitMs > 0) await waitForRead(waitMs, signal);
    try {
      assertOwnerRequest(scope);
      signal?.throwIfAborted();
      const value = await request();
      assertOwnerRequest(scope);
      signal?.throwIfAborted();
      return value;
    } catch (error) {
      assertOwnerRequest(scope);
      signal?.throwIfAborted();
      lastProblem = asProblem(error);
      if (
        !lastProblem.retryable ||
        lastProblem.kind === "unauthorized" ||
        lastProblem.kind === "forbidden" ||
        index === delaysMs.length - 1
      ) {
        throw lastProblem;
      }
    }
  }
  throw lastProblem ?? asProblem(new Error("Read request did not start"));
}

export function waitForRead(
  milliseconds: number,
  signal?: AbortSignal,
): Promise<void> {
  return new Promise((resolve, reject) => {
    signal?.throwIfAborted();
    const timer = globalThis.setTimeout(() => {
      signal?.removeEventListener("abort", abort);
      resolve();
    }, milliseconds);
    function abort(): void {
      globalThis.clearTimeout(timer);
      signal?.removeEventListener("abort", abort);
      const reason: unknown = signal?.reason;
      reject(
        reason instanceof Error
          ? reason
          : new DOMException("Read request aborted", "AbortError"),
      );
    }
    signal?.addEventListener("abort", abort, { once: true });
  });
}
