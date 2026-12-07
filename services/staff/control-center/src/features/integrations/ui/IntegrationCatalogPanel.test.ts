import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import { createSSRApp, h } from "vue";
import { describe, expect, it, vi } from "vitest";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
import { i18n } from "@/app/i18n";

import IntegrationCatalogPanel from "@/features/integrations/ui/IntegrationCatalogPanel.vue";
import IntegrationFieldSchema from "@/features/integrations/ui/IntegrationFieldSchema.vue";
import { buildIntegrationPackages } from "@/features/integrations/ui/model";
import type {
  IntegrationConfigurationField,
  IntegrationDefinition,
} from "@/shared/api/generated/openapi/types.gen";

const messages = {
  ru: {
    common: { actions: "Действия" },
    integrations: {
      connect: "Подключить",
      unavailable: "Сейчас недоступна",
      risk: {
        READ: "чтение",
        WRITE: "изменение",
        SENSITIVE: "чувствительные данные",
        DESTRUCTIVE: "необратимое действие",
      },
    },
    integrationsRedesign: {
      catalogTitle: "Каталог пакетов",
      catalogDescription: "Описание",
      packageCount: "Пакетов: {count}",
      searchPackages: "Найти",
      category: "Категория",
      table: {
        name: "Название",
        description: "Описание",
        category: "Категория и версия",
        state: "Состояние",
        access: "Доступ",
      },
      allCategories: "Все",
      packageCategories: { "source-control": "Разработка" },
      firstParty: "встроенный",
      customPackage: "пользовательский",
      connectionCount: "Подключений: {count}",
      capabilityCount: "Возможностей: {count}",
      approvalCapabilityCount: "С согласованием: {count}",
      packageDetails: "Подробнее",
      packageDetailsUnavailable: "Backend manifest недоступен",
      connectUnavailable: "Подключение недоступно",
      noPackages: "Не найдено",
      noPackagesHint: "Измените фильтр",
      zeroConnectionsReady: "Платформа работает без подключений",
    },
  },
};

function githubDefinition(): IntegrationDefinition {
  return {
    key: "github",
    name: "GitHub",
    description: "Репозитории и задачи",
    category: "source-control",
    builtIn: true,
    version: 1,
    nextActions: [],
    connectionCount: 0,
    healthyConnectionCount: 0,
    available: true,
    capabilities: [
      {
        key: "github.repository.read",
        name: "Чтение репозитория",
        description: "Чтение разрешённого репозитория",
        risk: "READ",
        approvalRequired: false,
        operation: "github.repository.read",
        approvalPolicy: "NONE",
        allowedApprovalPolicies: ["NONE"],
        resourceKind: "GITHUB_REPOSITORY",
        inputFields: [
          {
            key: "ref",
            label: "Ревизия",
            help: "Exact branch or commit",
            valueType: "TEXT",
            required: true,
          },
        ],
      },
    ],
    configurationFields: [
      {
        key: "base_url",
        label: "Адрес API",
        help: "HTTPS origin",
        valueType: "URL",
        required: true,
      },
    ],
    schemaVersion: "integrations.kodex.io/v1",
    definitionVersion: "1.0.0",
    origin: "SHIPPED",
    digest: "a".repeat(64),
    adapter: "GITHUB",
    adapterOwner: "integration-gateway",
    executionRoute: "MANAGED_MCP",
    adapterReadiness: "READY",
  };
}

describe("IntegrationCatalogPanel", () => {
  it.each([
    ["ru", "Инфраструктура", "Репозитории, задачи, pull requests"],
    ["en", "Infrastructure", "GitHub repositories, issues, pull requests"],
  ] as const)(
    "показывает описание штатного пакета и подпись категории для %s",
    async (locale, categoryLabel, description) => {
      const definitions = [
        { ...githubDefinition(), category: "infrastructure" },
        {
          ...githubDefinition(),
          key: "other-package",
          description: "Описание неизвестного пакета из манифеста",
        },
      ];
      const app = createSSRApp({
        render: () =>
          h(IntegrationCatalogPanel, {
            packages: buildIntegrationPackages(definitions, true),
            categories: ["infrastructure"],
            search: "",
            category: "",
          }),
      });
      app.use(
        createI18n({
          legacy: false,
          locale,
          messages: { [locale]: i18n.global.getLocaleMessage(locale) },
        }),
      );
      const html = await renderToString(app);
      expect(html).toContain(categoryLabel);
      expect(html).toContain(description);
      expect(html).toContain("Описание неизвестного пакета из манифеста");
    },
  );

  it("переводит категорию документации в строке пакета и фильтре", async () => {
    const definition = { ...githubDefinition(), category: "documentation" };
    const app = createSSRApp({
      render: () =>
        h(IntegrationCatalogPanel, {
          packages: buildIntegrationPackages([definition], true),
          categories: ["documentation"],
          search: "",
          category: "",
        }),
    });
    app.use(i18n);
    const html = await renderToString(app);
    expect(html).toMatch(
      /<option value="documentation"[^>]*>Документация<\/option>/,
    );
    expect(html).toMatch(/class="package-cell-text"[^>]*>Документация<\/span>/);
    expect(html).not.toContain("documentation ·");
  });
  it("показывает только определения, подтверждённые сервером", async () => {
    const packages = buildIntegrationPackages([githubDefinition()], true);
    const app = createSSRApp({
      render: () =>
        h(IntegrationCatalogPanel, {
          packages,
          categories: ["source-control"],
          search: "",
          category: "",
        }),
    });
    app.use(
      createI18n({ legacy: false, locale: "ru", messages, missingWarn: false }),
    );

    const html = await renderToString(app);

    expect(html).toContain("GitHub");
    expect(html).toContain('<table class="package-table"');
    expect(html).toContain('class="package-row"');
    expect(html).toContain("Разработка");
    expect(html).toContain("v1.0.0 · встроенный");
    expect(html).not.toContain("source-control ·");
    for (const missing of ["GitLab", "Jira", "Confluence", "Email"]) {
      expect(html).not.toContain(missing);
    }
    expect(html).not.toContain("YAML · API —");
    expect(html.match(/<button[^>]*disabled/g)).toBeNull();
    expect(html).toContain('aria-haspopup="dialog"');
    expect(html).toContain('aria-label="Подробнее"');
    expect(html).not.toContain("package-details");
    expect(html).not.toContain("zero-connection-notice");
  });
});

describe("IntegrationFieldSchema", () => {
  const field: IntegrationConfigurationField = {
    key: "base_url",
    label: "base_url",
    help: "",
    valueType: "URL",
    required: true,
  };

  it.each([
    ["ru", "Адрес GitLab", "Обязательное поле", "Введите базовый адрес API"],
    ["en", "GitLab URL", "Required field", "Enter the base API URL"],
  ] as const)(
    "показывает подпись подключения и один технический ключ для %s",
    async (locale, title, requirement, help) => {
      const app = createSSRApp({
        render: () =>
          h(IntegrationFieldSchema, {
            fields: [field],
            definitionName: "GitLab",
          }),
      });
      app.use(
        createI18n({
          legacy: false,
          locale,
          messages: { [locale]: i18n.global.getLocaleMessage(locale) },
        }),
      );
      const html = await renderToString(app);
      expect(html.match(/<strong[^>]*>([^<]*)<\/strong>/)?.[1]).toBe(title);
      expect(html).toContain(requirement);
      expect(html).toContain(help);
      expect(html.match(/base_url/g)).toEqual(["base_url"]);
    },
  );

  it("сохраняет описание параметра операции из определения пакета", async () => {
    const app = createSSRApp({
      render: () =>
        h(IntegrationFieldSchema, {
          fields: [{ ...field, help: "Цель операции" }],
        }),
    });
    app.use(i18n);
    const html = await renderToString(app);
    expect(html).toContain("Цель операции");
    expect(html).not.toContain("Введите базовый адрес API");
    expect(html.match(/base_url/g)).toEqual(["base_url"]);
  });
});
