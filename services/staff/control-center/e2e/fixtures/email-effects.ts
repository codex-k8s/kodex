import { syntheticEmailEffectFixture } from "../../src/test-utils/email-effect-fixture";
import { expect, type Page } from "@playwright/test";
import { installEmailOidc } from "./email-oidc";
import { sampleBrowserDiagnostics } from "./browser-diagnostics";
import type { SyntheticSnapshotInstaller } from "./runs-catalog";
import type { EmailReconciliationInput } from "../../src/shared/api/generated/openapi/types.gen";
export async function checkEmailEffects(
  page: Page,
  capture: () => Promise<void>,
  installSnapshot?: SyntheticSnapshotInstaller,
  checkOtherTab = false,
): Promise<void> {
  if (process.env.KODEX_SYNTHETIC_DIAGNOSTICS === "1")
    await sampleBrowserDiagnostics(page, "BEFORE_EMAIL");
  const { connection, view } = syntheticEmailEffectFixture(
    "email_synthetic",
    5,
    "Email synthetic",
  );
  let decisions = 0;
  const oidc = await installEmailOidc(page, view.receipt);
  await page.route("**/api/v1/integration-connections**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/v1/integration-connections") {
      await route.fulfill({
        json: { items: [connection], nextActions: [], nextPageToken: "" },
      });
      return;
    }
    if (path === `/api/v1/integration-connections/${connection.ref}`) {
      await route.fulfill({ json: connection });
      return;
    }
    if (
      path ===
      `/api/v1/integration-connections/${connection.ref}/email-mailbox/configurations`
    ) {
      await route.fulfill({
        json: {
          items: [],
          total: 0,
          nextPageToken: "",
          nextActions: [
            { action: "CREATE_DRAFT", enabled: true, reason: "NONE" },
          ],
        },
      });
      return;
    }
    if (
      path ===
      `/api/v1/integration-connections/${connection.ref}/email-mailbox/credentials`
    ) {
      await route.fulfill({ json: { items: [], total: 0, nextPageToken: "" } });
      return;
    }
    await route.fallback();
  });
  await page.route(
    "**/api/v1/integration-invocations/invocation_synthetic/email-effect-receipt",
    (route) => route.fulfill({ headers: { ETag: '"7"' }, json: view }),
  );
  await page.route(
    "**/api/v1/email-effect-receipts/receipt_synthetic/reconciliation",
    async (route) => {
      expect(route.request().headers()["if-match"]).toBe('"7"');
      expect(route.request().headers()["idempotency-key"]).toBeTruthy();
      const body = route.request().postDataJSON() as EmailReconciliationInput;
      expect(body).toEqual({
        expectedReceiptDigest: "b".repeat(64),
        outcome: "NO_EFFECT_CONFIRMED",
        note: "Synthetic owner decision",
      });
      decisions++;
      view.decision = {
        ref: "decision_synthetic",
        version: 1,
        receiptRef: view.receipt.ref,
        receiptVersion: 7,
        receiptDigest: view.receipt.externalReceiptDigest,
        invocationRef: view.receipt.invocationRef,
        outcome: body.outcome,
        actorRef: "subject_synthetic",
        createdAt: "2026-09-05T00:01:00Z",
        expiresAt: "2026-09-05T00:02:00Z",
      };
      await route.fulfill({
        headers: { ...oidc.consume(route.request().headers()), ETag: '"1"' },
        json: view.decision,
      });
    },
  );
  installSnapshot?.("INTEGRATION_CONNECTION", () => ({
    connections: {
      connections: [structuredClone(connection)],
      nextActions: [],
      page: {},
    },
  }));
  await page.goto("/integrations");
  await page
    .locator(".connection-row")
    .filter({ has: page.getByText(connection.name, { exact: true }) })
    .getByRole("button", { name: "Сведения о подключении", exact: true })
    .click();
  const dialog = page.getByRole("dialog", {
    name: connection.name,
    exact: true,
  });
  await dialog
    .getByLabel("Идентификатор операции", { exact: true })
    .fill(view.receipt.invocationRef);
  await dialog
    .getByRole("button", { name: "Найти квитанцию", exact: true })
    .click();
  await expect(
    dialog.getByText("Исход неизвестен", { exact: true }),
  ).toBeVisible();
  await expect(
    dialog
      .getByRole("region", { name: "Почтовые операции" })
      .getByRole("combobox"),
  ).toHaveCount(0);
  const [callback] = await Promise.all([
    page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === "/api/v1/session/callback" &&
        response.request().method() === "POST",
      { timeout: 15_000 },
    ),
    dialog
      .getByRole("button", { name: "Подтвердить через OIDC", exact: true })
      .click(),
  ]);
  expect(callback.ok()).toBe(true);
  // При возврате от IdP браузер заново загружает приложение.
  await expect(page).toHaveURL((url) => url.pathname === "/integrations", {
    timeout: 15_000,
  });
  expect(oidc.confirmations()).toBe(1);
  expect(oidc.stages).toEqual([
    "/api/v1/session/authorization",
    "/authorize",
    "/api/v1/session/callback",
  ]);
  if (process.env.KODEX_SYNTHETIC_DIAGNOSTICS === "1")
    await sampleBrowserDiagnostics(page, "AFTER_OIDC");
  await expect(
    dialog.getByText("Исход неизвестен", { exact: true }),
  ).toBeVisible();
  await expect(
    dialog.getByRole("button", { name: "Зафиксировать решение", exact: true }),
  ).toBeDisabled();
  expect(decisions).toBe(0);
  // Другая вкладка видит ту же cookie после OIDC, но ей не выдавался
  // допуск для подтверждения. Проверяем, что она перечитает сеанс сама.
  const peer = checkOtherTab ? await page.context().newPage() : undefined;
  if (peer) {
    await peer.goto("/");
    await expect(peer.locator("header .realtime-status")).toHaveAttribute(
      "data-presentation-state",
      "live",
    );
    await page.bringToFront();
  }
  if (process.env.KODEX_SYNTHETIC_DIAGNOSTICS === "1")
    await sampleBrowserDiagnostics(page, "BEFORE_SELECT");
  await dialog
    .getByRole("region", { name: "Почтовые операции" })
    .getByRole("combobox")
    .selectOption("NO_EFFECT_CONFIRMED");
  if (process.env.KODEX_SYNTHETIC_DIAGNOSTICS === "1")
    await sampleBrowserDiagnostics(page, "AFTER_SELECT");
  await dialog
    .getByLabel("Примечание", { exact: true })
    .fill("Synthetic owner decision");
  await dialog
    .getByRole("button", { name: "Зафиксировать решение", exact: true })
    .click();
  expect(decisions).toBe(0);
  const recheck = peer?.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/v1/session" &&
      response.request().method() === "GET",
  );
  await page
    .getByRole("dialog", { name: "Решение владельца", exact: true })
    .getByRole("button", { name: "Зафиксировать решение", exact: true })
    .click();
  await expect(
    dialog.getByText("decision_synthetic / v1", { exact: true }),
  ).toBeVisible();
  await expect(
    dialog.getByText("Исход неизвестен", { exact: true }),
  ).toBeVisible();
  await expect(
    dialog.getByRole("button", { name: "Зафиксировать решение", exact: true }),
  ).toHaveCount(0);
  if (peer && recheck) {
    expect((await recheck).ok()).toBe(true);
    await expect(
      peer.getByRole("heading", { name: "Вход в Kodex", exact: true }),
    ).toBeVisible();
    await expect(peer.locator("header .realtime-status")).toHaveCount(0);
    await expect(
      dialog.getByText("decision_synthetic / v1", { exact: true }),
    ).toBeVisible();
    await peer.close();
  }
  expect(decisions).toBe(1);
  expect(await page.evaluate(() => document.cookie)).toContain(
    `__Host-kodex-csrf=${oidc.replacementCsrf}`,
  );
  expect(
    await page.evaluate(() =>
      sessionStorage.getItem("kodex.email.reconciliation-attempts"),
    ),
  ).toBeNull();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
  await page.evaluate(() => window.scrollTo(0, 0));
  await capture();
  await dialog
    .getByRole("button", { name: "Закрыть", exact: true })
    .last()
    .click();
}
