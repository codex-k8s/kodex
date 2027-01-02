import { requestSignal } from "@/shared/api/client";
import { createOwnerSessionTicket } from "@/shared/api/generated/openapi/sdk.gen";
import { csrfToken } from "@/shared/api/mutation";
import { unwrap } from "@/shared/api/problem";
import { isRecord } from "@/shared/lib/exact-object";

export async function requestRealtimeTicket(
  signal: AbortSignal,
): Promise<string> {
  const response = await unwrap(
    createOwnerSessionTicket({
      headers: { "X-CSRF-Token": csrfToken() },
      signal: requestSignal(signal),
    }).then((result) => {
      // Прокси может вернуть 429 с текстом или без тела (SDK передаёт {}).
      // Сохраняем Retry-After для штатного повтора, не меняя решения API.
      const error: unknown = result.error;
      if (
        result.response?.status === 429 &&
        (typeof error === "string" ||
          (isRecord(error) && Object.keys(error).length === 0))
      )
        return {
          ...result,
          error: { status: 429, code: "RATE_LIMITED", retryable: true },
        };
      return result;
    }),
  );
  signal.throwIfAborted();
  if (
    !/^[A-Za-z0-9_-]{43}$/.test(response.data.ticket) ||
    !Number.isFinite(Date.parse(response.data.expiresAt))
  )
    throw new Error("WebSocket ticket response is invalid");
  return response.data.ticket;
}
