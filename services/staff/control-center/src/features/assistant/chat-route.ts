import type { AssistantScope } from "@/shared/api/generated/openapi/types.gen";
import { projectPath } from "@/shared/routes";

export function assistantChatPath(
  scope: AssistantScope,
  projectRef?: string,
  conversationRef?: string,
): string {
  const path =
    scope === "PROJECT" && projectRef
      ? `${projectPath(projectRef)}/chats/assistant`
      : "/chats/kodex";
  return conversationRef
    ? `${path}?${new URLSearchParams({ conversationRef })}`
    : path;
}

export function assistantChatSelection(value: unknown): string | null {
  if (value === undefined) return null;
  return typeof value === "string" && /^cnv_[A-Za-z0-9_-]{1,120}$/u.test(value)
    ? value
    : "";
}
