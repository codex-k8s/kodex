import { expect, type Page, type Route } from "@playwright/test";
import type {
  IntegrationCapability,
  IntegrationConnection,
  IntegrationDefinition,
  IntegrationOperationApprovalMinimum,
} from "../../src/shared/api/generated/openapi/types.gen";
import type { SyntheticSnapshotInstaller } from "./runs-catalog";

export async function checkIntegrationOperationApprovals(
  page: Page,
  base: IntegrationDefinition,
  installSnapshot: SyntheticSnapshotInstaller,
  publish: (connections: IntegrationConnection[]) => void,
): Promise<void> {
  const review = "github.pull_request.review.create";
  const comment = "github.issue.comment.create";
  const minimumPolicies: IntegrationOperationApprovalMinimum[] = [
    { capabilityKey: comment, minimum: "HUMAN_EACH_EFFECT" },
    { capabilityKey: review, minimum: "HUMAN_SCOPED" },
  ];
  const capabilities: IntegrationCapability[] = [
    ...base.capabilities,
    ...[
      { key: review, name: "Добавить ревью" },
      { key: comment, name: "Добавить комментарий" },
    ].map(
      ({ key, name }) =>
        ({
          key,
          name,
          description: "Действие над тестовым репозиторием",
          risk: "WRITE",
          approvalRequired: true,
          approvalPolicy: "HUMAN_EACH_EFFECT",
          allowedApprovalPolicies: [
            "NONE",
            "HUMAN_EACH_EFFECT",
            "HUMAN_SCOPED",
          ],
          resourceKind: "GITHUB_REPOSITORY",
          operation: key,
          inputFields: [],
        }) satisfies IntegrationCapability,
    ),
  ];
  const definition: IntegrationDefinition = {
    ...base,
    capabilities,
  };
  const catalog = {
    items: [definition],
    nextActions: ["CREATE_CONNECTION"],
    coreReady: true,
  };
  const name = "Тест согласования операций";
  const ref = "int_operation_approvals_fixture";
  const api = "/api/v1/integration-connections";
  let connection: IntegrationConnection | undefined;
  const receipts: string[] = [];
  const serveDefinition = (route: Route) => route.fulfill({ json: catalog });
  const serveConnection = async (route: Route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path === api && request.method() === "GET") {
      await route.fulfill({
        json: { items: connection ? [connection] : [], nextActions: [] },
      });
    } else if (path === api && request.method() === "POST") {
      expect(request.postDataJSON()).toEqual({
        definitionKey: definition.key,
        name,
        publicConfiguration: { owner: "fixture", repository: "approval" },
        approvalDefinitionDigest: definition.digest,
        approvalSettings: { minimumPolicies },
      });
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      connection = {
        ref,
        name,
        version: 1,
        definitionKey: definition.key,
        definitionVersion: definition.definitionVersion,
        definitionDigest: definition.digest,
        state: "NOT_CONNECTED",
        credentialsConfigured: false,
        credentialsHint: "",
        credentialPolicy: "PROJECT_SHARED",
        capabilities,
        grants: [],
        nextActions: ["OPEN", "EDIT"],
        publicConfiguration: { owner: "fixture", repository: "approval" },
        approvalMinimumPolicies: minimumPolicies,
      };
      await route.fulfill({ status: 201, json: connection });
    } else if (path === `${api}/${ref}` && connection) {
      expect(request.method()).toBe("GET");
      await route.fulfill({ json: connection });
    } else if (path === `${api}/${ref}/operation-approvals` && connection) {
      expect(request.method()).toBe("PUT");
      expect(request.headers()["if-match"]).toBe(
        `"${String(connection.version)}"`,
      );
      const requestKey = request.headers()["idempotency-key"] ?? "";
      expect(requestKey).not.toBe("");
      expect(receipts).not.toContain(requestKey);
      receipts.push(requestKey);
      expect(request.postDataJSON()).toEqual({
        minimumPolicies: [
          { capabilityKey: review, minimum: "HUMAN_EACH_EFFECT" },
        ],
      });
      connection = {
        ...connection,
        version: connection.version + 1,
        approvalMinimumPolicies: [
          { capabilityKey: review, minimum: "HUMAN_EACH_EFFECT" },
        ],
      };
      await route.fulfill({ json: connection });
    } else await route.fallback();
  };
  const definitionRoutes = "**/api/v1/integration-definitions**";
  const connectionRoutes = "**/api/v1/integration-connections**";
  await page.route(definitionRoutes, serveDefinition);
  await page.route(connectionRoutes, serveConnection);
  installSnapshot("INTEGRATION_CONNECTION", () => ({
    definitions: {
      definitions: [definition],
      coreReady: true,
      nextActions: ["CREATE_CONNECTION"],
      page: {},
    },
    connections: {
      connections: connection ? [connection] : [],
      nextActions: [],
      page: {},
    },
  }));
  try {
    await page.goto("/integrations?section=catalog");
    await page
      .locator(".package-row")
      .getByRole("button", { name: "Добавить подключение", exact: true })
      .click();
    const create = page.getByRole("dialog");
    await create
      .getByRole("textbox", { name: "Название", exact: true })
      .fill(name);
    await create
      .getByRole("textbox", { name: /Владелец репозитория/ })
      .fill("fixture");
    await create.getByRole("textbox", { name: /Репозиторий/ }).fill("approval");
    await create.getByText("Согласование действий", { exact: true }).click();
    await create.getByLabel("Добавить ревью").selectOption("HUMAN_SCOPED");
    await create
      .getByLabel("Добавить комментарий")
      .selectOption("HUMAN_EACH_EFFECT");
    await expect(create.getByLabel("Чтение репозитория")).toHaveCount(0);
    await create
      .getByRole("button", { name: "Подключить", exact: true })
      .click();
    await expect(create).toHaveCount(0);

    await page.evaluate(() => {
      document.documentElement.dataset.approvalsDocument = "original";
    });
    const row = page.getByRole("row", { name: new RegExp(name, "u") });
    await row.getByRole("button", { name: "Сведения о подключении" }).click();
    const details = page.getByRole("dialog", { name, exact: true });
    const open = details.getByRole("button", { name: "Согласование действий" });
    await open.click();
    const settings = page.getByRole("dialog", {
      name: `Согласование действий в «${name}»`,
    });
    const reviewPolicy = settings.getByLabel("Добавить ревью");
    const commentPolicy = settings.getByLabel("Добавить комментарий");
    await expect(reviewPolicy).toHaveValue("HUMAN_SCOPED");
    await expect(reviewPolicy).toBeFocused();
    await expect(commentPolicy).toHaveValue("HUMAN_EACH_EFFECT");
    const save = settings.getByRole("button", {
      name: "Сохранить",
      exact: true,
    });
    await expect(save).toBeDisabled();
    await reviewPolicy.selectOption("HUMAN_EACH_EFFECT");
    await commentPolicy.selectOption("");
    await save.click();
    await expect(settings).toHaveCount(0);
    await expect(open).toBeFocused();
    expect(receipts).toHaveLength(1);
    await expect(page.locator("html")).toHaveAttribute(
      "data-approvals-document",
      "original",
    );
    await open.click();
    await expect(reviewPolicy).toHaveValue("HUMAN_EACH_EFFECT");
    await expect(commentPolicy).toHaveValue("");
    if (!connection)
      throw new Error("Missing authoritative fixture connection");
    connection = { ...connection, version: connection.version + 1 };
    publish([connection]);
    await expect(settings.getByRole("status")).toContainText(
      "Настройки подключения изменились.",
    );
    await expect(reviewPolicy).toBeDisabled();
    await expect(save).toBeDisabled();
    await settings.getByRole("button", { name: "Отмена" }).click();
    await details
      .getByRole("button", { name: "Закрыть", exact: true })
      .last()
      .click();
  } finally {
    await page.unroute(definitionRoutes, serveDefinition);
    await page.unroute(connectionRoutes, serveConnection);
    installSnapshot("INTEGRATION_CONNECTION", () => undefined);
  }
}
