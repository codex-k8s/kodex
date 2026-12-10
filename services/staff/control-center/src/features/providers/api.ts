import { requestSignal } from "@/shared/api/client";
import {
  authorizeProviderAccountApiKey,
  createProviderAccount as createProviderAccountRequest,
  createProviderModelOffer,
  deleteProviderAccount,
  getProviderAccount,
  listProviderAccounts,
  listProviderDefinitions,
  listProviderModelOffers,
  reauthorizeProviderAccountDeviceCode,
  refreshProviderAccountAuthorization,
  revokeProviderAccount as revokeProviderAccountRequest,
  setProviderAccountEnabled as setProviderAccountEnabledRequest,
  setProviderAccountConcurrency as setProviderAccountConcurrencyRequest,
  startProviderAccountDeviceAuthorization,
  updateProviderModelOffer,
  verifyProviderAccountAuthorization,
} from "@/shared/api/generated/openapi/sdk.gen";
import {
  mutate,
  mutateWithRetry,
  type MutationHeaders,
} from "@/shared/api/mutation";
import { unwrap } from "@/shared/api/problem";
import { checkMutationRejection } from "@/shared/api/mutation-rejection";
import type {
  ProviderAccountUsageContext,
  ProviderModelOffer,
  ProviderModelOfferCreate,
  ProviderModelOfferPage,
  ProviderModelOfferUpdate,
} from "@/shared/api/generated/openapi/types.gen";
import { usageQuery } from "./usage";

import type {
  ProviderAccount,
  ProviderAccountCreateInput,
  ProviderAccountPage,
  ProviderDefinitionKey,
  ProviderDefinitionPage,
} from "./model";

function mutationHeaders(headers: MutationHeaders): {
  "Idempotency-Key": string;
  "X-CSRF-Token": string;
} {
  return {
    "Idempotency-Key": headers["Idempotency-Key"],
    "X-CSRF-Token": headers["X-CSRF-Token"],
  };
}

function versionedHeaders(headers: MutationHeaders): {
  "Idempotency-Key": string;
  "If-Match": string;
  "X-CSRF-Token": string;
} {
  if (!headers["If-Match"])
    throw new Error("Provider account version header is unavailable");
  return { ...mutationHeaders(headers), "If-Match": headers["If-Match"] };
}

export async function loadProviderDefinitions(
  query: string,
  pageToken?: string,
  signal: AbortSignal = requestSignal(),
  pageSize = 20,
): Promise<ProviderDefinitionPage> {
  return (
    await unwrap(
      listProviderDefinitions({
        query: {
          pageSize,
          ...(query.trim() ? { query: query.trim() } : {}),
          ...(pageToken ? { pageToken } : {}),
        },
        signal,
      }),
    )
  ).data;
}

export async function loadExactProviderDefinition(
  key: string,
  signal: AbortSignal,
): Promise<ProviderDefinitionPage["items"][number] | undefined> {
  let cursor: string | undefined;
  for (let scanned = 0; scanned < 4096; ) {
    const page = await loadProviderDefinitions(
      key,
      cursor,
      requestSignal(signal),
      100,
    );
    signal.throwIfAborted();
    const definition = page.items.find((item) => item.key === key);
    if (definition) return definition;
    if (
      !page.nextPageToken ||
      page.nextPageToken === cursor ||
      !page.items.length
    )
      break;
    scanned += page.items.length;
    cursor = page.nextPageToken;
  }
  return undefined;
}

export async function loadProviderAccounts(
  query: string,
  pageToken?: string,
  signal: AbortSignal = requestSignal(),
  definitionKey?: ProviderDefinitionKey,
  usageContext?: ProviderAccountUsageContext,
  pageSize = 20,
  personal = false,
): Promise<ProviderAccountPage> {
  return (
    await unwrap(
      listProviderAccounts({
        query: {
          pageSize,
          ...usageQuery(usageContext),
          ...(personal ? { personal: true } : {}),
          ...(definitionKey ? { definitionKey } : {}),
          ...(query.trim() ? { query: query.trim() } : {}),
          ...(pageToken ? { pageToken } : {}),
        },
        signal,
      }),
    )
  ).data;
}

export async function loadProviderAccount(
  providerAccountRef: string,
  signal: AbortSignal = requestSignal(),
  usageContext?: ProviderAccountUsageContext,
): Promise<ProviderAccount> {
  return (
    await unwrap(
      getProviderAccount({
        path: { providerAccountRef },
        query: usageQuery(usageContext),
        signal,
      }),
    )
  ).data;
}

export async function createProviderAccount(
  input: ProviderAccountCreateInput,
  attemptKey?: string,
): Promise<ProviderAccount> {
  const request = (headers: MutationHeaders) =>
    createProviderAccountRequest({
      body: input,
      headers: mutationHeaders(headers),
      signal: requestSignal(),
    });
  const result = attemptKey
    ? await mutateWithRetry(request, undefined, attemptKey)
    : await mutate(request);
  return result.data;
}

export async function loadProviderModelOffers(
  providerAccountRef: string,
  signal: AbortSignal,
): Promise<ProviderModelOfferPage> {
  return (
    await unwrap(
      listProviderModelOffers({
        path: { providerAccountRef },
        signal: requestSignal(signal),
      }),
    )
  ).data;
}

export async function addProviderModelOffer(
  providerAccountRef: string,
  input: ProviderModelOfferCreate,
  key: string,
  signal: AbortSignal,
): Promise<ProviderModelOffer> {
  return (
    await mutate(
      (headers) =>
        createProviderModelOffer({
          path: { providerAccountRef },
          body: input,
          headers: mutationHeaders(headers),
          signal: requestSignal(signal),
        }),
      undefined,
      key,
    )
  ).data;
}

export async function reviseProviderModelOffer(
  providerAccountRef: string,
  offer: ProviderModelOffer,
  input: ProviderModelOfferUpdate,
  key: string,
  signal: AbortSignal,
): Promise<ProviderModelOffer> {
  return (
    await mutate(
      (headers) =>
        updateProviderModelOffer({
          path: { providerAccountRef, offerRef: offer.ref },
          body: input,
          headers: versionedHeaders(headers),
          signal: requestSignal(signal),
        }),
      offer.version,
      key,
    )
  ).data;
}

export async function startDeviceAuthorization(
  account: ProviderAccount,
  key?: string,
): Promise<ProviderAccount> {
  return (
    await mutate(
      (headers) =>
        startProviderAccountDeviceAuthorization({
          path: { providerAccountRef: account.ref },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }).then(checkMutationRejection),
      account.version,
      key,
    )
  ).data;
}

export async function pollDeviceAuthorization(
  account: ProviderAccount,
): Promise<ProviderAccount> {
  return (
    await mutate(
      (headers) =>
        refreshProviderAccountAuthorization({
          path: { providerAccountRef: account.ref },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }).then(checkMutationRejection),
      account.version,
    )
  ).data;
}

export async function verifyAccountAuthorization(
  account: ProviderAccount,
  key?: string,
  modelId?: string,
): Promise<ProviderAccount> {
  return (
    await mutate(
      (headers) =>
        verifyProviderAccountAuthorization({
          path: { providerAccountRef: account.ref },
          ...(modelId ? { body: { modelId } } : {}),
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }).then(checkMutationRejection),
      account.version,
      key,
    )
  ).data;
}

export async function reauthorizeProviderDevice(
  account: ProviderAccount,
  key?: string,
): Promise<ProviderAccount> {
  return (
    await mutate(
      (headers) =>
        reauthorizeProviderAccountDeviceCode({
          path: { providerAccountRef: account.ref },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }).then(checkMutationRejection),
      account.version,
      key,
    )
  ).data;
}

export async function authorizeProviderApiKey(
  account: ProviderAccount,
  apiKey: string,
): Promise<ProviderAccount> {
  return (
    await mutate(
      (headers) =>
        authorizeProviderAccountApiKey({
          path: { providerAccountRef: account.ref },
          body: { apiKey },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      account.version,
    )
  ).data;
}

export async function revokeProviderAccount(
  account: ProviderAccount,
): Promise<ProviderAccount> {
  return (
    await mutate(
      (headers) =>
        revokeProviderAccountRequest({
          path: { providerAccountRef: account.ref },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      account.version,
    )
  ).data;
}

export async function deleteProviderAccountRecord(
  account: ProviderAccount,
  key?: string,
): Promise<ProviderAccount> {
  return (
    await mutate(
      (headers) =>
        deleteProviderAccount({
          path: { providerAccountRef: account.ref },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }).then(checkMutationRejection),
      account.version,
      key,
    )
  ).data;
}

export async function setProviderAccountEnabled(
  account: ProviderAccount,
  enabled: boolean,
): Promise<ProviderAccount> {
  return (
    await mutate(
      (headers) =>
        setProviderAccountEnabledRequest({
          path: { providerAccountRef: account.ref },
          body: { enabled },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      account.version,
    )
  ).data;
}

export async function setProviderAccountConcurrency(
  account: ProviderAccount,
  maximumConcurrentExecutions: number,
  signal: AbortSignal = requestSignal(),
): Promise<ProviderAccount> {
  return (
    await mutate(
      (headers) =>
        setProviderAccountConcurrencyRequest({
          path: { providerAccountRef: account.ref },
          body: { maximumConcurrentExecutions },
          headers: versionedHeaders(headers),
          signal,
        }).then(checkMutationRejection),
      account.version,
    )
  ).data;
}
