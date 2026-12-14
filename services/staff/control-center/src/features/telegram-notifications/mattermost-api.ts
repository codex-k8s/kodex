import {
  configureMattermostSubscription,
  getMattermostSubscription,
  listIntegrationConnections,
  listInteractionDeliveries,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  MattermostSubscription,
  MattermostSubscriptionInput,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { mutate } from "@/shared/api/mutation";
import { unwrap } from "@/shared/api/problem";
import { notificationEvents, type NotificationAudience } from "./model";

const reference = /^[A-Za-z0-9_-]{8,128}$/u;

function verifySubscription(
  item: MattermostSubscription,
  projectRef: string,
  audience: NotificationAudience,
): MattermostSubscription {
  if (
    item.projectRef !== projectRef ||
    item.personal !== (audience === "PERSONAL") ||
    !reference.test(item.ref) ||
    !reference.test(item.connectionRef) ||
    !Number.isSafeInteger(item.version) ||
    item.version < 1 ||
    item.eventTypes.length < 1 ||
    item.eventTypes.length > 3 ||
    new Set(item.eventTypes).size !== item.eventTypes.length ||
    !item.eventTypes.every((event) => notificationEvents.includes(event))
  )
    throw new Error("Mattermost subscription response is invalid");
  return item;
}

export async function readMattermostSubscription(
  projectRef: string,
  signal: AbortSignal,
  audience: NotificationAudience,
) {
  const { data } = await unwrap(
    getMattermostSubscription({
      path: { projectRef },
      query: { audience },
      signal: requestSignal(signal),
    }),
  );
  if (data.audience !== audience || typeof data.canManage !== "boolean")
    throw new Error("Mattermost subscription scope mismatch");
  const subscription = data.subscription
    ? verifySubscription(data.subscription, projectRef, audience)
    : undefined;
  const launch = data.launchChannels ?? [];
  if (
    launch.length > 1 ||
    launch.some(
      (channel) =>
        channel.kind !== "MATTERMOST" ||
        subscription?.state !== "ACTIVE" ||
        channel.ref !== subscription.ref,
    )
  )
    throw new Error("Mattermost notification channel scope mismatch");
  return { subscription, canManage: data.canManage, channel: launch[0] };
}

export async function saveMattermostSubscription(
  projectRef: string,
  signal: AbortSignal,
  audience: NotificationAudience,
  body: MattermostSubscriptionInput,
  version?: number,
) {
  const { data } = await mutate(
    (headers) =>
      configureMattermostSubscription({
        path: { projectRef },
        query: { audience },
        headers: { ...headers },
        body,
        signal: requestSignal(signal),
      }),
    version,
  );
  const item = verifySubscription(data, projectRef, audience);
  if (
    (body.action === "DISABLE" && item.state !== "DISABLED") ||
    (body.action === "TEST" && item.state !== "CHECKING") ||
    (body.action === "SAVE" &&
      (item.connectionRef !== body.connectionRef ||
        item.state !== "CHECK_REQUIRED"))
  )
    throw new Error("Mattermost subscription receipt mismatch");
  return item;
}

export async function readMattermostNotificationConnections(
  token: string | undefined,
  signal: AbortSignal,
  query?: string,
) {
  const { data } = await unwrap(
    listIntegrationConnections({
      query: {
        definitionKey: "mattermost",
        pageSize: 20,
        pageToken: token,
        query,
      },
      signal: requestSignal(signal),
    }),
  );
  return {
    items: data.items
      .filter(
        (item) =>
          item.definitionKey === "mattermost" &&
          item.credentialPolicy === "PROJECT_SHARED" &&
          item.state === "CONNECTED" &&
          item.credentialsConfigured,
      )
      .map((item) => ({ ref: item.ref, title: item.name })),
    nextPageToken: data.nextPageToken || undefined,
  };
}

export async function readMattermostNotificationDeliveries(
  projectRef: string,
  signal: AbortSignal,
  audience: NotificationAudience,
  token?: string,
) {
  const { data } = await unwrap(
    listInteractionDeliveries({
      path: { projectRef },
      query: {
        audience,
        provider: "MATTERMOST",
        pageSize: 20,
        pageToken: token,
      },
      signal: requestSignal(signal),
    }),
  );
  if (
    data.audience !== audience ||
    data.provider !== "MATTERMOST" ||
    data.items.length > 20
  )
    throw new Error("Mattermost delivery history scope mismatch");
  return data;
}
