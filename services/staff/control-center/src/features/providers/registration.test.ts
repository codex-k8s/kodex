import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import {
  buildProviderRegistration,
  maximumRegistrationModels,
  maximumRegistrationTokens,
  providerRegistrationApis,
  providerRegistrationFile,
  providerRegistrationRouteKinds,
  providerRegistrationSchema,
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
          minItems: 1,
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
            },
          },
        },
      },
      then: { required: ["route_version"] },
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
