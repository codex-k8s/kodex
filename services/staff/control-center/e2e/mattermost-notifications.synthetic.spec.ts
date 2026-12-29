import { expect, test } from "@playwright/test";
import type {
  IntegrationConnection,
  InteractionDeliveryView,
  MattermostSubscription,
  MattermostSubscriptionInput,
} from "../src/shared/api/generated/openapi/types.gen";
import { installSyntheticCsrf } from "./fixtures/browser-session";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";

const project = {
  ref: "prj_fixture01",
  name: "Команда уведомлений",
  lifecycle: "ACTIVE",
  nextActions: ["EDIT"],
  activeRunCount: 0,
  pendingGateCount: 0,
};
const connection: IntegrationConnection = {
  ref: "int_mattermost_fixture",
  version: 5,
  definitionKey: "mattermost",
  credentialPolicy: "PROJECT_SHARED",
  name: "Сервисный бот Mattermost",
  state: "CONNECTED",
  credentialsConfigured: true,
  credentialsHint: "Configured",
  capabilities: [],
  grants: [],
  nextActions: ["OPEN", "EDIT"],
  definitionVersion: "1.0.0",
  definitionDigest: "a".repeat(64),
  publicConfiguration: {},
};
const recipientUserId = "a".repeat(26);
const timestamp = "2026-12-09T12:00:00Z";
const scenarios = [
  { audience: "PROJECT", label: "Все запуски проекта", width: 1440 },
  { audience: "PERSONAL", label: "Только мои запуски", width: 1024 },
] as const;

for (const { audience, label, width } of scenarios) {
  test(`Mattermost настраивает, отключает и повторно проверяет подписку «${label}»`, async ({
    page,
    context,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await installSyntheticCsrf(context, "m");
    const personal = audience === "PERSONAL";
    const expectedSave: MattermostSubscriptionInput = {
      action: "SAVE",
      connectionRef: connection.ref,
      eventTypes: ["FINISHED", "HUMAN_GATE"],
      ...(personal && { recipientUserId }),
    };
    const failures: string[] = [];
    const keys = new Set<string>();
    const actions: MattermostSubscriptionInput["action"][] = [];
    let subscription: MattermostSubscription | undefined;
    let checkingReads = 0;
    let checkingHistoryReads = 0;
    const receipts: InteractionDeliveryView[] = [];
    const testDelivery: InteractionDeliveryView = {
      ref: "idl_mattermost_fixture",
      version: 2,
      connectionRef: connection.ref,
      runRef: "",
      gateRef: "",
      eventType: "TEST",
      state: "SUCCEEDED",
      attempt: 1,
      retryable: false,
      safeErrorCode: "",
      createdAt: timestamp,
      availableAt: timestamp,
      completedAt: timestamp,
      receiptRef: "idl_mattermost_fixture",
    };

    await page.route("**/*", async (route) => {
      const request = route.request();
      const url = new URL(request.url());
      if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
      if (url.pathname === "/api/v1/projects")
        return route.fulfill({ json: { items: [project] } });
      if (url.pathname === `/api/v1/projects/${project.ref}`)
        return route.fulfill({ json: project });
      if (url.pathname === "/api/v1/integration-connections") {
        expect(url.searchParams.get("definitionKey")).toBe("mattermost");
        return route.fulfill({ json: { items: [connection] } });
      }

      const scope = url.searchParams.get("audience");
      const projectPath = `/api/v1/projects/${project.ref}`;
      if (url.pathname === `${projectPath}/telegram-subscription`)
        return route.fulfill({ json: { audience: scope, canManage: false } });
      if (url.pathname === `${projectPath}/telegram-destination/me`)
        return route.fulfill({ json: {} });
      if (url.pathname === `${projectPath}/interaction-deliveries`) {
        const provider = url.searchParams.get("provider");
        if (provider === null || provider === "TELEGRAM")
          return route.fulfill({
            json: {
              audience: scope ?? "PROJECT",
              provider: "TELEGRAM",
              items: [],
            },
          });
        expect(scope).toBe(audience);
        expect(provider).toBe("MATTERMOST");
        if (subscription?.state === "CHECKING") checkingHistoryReads++;
        const delivered =
          checkingHistoryReads > 1 ||
          subscription?.state === "ACTIVE" ||
          subscription?.state === "DISABLED";
        return route.fulfill({
          json: {
            audience,
            provider,
            items: delivered ? receipts : receipts.slice(1),
          },
        });
      }
      if (url.pathname === `${projectPath}/mattermost-subscription`) {
        if (request.method() === "GET") {
          if (scope === audience && subscription?.state === "CHECKING") {
            checkingReads++;
            if (checkingReads > 1)
              subscription = { ...subscription, state: "ACTIVE" };
          }
          return route.fulfill({
            json: {
              audience: scope,
              canManage: true,
              subscription: scope === audience ? subscription : undefined,
            },
          });
        }
        expect(request.method()).toBe("PUT");
        expect(scope).toBe(audience);
        const key = request.headers()["idempotency-key"];
        if (!key) throw new Error("Synthetic command has no idempotency key");
        expect(keys.has(key)).toBe(false);
        keys.add(key);
        const input = request.postDataJSON() as MattermostSubscriptionInput;
        actions.push(input.action);
        expect(request.headers()["if-match"]).toBe(
          subscription
            ? JSON.stringify(String(subscription.version))
            : undefined,
        );
        if (input.action === "SAVE") {
          expect(input).toEqual(expectedSave);
          subscription = {
            ref: "mnt_mattermost_fixture",
            projectRef: project.ref,
            connectionRef: connection.ref,
            version: (subscription?.version ?? 0) + 1,
            state: "CHECK_REQUIRED",
            eventTypes: ["FINISHED", "HUMAN_GATE"],
            personal,
            enabled: true,
            updatedAt: timestamp,
          };
        } else {
          if (!subscription)
            throw new Error("Synthetic subscription is missing");
          expect(input).toEqual({ action: input.action });
          if (input.action === "TEST") {
            expect(subscription.enabled).toBe(true);
            checkingReads = 0;
            checkingHistoryReads = 0;
            receipts.unshift({
              ...testDelivery,
              ref: `idl_mattermost_${String(subscription.version)}`,
            });
          }
          subscription =
            input.action === "TEST"
              ? { ...subscription, state: "CHECKING" }
              : {
                  ...subscription,
                  version: subscription.version + 1,
                  state: "DISABLED",
                  enabled: false,
                };
        }
        return route.fulfill({ json: subscription });
      }
      if (url.pathname.startsWith("/api/")) {
        failures.push(`Unexpected request ${url.pathname}`);
        return route.abort();
      }
      return forwardSyntheticStaticRequest(route);
    });

    await page.goto("/e2e/fixtures/telegram-notifications.html?channels=1");
    await expect(
      page.getByText("Каналы связи ещё не настроены."),
    ).toBeVisible();
    await page.getByRole("button", { name: "Добавить канал" }).click();
    const dialog = page.getByRole("dialog", { name: "Добавить канал" });
    await dialog.getByRole("button", { name: "Проект" }).click();
    await page.getByRole("option", { name: project.name }).click();
    await dialog.getByRole("radio", { name: label }).check();
    await dialog.getByRole("radio", { name: "Mattermost" }).check();
    await dialog.getByRole("button", { name: "Сервисное подключение" }).click();
    await page.getByRole("option", { name: connection.name }).click();
    const save = dialog.getByRole("button", { name: "Сохранить", exact: true });
    if (personal) {
      const recipient = dialog.getByRole("textbox", {
        name: "ID пользователя Mattermost",
      });
      await recipient.fill("display-name");
      await expect(save).toBeDisabled();
      await recipient.fill(recipientUserId);
    } else {
      await expect(
        dialog.getByRole("textbox", { name: "ID пользователя Mattermost" }),
      ).toHaveCount(0);
    }
    await dialog.getByRole("checkbox", { name: "Ошибка выполнения" }).uncheck();
    await save.click();
    await expect(
      dialog.getByText("Требуется проверка назначения"),
    ).toBeVisible();
    const send = dialog.getByRole("button", {
      name: "Отправить тестовое сообщение",
    });
    await send.click();
    await expect(
      dialog.getByText("Тестовое сообщение в очереди"),
    ).toBeVisible();
    await expect(send).toBeDisabled();
    await expect(dialog.getByText("Подключено", { exact: true })).toBeVisible();
    const history = dialog.locator(".mattermost-notifications__history");
    await expect(
      history.getByText("Тестовое сообщение", { exact: true }),
    ).toBeVisible();
    await expect(history.getByRole("link")).toHaveCount(0);
    await dialog
      .getByRole("button", { name: "Отключить", exact: true })
      .click();
    await expect(dialog.getByText("Отключено", { exact: true })).toBeVisible();
    await expect(send).toHaveCount(0);
    await expect(
      history.getByText("Тестовое сообщение", { exact: true }),
    ).toBeVisible();
    await dialog.getByRole("button", { name: "Отмена", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(
      page.getByRole("row").filter({ hasText: label }),
    ).toContainText("Отключено");
    await page.reload();
    const row = page.getByRole("row").filter({ hasText: label });
    await expect(row).toContainText("Отключено");
    await row.getByRole("button", { name: "Настройка канала" }).click();
    const editor = page.getByRole("dialog", { name: "Настройка канала" });
    const check = editor.getByRole("button", {
      name: "Отправить тестовое сообщение",
    });
    const enable = editor.getByRole("button", {
      name: "Сохранить",
      exact: true,
    });
    await expect(editor.getByText("Отключено", { exact: true })).toBeVisible();
    await expect(check).toHaveCount(0);
    if (personal) {
      const field = editor.getByRole("textbox", {
        name: "ID пользователя Mattermost",
      });
      await expect(field).toHaveValue("");
      await expect(enable).toBeDisabled();
      await field.fill(recipientUserId);
    }
    await enable.click();
    await expect(
      editor.getByText("Требуется проверка назначения"),
    ).toBeVisible();
    expect(actions).toEqual(["SAVE", "TEST", "DISABLE", "SAVE"]);
    await check.click();
    await expect(check).toBeDisabled();
    await expect(editor.getByText("Подключено", { exact: true })).toBeVisible();
    await expect(
      editor
        .locator(".mattermost-notifications__history")
        .getByText("Тестовое сообщение", { exact: true }),
    ).toHaveCount(2);
    expect(actions).toEqual(["SAVE", "TEST", "DISABLE", "SAVE", "TEST"]);
    expect(failures).toEqual([]);
  });
}
