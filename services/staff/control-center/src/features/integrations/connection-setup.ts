import { isSSHBrokerDefinition } from "./ssh-identity-setup-context";
import type {
  IntegrationConnection,
  IntegrationConnectionInput,
  IntegrationConfigurationField,
  IntegrationDefinition,
} from "@/shared/api/generated/openapi/types.gen";
import { readCredentialDelivery } from "./credential-delivery";
import { integrationInteger, readIntegerBounds } from "./integer-bounds";

export interface PendingCredentialSetup {
  connectionRef: string;
  version: number;
  idempotencyKey: string;
}

export type ConnectionSetupOutcome =
  | {
      status: "COMPLETE";
      connection: IntegrationConnection;
    }
  | {
      status: "CREDENTIAL_FAILED";
      pending: PendingCredentialSetup;
      error: unknown;
    };

interface ConnectionSetupDependencies {
  create: (input: IntegrationConnectionInput) => Promise<IntegrationConnection>;
  configure: (
    target: Pick<PendingCredentialSetup, "connectionRef" | "version">,
    credentialValue: string,
    idempotencyKey: string,
  ) => Promise<IntegrationConnection>;
  createIdempotencyKey: () => string;
}

export type ConnectionConfigurationProblem =
  | "REQUIRED"
  | "INVALID_HTTPS_URL"
  | "INVALID_RESOURCE_PATH"
  | "INVALID_VALUE";

export interface PreparedConnectionConfiguration {
  value: Record<string, unknown>;
  problems: Partial<Record<string, ConnectionConfigurationProblem>>;
}

function fieldValue(
  field: IntegrationConfigurationField,
  rawValue: string,
): string | string[] {
  const normalized = rawValue.trim();
  if (field.valueType !== "STRING_LIST") return normalized;
  return normalized
    .split(",")
    .map((item) => item.trim())
    .filter((item, index, values) => item && values.indexOf(item) === index);
}

function validHttpsUrl(value: string, originOnly: boolean): boolean {
  try {
    const parsed = new URL(value);
    return (
      parsed.protocol === "https:" &&
      !parsed.username &&
      !parsed.password &&
      (!originOnly ||
        ((!parsed.pathname || parsed.pathname === "/") &&
          !parsed.search &&
          !parsed.hash))
    );
  } catch {
    return false;
  }
}

function validHttpsResourcePath(value: string): boolean {
  return (
    /^\/[A-Za-z0-9/._~-]*$/.test(value) &&
    !value.startsWith("//") &&
    !value.includes("//") &&
    !value.split("/").some((segment) => segment === "." || segment === "..")
  );
}

export function prepareConnectionConfiguration(
  fields: readonly IntegrationConfigurationField[],
  values: Readonly<Record<string, string>>,
): PreparedConnectionConfiguration {
  const value: Record<string, unknown> = {};
  const problems: PreparedConnectionConfiguration["problems"] = {};

  for (const field of fields) {
    const bounds = readIntegerBounds(field);
    if (field.valueType === "INTEGER" && !bounds.valid) {
      problems[field.key] = "INVALID_VALUE";
      continue;
    }
    const prepared = fieldValue(field, values[field.key] ?? "");
    const empty = Array.isArray(prepared)
      ? prepared.length === 0
      : prepared.length === 0;
    if (empty) {
      if (field.required) problems[field.key] = "REQUIRED";
      continue;
    }
    if (field.valueType === "INTEGER") {
      const number =
        typeof prepared === "string"
          ? integrationInteger(prepared, bounds)
          : undefined;
      if (number === undefined) problems[field.key] = "INVALID_VALUE";
      else value[field.key] = number;
      continue;
    }
    if (field.valueType === "BOOLEAN") {
      if (prepared !== "true" && prepared !== "false")
        problems[field.key] = "INVALID_VALUE";
      else value[field.key] = prepared === "true";
      continue;
    }
    const strings = Array.isArray(prepared) ? prepared : [prepared];
    if (
      strings.some(
        (item) =>
          (field.maximumLength !== undefined &&
            item.length > field.maximumLength) ||
          (field.allowedValues?.length && !field.allowedValues.includes(item)),
      )
    ) {
      problems[field.key] = "INVALID_VALUE";
      continue;
    }
    if (
      field.valueType === "URL" &&
      typeof prepared === "string" &&
      !validHttpsUrl(prepared, field.format === "HTTPS_ORIGIN")
    ) {
      problems[field.key] = "INVALID_HTTPS_URL";
      continue;
    }
    if (
      field.format === "HTTPS_PATH" &&
      (typeof prepared !== "string" || !validHttpsResourcePath(prepared))
    ) {
      problems[field.key] = "INVALID_RESOURCE_PATH";
      continue;
    }
    value[field.key] = prepared;
  }

  return { value, problems };
}

export function definitionRequiresCredential(
  definition: IntegrationDefinition | undefined,
): boolean {
  return Boolean(definition?.credentialSecretKey?.trim());
}

export function canConfigureCredential(
  definition: IntegrationDefinition | undefined,
  connection: IntegrationConnection,
): boolean {
  const nextActions = connection.nextActions as readonly string[];
  // Шаблон OpenAPI не имеет собственного токена. После привязки тип
  // реквизита и доступность настройки задаёт опубликованная редакция.
  const boundOpenApi =
    definition?.key === "openapi-mcp" &&
    connection.definitionKey === definition.key &&
    !!connection.definitionDigest &&
    connection.definitionDigest !== definition.digest &&
    connection.capabilities.length > 0;
  return (
    !isSSHBrokerDefinition(connection.definitionKey) &&
    readCredentialDelivery(connection.credentialDelivery)?.kind === "TOKEN" &&
    connection.definitionKey !== "email" &&
    definition?.key !== "email" &&
    (boundOpenApi || definitionRequiresCredential(definition)) &&
    connection.credentialPolicy === "PROJECT_SHARED" &&
    definition?.available === true &&
    !connection.credentialsConfigured &&
    nextActions.includes("CONFIGURE_CREDENTIAL")
  );
}

export async function executeConnectionSetup(
  input: {
    connection: IntegrationConnectionInput;
    credentialValue: string;
    requiresCredential: boolean;
    pending?: PendingCredentialSetup;
  },
  dependencies: ConnectionSetupDependencies,
): Promise<ConnectionSetupOutcome> {
  let pending = input.pending;
  if (!pending) {
    const connection = await dependencies.create(input.connection);
    if (!input.requiresCredential) return { status: "COMPLETE", connection };
    pending = {
      connectionRef: connection.ref,
      version: connection.version,
      idempotencyKey: dependencies.createIdempotencyKey(),
    };
  }

  try {
    const connection = await dependencies.configure(
      {
        connectionRef: pending.connectionRef,
        version: pending.version,
      },
      input.credentialValue,
      pending.idempotencyKey,
    );
    return { status: "COMPLETE", connection };
  } catch (error) {
    return { status: "CREDENTIAL_FAILED", pending, error };
  }
}
