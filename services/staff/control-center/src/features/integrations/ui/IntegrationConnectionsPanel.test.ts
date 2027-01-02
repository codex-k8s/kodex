import { kubernetesIdentitySetupMessages } from "../kubernetes-identity-setup-messages";
import { kubernetesResourceMaterialMessages } from "../kubernetes-resource-material-messages";
import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import { createMemoryHistory, createRouter } from "vue-router";
import { createSSRApp, h } from "vue";
import { describe, expect, it } from "vitest";

import IntegrationConnectionsPanel from "@/features/integrations/ui/IntegrationConnectionsPanel.vue";
import type {
  IntegrationConnection,
  IntegrationDefinition,
  MyEmailMailbox,
  PersonalIntegrationConnection,
} from "@/shared/api/generated/openapi/types.gen";
import type { IntegrationConnectionFilter } from "./model";

const definition: IntegrationDefinition = {
  key: "synthetic",
  name: "Synthetic HTTP",
  description: "Локальная проверка lifecycle",
  category: "testing",
  builtIn: true,
  version: 1,
  nextActions: [],
  connectionCount: 1,
  healthyConnectionCount: 1,
  available: true,
  capabilities: [
    {
      key: "synthetic.journal.write",
      name: "Изменить journal",
      description: "Versioned write",
      risk: "WRITE",
      approvalRequired: true,
      operation: "synthetic.journal.write",
      approvalPolicy: "HUMAN_EACH_EFFECT",
      allowedApprovalPolicies: ["HUMAN_EACH_EFFECT"],
      resourceKind: "SYNTHETIC_JOURNAL",
      inputFields: [],
    },
  ],
  configurationFields: [
    {
      key: "journal",
      label: "Журнал",
      help: "Exact journal",
      valueType: "TEXT",
      required: true,
    },
  ],
  schemaVersion: "integrations.kodex.io/v1",
  definitionVersion: "3.0.0",
  origin: "SHIPPED",
  digest: "a".repeat(64),
  adapter: "SYNTHETIC_HTTP",
  adapterOwner: "integration-gateway",
  executionRoute: "MANAGED_MCP",
  adapterReadiness: "READY",
};

const connection: IntegrationConnection = {
  credentialDelivery: { kind: "TOKEN" },
  ref: "connection_synthetic",
  version: 3,
  definitionKey: definition.key,
  name: "Synthetic lifecycle",
  state: "CONNECTED",
  credentialPolicy: "PROJECT_SHARED",
  credentialsConfigured: true,
  credentialsHint: "Не требуются",
  lastTestedAt: "2026-08-30T10:00:00Z",
  lastTestOutcome: "READY",
  capabilities: definition.capabilities,
  grants: [],
  nextActions: ["TEST", "DISABLE", "MANAGE_GRANTS", "UPDATE", "DELETE"],
  definitionVersion: definition.definitionVersion,
  definitionDigest: definition.digest,
  publicConfiguration: {
    journal: "ui-lifecycle",
    token: "must-never-be-rendered",
  },
};

const messages = {
  ru: {
    personalConnections: { states: { READY: "Проверка ключа пройдена" } },
    states: {
      CONNECTED: "Подключено",
      NOT_CONNECTED: "Не подключено",
      DISABLED: "Отключено",
      TESTING: "Проверяется",
    },
    kubernetesResourceMaterial: kubernetesResourceMaterialMessages.ru,
    kubernetesIdentitySetup: kubernetesIdentitySetupMessages.ru,
    serverMessages: {
      INTEGRATION_CREDENTIAL_PERSONAL_REQUIRED:
        "Каждый пользователь добавляет личный ключ в разделе «Мои подключения»",
    },
    common: {
      actions: "Действия",
      noData: "Нет данных",
      test: "Проверить",
      enable: "Включить",
      disable: "Отключить",
      edit: "Изменить",
      delete: "Удалить",
    },
    credentialPolicy: {
      modes: {
        INITIATOR_REQUIRED: "Личный ключ инициатора",
        PROJECT_SHARED: "Общий сервисный ключ",
      },
    },
    integrations: {
      credentialsReadyShort: "Настроено",
      credentialsOptionalShort: "Не требуются",
      credentialsMissingShort: "Не настроено",
      credentialsConfigured: "Учётные данные настроены",
      credentialsNotConfigured: "Учётные данные не настроены",
      configureCredential: "Настроить учётные данные",
      lastTest: "Последняя проверка",
      manageGrants: "Настроить разрешения",
      noConnectionsTitle: "Платформа работает без интеграций",
      noConnections: "Откройте каталог, чтобы настроить подключение.",
      webOnlyReady:
        "Подключения необязательны: core-сценарии работают без внешних систем.",
      risk: { WRITE: "изменение" },
    },
    integrationsRedesign: {
      connectionFilters: { ALL: "Все", SHARED: "Общие", MINE: "Мои" },
      connectionsTitle: "Рабочие подключения",
      personalSettings: "Личные настройки",
      connectionsDescription: "Описание",
      connectionCount: "Подключений: {count}",
      connectionsLoadedCount: "Показано подключений: {count}",
      searchConnections: "Найти подключение по названию",
      noConnectionMatches: "Подключения не найдены",
      tryAnotherSearch: "Измените поисковый запрос.",
      noConnectionsYet: "Подключений пока нет",
      activeGrants: "разрешений",
      capabilitiesShort: "возможностей",
      capabilityCount: "Возможностей: {count}",
      table: {
        name: "Название",
        package: "Пакет",
        state: "Состояние",
        credentials: "Учётные данные",
        access: "Доступ",
        lastTest: "Последняя проверка",
        grants: "Разрешений: {count}",
      },
    },
  },
};

async function renderPanel(
  values: readonly IntegrationConnection[],
  coreReady: boolean,
  hasMore = false,
  search = "",
  currentDefinition = definition,
  directory?: {
    filter: IntegrationConnectionFilter;
    personal: PersonalIntegrationConnection[];
    mailboxes: MyEmailMailbox[];
  },
): Promise<string> {
  const app = createSSRApp({
    render: () =>
      h(IntegrationConnectionsPanel, {
        connections: values,
        definitions: { synthetic: currentDefinition },
        coreReady,
        busyRef: "",
        cursor: hasMore ? "next" : undefined,
        search,
        ...directory,
      }),
  });
  app.use(
    createI18n({ legacy: false, locale: "ru", messages, missingWarn: false }),
  );
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      {
        path: "/integrations",
        name: "integrations",
        component: { render: () => null },
      },
    ],
  });
  app.use(router);
  await router.push("/integrations");
  return renderToString(app);
}

describe("IntegrationConnectionsPanel", () => {
  it("объединяет личный ящик и его рабочее подключение в одной строке", async () => {
    const mailbox: MyEmailMailbox = {
      name: "Проверочный почтовый ящик",
      enabled: true,
      available: false,
      ownership: {
        connectionRef: "int_mailbox_test",
        connectionVersion: 3,
        deliveryKind: "MAILBOX_CONFIGURATION",
        policy: "INITIATOR_REQUIRED",
        state: "UNCONFIGURED",
        ownerEligible: false,
        generation: 0,
      },
    };
    const items: IntegrationConnection[] = [
      connection,
      {
        ...connection,
        ref: mailbox.ownership.connectionRef,
        name: mailbox.name,
        definitionKey: "email",
        credentialPolicy: "INITIATOR_REQUIRED",
      },
    ];
    const catalog = { personal: [], mailboxes: [mailbox] };
    const all = await renderPanel(items, true, false, "", definition, {
      ...catalog,
      filter: "ALL",
    });
    expect(all.match(/class="connection-row"/g)).toHaveLength(2);
    expect(all).toContain("connectionRef=int_mailbox_test");
    const mine = await renderPanel(items, true, false, "", definition, {
      ...catalog,
      filter: "MINE",
    });
    expect(mine.match(/class="connection-row"/g)).toHaveLength(1);
    expect(mine).toContain(mailbox.name);
    expect(mine).not.toContain(connection.name);
    const shared = await renderPanel(items, true, false, "", definition, {
      ...catalog,
      filter: "SHARED",
    });
    expect(shared.match(/class="connection-row"/g)).toHaveLength(1);
    expect(shared).toContain(connection.name);
    expect(shared).not.toContain(mailbox.name);
  });

  it("использует проверку инициатора только для актуального активного личного подключения", async () => {
    const personal: PersonalIntegrationConnection = {
      enabled: true,
      available: true,
      policy: "INITIATOR_REQUIRED",
      connectionRef: connection.ref,
      connectionVersion: connection.version,
      name: connection.name,
      definitionKey: connection.definitionKey,
      credential: {
        credentialConfigured: true,
        connectionRef: connection.ref,
        connectionVersion: connection.version,
        bindingRef: "ipc_example1",
        version: 2,
        policy: "INITIATOR_REQUIRED",
        state: "READY",
        verifiedCapabilityKeys: ["gitlab.project.list"],
        deniedCapabilityKeys: [],
      },
    };
    const shared: IntegrationConnection = {
      ...connection,
      credentialPolicy: "INITIATOR_REQUIRED",
      state: "NOT_CONNECTED",
    };
    async function state(
      row: IntegrationConnection,
      current: PersonalIntegrationConnection,
    ) {
      const html = await renderPanel([row], true, false, "", definition, {
        filter: "ALL",
        personal: [current],
        mailboxes: [],
      });
      return html.match(/<td[\s>][\s\S]*?<\/td>/g)?.[2];
    }
    expect(await state(shared, personal)).toContain("Подключено");
    const html = await renderPanel([shared], true, false, "", definition, {
      filter: "ALL",
      personal: [personal],
      mailboxes: [],
    });
    expect(html).toContain("Проверка ключа пройдена");
    expect(html).not.toContain(connection.lastTestedAt);
    expect(await state({ ...shared, state: "DISABLED" }, personal)).toContain(
      "Отключено",
    );
    expect(await state({ ...shared, version: 4 }, personal)).toContain(
      "Не подключено",
    );
    expect(
      await state({ ...shared, credentialPolicy: "PROJECT_SHARED" }, personal),
    ).toContain("Не подключено");
    expect(await state(shared, { ...personal, available: false })).toContain(
      "Не подключено",
    );
    if (!personal.credential) throw new Error("Missing test credential");
    personal.credential.state = "CHECKING";
    expect(await state(shared, personal)).toContain("Проверяется");
  });

  it("показывает статус личного ключа в учётных данных, а ссылку в действиях", async () => {
    const html = await renderPanel(
      [
        {
          ...connection,
          credentialPolicy: "INITIATOR_REQUIRED",
          credentialsConfigured: false,
          credentialsHint: "i18n:INTEGRATION_CREDENTIAL_PERSONAL_REQUIRED",
        },
      ],
      true,
    );
    const cells = html.match(/<td[\s>][\s\S]*?<\/td>/g);
    expect(cells).toHaveLength(7);
    expect(cells?.[3]).toContain("Личный ключ инициатора");
    expect(cells?.[3]).toContain("Не настроено");
    expect(cells?.[3]).not.toMatch(/<(a|button)[\s>]/);
    expect(cells?.[6]).toContain('href="/integrations?connections=mine"');
    expect(cells?.[6]).toContain('aria-label="Личные настройки"');
    expect(html).not.toContain("i18n:INTEGRATION_CREDENTIAL_PERSONAL_REQUIRED");
    expect(html).not.toContain("Настроить учётные данные");
  });
  it("не выдаёт число загруженных строк за точное общее количество", async () => {
    expect(await renderPanel([connection], true, true)).toContain(
      "Показано подключений: 1",
    );
    expect(await renderPanel([connection], true)).toContain("Подключений: 1");
  });
  it("показывает только разрешённые server-owned lifecycle действия", async () => {
    const html = await renderPanel([connection], true);

    expect(html).not.toContain("Платформа работает без интеграций");
    expect(html).not.toContain("Подключения необязательны");
    expect(html).toContain("Synthetic lifecycle");
    expect(html).toContain('<table class="connection-table"');
    expect(html).toContain("Synthetic HTTP");
    expect(html).toContain("Разрешений: 0");
    expect(html).toContain("Возможностей: 1");
    expect(html).not.toContain("ui-lifecycle");
    expect(html).not.toContain("must-never-be-rendered");
    expect(html).toContain("Проверить");
    expect(html).toContain("Отключить");
    expect(html).toContain("Изменить");
    expect(html).toContain("Удалить");
    expect(html).not.toMatch(/<button[^>]*disabled/);
    expect(html).toContain("Настроено");
    expect(html).not.toContain("Не требуются");
    expect(html).not.toContain("Учётные данные настроены");
  });

  it("отделяет пустой список от неподтверждённой готовности core", async () => {
    const html = await renderPanel([], false);

    expect(html).toContain("Подключений пока нет");
    expect(html).toContain("Откройте каталог, чтобы настроить подключение.");
    expect(html).not.toContain("Платформа работает без интеграций");
    expect(html).not.toContain("Подключения необязательны");
  });
  it("не показывает плашку про отсутствие интеграций для пустого поиска", async () => {
    const html = await renderPanel([], true, false, "неизвестное");
    expect(html).toContain("Подключения не найдены");
    expect(html).not.toContain("Платформа работает без интеграций");
  });
  it("поясняет необязательность интеграций только в пустом каталоге", async () => {
    const html = await renderPanel([], true);
    expect(html).toContain("Платформа работает без интеграций");
    expect(html).toContain("Подключения необязательны");
  });

  it("оставляет полный набор возможностей в счётчике, но не растягивает строку", async () => {
    const capability = definition.capabilities[0];
    if (!capability) {
      throw new Error("fixture capability is required");
    }
    const capabilities = Array.from({ length: 4 }, (_, index) => ({
      ...capability,
      key: `synthetic.capability.${String(index + 1)}`,
      name: `Возможность ${String(index + 1)}`,
    }));
    const html = await renderPanel([{ ...connection, capabilities }], true);

    expect(html).toContain("Возможность 1");
    expect(html).toContain("Возможность 3");
    expect(html).not.toContain("Возможность 4");
    expect(html).toContain("Возможностей: 4");
    expect(html).toContain('class="connection-row"');
  });
});

it("защищённый материал доступен manager только explicit shared KUBE и server UPDATE", async () => {
  const delivery = {
    kind: "BROKER_IDENTITY",
    brokerPurpose: "KUBERNETES_TARGET",
  } as const;
  const kubeDefinition = { ...definition, credentialDelivery: delivery };
  const kubeConnection = {
    ...connection,
    credentialDelivery: delivery,
    kubernetesSetupRequirements: {
      targetRef: "ktg_fixture01",
      targetRevision: 2,
      canonicalContext: "operator-context",
      connectionVersion: connection.version,
      credentialPolicy: "PROJECT_SHARED" as const,
    },
  };
  const setupAction = `aria-label="${kubernetesIdentitySetupMessages.ru.sharedTitle}"`;
  expect(
    await renderPanel([kubeConnection], true, false, "", kubeDefinition),
  ).toContain(setupAction);
  for (const change of [
    { credentialPolicy: "INITIATOR_REQUIRED" as const },
    { nextActions: ["TEST"] as IntegrationConnection["nextActions"] },
    { credentialDelivery: { kind: "TOKEN" } as const },
    {
      credentialDelivery: {
        kind: "BROKER_IDENTITY",
        brokerPurpose: "SSH_TARGET",
      } as const,
    },
    { credentialDelivery: undefined },
  ]) {
    const html = await renderPanel(
      [{ ...kubeConnection, ...change }],
      true,
      false,
      "",
      kubeDefinition,
    );
    expect(html).not.toContain(setupAction);
  }
  expect(
    await renderPanel([kubeConnection], true, false, "", {
      ...kubeDefinition,
      available: false,
    }),
  ).not.toContain(setupAction);
});
