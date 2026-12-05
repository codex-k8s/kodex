import { requestSignal } from "@/shared/api/client";
import { setIntegrationOperationApprovals } from "@/shared/api/generated/openapi/sdk.gen";
import type {
  IntegrationCapability,
  IntegrationConnection,
  IntegrationOperationApprovalMinimum,
} from "@/shared/api/generated/openapi/types.gen";
import { etag, mutateWithRetry } from "@/shared/api/mutation";
import { allowedIntegrationApprovalPolicies } from "./ui/model";

export function configurableApprovalOperations(
  capabilities: readonly IntegrationCapability[],
  definitionKey: string,
  scopeKind: unknown,
): IntegrationCapability[] {
  const instanceScope =
    scopeKind === "INSTANCE" &&
    ["jira-server-dc", "confluence-server-dc"].includes(definitionKey);
  return capabilities.filter(
    (capability) =>
      allowedIntegrationApprovalPolicies(capability).length > 1 &&
      (!instanceScope || capability.risk === "READ"),
  );
}

export function approvalSettingsIdentity(
  policies: readonly IntegrationOperationApprovalMinimum[],
): string {
  return JSON.stringify(
    policies
      .map(({ capabilityKey, minimum }) => [capabilityKey, minimum] as const)
      .sort(([left], [right]) => left.localeCompare(right, "en")),
  );
}

export async function saveOperationApprovals(
  current: IntegrationConnection,
  policies: IntegrationOperationApprovalMinimum[],
  requestKey: string,
  signal: AbortSignal,
): Promise<IntegrationConnection> {
  const { data } = await mutateWithRetry(
    (headers) =>
      setIntegrationOperationApprovals({
        path: { connectionRef: current.ref },
        body: { minimumPolicies: policies },
        headers: { ...headers, "If-Match": etag(current.version) },
        signal: requestSignal(signal),
      }),
    current.version,
    requestKey,
  );
  if (
    data.ref !== current.ref ||
    data.version !== current.version + 1 ||
    data.definitionKey !== current.definitionKey ||
    data.definitionVersion !== current.definitionVersion ||
    data.definitionDigest !== current.definitionDigest ||
    approvalSettingsIdentity(data.approvalMinimumPolicies ?? []) !==
      approvalSettingsIdentity(policies)
  )
    throw new Error("Integration operation approval receipt is invalid");
  return data;
}
