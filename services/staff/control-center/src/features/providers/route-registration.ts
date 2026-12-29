import type {
  ProviderRouteReview,
  DeclineProviderRouteRegistrationData,
} from "@/shared/api/generated/openapi/types.gen";
import { isRecord } from "@/shared/lib/exact-object";
import type { ProviderRouteRegistration } from "@/shared/api/generated/openapi/types.gen";
import {
  decodeProviderRegistrationReference,
  localHttpBaseUrl,
  validLocalProviderPin,
  providerRegistrationApis,
  providerRegistrationDefinitionKey,
} from "./registration";

const routeRegistrationStates = [
  "SUBMITTED",
  "CANCELLED",
  "APPROVED",
  "APPLYING",
  "PUBLISHED",
  "DECLINED",
  "RECONCILIATION_REQUIRED",
] as const satisfies readonly ProviderRouteRegistration["state"][];

const routeRegistrationProblems = [
  "DECLINED_BY_OPERATOR",
  "CATALOG_CHANGED",
  "DEPLOYMENT_STATE_UNKNOWN",
  "TLS_PROOF_FAILED",
] as const satisfies readonly NonNullable<
  ProviderRouteRegistration["problemCode"]
>[];

export type { ProviderRouteRegistration } from "@/shared/api/generated/openapi/types.gen";

export function decodeProviderRouteRegistration(
  value: unknown,
): ProviderRouteRegistration {
  if (!isRecord(value)) throw new Error("Invalid provider route registration");
  const {
    ref,
    version,
    providerId,
    definitionKey,
    registrationSha256,
    submittedAt,
    updatedAt,
  } = value;
  const reference = decodeProviderRegistrationReference({
    providerId,
    sha256: registrationSha256,
  });
  const state = routeRegistrationStates.find(
    (allowed) => allowed === value.state,
  );
  const problemCode = routeRegistrationProblems.find(
    (allowed) => allowed === value.problemCode,
  );
  if (
    !reference ||
    typeof ref !== "string" ||
    !/^preg_[A-Za-z0-9_-]{24}$/.test(ref) ||
    typeof version !== "number" ||
    !Number.isSafeInteger(version) ||
    version < 1 ||
    definitionKey !== providerRegistrationDefinitionKey(reference) ||
    !state ||
    typeof submittedAt !== "string" ||
    !Number.isFinite(Date.parse(submittedAt)) ||
    typeof updatedAt !== "string" ||
    !Number.isFinite(Date.parse(updatedAt)) ||
    (value.problemCode !== undefined && !problemCode)
  )
    throw new Error("Invalid provider route registration");
  return {
    ref,
    version,
    providerId: reference.providerId,
    definitionKey,
    registrationSha256: reference.sha256,
    state,
    submittedAt,
    updatedAt,
    ...(value.review !== undefined
      ? { review: decodeRouteReview(value.review, state) }
      : {}),
    ...(problemCode ? { problemCode } : {}),
  };
}

export type DeclineReason =
  DeclineProviderRouteRegistrationData["body"]["reasonCode"];
export const declineReasons = [
  "NETWORK_POLICY",
  "UNSUPPORTED_MODELS",
  "DUPLICATE_ROUTE",
  "BUSINESS_POLICY",
] as const satisfies readonly DeclineReason[];
const reviewProblems = [
  ...declineReasons,
  "DNS_FAILED",
  "TLS_FAILED",
  "ADDRESS_DENIED",
  "CATALOG_CONFLICT",
  "TARGET_CHANGED",
  "COMPONENT_UNAVAILABLE",
] as const satisfies readonly ProviderRouteReview["reasonCode"][];
const reviewSteps = [
  "WAITING",
  "CHECKING",
  "VERIFIED",
  "CHECK_FAILED",
  "APPROVED",
  "CATALOG",
  "EGRESS",
  "BROKER",
  "CONTROL_PLANE",
  "VERIFYING",
  "PUBLISHED",
  "RECOVERY_REQUIRED",
  "DECLINED",
  "CANCELLED",
] as const satisfies readonly ProviderRouteReview["step"][];

function decodeRouteReview(
  value: unknown,
  state: ProviderRouteRegistration["state"],
): ProviderRouteReview {
  if (!isRecord(value)) throw new Error("Missing route review");
  const step = reviewSteps.find((s) => s === value.step);
  const reasonCode = reviewProblems.find(
    (reason) => reason === value.reasonCode,
  );
  const { baseUrl, protocol, modelIds, addresses, expiresAt, planSha256 } =
    value;
  const local =
    typeof baseUrl === "string" && localHttpBaseUrl(baseUrl) === baseUrl;
  if (
    !step ||
    typeof baseUrl !== "string" ||
    (!local && !baseUrl.startsWith("https://")) ||
    (local && !providerRegistrationApis.some((api) => api === protocol)) ||
    typeof protocol !== "string" ||
    !Array.isArray(modelIds) ||
    (local ? modelIds.length !== 0 : !modelIds.length) ||
    !modelIds.every((id: unknown) => typeof id === "string") ||
    (value.reasonCode !== undefined && !reasonCode)
  )
    throw new Error("Invalid route review");
  const review: ProviderRouteReview = {
    step,
    baseUrl,
    protocol,
    modelIds,
    reasonCode,
  };
  if (step === "VERIFIED") {
    if (
      state !== "SUBMITTED" ||
      typeof planSha256 !== "string" ||
      !/^[a-f0-9]{64}$/.test(planSha256) ||
      typeof expiresAt !== "string" ||
      !Number.isFinite(Date.parse(expiresAt)) ||
      !Array.isArray(addresses) ||
      !addresses.length ||
      addresses.length > 32 ||
      !addresses.every(
        (ip: unknown) =>
          typeof ip === "string" &&
          (local
            ? validLocalProviderPin(baseUrl, ip)
            : /^[a-f0-9.:]+\/(32|128)$/.test(ip)),
      )
    )
      throw new Error("Invalid route verification evidence");
    return { ...review, addresses, expiresAt, planSha256 };
  }
  return review;
}
