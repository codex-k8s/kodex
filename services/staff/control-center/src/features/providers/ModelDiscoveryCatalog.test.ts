import { createSSRApp, ref } from "vue";
import { renderToString } from "@vue/server-renderer";
import { modelDiscoveryMessages } from "./model-discovery-messages";
import { createI18n } from "vue-i18n";
import { describe, expect, it, vi } from "vitest";

const fixture = vi.hoisted(() => ({
  count: 1,
  key: undefined as string | undefined,
  known: "KNOWN",
  adapter: "BUNDLED",
  type: "chat",
}));

vi.mock("./model-discovery", () => ({
  useModelDiscovery: () => {
    const model = {
      providerId: "zai-coding-plan",
      providerName: "Z.AI Coding Plan",
      modelId: "glm-5.3",
      name: "GLM-5.3",
      family: "glm",
      contextTokens: "1000000",
      outputTokens: "131072",
      contextKnown: true,
      outputKnown: true,
      tools: "UNKNOWN",
      reasoning: "SUPPORTED",
      cache: "IMPLICIT",
      inputModalities: ["text"],
      outputModalities: ["text"],
      known: fixture.known,
      adapter: fixture.adapter,
      type: fixture.type,
      account: "UNKNOWN",
      allowed: "UNAVAILABLE",
      tested: "NOT_RUN",
      routeConfigured: Boolean(fixture.key),
      configuredDefinitionKey: fixture.key,
    };
    const items = Array.from({ length: fixture.count }, (_, index) => ({
      ...model,
      modelId: index ? `model-${String(index)}` : model.modelId,
    }));
    return {
      query: ref("glm"),
      filters: {
        providerId: "",
        family: "",
        minimumContextTokens: 0,
        inputModality: "",
        outputModality: "",
        tools: "",
        reasoning: "",
        cache: "",
        groupBy: "PROVIDER",
      },
      groups: ref([{ id: "glm", label: "glm", items }]),
      items: ref(items),
      source: ref({
        upstreamSchema: "models.dev/experimental-v2.0",
        sourceRevision: "a".repeat(40),
        catalogSha256: "b".repeat(64),
        retrievedAt: "2026-11-14T04:03:01Z",
      }),
      total: ref("1"),
      nextPageToken: ref(""),
      loading: ref(false),
      failed: ref(false),
      loaded: ref(true),
      search: vi.fn(),
    };
  },
}));
import ModelDiscoveryCatalog from "./ModelDiscoveryCatalog.vue";

describe("панель поиска моделей", () => {
  it("делит большой список на блоки без потери заголовка и последней карточки", async () => {
    fixture.count = 101;
    try {
      const app = createSSRApp(ModelDiscoveryCatalog);
      app.use(
        createI18n({
          legacy: false,
          locale: "ru",
          messages: { ru: { modelDiscovery: modelDiscoveryMessages.ru } },
        }),
      );
      const html = await renderToString(app);
      expect(html.match(/<h3\b[^>]*>glm<\/h3>/g)).toHaveLength(1);
      expect(
        html.match(/<ul\b[^>]*class="model-discovery__models"/g)?.length,
      ).toBeGreaterThan(1);
      expect(html.match(/<h4\b/g)).toHaveLength(101);
      expect(html).toContain("model-100");
    } finally {
      fixture.count = 1;
    }
  });
  it("показывает владельцу все пять независимых статусов и отдельное отсутствие маршрута", async () => {
    const app = createSSRApp(ModelDiscoveryCatalog);
    app.use(
      createI18n({
        legacy: false,
        locale: "ru",
        messages: { ru: { modelDiscovery: modelDiscoveryMessages.ru } },
      }),
    );
    const html = await renderToString(app);
    for (const text of [
      "Известна каталогу",
      "Адаптер в поставке",
      "Каталог аккаунта",
      "Право запуска",
      "Проверка исполнения",
      "Маршрут не настроен",
      "SDK поставляется; модель отдельно не проверена",
      "Исполнение не проверено",
      "GLM-5.3",
      "Z.AI Coding Plan",
    ])
      expect(html).toContain(text);
    expect(html).toContain("a".repeat(40));
    expect(html).toContain("b".repeat(64));
  });

  it("предлагает подключение через точный профиль только при разрешённом создании аккаунта", async () => {
    fixture.key = "opencode-qualified";
    try {
      for (const connectEnabled of [true, false]) {
        const app = createSSRApp(ModelDiscoveryCatalog, { connectEnabled });
        app.use(
          createI18n({
            legacy: false,
            locale: "ru",
            messages: { ru: { modelDiscovery: modelDiscoveryMessages.ru } },
          }),
        );
        const html = await renderToString(app);
        expect(html.includes("Подключить через opencode-qualified")).toBe(
          connectEnabled,
        );
      }
    } finally {
      fixture.key = undefined;
    }
  });

  it.each([
    [true, undefined, "KNOWN", "BUNDLED", "chat", true],
    [false, undefined, "KNOWN", "BUNDLED", "chat", false],
    [true, "opencode-qualified", "KNOWN", "BUNDLED", "chat", false],
    [true, undefined, "REMOVED", "BUNDLED", "chat", false],
    [true, undefined, "KNOWN", "UNSUPPORTED", "chat", false],
    [true, undefined, "KNOWN", "BUNDLED", "embedding", false],
  ] as const)(
    "показывает заявку с учётом права %s, маршрута %s, записи %s и адаптера %s для типа %s",
    async (prepareEnabled, key, known, adapter, type, expected) => {
      Object.assign(fixture, { key, known, adapter, type });
      try {
        const app = createSSRApp(ModelDiscoveryCatalog, { prepareEnabled });
        app.use(
          createI18n({
            legacy: false,
            locale: "ru",
            messages: { ru: { modelDiscovery: modelDiscoveryMessages.ru } },
          }),
        );
        const html = await renderToString(app);
        expect(html.includes("Подготовить заявку на провайдера")).toBe(
          expected,
        );
      } finally {
        Object.assign(fixture, {
          key: undefined,
          known: "KNOWN",
          adapter: "BUNDLED",
          type: "chat",
        });
      }
    },
  );
});
