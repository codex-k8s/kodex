import { isRecord } from "@/shared/lib/exact-object";
import type { ProviderRouteRegistration } from "@/shared/api/generated/openapi/types.gen";
import {
  decodeProviderRegistrationReference,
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
    ...(problemCode ? { problemCode } : {}),
  };
}
