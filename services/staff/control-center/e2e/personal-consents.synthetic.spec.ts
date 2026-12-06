import { expect, test, type Page } from "@playwright/test";

import type { IntegrationApprovalConsent } from "../src/shared/api/generated/openapi/types.gen";
import {
  installSyntheticCsrf,
  syntheticBrowserSession,
} from "./fixtures/browser-session";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";

const collection = "/api/v1/me/integration-approval-consents";
const consentRef = "ias_" + "7".repeat(32);

async function prepareConsents(page: Page, lostResponse: boolean) {
  const session = syntheticBrowserSession();
  const failures: string[] = [];
  let consent: IntegrationApprovalConsent = {
    ref: consentRef,
    version: 1,
    connectionRef: "int_fixture",
    connectionName: "Учебное подключение",
    capabilityKey: "github.repository.metadata.read",
    agentRef: "agt_fixture",
    rootRunRef: "run_fixture",
    lifetime: "ROOT_RUN",
    state: "ACTIVE",
    scopePaths: ["repository"],
    scopeValuesJSON: JSON.stringify([{ repository: "example/repository" }]),
    maxEffects: 3,
    reservedEffects: 1,
    createdAt: session.serverTime,
    expiresAt: session.expiresAt,
  };
  let reads = 0;
  let writes = 0;
  let finish: () => void = () => undefined;
  const allowResult = new Promise<void>((resolve) => {
    finish = resolve;
  });
  await installSyntheticCsrf(page.context(), "c");
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (!url.pathname.startsWith("/api/")) {
      await forwardSyntheticStaticRequest(route);
    } else if (url.pathname === "/api/v1/session") {
      await route.fulfill({ json: session });
    } else if (url.pathname === "/api/v1/bootstrap") {
      await route.fulfill({
        headers: { etag: '"1"' },
        json: {
          organizationRef: "org_fixture",
          initialized: true,
          onboardingComplete: true,
          webOnlyReady: true,
          assistant: { displayName: "Kodex", nextActions: [] },
          currentUser: { displayName: "Владелец", ref: "usr_fixture" },
          platformRole: "OWNER",
          nextActions: [],
          speechTranscription: { available: false, reason: "STT_DISABLED" },
        },
      });
    } else if (url.pathname === collection && request.method() === "GET") {
      reads++;
      await route.fulfill({ json: { items: [consent] } });
    } else if (
      url.pathname === `${collection}/${consentRef}/revoke` &&
      request.method() === "POST"
    ) {
      writes++;
      expect(request.headers()["if-match"]).toBe('"1"');
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      await allowResult;
      consent = { ...consent, version: 2, state: "REVOKED" };
      await route.fulfill(
        lostResponse
          ? {
              status: 503,
              json: { status: 503, code: "UNAVAILABLE", retryable: true },
            }
          : { headers: { etag: '"2"' }, json: consent },
      );
    } else if (request.method() === "GET") {
      await route.fulfill({ json: { items: [] } });
    } else {
      await route.fulfill({
        status: 503,
        json: { status: 503, code: "UNAVAILABLE" },
      });
    }
  });
  return {
    finish: () => finish(),
    counts: () => ({ reads, writes }),
    failures,
  };
}

for (const outcome of [
  "подтверждение",
  "фокус уже перенесён",
  "ответ потерян",
]) {
  test(`synthetic: отзыв временного разрешения — ${outcome}`, async ({
    page,
  }) => {
    const fixture = await prepareConsents(page, outcome === "ответ потерян");
    try {
      await page.goto("/integrations?section=grants");
      const panel = page
        .getByRole("region", { name: "Мои временные разрешения", exact: true })
        .first();
      const button = panel.getByRole("button", { name: "Отозвать разрешение" });
      await button.focus();
      await page.keyboard.press("Enter");
      await expect.poll(fixture.counts).toEqual({ reads: 1, writes: 1 });
      await expect(button).toBeFocused();
      await expect(button).toHaveAttribute("aria-disabled", "true");
      await page.keyboard.press("Enter");

      const other = panel.locator("tbody details summary");
      if (outcome === "фокус уже перенесён") await other.focus();
      fixture.finish();
      if (outcome === "ответ потерян") {
        await expect(panel.getByRole("alert")).toBeVisible();
        await expect(button).toBeFocused();
        await panel.getByRole("button", { name: "Повторить" }).click();
        await expect.poll(fixture.counts).toEqual({ reads: 2, writes: 1 });
      }

      const status = panel.locator("[data-consent-status]");
      await expect(status).toContainText("Отозвано");
      await expect(button).toHaveCount(0);
      if (outcome === "подтверждение") await expect(status).toBeFocused();
      if (outcome === "фокус уже перенесён") await expect(other).toBeFocused();
      expect(fixture.counts().writes).toBe(1);
      expect(fixture.failures).toEqual([]);
    } finally {
      fixture.finish();
      await page.unrouteAll({ behavior: "wait" });
    }
  });
}
