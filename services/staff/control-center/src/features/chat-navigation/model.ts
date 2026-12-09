import { projectPath } from "@/shared/routes";

export const systemChatPath = "/chats/kodex";
export const chatSections = ["agents", "workflows", "runs"] as const;
export type ChatSection = (typeof chatSections)[number];

export function projectAssistantChatPath(projectRef: string): string {
  return `${projectPath(projectRef)}/chats/assistant`;
}

export function targetChatPath(
  projectRef: string,
  type: "AGENT" | "WORKFLOW",
  ref: string,
): string {
  const query = new URLSearchParams({
    chat: "1",
    targetType: type,
    targetRef: ref,
  });
  return `${projectPath(projectRef)}/runs/new?${query}`;
}

export function chatNodeKey(
  kind: string,
  ref: string,
  rootRunRef?: string,
): string {
  return JSON.stringify([kind, ref, rootRunRef]);
}

export function compareLastUse(
  lastUsed: Readonly<Record<string, number>>,
  left: { key: string; title: string; lastUsedAt?: string },
  right: { key: string; title: string; lastUsedAt?: string },
): number {
  const activity = (item: typeof left) =>
    Math.max(lastUsed[item.key] ?? 0, Date.parse(item.lastUsedAt ?? "") || 0);
  return (
    activity(right) - activity(left) || left.title.localeCompare(right.title)
  );
}
