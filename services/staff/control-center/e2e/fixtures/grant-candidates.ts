import { expect, type Page } from "@playwright/test";
import { grantCapability, grantOperations } from "./grant-wizard";
import type { SyntheticSnapshotInstaller } from "./runs-catalog";
import type {
  IntegrationConnection,
  IntegrationCapability,
  IntegrationGrantCandidateContext,
  IntegrationGrantCandidatePins,
  IntegrationGrantConnectionCandidatePage,
  IntegrationGrantProjectCandidatePage,
  IntegrationGrantRecipientCandidatePage,
  IntegrationGrantCapabilityCandidatePage,
} from "../../src/shared/api/generated/openapi/types.gen";

export { grantCapability } from "./grant-wizard";

export async function checkGrantCandidates(
  page: Page,
  projectRef: string,
  installSnapshot?: SyntheticSnapshotInstaller,
  invalidateConnections?: (connections: IntegrationConnection[]) => void,
  key:
    | "github.read"
    | "mattermost.notifications"
    | "mattermost.result_mirror" = "github.read",
): Promise<void> {
  const mattermost = key !== "github.read";
  const capability: IntegrationCapability = {
    key,
    name: grantOperations[key],
    description: "Точный ресурс",
    risk: mattermost ? "WRITE" : "READ",
    approvalRequired: mattermost,
    approvalPolicy: mattermost ? "HUMAN_EACH_EFFECT" : "NONE",
    allowedApprovalPolicies: mattermost ? ["HUMAN_EACH_EFFECT"] : ["NONE"],
    operation: mattermost ? key : "read",
    resourceKind: mattermost ? "MATTERMOST_CHANNEL" : "GITHUB_REPOSITORY",
    inputFields: [],
  };
  const scope: Record<string, string> = mattermost
    ? {
        base_url: "https://mattermost.fixture.invalid",
        team_name: "synthetic",
        channel_name: "deliveries",
      }
    : { repository: "synthetic/repo" };
  let connection: IntegrationConnection = {
    ref: "connection_candidates",
    version: 7,
    definitionKey: mattermost ? "mattermost" : "github",
    definitionVersion: mattermost ? "2.2.1" : "2.3",
    definitionDigest: "b".repeat(64),
    name: mattermost ? "Mattermost для проверок" : "Каталог разрешений",
    state: "CONNECTED",
    credentialPolicy: "PROJECT_SHARED",
    credentialsConfigured: true,
    credentialsHint: "Настроены",
    publicConfiguration: {},
    nextActions: ["MANAGE_GRANTS"],
    grants: [],
    capabilities: [capability],
  };
  const pins: IntegrationGrantCandidatePins = {
    contextDigest: "a".repeat(64),
    connectionVersion: 7,
    definitionVersion: mattermost ? "2.2.1" : "2.3",
    definitionDigest: "b".repeat(64),
  };
  const reads: string[] = [];
  let grants = 0;
  let revocations = 0;
  let laterPage = false;
  await page.route("**/api/v1/integration-connections*", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path !== "/api/v1/integration-connections") return route.fallback();
    await route.fulfill({
      json: { items: [connection], total: 1, nextPageToken: "" },
    });
  });
  await page.route(
    `**/api/v1/integration-connections/${connection.ref}`,
    (route) => route.fulfill({ json: connection }),
  );
  await page.route(
    "**/api/v1/integration-grant-candidates/*",
    async (route) => {
      const url = new URL(route.request().url());
      const kind = url.pathname.split("/").at(-1);
      reads.push(kind ?? "");
      const context: IntegrationGrantCandidateContext = {};
      if (kind !== "connections") {
        expect(url.searchParams.get("connectionRef")).toBe(connection.ref);
        context.connectionRef = connection.ref;
      }
      if (kind === "recipients" || kind === "capabilities") {
        expect(url.searchParams.get("projectRef")).toBe(projectRef);
        expect(url.searchParams.get("recipientKind")).toBe("AGENT");
        context.projectRef = projectRef;
        context.recipientKind = "AGENT";
      }
      if (kind === "capabilities") {
        expect(url.searchParams.get("recipientRef")).toBe("agent_candidate");
        context.recipientRef = "agent_candidate";
      }
      const base = { context, contextDigest: pins.contextDigest, pins };
      if (kind === "connections") {
        expect(url.searchParams.get("purpose")).toBe("GRANT");
        const result: IntegrationGrantConnectionCandidatePage = {
          ...base,
          total: 2,
          items: [
            {
              connectionRef: "connection_denied",
              name: "Недоступное подключение",
              definitionKey: mattermost ? "mattermost" : "github",
              providerName: mattermost ? "Mattermost" : "GitHub",
              resourceScope: {},
              grantable: false,
              usable: false,
              reason: "CONNECTION_UNAVAILABLE",
              pins,
            },
            {
              connectionRef: connection.ref,
              name: connection.name,
              definitionKey: mattermost ? "mattermost" : "github",
              providerName: mattermost ? "Mattermost" : "GitHub",
              credentialKind: "TOKEN",
              resourceScope: scope,
              grantable: true,
              usable: false,
              reason: "READY",
              pins,
            },
          ],
        };
        await route.fulfill({ json: result });
        return;
      }
      if (kind === "projects") {
        const projectPins = { ...pins, projectVersion: 3 };
        const result: IntegrationGrantProjectCandidatePage = {
          ...base,
          total: 1,
          items: [
            {
              projectRef,
              name: "Проект для разрешения",
              grantable: true,
              reason: "READY",
              pins: projectPins,
            },
          ],
        };
        await route.fulfill({ json: result });
        return;
      }
      if (kind === "recipients") {
        const targetPins = { ...pins, projectVersion: 3, recipientVersion: 8 };
        const result: IntegrationGrantRecipientCandidatePage = {
          ...base,
          pins: { ...pins, projectVersion: 3 },
          total: mattermost ? 3 : 2,
          items: [
            ...(mattermost
              ? [
                  {
                    recipientRef: "agent_other",
                    name: "Получатель разрешения (другой)",
                    recipientKind: "AGENT" as const,
                    projectRef,
                    grantable: true,
                    reason: "READY" as const,
                    pins: targetPins,
                  },
                ]
              : []),
            {
              recipientRef: "agent_denied",
              name: "Недоступный получатель",
              recipientKind: "AGENT",
              projectRef,
              grantable: false,
              reason: "RECIPIENT_UNAVAILABLE",
              pins: targetPins,
            },
            {
              recipientRef: "agent_candidate",
              name: "Получатель разрешения",
              recipientKind: "AGENT",
              projectRef,
              grantable: true,
              reason: "READY",
              pins: targetPins,
            },
          ],
        };
        await route.fulfill({ json: result });
        return;
      }
      if (kind === "capabilities") {
        const finalPins = { ...pins, projectVersion: 3, recipientVersion: 8 };
        const result: IntegrationGrantCapabilityCandidatePage = {
          ...base,
          pins: finalPins,
          total: mattermost ? 2 : 1,
          items: [
            ...(mattermost
              ? [
                  {
                    capability: {
                      ...capability,
                      key: "mattermost.gate_decisions",
                      name: "Принимать решения Human Gate",
                      operation: "mattermost.gate_decisions",
                      risk: "SENSITIVE" as const,
                    },
                    resourceScope: scope,
                    grantable: true,
                    reason: "READY" as const,
                    pins: finalPins,
                  },
                ]
              : []),
            {
              capability,
              resourceScope: scope,
              grantable: true,
              reason: "READY",
              pins: finalPins,
            },
          ],
        };
        await route.fulfill({ json: result });
        return;
      }
      throw new Error("Unexpected candidate kind");
    },
  );
  await page.route(
    `**/api/v1/integration-connections/${connection.ref}/grants`,
    async (route) => {
      if (laterPage) {
        expect(route.request().headers()["if-match"]).toBe('"8"');
        expect(route.request().postDataJSON()).toEqual({
          capabilityKey: key,
          agentRef: "agent_candidate",
          enabled: false,
          approvalPolicy: capability.approvalPolicy,
        });
        revocations++;
        connection = {
          ...connection,
          version: 9,
          nextActions: ["DISABLE"],
          grants: connection.grants.map((item) => ({
            ...item,
            enabled: false,
            version: 2,
          })),
        };
        await route.fulfill({ json: connection });
        return;
      }
      expect(route.request().headers()["if-match"]).toBe('"7"');
      expect(route.request().headers()["idempotency-key"]).toBeTruthy();
      expect(route.request().headers()["x-csrf-token"]).toBeTruthy();
      expect(route.request().postDataJSON()).toEqual({
        capabilityKey: key,
        agentRef: "agent_candidate",
        enabled: true,
        approvalPolicy: capability.approvalPolicy,
      });
      grants++;
      connection = {
        ...connection,
        version: 8,
        grants: [
          {
            ref: "grant_candidate",
            version: 1,
            targetName: "Получатель разрешения",
            risk: capability.risk,
            approvalPolicy: capability.approvalPolicy,
            resourceScope: {
              kind: capability.resourceKind,
              values: scope,
              digest: "c".repeat(64),
            },
            capabilityKey: key,
            agentRef: "agent_candidate",
            enabled: true,
          },
        ],
      };
      await route.fulfill({ json: connection });
    },
  );
  installSnapshot?.("INTEGRATION_CONNECTION", () => ({
    connections: {
      connections: laterPage ? [] : [structuredClone(connection)],
      nextActions: [],
      page: laterPage ? { nextPageToken: "second" } : {},
    },
  }));
  await page.goto("/integrations");
  await expect(
    page.getByRole("tab", { name: /^Разрешения\s*0$/ }),
  ).toBeVisible();
  const target = {
    connectionName: connection.name,
    connectionRef: connection.ref,
    projectName: "Проект для разрешения",
    projectRef,
    agentName: "Получатель разрешения",
    agentRef: "agent_candidate",
    capabilityName: capability.name,
    approvalPolicy: mattermost ? "HUMAN_EACH_EFFECT" : "NONE",
  } as const;
  if (key === "mattermost.notifications") {
    // Показываем похожие имена, но подставляем другую ссылку на сотрудника.
    // Мастер должен остановиться до выдачи или согласования действия.
    await expect(
      grantCapability(page, { ...target, agentRef: "agent_other" }),
    ).rejects.toThrow("Unexpected grant candidate identity");
    expect(grants).toBe(0);
    await page.goto("/integrations");
  }
  await grantCapability(page, target, {
    denied: true,
    beforeConfirm: async (wizard, confirm) => {
      if (!invalidateConnections) return;
      // Сервер возвращает тот же выбранный объект вместе с новым подключением.
      // Мастер должен сохранить подтверждённые параметры и разрешить выдачу.
      invalidateConnections([
        structuredClone(connection),
        {
          ...structuredClone(connection),
          ref: "connection_refresh_proof",
          name: "Обновление каталога",
        },
      ]);
      await expect(
        page.getByRole("tab", {
          name: /^Подключения\s*2$/,
          includeHidden: true,
        }),
      ).toBeVisible();
      await expect(wizard).toContainText("Проект для разрешения");
      await expect(wizard).toContainText("Получатель разрешения");
      await expect(wizard).toContainText("Читать репозиторий");
      await expect(confirm).toBeEnabled();
      expect(grants).toBe(0);
    },
  });
  await expect.poll(() => grants).toBe(1);
  if (key === "github.read") {
    // Повторное чтение должно показать единственное выданное разрешение
    // выбранному сотруднику без повторной отправки формы.
    await page.reload();
    await page.getByRole("tab", { name: /^Разрешения\s*1$/ }).click();
    const row = page.locator(".grant-row");
    await expect(row).toHaveCount(1);
    await expect(row.locator(".grant-target strong")).toHaveText(
      target.agentName,
    );
    await expect(row.locator(".grant-capability strong")).toHaveText(
      target.capabilityName,
    );
    expect(grants).toBe(1);
    if (!invalidateConnections) {
      // Поиск находит подключение за пределами первой страницы общего снимка.
      // После отзыва ответ должен заменить именно найденную строку без перезагрузки.
      laterPage = true;
      await page.reload();
      await page.getByRole("tab", { name: /^Разрешения/ }).click();
      const search = page.getByRole("searchbox", {
        name: "Поиск по подключению",
      });
      const lookup = page.waitForResponse((response) => {
        const url = new URL(response.url());
        return (
          url.pathname === "/api/v1/integration-connections" &&
          url.searchParams.get("query") === connection.name
        );
      });
      await search.fill(connection.name);
      await lookup;
      const revoke = row.getByRole("button", { name: "Отозвать", exact: true });
      await revoke.click();
      await expect(row).toContainText("Отозвано");
      await expect(revoke).toHaveCount(0);
      await expect(search).toHaveValue(connection.name);
      expect(revocations).toBe(1);
      let commands = 0;
      await page.route(
        `**/api/v1/integration-connections/${connection.ref}/commands`,
        async (route) => {
          expect(route.request().headers()["if-match"]).toBe('"9"');
          expect(route.request().postDataJSON()).toEqual({ action: "DISABLE" });
          commands++;
          connection = {
            ...connection,
            version: 10,
            state: "DISABLED",
            nextActions: ["ENABLE"],
          };
          await route.fulfill({ json: connection });
        },
      );
      await page.getByRole("tab", { name: /^Подключения/ }).click();
      const found = page
        .locator(".connection-row")
        .filter({ hasText: connection.name });
      await expect(page.locator(".connection-search input")).toHaveValue(
        connection.name,
      );
      const disable = found.getByRole("button", {
        name: "Отключить",
        exact: true,
      });
      await disable.click();
      await page
        .getByRole("dialog")
        .getByRole("button", { name: "Отключить", exact: true })
        .click();
      await expect(
        found.getByRole("button", { name: "Включить", exact: true }),
      ).toBeVisible();
      await expect(disable).toHaveCount(0);
      expect(commands).toBe(1);
    }
  }
  expect(new Set(reads)).toEqual(
    new Set(["connections", "projects", "recipients", "capabilities"]),
  );
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
}
