import { requestSignal } from "@/shared/api/client";
import {
  cancelProviderRouteRegistration as cancelRouteRegistrationRequest,
  listProviderRouteRegistrations as listRouteRegistrationsRequest,
  submitProviderRouteRegistration as submitRouteRegistrationRequest,
} from "@/shared/api/generated/openapi/sdk.gen";
import { mutateWithRetry } from "@/shared/api/mutation";
import { unwrap } from "@/shared/api/problem";
import type { ProviderRegistration } from "./registration";
import {
  decodeProviderRouteRegistration,
  type ProviderRouteRegistration,
} from "./route-registration";

export async function listProviderRouteRegistrations(
  signal: AbortSignal,
): Promise<ProviderRouteRegistration[]> {
  const { data } = await unwrap(
    listRouteRegistrationsRequest({
      signal: requestSignal(signal),
    }),
  );
  return data.items.map(decodeProviderRouteRegistration);
}

export async function submitProviderRouteRegistration(
  input: ProviderRegistration,
  attemptKey: string,
  signal: AbortSignal,
): Promise<ProviderRouteRegistration> {
  const { data } = await mutateWithRetry(
    (headers) => {
      signal.throwIfAborted();
      return submitRouteRegistrationRequest({
        body: input,
        headers: {
          "Idempotency-Key": headers["Idempotency-Key"],
          "X-CSRF-Token": headers["X-CSRF-Token"],
        },
        signal: requestSignal(signal),
      });
    },
    undefined,
    attemptKey,
  );
  return decodeProviderRouteRegistration(data.registration);
}

export async function cancelProviderRouteRegistration(
  item: ProviderRouteRegistration,
  attemptKey: string,
  signal: AbortSignal,
): Promise<ProviderRouteRegistration> {
  const { data } = await mutateWithRetry(
    (headers) => {
      signal.throwIfAborted();
      if (!headers["If-Match"])
        throw new Error(
          "Provider route registration version header is unavailable",
        );
      return cancelRouteRegistrationRequest({
        path: { registrationRef: item.ref },
        headers: { ...headers, "If-Match": headers["If-Match"] },
        signal: requestSignal(signal),
      });
    },
    item.version,
    attemptKey,
  );
  const cancelled = decodeProviderRouteRegistration(data.registration);
  if (
    cancelled.ref !== item.ref ||
    cancelled.version !== item.version + 1 ||
    cancelled.definitionKey !== item.definitionKey ||
    cancelled.registrationSha256 !== item.registrationSha256 ||
    cancelled.state !== "CANCELLED"
  )
    throw new Error("Provider route cancellation receipt mismatch");
  return cancelled;
}
