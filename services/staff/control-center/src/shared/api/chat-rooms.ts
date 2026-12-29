import type {
  ChatRoom,
  ChatRoomMember,
  ReplaceChatRoomMembersInput,
  SendChatRoomMessageInput,
} from "./generated/openapi/types.gen";
import {
  listChatRooms,
  readChatRoom,
  sendChatRoomMessage,
  listAgents,
  listProjects,
  createChatRoom,
  replaceChatRoomMembers,
} from "@/shared/api/generated/openapi/sdk.gen";
import { requestSignal } from "@/shared/api/client";
import { mutateWithRetry } from "@/shared/api/mutation";
import { versionedMutationHeaders } from "@/shared/api/versioned-mutation-headers";
import { AppProblem, unwrap } from "@/shared/api/problem";

export async function roomDirectory(
  projectRef: string | undefined,
  signal: AbortSignal,
  cursor?: string,
) {
  return (
    await unwrap(
      listChatRooms({
        query: { projectRef, cursor },
        signal: requestSignal(signal),
      }),
    )
  ).data;
}

export async function roomHistory(
  roomRef: string,
  signal: AbortSignal,
  cursor?: string,
) {
  return (
    await unwrap(
      readChatRoom({
        cache: "no-store",
        path: { roomRef },
        query: { cursor },
        signal: requestSignal(signal),
      }),
    )
  ).data;
}

export async function roomOptions(
  projectRef: string,
  selected: string[],
  signal: AbortSignal,
) {
  let token: string | undefined;
  const result: ChatRoomMember[] = [];
  const seen = new Set<string>();
  do {
    const query = { pageSize: 100, pageToken: token };
    if (projectRef) {
      const { data } = await unwrap(
        listAgents({
          path: { projectRef },
          query,
          signal: requestSignal(signal),
        }),
      );
      result.push(
        ...data.items.filter(
          (a) =>
            !a.system &&
            ((a.enabled && a.state === "READY") || selected.includes(a.ref)),
        ),
      );
      token = data.nextPageToken;
    } else {
      const { data } = await unwrap(
        listProjects({ query, signal: requestSignal(signal) }),
      );
      result.push(...data.items.filter((p) => p.lifecycle === "ACTIVE"));
      token = data.nextPageToken;
    }
    signal.throwIfAborted();
    if (token && seen.has(token))
      throw new Error("Repeated project or agent page token");
    if (token) seen.add(token);
  } while (token);
  return result;
}

export async function saveRoom(
  room: ChatRoom | undefined,
  projectRef: string,
  title: string,
  members: ReplaceChatRoomMembersInput,
  key: string,
  signal: AbortSignal,
) {
  return mutateWithRetry(
    (headers) =>
      room
        ? replaceChatRoomMembers({
            headers: versionedMutationHeaders(headers),
            path: { roomRef: room.ref },
            body: members,
            signal: requestSignal(signal),
          })
        : createChatRoom({
            headers: { ...headers },
            body: {
              ...members,
              projectRef,
              title,
            },
            signal: requestSignal(signal),
          }),
    room?.version,
    key,
  );
}

export interface RoomAttempt {
  key: string;
  version: number;
  payload: SendChatRoomMessageInput;
}
export function sendRoomMessage(
  roomRef: string,
  attempt: RoomAttempt,
  signal: AbortSignal,
  canSend: () => boolean,
) {
  return mutateWithRetry(
    (headers) => {
      // Между попытками могло завершиться перечитывание состава или прав.
      // Не заменяем команду и не выдаём локальную остановку за ответ сервера.
      if (signal.aborted || !canSend())
        throw new AppProblem({
          status: 0,
          code: "CHAT_ROOM_SEND_INTERRUPTED",
          kind: "unknown",
          retryable: false,
        });
      return sendChatRoomMessage({
        path: { roomRef },
        body: attempt.payload,
        headers: versionedMutationHeaders(headers),
        signal: requestSignal(signal),
      });
    },
    attempt.version,
    attempt.key,
  );
}
