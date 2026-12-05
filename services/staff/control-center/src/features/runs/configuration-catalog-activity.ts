import { assistantContextOperations } from "@/features/assistant/context";
import { hasExactKeys, isRecord } from "@/shared/lib/exact-object";
import type { RunActivityItem } from "./run-activity";

type ToolCall = NonNullable<RunActivityItem["toolCall"]>;
type CatalogMode = "INDEX" | "OPERATION_SCHEMAS" | "RESOURCE" | "UNKNOWN";
type CatalogActivity = {
  request: {
    mode: CatalogMode;
    requested: string[];
    details: Record<string, string | number>;
  };
  status?: "pending" | "failed" | "unavailable" | "resourceRead" | "empty";
  receipt?: { available: number; returned: string[] };
};

const catalogOperations = new Set<string>([
  ...assistantContextOperations,
  "CREATE_PROJECT_FILE_REVISION",
]);

export const configurationCatalogKinds = new Set([
  "INTEGRATION_DEFINITIONS",
  "ASSISTANTS",
  "RUNTIME_PROFILES",
  "PROVIDER_ACCOUNTS",
  "MODELS",
  "ROLE_IMAGE_RECIPES",
  "IMAGE_ARTIFACTS",
  "ROLE_ENVIRONMENTS",
  "CURRENT_CONFIGURATION",
  "PROJECT_INTEGRATION_GRANTS",
  "RECIPIENT_INTEGRATION_GRANTS",
  "WORKFLOW_CONFIGURATION",
  "WORKFLOW_METADATA",
  "AGENT_CONFIGURATION",
  "AGENT_RUNTIME_CONFIGURATION",
]);

function catalogDetails(parameters: ToolCall["safeParameters"]) {
  const kind = parameters.catalogKind;
  if (typeof kind !== "string" || !configurationCatalogKinds.has(kind))
    return {};
  const detail: Record<string, string | number> = { catalogKind: kind };
  for (const key of ["offset_bytes", "maximum_bytes"] as const) {
    const value = parameters[key];
    if (typeof value === "number" && Number.isSafeInteger(value) && value >= 0)
      detail[key] = value;
  }
  return detail;
}

function operationNames(value: unknown): string[] | undefined {
  if (
    !Array.isArray(value) ||
    value.length > 4 ||
    new Set(value).size !== value.length ||
    !value.every(
      (name): name is string =>
        typeof name === "string" && catalogOperations.has(name),
    )
  )
    return undefined;
  return value;
}

function catalogReceipt(value: string) {
  if (value.length > 512) return undefined;
  let parsed: unknown;
  try {
    parsed = JSON.parse(value);
  } catch {
    return undefined;
  }
  if (
    !isRecord(parsed) ||
    !hasExactKeys(parsed, [
      "kind",
      "version",
      "availableOperationCount",
      "returnedOperationTypes",
    ]) ||
    parsed.kind !== "assistant_configuration_catalog" ||
    parsed.version !== 1 ||
    typeof parsed.availableOperationCount !== "number" ||
    !Number.isSafeInteger(parsed.availableOperationCount) ||
    parsed.availableOperationCount < 0 ||
    parsed.availableOperationCount > 128
  )
    return undefined;
  const returned = operationNames(parsed.returnedOperationTypes);
  if (!returned || returned.length > parsed.availableOperationCount)
    return undefined;
  return { available: parsed.availableOperationCount, returned };
}

export function configurationCatalogActivity(
  tool: ToolCall,
): CatalogActivity | undefined {
  if (tool.tool !== "get_configuration_catalog") return undefined;
  const details = catalogDetails(tool.safeParameters);
  const selectionMode = tool.safeParameters.catalogMode;
  const mode =
    selectionMode === "INDEX" || selectionMode === "OPERATION_SCHEMAS"
      ? selectionMode
      : Object.hasOwn(tool.safeParameters, "catalogMode")
        ? "UNKNOWN"
        : details.catalogKind
          ? "RESOURCE"
          : undefined;
  if (!mode) return undefined;
  const requested =
    mode === "OPERATION_SCHEMAS"
      ? (operationNames(tool.safeParameters.operationTypes) ?? [])
      : [];
  const request = { mode, requested, details } as const;
  if (tool.state === "RUNNING") return { request, status: "pending" };
  if (tool.state === "FAILED") return { request, status: "failed" };
  if (tool.state !== "SUCCEEDED") return { request, status: "unavailable" };
  if (
    mode === "RESOURCE" &&
    tool.safeResult === "get_configuration_catalog:completed"
  )
    return { request, status: "resourceRead" };

  const receipt =
    mode === "INDEX" || (mode === "OPERATION_SCHEMAS" && requested.length)
      ? catalogReceipt(tool.safeResult)
      : undefined;
  if (!receipt || !receipt.returned.every((name) => requested.includes(name)))
    return { request, status: "unavailable" };
  return {
    request,
    status:
      mode === "OPERATION_SCHEMAS" && receipt.returned.length === 0
        ? "empty"
        : undefined,
    receipt,
  };
}
