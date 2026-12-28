import { describe, expect, it, vi } from "vitest";

import {
  canConfigureCredential,
  executeConnectionSetup,
  prepareConnectionConfiguration,
} from "@/features/integrations/connection-setup";
import type {
  IntegrationConnection,
  IntegrationDefinition,
} from "@/shared/api/generated/openapi/types.gen";

function definition(credentialSecretKey?: string): IntegrationDefinition {
  return {
    key: "github",
    name: "GitHub",
    description: "Репозитории и задачи",
    category: "DEVELOPMENT",
    builtIn: true,
    version: 1,
    nextActions: [],
    connectionCount: 0,
    healthyConnectionCount: 0,
    available: true,
    capabilities: [],
    configurationFields: [],
    schemaVersion: "v1",
    definitionVersion: "1.0.0",
    origin: "SHIPPED",
    digest: "sha256:definition",
    adapter: "GITHUB",
    adapterOwner: "integration-gateway",
    executionRoute: "MANAGED_MCP",
    adapterReadiness: "READY",
    ...(credentialSecretKey ? { credentialSecretKey } : {}),
  };
}

function connection(
  version: number,
  credentialsConfigured = false,
): IntegrationConnection {
  return {
    ref: "connection_github",
    credentialDelivery: { kind: "TOKEN" },
    version,
    definitionKey: "github",
    name: "Основная организация",
    state: credentialsConfigured ? "CONNECTED" : "NOT_CONNECTED",
    credentialPolicy: "PROJECT_SHARED",
    credentialsConfigured,
    credentialsHint: credentialsConfigured ? "••••••••" : "Не настроены",
    capabilities: [],
    grants: [],
    nextActions: (credentialsConfigured
      ? ["TEST"]
      : ["CONFIGURE_CREDENTIAL"]) as IntegrationConnection["nextActions"],
    definitionVersion: "1.0.0",
    definitionDigest: "sha256:definition",
    publicConfiguration: {},
  };
}

describe("двухфазная настройка подключения", () => {
  it("принимает TOKEN опубликованной привязки OpenAPI после проверки версии и действия", () => {
    const template = { ...definition(), key: "openapi-mcp" };
    const bound: IntegrationConnection = {
      ...connection(3),
      definitionKey: template.key,
      definitionDigest: "sha256:published",
      capabilities: [
        {
          key: "op.read",
          name: "Страница",
          description: "Чтение",
          risk: "READ",
          approvalRequired: false,
          operation: "openapi.op.read",
          approvalPolicy: "NONE",
          allowedApprovalPolicies: ["NONE"],
          resourceKind: "HTTPS_RESOURCE",
          inputFields: [],
        },
      ],
    };
    expect(canConfigureCredential(template, bound)).toBe(true);
    expect(
      canConfigureCredential(template, {
        ...bound,
        definitionDigest: template.digest,
      }),
    ).toBe(false);
    expect(
      canConfigureCredential(template, {
        ...bound,
        credentialDelivery: { kind: "NONE" },
      }),
    ).toBe(false);
    expect(
      canConfigureCredential(template, { ...bound, nextActions: [] }),
    ).toBe(false);
  });
  it("разрешает смену настроенного ключа только по действию сервера", () => {
    const current = connection(3, true);
    const token = definition("github-token");
    expect(canConfigureCredential(token, current)).toBe(false);
    expect(
      canConfigureCredential(token, {
        ...current,
        nextActions: ["CONFIGURE_CREDENTIAL"],
      }),
    ).toBe(true);
    expect(
      canConfigureCredential(token, {
        ...current,
        credentialPolicy: "INITIATOR_REQUIRED",
        nextActions: ["CONFIGURE_CREDENTIAL"],
      }),
    ).toBe(false);
  });

  it("не выбирает TOKEN endpoint при missing либо broker metadata", () => {
    const missing = connection(3);
    delete missing.credentialDelivery;
    expect(canConfigureCredential(definition("token"), missing)).toBe(false);
    const broker = connection(3);
    broker.credentialDelivery = {
      kind: "BROKER_IDENTITY",
      brokerPurpose: "SSH_TARGET",
    };
    expect(canConfigureCredential(definition("token"), broker)).toBe(false);
  });

  it("не открывает generic TOKEN dialog для mailbox NONE даже с устаревшими hints", () => {
    const email = { ...connection(3), definitionKey: "email" };
    expect(
      canConfigureCredential(
        { ...definition(), key: "email", adapter: "EMAIL_HTTPS" },
        email,
      ),
    ).toBe(false);
    expect(
      canConfigureCredential(
        { ...definition("token"), key: "email", adapter: "EMAIL_HTTPS" },
        email,
      ),
    ).toBe(false);
    expect(canConfigureCredential(definition("token"), email)).toBe(false);
  });
  it("не предлагает общий ключ для персональной политики при устаревшем action hint", () => {
    const personal = connection(3);
    personal.credentialPolicy = "INITIATOR_REQUIRED";
    expect(canConfigureCredential(definition("token"), personal)).toBe(false);
    const shared = connection(3);
    expect(canConfigureCredential(definition("token"), shared)).toBe(true);
  });
  it("типизированно сериализует публичную конфигурацию и валидирует URL", () => {
    const fields: IntegrationDefinition["configurationFields"] = [
      {
        key: "base_url",
        label: "Адрес API",
        help: "HTTPS endpoint",
        valueType: "URL",
        required: true,
      },
      {
        key: "labels",
        label: "Метки",
        help: "Список меток",
        valueType: "STRING_LIST",
        required: false,
      },
    ];

    expect(
      prepareConnectionConfiguration(fields, {
        base_url: "not a url",
        labels: "release, urgent, release",
      }),
    ).toEqual({
      value: { labels: ["release", "urgent"] },
      problems: { base_url: "INVALID_HTTPS_URL" },
    });
    expect(prepareConnectionConfiguration(fields, {})).toEqual({
      value: {},
      problems: { base_url: "REQUIRED" },
    });
    expect(
      prepareConnectionConfiguration(fields, {
        base_url: "https://example.invalid",
        labels: "",
      }),
    ).toEqual({
      value: { base_url: "https://example.invalid" },
      problems: {},
    });
  });

  it("проверяет закреплённый HTTPS-путь до создания подключения", () => {
    const fields: IntegrationDefinition["configurationFields"] = [
      {
        key: "resource_path",
        label: "Путь JSON-ресурса",
        help: "Путь без query",
        valueType: "TEXT",
        format: "HTTPS_PATH",
        required: true,
        maximumLength: 512,
      },
    ];
    expect(
      prepareConnectionConfiguration(fields, { resource_path: "/v1/status" }),
    ).toEqual({ value: { resource_path: "/v1/status" }, problems: {} });
    for (const path of [
      "//other",
      "/v1/../status",
      "/v1/%2e",
      "/v1/status?token=x",
    ]) {
      expect(
        prepareConnectionConfiguration(fields, { resource_path: path }),
      ).toEqual({
        value: {},
        problems: { resource_path: "INVALID_RESOURCE_PATH" },
      });
    }
  });

  it("создаёт metadata один раз и повторяет только credential с тем же ключом", async () => {
    const rawCredential = "test-only-secret-value";
    const created = connection(4);
    const configured = connection(5, true);
    const create = vi.fn().mockResolvedValue(created);
    const configure = vi
      .fn()
      .mockRejectedValueOnce(new Error("temporary failure"))
      .mockResolvedValueOnce(configured);
    const dependencies = {
      create,
      configure,
      createIdempotencyKey: vi.fn(() => "credential-request-key"),
    };
    const input = {
      connection: {
        definitionKey: "github",
        name: "Основная организация",
      },
      credentialValue: rawCredential,
      requiresCredential: true,
    };

    const failed = await executeConnectionSetup(input, dependencies);
    expect(failed.status).toBe("CREDENTIAL_FAILED");
    if (failed.status !== "CREDENTIAL_FAILED") return;

    const completed = await executeConnectionSetup(
      { ...input, pending: failed.pending },
      dependencies,
    );

    expect(completed).toEqual({ status: "COMPLETE", connection: configured });
    expect(create).toHaveBeenCalledOnce();
    expect(configure).toHaveBeenCalledTimes(2);
    expect(configure).toHaveBeenNthCalledWith(
      1,
      { connectionRef: created.ref, version: created.version },
      rawCredential,
      "credential-request-key",
    );
    expect(configure).toHaveBeenNthCalledWith(
      2,
      { connectionRef: created.ref, version: created.version },
      rawCredential,
      "credential-request-key",
    );
    expect(JSON.stringify(failed)).not.toContain(rawCredential);
    expect(JSON.stringify(completed)).not.toContain(rawCredential);
  });

  it("не запускает credential-шаг для подключения без секрета", async () => {
    const created = connection(1, true);
    const create = vi.fn().mockResolvedValue(created);
    const configure = vi.fn();

    const result = await executeConnectionSetup(
      {
        connection: { definitionKey: "synthetic", name: "Тестовый сервис" },
        credentialValue: "",
        requiresCredential: false,
      },
      {
        create,
        configure,
        createIdempotencyKey: () => "unused",
      },
    );

    expect(result).toEqual({ status: "COMPLETE", connection: created });
    expect(configure).not.toHaveBeenCalled();
  });

  it("разрешает донастройку только по server-owned action", () => {
    const pending = connection(2);

    expect(canConfigureCredential(definition("github-token"), pending)).toBe(
      true,
    );
    // OpenAPI-пакет может требовать ключ, хотя поставленный шаблон его не требует.
    expect(canConfigureCredential(definition(), pending)).toBe(false);
    expect(
      canConfigureCredential(definition("github-token"), {
        ...pending,
        nextActions: [],
      }),
    ).toBe(false);
    expect(
      canConfigureCredential(definition("github-token"), connection(3, true)),
    ).toBe(false);
  });
});
