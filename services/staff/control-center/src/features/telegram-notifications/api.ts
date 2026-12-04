import {
  getTelegramSubscription,
  configureTelegramSubscription,
  listInteractionDeliveries,
  listIntegrationConnections,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  RunNotificationChannel,
  TelegramSubscriptionInput,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { unwrap } from "@/shared/api/problem";
import { mutate } from "@/shared/api/mutation";
import {
  subscriptionView,
  deliveryView,
  type ConnectionChoice,
  type NotificationAudience,
} from "./model";

function isLaunchChannel(value: unknown): value is RunNotificationChannel {
  return (
    typeof value === "object" &&
    value !== null &&
    "kind" in value &&
    value.kind === "TELEGRAM" &&
    "ref" in value &&
    typeof value.ref === "string" &&
    /^[A-Za-z0-9_-]{8,128}$/.test(value.ref) &&
    (!("displayName" in value) ||
      (typeof value.displayName === "string" &&
        value.displayName.trim() === value.displayName &&
        Boolean(value.displayName) &&
        Array.from(value.displayName).length <= 80))
  );
}

export async function readSubscription(
  projectRef: string,
  signal: AbortSignal,
  audience: NotificationAudience = "PROJECT",
) {
  const { data } = await unwrap(
    getTelegramSubscription({
      path: { projectRef },
      ...(audience === "PERSONAL" && { query: { audience } }),
      signal: requestSignal(signal),
    }),
  );
  if (
    typeof data.canManage !== "boolean" ||
    (data.audience ?? "PROJECT") !== audience
  )
    throw new Error("Telegram subscription eligibility is invalid");
  const subscription =
    data.subscription === undefined
      ? undefined
      : subscriptionView(data.subscription, projectRef, audience);
  if (subscription && subscription.canManage !== data.canManage)
    throw new Error("Telegram subscription eligibility changed");
  const launchChannels: unknown = data.launchChannels;
  if (
    launchChannels !== undefined &&
    (!Array.isArray(launchChannels) ||
      launchChannels.length > 8 ||
      !launchChannels.every(isLaunchChannel) ||
      new Set(launchChannels.map(({ ref }) => ref)).size !==
        launchChannels.length)
  )
    throw new Error("Launch notification channels are invalid");
  const personalLaunchChannel: unknown = data.personalLaunchChannel;
  const personalLaunchSelectionSupported =
    data.personalLaunchSelectionSupported === true;
  if (
    (data.personalLaunchSelectionSupported !== undefined &&
      typeof data.personalLaunchSelectionSupported !== "boolean") ||
    (personalLaunchSelectionSupported &&
      (audience !== "PROJECT" || launchChannels === undefined)) ||
    (personalLaunchChannel !== undefined &&
      (!personalLaunchSelectionSupported ||
        !isLaunchChannel(personalLaunchChannel) ||
        launchChannels?.some(({ ref }) => ref === personalLaunchChannel.ref)))
  )
    throw new Error("Personal launch notification channel is invalid");
  return {
    subscription,
    canManage: data.canManage,
    ...(launchChannels === undefined ? {} : { launchChannels }),
    ...(personalLaunchSelectionSupported && {
      personalLaunchSelectionSupported,
    }),
    ...(personalLaunchChannel === undefined ? {} : { personalLaunchChannel }),
  };
}

// Одна попытка команды. Неоднозначная ошибка требует авторитетного чтения, а не продления срока повтором.
export async function saveSubscription(
  projectRef: string,
  input: TelegramSubscriptionInput,
  version: number | undefined,
  signal: AbortSignal,
  audience: NotificationAudience = "PROJECT",
) {
  const { data } = await mutate(
    (headers) =>
      configureTelegramSubscription({
        path: { projectRef },
        ...(audience === "PERSONAL" && { query: { audience } }),
        headers: { ...headers },
        body: input,
        signal: requestSignal(signal),
      }),
    version,
  );
  const subscription = subscriptionView(data, projectRef, audience);
  if (
    subscription.enabled !== input.enabled ||
    (input.enabled &&
      (subscription.connectionRef !== input.connectionRef ||
        (subscription.expiresAt !== undefined) !==
          (input.durationSeconds !== undefined) ||
        subscription.maxEffects !== input.maxEffects)) ||
    (version !== undefined && subscription.version !== version + 1)
  )
    throw new Error("Telegram subscription receipt is invalid");
  return subscription;
}

export async function readDeliveries(
  projectRef: string,
  pageToken: string | undefined,
  signal: AbortSignal,
  audience: NotificationAudience = "PROJECT",
) {
  const { data } = await unwrap(
    listInteractionDeliveries({
      path: { projectRef },
      query: {
        pageSize: 20,
        pageToken,
        ...(audience === "PERSONAL" && { audience }),
      },
      signal: requestSignal(signal),
    }),
  );
  if (
    (data.audience ?? "PROJECT") !== audience ||
    !Array.isArray(data.items) ||
    data.items.length > 20 ||
    (data.nextPageToken !== undefined &&
      (typeof data.nextPageToken !== "string" ||
        data.nextPageToken.length > 512))
  )
    throw new Error("Interaction delivery page is invalid");
  const items = data.items.map(deliveryView);
  if (new Set(items.map((item) => item.ref)).size !== items.length)
    throw new Error("Interaction delivery page contains duplicate rows");
  return { items, nextPageToken: data.nextPageToken || undefined };
}

export async function readConnections(
  pageToken: string | undefined,
  signal: AbortSignal,
  query?: string,
) {
  const { data } = await unwrap(
    listIntegrationConnections({
      query: {
        definitionKey: "telegram",
        pageSize: 20,
        pageToken,
        ...(query && { query }),
      },
      signal: requestSignal(signal),
    }),
  );
  if (
    !Array.isArray(data.items) ||
    data.items.length > 20 ||
    typeof data.nextPageToken !== "string" ||
    data.nextPageToken.length > 512
  )
    throw new Error("Telegram connection page is invalid");
  const items: ConnectionChoice[] = [];
  for (const item of data.items) {
    if (
      item.definitionKey !== "telegram" ||
      !item.ref ||
      typeof item.name !== "string" ||
      !Array.isArray(item.nextActions)
    )
      throw new Error("Telegram connection metadata is invalid");
    if (
      item.credentialPolicy === "PROJECT_SHARED" &&
      item.state === "CONNECTED" &&
      item.credentialsConfigured &&
      item.nextActions.includes("EDIT")
    )
      items.push({ ref: item.ref, name: item.name });
  }
  return { items, nextPageToken: data.nextPageToken || undefined };
}
