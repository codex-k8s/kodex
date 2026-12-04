import {
  configurePersonalTelegramDestination,
  getPersonalTelegramDestination,
  revokePersonalTelegramDestination,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  PersonalTelegramDestination,
  PersonalTelegramDestinationInputWritable,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { etag, mutate } from "@/shared/api/mutation";
import { unwrap } from "@/shared/api/problem";

const states = ["CHECKING", "READY", "CHECK_FAILED", "DISABLED"] as const;
const telegramIDLimit = 4503599627370495;

export function validChatID(chatId: string): boolean {
  return (
    /^-?[1-9][0-9]{0,15}$/.test(chatId) &&
    Math.abs(Number(chatId)) <= telegramIDLimit
  );
}

function checkedDestination(
  data: PersonalTelegramDestination | null | undefined,
  projectRef: string,
): PersonalTelegramDestination {
  if (
    !data ||
    data.projectRef !== projectRef ||
    typeof data.connectionRef !== "string" ||
    !/^[A-Za-z0-9_-]{8,96}$/.test(data.connectionRef) ||
    !Number.isSafeInteger(data.version) ||
    data.version < 1 ||
    typeof data.chatId !== "string" ||
    !validChatID(data.chatId) ||
    !states.includes(data.state) ||
    data.credentialConfigured !== (data.state !== "DISABLED") ||
    Object.keys(data).length !== 6
  )
    throw new Error("Personal Telegram destination response is invalid");
  return data;
}

export async function readPersonalDestination(
  projectRef: string,
  signal: AbortSignal,
) {
  const { data } = await unwrap(
    getPersonalTelegramDestination({
      path: { projectRef },
      signal: requestSignal(signal),
    }),
  );
  return data.destination === undefined
    ? undefined
    : checkedDestination(data.destination, projectRef);
}

export async function savePersonalDestination(
  projectRef: string,
  body: PersonalTelegramDestinationInputWritable,
  version: number | undefined,
  signal: AbortSignal,
) {
  const { data } = await mutate(
    (headers) =>
      configurePersonalTelegramDestination({
        path: { projectRef },
        body,
        headers: { ...headers },
        signal: requestSignal(signal),
      }),
    version,
  );
  const destination = checkedDestination(data, projectRef);
  if (
    destination.state !== "CHECKING" ||
    destination.chatId !== body.chatId ||
    (version !== undefined && destination.version !== version + 1)
  )
    throw new Error("Personal Telegram setup receipt is invalid");
  return destination;
}

export async function disablePersonalDestination(
  projectRef: string,
  version: number,
  signal: AbortSignal,
) {
  const { data } = await mutate(
    (headers) =>
      revokePersonalTelegramDestination({
        path: { projectRef },
        headers: { ...headers, "If-Match": etag(version) },
        signal: requestSignal(signal),
      }),
    version,
  );
  const destination = checkedDestination(data, projectRef);
  if (destination.state !== "DISABLED" || destination.version !== version + 1)
    throw new Error("Personal Telegram disable receipt is invalid");
  return destination;
}
