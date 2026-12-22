import { requestSignal } from "@/shared/api/client";
import {
  approveProviderRouteRegistration,
  declineProviderRouteRegistration,
  cancelProviderRouteRegistration as cancelRouteRegistrationRequest,
  listProviderRouteRegistrations as listRouteRegistrationsRequest,
  submitProviderRouteRegistration as submitRouteRegistrationRequest,
} from "@/shared/api/generated/openapi/sdk.gen";
import { mutate, mutateWithRetry } from "@/shared/api/mutation";
import { unwrap } from "@/shared/api/problem";
import type { ProviderRegistration } from "./registration";
import {
  decodeProviderRouteRegistration,
  type ProviderRouteRegistration,
  type DeclineReason,
} from "./route-registration";

export async function listProviderRouteRegistrations(
  signal: AbortSignal,
): Promise<{ items: ProviderRouteRegistration[]; canDecide: boolean }> {
  const { data } = await unwrap(
    listRouteRegistrationsRequest({
      signal: requestSignal(signal),
    }),
  );
  return {
    items: data.items.map(decodeProviderRouteRegistration),
    canDecide: data.canDecide === true,
  };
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
  const { data } = await mutate(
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

export type RouteDecision =
  | { planSha256: string }
  | { reasonCode: DeclineReason };

export async function decideRoute(
  item: ProviderRouteRegistration,
  decision: RouteDecision,
  attemptKey: string,
  signal: AbortSignal,
) {
  const approve = "planSha256" in decision;
  if (
    item.state !== "SUBMITTED" ||
    (approve &&
      (!item.review?.expiresAt ||
        Date.parse(item.review.expiresAt) <= Date.now() ||
        decision.planSha256 !== item.review.planSha256))
  )
    throw new Error("Route review expired");
  const { data } = await mutate(
    (headers) => {
      signal.throwIfAborted();
      if (!headers["If-Match"]) throw new Error("Missing route precondition");
      const options = {
        path: { registrationRef: item.ref },
        headers: { ...headers, "If-Match": headers["If-Match"] },
        signal: requestSignal(signal),
      };
      return approve
        ? approveProviderRouteRegistration({ ...options, body: decision })
        : declineProviderRouteRegistration({ ...options, body: decision });
    },
    item.version,
    attemptKey,
  );
  const receipt = decodeProviderRouteRegistration(data.registration);
  if (
    receipt.ref !== item.ref ||
    receipt.version !== item.version + 1 ||
    receipt.registrationSha256 !== item.registrationSha256 ||
    receipt.definitionKey !== item.definitionKey ||
    receipt.state !== (approve ? "APPROVED" : "DECLINED")
  )
    throw new Error("Route decision receipt mismatch");
  return receipt;
}
