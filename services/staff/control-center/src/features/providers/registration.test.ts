import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import type { ProviderDefinition } from "@/shared/api/generated/openapi/types.gen";
import {
  buildProviderRegistration,
  localHttpRegistration,
  localRegistrationUrl,
  decodeProviderRegistrationReference,
  providerRegistrationPublication,
  providerRegistrationReference,
  maximumRegistrationModels,
  maximumRegistrationThinkingBudget,
  maximumRegistrationTokens,
  minimumRegistrationThinkingBudget,
  providerRegistrationApis,
  providerRegistrationFile,
  providerRegistrationRouteKinds,
  providerRegistrationSchema,
  registrationEffortsForApi,
  registrationSeed,
  type ProviderRegistrationDraft,
} from "./registration";

const model = {
  id: "research/model:7b",
  contextTokens: 32_768,
  outputTokens: 8_192,
};
const draft: ProviderRegistrationDraft = {
  providerId: "test-provider",
  baseUrl: "https://api.example.com/v1",
  api: "CHAT_COMPLETIONS",
  routeKind: "DIRECT",
  routeVersion: "",
  models: [model],
};

describe("заявка на модельный маршрут", () => {
  it("передаёт поддержку изображений только по явной настройке предложения", () => {
    expect(
      buildProviderRegistration(draft).registration?.models[0],
    ).not.toHaveProperty("image_input");
    expect(
      buildProviderRegistration({
        ...draft,
        models: [{ ...model, imageInput: true }],
      }).registration?.models[0]?.image_input,
    ).toBe(true);
  });
  it("совпадает с установочной схемой по полям и границам", () => {
    const schema = JSON.parse(
      readFileSync(
        new URL(
          "../../../../../../contracts/model-provider/v1/registration.schema.json",
          import.meta.url,
        ),
        "utf8",
      ),
    ) as unknown;
    expect(schema).toMatchObject({
      additionalProperties: false,
      required: [
        "schema",
        "provider_id",
        "base_url",
        "api",
        "route_kind",
        "models",
      ],
      properties: {
        schema: { const: providerRegistrationSchema },
        api: { enum: providerRegistrationApis },
        route_kind: { enum: providerRegistrationRouteKinds },
        models: {
          minItems: 0,
          maxItems: maximumRegistrationModels,
          items: {
            additionalProperties: false,
            required: ["id", "context_window_tokens", "maximum_output_tokens"],
            properties: {
              context_window_tokens: {
                minimum: 1,
                maximum: maximumRegistrationTokens,
              },
              maximum_output_tokens: {
                minimum: 1,
                maximum: maximumRegistrationTokens,
              },
              reasoning_effort: {
                additionalProperties: false,
                required: ["allowed_efforts", "default_effort"],
                properties: {
                  allowed_efforts: {
                    minItems: 1,
                    maxItems: registrationEffortsForApi("RESPONSES").length,
                    uniqueItems: true,
                    items: { $ref: "#/$defs/responses_effort" },
                  },
                  default_effort: { $ref: "#/$defs/responses_effort" },
                },
              },
              thinking_budget_tokens: {
                type: "integer",
                minimum: minimumRegistrationThinkingBudget,
                maximum: maximumRegistrationThinkingBudget,
              },
            },
          },
        },
      },
      then: { required: ["route_version"] },
      allOf: expect.arrayContaining([
        expect.objectContaining({
          if: { properties: { base_url: { pattern: "^http://" } } },
          then: {
            required: ["route_kind", "api"],
            properties: {
              route_kind: { const: "DIRECT" },
              models: { maxItems: 0 },
            },
          },
          else: { properties: { models: { minItems: 1 } } },
        }),
      ]) as unknown,
      $defs: {
        chat_effort: { enum: registrationEffortsForApi("CHAT_COMPLETIONS") },
        responses_effort: { enum: registrationEffortsForApi("RESPONSES") },
      },
    });
  });

  it("выдаёт ограниченный JSON-файл с точным адресом, версией и несколькими моделями", async () => {
    const { registration } = buildProviderRegistration({
      ...draft,
      baseUrl: " https://api.example.com:443/custom/v1 ",
      api: "RESPONSES",
      routeKind: "LITELLM",
      routeVersion: "1.12.3-rc5",
      models: [
        { ...model, outputTokens: "8192" },
        {
          id: "large/tool-model",
          contextTokens: maximumRegistrationTokens,
          outputTokens: 1,
        },
      ],
    });
    if (!registration) throw new Error("Missing test registration");
    const { body, name } = providerRegistrationFile(registration);
    expect(name).toBe("test-provider-registration.json");
    await expect(providerRegistrationReference(registration)).resolves.toEqual({
      providerId: "test-provider",
      sha256:
        "15d34bd6edd07a82fc81cc5ce9ad006cbe23bbb7b05b83d1808e5245e3ee9899",
    });

    expect(body.type).toBe("application/json");
    expect(JSON.parse(await body.text()) as unknown).toEqual({
      schema: "kodex.model-provider-registration/v1",
      provider_id: "test-provider",
      base_url: "https://api.example.com:443/custom/v1",
      api: "RESPONSES",
      route_kind: "LITELLM",
      route_version: "1.12.3-rc5",
      models: [
        {
          id: "research/model:7b",
          context_window_tokens: 32_768,
          maximum_output_tokens: 8_192,
        },
        {
          id: "large/tool-model",
          context_window_tokens: 2_000_000,
          maximum_output_tokens: 1,
        },
      ],
    });
  });

  it("учитывает приём изображений в отпечатке публикации", async () => {
    const { registration } = buildProviderRegistration({
      ...draft,
      models: [{ ...model, imageInput: true }],
    });
    if (!registration) throw new Error("Missing test registration");
    await expect(providerRegistrationReference(registration)).resolves.toEqual({
      providerId: "test-provider",
      sha256:
        "439a26e71fcdf79e50f881383f99210faa3b6081617c359d070bfe2f2c8252cd",
    });
  });

  it("восстанавливает из вкладки только точный ID и hex SHA-256", () => {
    const reference = { providerId: "test-provider", sha256: "a1".repeat(32) };
    expect(decodeProviderRegistrationReference(reference)).toEqual(reference);
    for (const fail of [
      null,
      { ...reference, providerId: "other.example.com" },
      { ...reference, sha256: "A1".repeat(32) },
      { ...reference, sha256: "a" },
      { ...reference, endpoint: "https://models.example.com" },
    ])
      expect(decodeProviderRegistrationReference(fail)).toBeNull();
  });

  it("различает отсутствие, недоступность, пустой, чужой и совпавший отпечаток", () => {
    const reference = { providerId: "test-provider", sha256: "a1".repeat(32) };
    const installed: ProviderDefinition = {
      key: "opencode-test-provider",
      name: "Synthetic provider",
      description: "",
      authorizationMethods: ["API_KEY"],
      modelIds: ["test/model"],
      defaultModelId: "test/model",
      available: true,
      ready: false,
      readinessBlockers: [],
    };
    expect(providerRegistrationPublication(reference, undefined)).toEqual({
      state: "ABSENT",
    });
    expect(
      providerRegistrationPublication(reference, {
        ...installed,
        key: "opencode-other",
        registrationSha256: reference.sha256,
      }),
    ).toEqual({ state: "ABSENT" });
    expect(
      providerRegistrationPublication(reference, {
        ...installed,
        available: false,
        registrationSha256: reference.sha256,
      }),
    ).toEqual({ state: "INACTIVE" });
    expect(providerRegistrationPublication(reference, installed)).toEqual({
      state: "NO_DIGEST",
    });
    expect(
      providerRegistrationPublication(reference, {
        ...installed,
        registrationSha256: "",
      }),
    ).toEqual({ state: "NO_DIGEST" });
    expect(
      providerRegistrationPublication(reference, {
        ...installed,
        registrationSha256: "a".repeat(64),
      }),
    ).toEqual({ state: "MISMATCH" });
    const exact = { ...installed, registrationSha256: reference.sha256 };
    expect(providerRegistrationPublication(reference, exact)).toEqual({
      state: "PUBLISHED",
      definition: exact,
    });
  });

  it("экспортирует поддержанные степени каждого ID с выбранным default без вывода квалификации", () => {
    const { registration } = buildProviderRegistration({
      ...draft,
      api: "RESPONSES",
      models: [
        {
          ...model,
          reasoningEfforts: ["max", "none", "low"],
          defaultReasoningEffort: "max",
        },
        {
          ...model,
          id: "research/another",
          reasoningEfforts: ["xhigh", "minimal"],
          defaultReasoningEffort: "minimal",
        },
        { ...model, id: "research/no-effort" },
      ],
    });
    expect(registration?.models).toEqual([
      {
        id: model.id,
        context_window_tokens: 32_768,
        maximum_output_tokens: 8_192,
        reasoning_effort: {
          allowed_efforts: ["none", "low", "max"],
          default_effort: "max",
        },
      },
      {
        id: "research/another",
        context_window_tokens: 32_768,
        maximum_output_tokens: 8_192,
        reasoning_effort: {
          allowed_efforts: ["minimal", "xhigh"],
          default_effort: "minimal",
        },
      },
      {
        id: "research/no-effort",
        context_window_tokens: 32_768,
        maximum_output_tokens: 8_192,
      },
    ]);
  });

  it.each([
    ["CHAT_COMPLETIONS", ["low", "high"], "high"],
    ["RESPONSES", ["minimal", "medium", "xhigh"], "medium"],
  ])(
    "поддерживает точный набор степеней для %s",
    (api, reasoningEfforts, defaultReasoningEffort) => {
      const { registration } = buildProviderRegistration({
        ...draft,
        api,
        models: [{ ...model, reasoningEfforts, defaultReasoningEffort }],
      });
      expect(registration?.models[0]?.reasoning_effort).toEqual({
        allowed_efforts: reasoningEfforts,
        default_effort: defaultReasoningEffort,
      });
    },
  );

  it.each([
    ["CHAT_COMPLETIONS", ["xhigh"], "xhigh", "reasoningEfforts"],
    ["CHAT_COMPLETIONS", ["medium", "medium"], "medium", "reasoningEfforts"],
    ["RESPONSES", ["unknown"], "unknown", "reasoningEfforts"],
    ["MESSAGES", ["low"], "low", "reasoningEfforts"],
    ["RESPONSES", ["low"], "medium", "defaultReasoningEffort"],
    ["RESPONSES", ["low"], "", "defaultReasoningEffort"],
    ["RESPONSES", [], "low", "defaultReasoningEffort"],
  ] as const)(
    "отклоняет несовместимую или неполную политику %s %j / %s",
    (api, reasoningEfforts, defaultReasoningEffort, field) => {
      expect(
        buildProviderRegistration({
          ...draft,
          api,
          models: [{ ...model, reasoningEfforts, defaultReasoningEffort }],
        }),
      ).toEqual({ issue: { field, modelIndex: 0 } });
    },
  );

  it.each([
    [2_048, 1_024],
    [2_049, 1_024],
    [32_000, 16_000],
  ])(
    "экспортирует Messages budget %s / %s как число",
    (outputTokens, thinkingBudgetTokens) => {
      const { registration } = buildProviderRegistration({
        ...draft,
        api: "MESSAGES",
        models: [
          {
            ...model,
            outputTokens,
            thinkingBudgetTokens: String(thinkingBudgetTokens),
          },
        ],
      });
      expect(registration?.models[0]).toEqual({
        id: model.id,
        context_window_tokens: 32_768,
        maximum_output_tokens: outputTokens,
        thinking_budget_tokens: thinkingBudgetTokens,
      });
    },
  );

  it.each([
    ["CHAT_COMPLETIONS", 32_000, 1_024],
    ["RESPONSES", 32_000, 1_024],
    ["MESSAGES", 32_000, 1_023],
    ["MESSAGES", 32_001, 16_001],
    ["MESSAGES", 2_047, 1_024],
    ["MESSAGES", 6_000, 3_001],
    ["MESSAGES", 6_000, 2_048.5],
  ])(
    "отклоняет неверный Messages budget %s / %s / %s",
    (api, outputTokens, thinkingBudgetTokens) => {
      expect(
        buildProviderRegistration({
          ...draft,
          api,
          models: [{ ...model, outputTokens, thinkingBudgetTokens }],
        }),
      ).toEqual({ issue: { field: "thinkingBudgetTokens", modelIndex: 0 } });
    },
  );

  it("берёт только допустимые справочные ID и известные пределы", () => {
    const source = {
      providerId: "catalog-provider",
      modelId: "vendor/catalog-model",
      contextKnown: true,
      contextTokens: "32768",
      outputKnown: true,
      outputTokens: "16384",
      reasoningEfforts: ["high"],
      details: { recommendedApi: "MESSAGES" },
    };
    expect(registrationSeed(source)).toEqual({
      providerId: "catalog-provider",
      baseUrl: "",
      api: "",
      routeKind: "DIRECT",
      routeVersion: "",
      probeMode: "",
      models: [
        {
          id: "vendor/catalog-model",
          contextTokens: 32_768,
          outputTokens: 16_384,
        },
      ],
    });
    expect(
      registrationSeed({
        ...source,
        providerId: "bad id",
        modelId: "invalid?model",
        contextKnown: false,
        outputTokens: "2000001",
      }),
    ).toMatchObject({
      providerId: "",
      baseUrl: "",
      api: "",
      models: [{ id: "", contextTokens: "", outputTokens: "" }],
    });
    expect(
      registrationSeed({ ...source, outputTokens: "32769" }).models[0]
        ?.outputTokens,
    ).toBe("");
    expect(
      registrationSeed({ ...source, contextTokens: "2000001" }).models[0]
        ?.contextTokens,
    ).toBe("");
    expect(
      registrationSeed({ ...source, outputKnown: false }).models[0]
        ?.outputTokens,
    ).toBe("");
  });

  it("собирает прямой маршрут без версии посредника и поддерживает верхнюю границу числа моделей", () => {
    const { registration } = buildProviderRegistration({
      ...draft,
      routeVersion: "1.2.3",
      api: "MESSAGES",
      models: Array.from({ length: maximumRegistrationModels }, (_, index) => ({
        ...model,
        id: `model-${String(index)}`,
      })),
    });
    expect(registration).toMatchObject({
      api: "MESSAGES",
      route_kind: "DIRECT",
    });
    expect(registration).not.toHaveProperty("route_version");
    expect(registration?.models).toHaveLength(128);
  });

  it.each([
    "http://api.example.com/v1",
    "https://name:password@api.example.com/v1",
    "https://api.example.com/v1?token=forbidden",
    "https://api.example.com/v1#forbidden",
    "https://api.example.com:444/v1",
    "https://api.example.com/v1/",
    "https://api.example.com/a/../v1",
    "https://api.example.com/v%31",
    "https://api.example.com//v1",
    "https://127.0.0.1/v1",
    "https://127.1/v1",
    "https://[::1]/v1",
    "https://api.home.arpa/v1",
    "https://api.example.invalid/v1",
    "https://api.example.internal/v1",
    "https://api.example.1com/v1",
    "https://EXAMPLE.com/v1",
    "https://api.example.com\\v1",
  ])(
    "не экспортирует неоднозначный или секретосодержащий адрес %s",
    (baseUrl) => {
      expect(buildProviderRegistration({ ...draft, baseUrl })).toEqual({
        issue: { field: "baseUrl" },
      });
    },
  );

  it.each([
    [
      "provider ID с пробелом",
      { providerId: "test provider" },
      { field: "providerId" },
    ],
    [
      "слишком длинный provider ID",
      { providerId: "a".repeat(64) },
      { field: "providerId" },
    ],
    ["неизвестный протокол", { api: "OPENAI" }, { field: "api" }],
    [
      "неизвестный тип маршрута",
      { routeKind: "MANUAL" },
      { field: "routeKind" },
    ],
    [
      "vLLM без точной версии",
      { routeKind: "VLLM" },
      { field: "routeVersion" },
    ],
    [
      "несемантическая версия LiteLLM",
      { routeKind: "LITELLM", routeVersion: "latest" },
      { field: "routeVersion" },
    ],
    ["нет моделей", { models: [] }, { field: "models" }],
    [
      "129 моделей",
      {
        models: Array.from(
          { length: maximumRegistrationModels + 1 },
          () => model,
        ),
      },
      { field: "models" },
    ],
    [
      "повтор ID",
      { models: [model, model] },
      { field: "id", modelIndex: 1, duplicate: true },
    ],
    [
      "дробный предел",
      { models: [{ ...model, contextTokens: 3.5 }] },
      { field: "contextTokens", modelIndex: 0 },
    ],
    [
      "превышение общего потолка",
      { models: [{ ...model, contextTokens: maximumRegistrationTokens + 1 }] },
      { field: "contextTokens", modelIndex: 0 },
    ],
    [
      "превышение размера контекста",
      { models: [{ ...model, outputTokens: model.contextTokens + 1 }] },
      { field: "outputTokens", modelIndex: 0 },
    ],
    [
      "пустой предел ответа",
      { models: [{ ...model, outputTokens: "" }] },
      { field: "outputTokens", modelIndex: 0 },
    ],
  ] as const)("не готовит файл при ошибке «%s»", (_scenario, input, issue) => {
    expect(buildProviderRegistration({ ...draft, ...input })).toEqual({
      issue,
    });
  });
});

it("согласует поле лимита с протоколом и сохраняет запрет прямых запросов", () => {
  const request = { ...draft, probeMode: "MAX_TOKENS" as const };
  expect(buildProviderRegistration(request).registration?.probe_mode).toBe(
    "MAX_TOKENS",
  );
  expect(
    buildProviderRegistration({ ...request, api: "RESPONSES" }).registration,
  ).toBeUndefined();
  expect(
    buildProviderRegistration({
      ...request,
      api: "RESPONSES",
      probeMode: "DISABLED",
    }).registration?.probe_mode,
  ).toBe("DISABLED");
  expect(buildProviderRegistration(draft).registration).not.toHaveProperty(
    "probe_mode",
  );
});

describe("Локальная регистрация по HTTP", () => {
  it.each(providerRegistrationApis)(
    "создаёт постоянный ID без ключа и не дублирует путь для %s",
    async (api) => {
      const base = "http://192.168.10.50:8080/api/v1";
      const registered = await localHttpRegistration(base, api);
      expect(registered.provider_id).toMatch(/^local-[a-f0-9]{24}$/u);
      expect(registered).toEqual({
        schema: providerRegistrationSchema,
        provider_id: registered.provider_id,
        route_kind: "DIRECT",
        base_url: base,
        api,
        ...(api === "CHAT_COMPLETIONS" ? { probe_mode: "MAX_TOKENS" } : {}),
        models: [],
      });
      for (const suffix of ["/", "/models", "/models/"])
        await expect(
          localHttpRegistration(base + suffix, api),
        ).resolves.toEqual(registered);
      expect(buildProviderRegistration({ ...draft, baseUrl: base })).toEqual({
        issue: { field: "baseUrl" },
      });
    },
  );

  it.each([
    "10.2.3.4:80",
    "172.16.0.1:1",
    "172.31.255.254:65535",
    "llama.office.lan:8090",
    "llama.internal:1234",
  ])("принимает адрес %s для последующей проверки платформой", (host) => {
    const url = "http://" + host + "/v1";
    expect(localRegistrationUrl(url)).toBe(url);
  });

  it.each([
    "8.8.8.8:8080",
    "172.32.0.1:8000",
    "172.15.0.1:8000",
    "100.64.1.1:8080",
    "127.0.0.1:80",
    "127.1:80",
    "[::1]:8080",
    "0x7f.0.0.1:8080",
    "192.168.01.2:8080",
    "192.168.1.300:8080",
    "169.254.169.254:80",
    "localhost:8080",
    "metadata.google.internal:80",
    "kubernetes.default.svc:443",
    "web.ns.svc.cluster.local:8888",
    "a.localhost.localdomain:80",
    "llama:8000",
    "10.0.0.1:0",
    "10.0.0.1:65536",
    "10.0.0.1",
    "10.0.0.1:080",
    "u@10.0.0.1:8000",
    "10.0.0.1:8000/v1//",
    "10.0.0.1:8000/v1?x=y",
    "10.0.0.1:8000/v1#x",
    "10.0.0.1:8000/../v1",
    "10.0.0.1:8000/%2e",
  ])("отклоняет %s", (host) => {
    expect(localRegistrationUrl("http://" + host)).toBeUndefined();
  });

  it("не меняет схему адреса и не выбирает протокол неявно", async () => {
    await expect(
      localHttpRegistration("https://models.office.lan:443/v1", "MESSAGES"),
    ).rejects.toThrow();
    await expect(
      localHttpRegistration("http://models.office.lan:80/v1", ""),
    ).rejects.toThrow();
  });
});
