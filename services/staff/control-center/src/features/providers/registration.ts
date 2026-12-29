import type {
  ModelDiscoveryModel,
  ProviderDefinition,
} from "@/shared/api/generated/openapi/types.gen";
import { hasExactKeys, isRecord } from "@/shared/lib/exact-object";

export const providerRegistrationSchema =
  "kodex.model-provider-registration/v1";
export const providerRegistrationApis = [
  "CHAT_COMPLETIONS",
  "RESPONSES",
  "MESSAGES",
] as const;
export const providerRegistrationRouteKinds = [
  "DIRECT",
  "LITELLM",
  "VLLM",
] as const;
export const maximumRegistrationModels = 128;
export const maximumRegistrationTokens = 2_000_000;
export const minimumRegistrationThinkingBudget = 1_024;
export const maximumRegistrationThinkingBudget = 16_000;

const chatReasoningEfforts = ["low", "medium", "high"] as const;
const responsesReasoningEfforts = [
  "none",
  "minimal",
  ...chatReasoningEfforts,
  "xhigh",
  "max",
] as const;
type RegistrationReasoningEffort = (typeof responsesReasoningEfforts)[number];

export function registrationEffortsForApi(
  api: string,
): readonly RegistrationReasoningEffort[] {
  if (api === "CHAT_COMPLETIONS") return chatReasoningEfforts;
  if (api === "RESPONSES") return responsesReasoningEfforts;
  return [];
}

type RegistrationApi = (typeof providerRegistrationApis)[number];
type RegistrationRouteKind = (typeof providerRegistrationRouteKinds)[number];

export interface ProviderRegistrationModelDraft {
  id: string;
  contextTokens: number | string;
  outputTokens: number | string;
  imageInput?: boolean;
  reasoningEfforts?: readonly string[];
  defaultReasoningEffort?: string;
  thinkingBudgetTokens?: number | string;
}

type ProbeMode = "DISABLED" | "MAX_TOKENS" | "MAX_COMPLETION_TOKENS";

export interface ProviderRegistrationDraft {
  providerId: string;
  baseUrl: string;
  api: string;
  routeKind: string;
  routeVersion: string;
  probeMode?: ProbeMode | "";
  models: readonly ProviderRegistrationModelDraft[];
}

interface RegistrationModel {
  id: string;
  context_window_tokens: number;
  maximum_output_tokens: number;
  image_input?: true;
  reasoning_effort?: {
    allowed_efforts: RegistrationReasoningEffort[];
    default_effort: RegistrationReasoningEffort;
  };
  thinking_budget_tokens?: number;
}

// Формат оператора из contracts/model-provider/v1/registration.schema.json.
export interface ProviderRegistration {
  schema: typeof providerRegistrationSchema;
  provider_id: string;
  base_url: string;
  api: RegistrationApi;
  route_kind: RegistrationRouteKind;
  route_version?: string;
  probe_mode?: ProbeMode;
  models: RegistrationModel[];
}

type RegistrationIssue =
  | {
      field:
        | "providerId"
        | "baseUrl"
        | "api"
        | "routeKind"
        | "routeVersion"
        | "models";
    }
  | {
      field:
        | "id"
        | "contextTokens"
        | "outputTokens"
        | "reasoningEfforts"
        | "defaultReasoningEffort"
        | "thinkingBudgetTokens";
      modelIndex: number;
      duplicate?: boolean;
    };

type RegistrationResult =
  | { registration: ProviderRegistration; issue?: never }
  | { registration?: never; issue: RegistrationIssue };

const dnsLabelPattern = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/u;
const registrationDigestPattern = /^[a-f0-9]{64}$/u;

function validRegistrationProviderId(value: string): boolean {
  return value.length <= 63 && dnsLabelPattern.test(value);
}
const routeVersionPattern =
  /^[0-9]+\.[0-9]+\.[0-9]+(?:[._+-][A-Za-z0-9._+-]+)?$/u;
export const modelIdPattern = /^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/u;
// Синхронно с validRuntimeWebReadHostname в libs/go/runtimecontract/web_read.go.
const reservedDnsSuffixes = new Set([
  "local",
  "localhost",
  "internal",
  "invalid",
  "test",
  "example",
  "onion",
  "lan",
  "home",
]);

function validRegistrationBaseUrl(value: string): boolean {
  if (
    value.length > 512 ||
    !/^[\x21-\x7e]+$/u.test(value) ||
    /[%\\?#;]/u.test(value)
  )
    return false;
  const match = /^https:\/\/([a-z0-9.-]+)(?::443)?(\/.*)?$/u.exec(value);
  const host = match?.[1];
  const path = match?.[2];
  const suffix = host?.slice(host.lastIndexOf(".") + 1);
  if (
    !host?.includes(".") ||
    host.length > 253 ||
    !suffix ||
    !/^[a-z]/u.test(suffix) ||
    reservedDnsSuffixes.has(suffix) ||
    host.endsWith(".home.arpa") ||
    host
      .split(".")
      .some((label) => label.length > 63 || !dnsLabelPattern.test(label)) ||
    path?.endsWith("/") ||
    path?.includes("//") ||
    path?.includes("/.")
  )
    return false;

  // URL может нормализовать сокращённую запись IPv4 и меняет отдельные байты пути.
  // Экспортируем только точный DNS-адрес, который оператор сможет проверить.
  try {
    const endpoint = new URL(value);
    return endpoint.hostname === host && endpoint.pathname === (path ?? "/");
  } catch {
    return false;
  }
}

// DNS разрешает и закрепляет только платформа при проверке плана публикации.
function privateIPv4(host: string): boolean {
  const octets = host.split(".");
  if (
    octets.length !== 4 ||
    !octets.every(
      (part) => /^(?:0|[1-9][0-9]{0,2})$/u.test(part) && Number(part) <= 255,
    )
  )
    return false;
  const [first, second] = octets.map(Number);
  return (
    first === 10 ||
    (first === 172 && Number(second) >= 16 && Number(second) <= 31) ||
    (first === 192 && second === 168)
  );
}

export function validLocalProviderPin(baseUrl: string, cidr: string): boolean {
  const host = new URL(baseUrl).hostname;
  const ip = cidr.slice(0, -3);
  return (
    cidr.endsWith("/32") &&
    privateIPv4(ip) &&
    (!privateIPv4(host) || host === ip)
  );
}

function localHost(host: string): boolean {
  if (/^[0-9.]+$/u.test(host)) return privateIPv4(host);
  const labels = host.split(".");
  return (
    host.length <= 253 &&
    labels.length > 1 &&
    labels.every(
      (label) => label.length <= 63 && dnsLabelPattern.test(label),
    ) &&
    /^[a-z]/u.test(labels.at(-1) ?? "") &&
    ![
      "localhost",
      "svc",
      "cluster.local",
      "arpa",
      "onion",
      "invalid",
      "localhost.localdomain",
      "metadata.google.internal",
    ].some((suffix) => host === suffix || host.endsWith(`.${suffix}`))
  );
}

export function localHttpBaseUrl(input: string): string | undefined {
  const value = input.trim();
  if (value.length > 512) return;
  const match =
    /^http:\/\/([a-z0-9.-]+):([1-9][0-9]{0,4})(?:\/[a-zA-Z0-9_~-][a-zA-Z0-9._~-]*)*\/?$/u.exec(
      value,
    );
  if (!match?.[1] || !localHost(match[1]) || Number(match[2]) > 65535) return;
  // Браузер может переосмыслить нестандартную запись IPv4.
  try {
    if (new URL(value).hostname !== match[1]) return;
  } catch {
    return;
  }
  return value.endsWith("/") ? value.slice(0, -1) : value;
}

export function localRegistrationUrl(input: string): string | undefined {
  return localHttpBaseUrl(input)?.replace(/\/models$/u, "");
}

export async function localHttpRegistration(
  input: string,
  protocol: string,
): Promise<ProviderRegistration> {
  const baseUrl = localRegistrationUrl(input);
  const api = providerRegistrationApis.find((value) => value === protocol);
  if (!baseUrl || !api) throw new Error("Invalid local provider route");
  const fingerprint = await registrationDigest([baseUrl, api]);
  return {
    schema: providerRegistrationSchema,
    provider_id: `local-${fingerprint.slice(0, 24)}`,
    base_url: baseUrl,
    api,
    route_kind: "DIRECT",
    ...(api === "CHAT_COMPLETIONS" ? { probe_mode: "MAX_TOKENS" } : {}),
    models: [],
  };
}

function registrationTokenCount(value: number | string): number | undefined {
  const count = typeof value === "number" ? value : Number(value.trim());
  return Number.isInteger(count) &&
    count >= 1 &&
    count <= maximumRegistrationTokens
    ? count
    : undefined;
}

export function registrationThinkingBudgetMaximum(
  outputTokens: number | string,
): number {
  return Math.min(
    maximumRegistrationThinkingBudget,
    Math.floor((registrationTokenCount(outputTokens) ?? 0) / 2),
  );
}

type ModelDiscoverySeed = Pick<
  ModelDiscoveryModel,
  | "providerId"
  | "modelId"
  | "contextKnown"
  | "contextTokens"
  | "outputKnown"
  | "outputTokens"
>;

export function registrationSeed(
  model?: ModelDiscoverySeed,
): ProviderRegistrationDraft {
  const providerId = model?.providerId ?? "";
  const modelId = model?.modelId ?? "";
  const context =
    model?.contextKnown && /^[1-9][0-9]*$/u.test(model.contextTokens)
      ? registrationTokenCount(model.contextTokens)
      : undefined;
  const output =
    model?.outputKnown && /^[1-9][0-9]*$/u.test(model.outputTokens)
      ? registrationTokenCount(model.outputTokens)
      : undefined;
  return {
    providerId: validRegistrationProviderId(providerId) ? providerId : "",
    baseUrl: "",
    api: model ? "" : "CHAT_COMPLETIONS",
    routeKind: "DIRECT",
    routeVersion: "",
    probeMode: "",
    models: [
      {
        id: modelIdPattern.test(modelId) ? modelId : "",
        contextTokens: context ?? "",
        outputTokens: context && output && output <= context ? output : "",
      },
    ],
  };
}

export function buildProviderRegistration(
  input: ProviderRegistrationDraft,
): RegistrationResult {
  const providerId = input.providerId.trim();
  if (!validRegistrationProviderId(providerId))
    return { issue: { field: "providerId" } };
  const baseUrl = input.baseUrl.trim();
  if (!validRegistrationBaseUrl(baseUrl))
    return { issue: { field: "baseUrl" } };
  const api = providerRegistrationApis.find((value) => value === input.api);
  if (!api) return { issue: { field: "api" } };
  const routeKind = providerRegistrationRouteKinds.find(
    (value) => value === input.routeKind,
  );
  if (!routeKind) return { issue: { field: "routeKind" } };
  const probeMode = input.probeMode;
  if (
    probeMode &&
    probeMode !== "DISABLED" &&
    (routeKind !== "DIRECT" ||
      api !== "CHAT_COMPLETIONS" ||
      !["MAX_TOKENS", "MAX_COMPLETION_TOKENS"].includes(probeMode))
  )
    return { issue: { field: "routeKind" } };
  const routeVersion = input.routeVersion.trim();
  if (
    routeKind !== "DIRECT" &&
    (routeVersion.length > 64 || !routeVersionPattern.test(routeVersion))
  )
    return { issue: { field: "routeVersion" } };
  if (!input.models.length || input.models.length > maximumRegistrationModels)
    return { issue: { field: "models" } };

  const ids = new Set<string>();
  const models: RegistrationModel[] = [];
  for (const [modelIndex, model] of input.models.entries()) {
    const id = model.id.trim();
    if (!modelIdPattern.test(id)) return { issue: { field: "id", modelIndex } };
    if (ids.has(id))
      return { issue: { field: "id", modelIndex, duplicate: true } };
    const contextTokens = registrationTokenCount(model.contextTokens);
    if (!contextTokens)
      return { issue: { field: "contextTokens", modelIndex } };
    const outputTokens = registrationTokenCount(model.outputTokens);
    if (!outputTokens || outputTokens > contextTokens)
      return { issue: { field: "outputTokens", modelIndex } };
    const registrationModel: RegistrationModel = {
      id,
      context_window_tokens: contextTokens,
      maximum_output_tokens: outputTokens,
    };
    if (model.imageInput === true) registrationModel.image_input = true;
    const selectedEfforts = model.reasoningEfforts ?? [];
    const selectedDefault = model.defaultReasoningEffort ?? "";
    if (selectedEfforts.length || selectedDefault) {
      // Правило протокола и устойчивый порядок проверяются независимо от формы.
      const supported = registrationEffortsForApi(api);
      const allowed = supported.filter((effort) =>
        selectedEfforts.includes(effort),
      );
      if (!supported.length || allowed.length !== selectedEfforts.length)
        return { issue: { field: "reasoningEfforts", modelIndex } };
      const defaultEffort = allowed.find(
        (effort) => effort === selectedDefault,
      );
      if (!defaultEffort)
        return { issue: { field: "defaultReasoningEffort", modelIndex } };
      registrationModel.reasoning_effort = {
        allowed_efforts: allowed,
        default_effort: defaultEffort,
      };
    }

    const requestedBudget = model.thinkingBudgetTokens;
    if (requestedBudget !== undefined && requestedBudget !== "") {
      const budget = registrationTokenCount(requestedBudget);
      if (
        api !== "MESSAGES" ||
        !budget ||
        budget < minimumRegistrationThinkingBudget ||
        budget > registrationThinkingBudgetMaximum(outputTokens)
      )
        return { issue: { field: "thinkingBudgetTokens", modelIndex } };
      registrationModel.thinking_budget_tokens = budget;
    }

    ids.add(id);
    models.push(registrationModel);
  }

  return {
    registration: {
      schema: providerRegistrationSchema,
      provider_id: providerId,
      base_url: baseUrl,
      api,
      route_kind: routeKind,
      ...(routeKind !== "DIRECT" ? { route_version: routeVersion } : {}),
      ...(probeMode ? { probe_mode: probeMode } : {}),
      models,
    },
  };
}

export function providerRegistrationFile(registration: ProviderRegistration): {
  body: Blob;
  name: string;
} {
  return {
    body: new Blob([JSON.stringify(registration, null, 2), "\n"], {
      type: "application/json",
    }),
    name: `${registration.provider_id}-registration.json`,
  };
}

export interface ProviderRegistrationReference {
  providerId: string;
  sha256: string;
}

export function decodeProviderRegistrationReference(
  value: unknown,
): ProviderRegistrationReference | null {
  if (
    !isRecord(value) ||
    !hasExactKeys(value, ["providerId", "sha256"]) ||
    typeof value.providerId !== "string" ||
    !validRegistrationProviderId(value.providerId) ||
    typeof value.sha256 !== "string" ||
    !registrationDigestPattern.test(value.sha256)
  )
    return null;
  return { providerId: value.providerId, sha256: value.sha256 };
}

async function registrationDigest(
  value: ProviderRegistration | string[],
): Promise<string> {
  const digest = new Uint8Array(
    await crypto.subtle.digest(
      "SHA-256",
      new TextEncoder().encode(JSON.stringify(value)),
    ),
  );
  return Array.from(digest, (byte) => byte.toString(16).padStart(2, "0")).join(
    "",
  );
}

export async function providerRegistrationReference(
  registration: ProviderRegistration,
): Promise<ProviderRegistrationReference> {
  return {
    providerId: registration.provider_id,
    sha256: await registrationDigest(registration),
  };
}

export function providerRegistrationDefinitionKey(
  reference: ProviderRegistrationReference,
): string {
  return `opencode-${reference.providerId}`;
}

export type ProviderRegistrationPublication =
  | { state: "PUBLISHED"; definition: ProviderDefinition }
  | {
      state:
        | "ABSENT"
        | "INACTIVE"
        | "NO_DIGEST"
        | "MISMATCH"
        | "READ_FAILED"
        | "CHANGED";
    };

export function providerRegistrationPublication(
  reference: ProviderRegistrationReference,
  definition: ProviderDefinition | undefined,
): ProviderRegistrationPublication {
  if (
    !definition ||
    definition.key !== providerRegistrationDefinitionKey(reference)
  )
    return { state: "ABSENT" };
  if (!definition.available) return { state: "INACTIVE" };
  const sha256 = definition.registrationSha256;
  if (!sha256 || !registrationDigestPattern.test(sha256))
    return { state: "NO_DIGEST" };
  if (sha256 !== reference.sha256) return { state: "MISMATCH" };
  return { state: "PUBLISHED", definition };
}
