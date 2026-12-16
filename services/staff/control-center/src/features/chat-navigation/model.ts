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

// У процесса показываем всю работу, у сотрудника — только его участия.
// Пустая работа видна у своей цели ещё до появления первой сессии.
export function groupTargetWorks<
  T extends {
    target: { type: string; ref: string };
    children: readonly { agentRef?: string }[];
  },
>(works: readonly T[]) {
  const groups = new Map<
    string,
    {
      work: T;
      children: T["children"][number][];
    }[]
  >();
  for (const work of works) {
    const members = new Map<string, T["children"][number][]>();
    if (work.target.type === "WORKFLOW")
      members.set(chatNodeKey("WORKFLOW", work.target.ref), [...work.children]);
    if (work.target.type === "AGENT")
      members.set(chatNodeKey("AGENT", work.target.ref), []);
    for (const child of work.children) {
      const agent =
        child.agentRef ??
        (work.target.type === "AGENT" && work.children.length === 1
          ? work.target.ref
          : undefined);
      if (!agent) continue;
      const key = chatNodeKey("AGENT", agent);
      const sessions = members.get(key) ?? [];
      sessions.push(child);
      members.set(key, sessions);
    }
    for (const [key, children] of members) {
      const list = groups.get(key) ?? [];
      list.push({
        work,
        children,
      });
      groups.set(key, list);
    }
  }
  return groups;
}
