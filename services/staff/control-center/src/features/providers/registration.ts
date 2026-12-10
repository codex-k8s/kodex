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

type RegistrationApi = (typeof providerRegistrationApis)[number];
type RegistrationRouteKind = (typeof providerRegistrationRouteKinds)[number];

export interface ProviderRegistrationModelDraft {
  id: string;
  contextTokens: number | string;
  outputTokens: number | string;
}

export interface ProviderRegistrationDraft {
  providerId: string;
  baseUrl: string;
  api: string;
  routeKind: string;
  routeVersion: string;
  models: readonly ProviderRegistrationModelDraft[];
}

interface RegistrationModel {
  id: string;
  context_window_tokens: number;
  maximum_output_tokens: number;
}

// Формат оператора из contracts/model-provider/v1/registration.schema.json.
export interface ProviderRegistration {
  schema: typeof providerRegistrationSchema;
  provider_id: string;
  base_url: string;
  api: RegistrationApi;
  route_kind: RegistrationRouteKind;
  route_version?: string;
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
      field: "id" | "contextTokens" | "outputTokens";
      modelIndex: number;
      duplicate?: boolean;
    };

type RegistrationResult =
  | { registration: ProviderRegistration; issue?: never }
  | { registration?: never; issue: RegistrationIssue };

const dnsLabelPattern = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/u;
const routeVersionPattern =
  /^[0-9]+\.[0-9]+\.[0-9]+(?:[._+-][A-Za-z0-9._+-]+)?$/u;
const modelIdPattern = /^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/u;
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

function registrationTokenCount(value: number | string): number | undefined {
  const count = typeof value === "number" ? value : Number(value.trim());
  return Number.isInteger(count) &&
    count >= 1 &&
    count <= maximumRegistrationTokens
    ? count
    : undefined;
}

export function buildProviderRegistration(
  input: ProviderRegistrationDraft,
): RegistrationResult {
  const providerId = input.providerId.trim();
  if (providerId.length > 63 || !dnsLabelPattern.test(providerId))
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
    ids.add(id);
    models.push({
      id,
      context_window_tokens: contextTokens,
      maximum_output_tokens: outputTokens,
    });
  }

  return {
    registration: {
      schema: providerRegistrationSchema,
      provider_id: providerId,
      base_url: baseUrl,
      api,
      route_kind: routeKind,
      ...(routeKind !== "DIRECT" ? { route_version: routeVersion } : {}),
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
