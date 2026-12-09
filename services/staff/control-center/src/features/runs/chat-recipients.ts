import type { LogicalWorkSession } from "@/shared/api/generated/openapi/types.gen";

export function chatRecipientIdentity(session: LogicalWorkSession): string {
  return session.agentRef
    ? `agent:${session.agentRef}`
    : `session:${session.sessionRef}`;
}

export function selectChatRecipients(
  participants: readonly LogicalWorkSession[],
  sessionRefs: readonly string[],
): LogicalWorkSession[] {
  const bySession = new Map(
    participants.map((session) => [session.sessionRef, session]),
  );
  const selected = new Map<string, LogicalWorkSession>();
  for (const ref of sessionRefs) {
    const session = bySession.get(ref);
    if (session) selected.set(chatRecipientIdentity(session), session);
  }
  return [...selected.values()];
}

export function hasRepeatedChatRecipients(
  participants: readonly LogicalWorkSession[],
): boolean {
  return (
    new Set(participants.map(chatRecipientIdentity)).size < participants.length
  );
}
