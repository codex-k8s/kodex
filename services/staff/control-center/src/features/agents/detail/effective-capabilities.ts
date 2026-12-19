import { getAgentEffectiveCapabilities } from "@/shared/api/generated/openapi/sdk.gen";
import type {
  AgentEffectiveCapability,
  AgentEffectiveCapabilityPage,
  BootstrapState,
} from "@/shared/api/generated/openapi/types.gen";
import type { RouteLocationRaw } from "vue-router";
import { requestSignal } from "@/shared/api/client";
import { AppProblem, unwrap } from "@/shared/api/problem";

export interface EffectiveCapabilityScope {
  agentRef: string;
  agentVersion?: number;
  projectRef?: string;
  workflowRef?: string;
  workflowVersionRef?: string;
  stepKey?: string;
}

// Ссылки строятся после проверки ответа на принадлежность текущей области.
// Помощник может иметь проект, но не отдельную карточку сотрудника.
export function capabilitySettings(
  page: AgentEffectiveCapabilityPage,
  mode: "GRANTS" | "REQUIREMENTS" | "READ",
  user?: Pick<BootstrapState, "currentUser" | "platformRole">,
) {
  const links: { label: string; to: RouteLocationRaw }[] = [];
  const { projectRef, agentRef } = page;
  const step = mode === "REQUIREMENTS" || Boolean(page.workflowRef);
  if (projectRef && (step || mode === "GRANTS")) {
    const agent = { name: "agent", params: { projectRef, agentRef } };
    if (step)
      links.push({
        label: "capabilityAuthority.agentAccess",
        to: { ...agent, query: { tab: "access" } },
      });
    links.push({
      label: "capabilityAuthority.environmentPolicy",
      to: { ...agent, query: { tab: "environment" } },
    });
    if (!page.runtimeReady)
      links.push({
        label: "capabilityAuthority.runtimeSettings",
        to: { ...agent, query: { tab: "runtime" } },
      });
  }
  if (step)
    links.push({
      label: "runtime.integrationGrantsLink",
      to: { name: "integrations", query: { section: "grants" } },
    });
  if (user?.currentUser.ref) {
    const subjectRef = user.currentUser.ref;
    if (projectRef)
      links.push({
        label: "capabilityAuthority.projectPermissions",
        to: {
          name: "project-access",
          params: { projectRef },
          query: { section: "effective", subjectRef },
        },
      });
    if (["OWNER", "ADMINISTRATOR"].includes(user.platformRole))
      links.push({
        label: "capabilityAuthority.platformPermissions",
        to: {
          name: "access",
          params: { section: "effective" },
          query: { subjectRef },
        },
      });
  }
  return links;
}

export function effectiveCapabilityIdentity(
  item: AgentEffectiveCapability,
): string {
  return `${item.key}:${item.connectionRef ?? ""}:${item.grantRef ?? ""}`;
}

export async function loadEffectiveCapabilities(
  scope: EffectiveCapabilityScope,
  query: string,
  pageToken: string | undefined,
  digest: string | undefined,
  signal: AbortSignal,
  pageSize = 20,
) {
  if (
    Boolean(scope.workflowRef) !== Boolean(scope.stepKey) ||
    Boolean(scope.workflowRef) !== Boolean(scope.workflowVersionRef)
  )
    throw new Error("Incomplete workflow capability scope");
  const page = (
    await unwrap(
      getAgentEffectiveCapabilities({
        path: { agentRef: scope.agentRef },
        query: {
          query,
          pageToken,
          pageSize: Math.min(100, Math.max(1, Math.floor(pageSize))),
          workflowRef: scope.workflowRef,
          stepKey: scope.stepKey,
        },
        signal: requestSignal(signal),
      }),
    )
  ).data;
  signal.throwIfAborted();
  if (
    page.agentRef !== scope.agentRef ||
    (scope.projectRef !== undefined &&
      (page.projectRef ?? "") !== scope.projectRef) ||
    (page.workflowRef ?? "") !== (scope.workflowRef ?? "") ||
    (page.stepKey ?? "") !== (scope.stepKey ?? "") ||
    !Number.isSafeInteger(page.total) ||
    page.total < page.items.length ||
    new Set(page.items.map(effectiveCapabilityIdentity)).size !==
      page.items.length
  )
    throw new Error("Invalid effective capability scope or page");
  if (
    (scope.agentVersion !== undefined &&
      page.agentVersion !== scope.agentVersion) ||
    (scope.workflowRef &&
      page.workflowVersionRef !== scope.workflowVersionRef) ||
    (digest && page.digest !== digest)
  )
    throw new AppProblem({
      status: 412,
      code: "VERSION_MISMATCH",
      kind: "conflict",
      retryable: true,
    });
  return page;
}

export function canChangePlatformCapability(
  item: AgentEffectiveCapability,
  canManage: boolean,
): boolean {
  return (
    item.source === "PLATFORM" &&
    canManage &&
    (item.requested || item.grantable)
  );
}
