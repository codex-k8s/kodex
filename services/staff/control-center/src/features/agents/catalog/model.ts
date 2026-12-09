import type { Agent } from "@/shared/api/generated/openapi/types.gen";
import { avatarInitials, avatarTone } from "@/shared/lib/avatar";

export { avatarInitials as agentInitials, avatarTone as agentAvatarTone };

export type AgentStatusTone = "success" | "accent" | "neutral";

export interface AgentCatalogItem {
  ref: string;
  name: string;
  purpose: string;
  role: string;
  roleDescription: string;
  state: Agent["state"];
  statusTone: AgentStatusTone;
  avatarUrl?: string;
  initials: string;
  avatarTone: number;
  runtimeName: string;
  runtimeProvider?: string;
  runtimeModel?: string;
  runtimeRevision?: string;
  runtimeReady: boolean;
  currentActivity?: string;
  currentRunRef?: string;
  updatedAt: string;
}

export function sameOriginAvatarUrl(value?: string): string | undefined {
  const source = value?.trim();
  if (!source) return undefined;
  return /^\/api\/v1\/artifacts\/[A-Za-z0-9_-]{8,96}\/content\?purpose=PREVIEW$/.test(
    source,
  )
    ? source
    : undefined;
}

export function agentStatusTone(state: Agent["state"]): AgentStatusTone {
  if (state === "READY") return "success";
  if (state === "RUNNING") return "accent";
  return "neutral";
}

export function toAgentCatalogItem(agent: Agent): AgentCatalogItem {
  return {
    ref: agent.ref,
    name: agent.name,
    purpose: agent.purpose,
    role: agent.roleDefinitionName?.trim() ?? "",
    roleDescription: agent.roleDescription,
    state: agent.state,
    statusTone: agentStatusTone(agent.state),
    avatarUrl: sameOriginAvatarUrl(
      agent.avatar?.contentPath ?? agent.avatarUrl,
    ),
    initials: avatarInitials(agent.name),
    avatarTone: avatarTone(agent.ref || agent.name),
    runtimeName: agent.runtimeName,
    runtimeProvider: agent.runtimeProvider,
    runtimeModel: agent.runtimeModel,
    runtimeRevision: agent.runtimeRevision,
    runtimeReady: agent.runtimeReady,
    currentActivity: agent.currentActivity,
    currentRunRef: agent.currentRunRef,
    updatedAt: agent.updatedAt,
  };
}
