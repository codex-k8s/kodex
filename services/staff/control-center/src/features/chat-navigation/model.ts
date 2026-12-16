import { projectPath } from "@/shared/routes";

export const systemChatPath = "/chats/kodex";
export const chatSections = ["agents", "workflows"] as const;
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

// Место работы определяет цель запуска. Координатор и исполнители остаются
// сессиями этой работы, даже если у них есть отдельные личные чаты.
export function groupTargetWorks<
  T extends { target: { type: string; ref: string } },
>(works: readonly T[]) {
  const groups = new Map<string, T[]>();
  for (const work of works) {
    const { type, ref } = work.target;
    if (type !== "AGENT" && type !== "WORKFLOW") continue;
    const key = chatNodeKey(type, ref);
    const list = groups.get(key) ?? [];
    list.push(work);
    groups.set(key, list);
  }
  return groups;
}
