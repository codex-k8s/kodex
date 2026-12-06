import { expect, test, type Page } from "@playwright/test";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";

async function prepareLoginPage(page: Page, initiallyAssigned: boolean) {
  const api: string[] = [];
  const failures: string[] = [];
  let assigned = initiallyAssigned;
  let authenticated = false;
  let authorizationCount = 0;
  let initialRouteModuleRequested = false;
  let releaseInitialRouteModule: () => void = () => undefined;
  const waitForAuthorization = new Promise<void>((resolve) => {
    releaseInitialRouteModule = resolve;
  });
  const now = Date.now();
  const session = {
    generation: "11111111-1111-4111-8111-111111111111",
    version: 1,
    sessionRevision: 7,
    serverTime: new Date(now).toISOString(),
    expiresAt: new Date(now + 600_000).toISOString(),
    accessExpiresAt: new Date(now + 600_000).toISOString(),
    absoluteExpiresAt: new Date(now + 1_200_000).toISOString(),
    renewAfter: new Date(now + 300_000).toISOString(),
    renewalMode: "REAUTHENTICATION",
  };
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (
      url.origin === "https://identity.invalid" &&
      url.pathname === "/authorize"
    ) {
      const state = url.searchParams.get("state");
      if (!state) throw new Error("Synthetic authorization requires state");
      const callback = new URL("https://kodex.test/auth/callback");
      callback.searchParams.set("code", "synthetic-code");
      callback.searchParams.set("state", state);
      await route.fulfill({
        contentType: "text/html",
        body: `<!doctype html><script>location.replace(${JSON.stringify(callback.href)})</script>`,
      });
      return;
    }
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (!url.pathname.startsWith("/api/")) {
      if (
        initiallyAssigned &&
        !authenticated &&
        /^\/assets\/IntegrationsPage-[A-Za-z0-9_-]+\.js$/.test(url.pathname)
      ) {
        initialRouteModuleRequested = true;
        await waitForAuthorization;
      }
      await forwardSyntheticStaticRequest(route);
      return;
    }
    api.push(url.pathname);
    if (url.pathname === "/api/v1/session/authorization") {
      authorizationCount++;
      releaseInitialRouteModule();
      const state = String(authorizationCount).repeat(43);
      await route.fulfill({
        json: {
          authorizationUrl: `https://identity.invalid/authorize?state=${state}`,
        },
      });
      return;
    }
    if (url.pathname === "/api/v1/session/callback") {
      authenticated = assigned;
      await route.fulfill(
        assigned
          ? { headers: { etag: '"7"' }, json: session }
          : {
              status: 403,
              json: {
                status: 403,
                code: "OIDC_ACCESS_PENDING",
                retryable: false,
              },
            },
      );
      return;
    }
    if (!authenticated) {
      await route.fulfill({
        status: 401,
        json: { status: 401, code: "UNAUTHENTICATED" },
      });
      return;
    }
    if (url.pathname === "/api/v1/bootstrap") {
      await route.fulfill({
        headers: { etag: '"7"' },
        json: {
          organizationRef: "org_first_access",
          initialized: true,
          onboardingComplete: true,
          webOnlyReady: true,
          assistant: { displayName: "Kodex", nextActions: [] },
          currentUser: {
            displayName: "Synthetic reader",
            ref: "usr_first_access",
          },
          platformRole: "MEMBER",
          nextActions: [],
          speechTranscription: { available: false, reason: "STT_DISABLED" },
        },
      });
      return;
    }
    if (url.pathname === "/api/v1/session") {
      await route.fulfill({ headers: { etag: '"7"' }, json: session });
      return;
    }
    if (request.method() === "GET") {
      await route.fulfill({ json: { items: [], total: 0 } });
      return;
    }
    await route.fulfill({
      status: 503,
      json: { status: 503, code: "UNAVAILABLE", retryable: false },
    });
  });
  return {
    api,
    failures,
    get authorizationCount() {
      return authorizationCount;
    },
    get initialRouteModuleRequested() {
      return initialRouteModuleRequested;
    },
    allowAccess() {
      assigned = true;
    },
  };
}

test("first OIDC login waits for an assignment before loading the workspace", async ({
  page,
}, testInfo) => {
  const login = await prepareLoginPage(page, false);
  await page.goto("/organization/role-images");
  await page.getByRole("button", { name: "Войти", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Учётная запись создана" }),
  ).toBeVisible();
  await expect(
    page.getByText("Обратитесь к администратору, чтобы получить доступ."),
  ).toBeVisible();
  await expect(page.locator(".app-shell, .problem-notice")).toHaveCount(0);
  expect(
    login.api.slice(login.api.indexOf("/api/v1/session/callback")),
  ).toEqual(["/api/v1/session/callback"]);
  await page.screenshot({
    path: testInfo.outputPath("first-access-pending.png"),
  });

  login.allowAccess();
  await page.getByRole("button", { name: "Проверить доступ" }).click();
  await expect(page.locator(".app-shell")).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Учётная запись создана" }),
  ).toHaveCount(0);
  await expect(page).toHaveURL("https://kodex.test/");
  expect(login.authorizationCount).toBe(2);
  expect(login.failures).toEqual([]);
  await page.unrouteAll({ behavior: "wait" });
});

test("OIDC login returns to the requested integration section", async ({
  page,
}) => {
  const login = await prepareLoginPage(page, true);
  await page.goto("/integrations?section=grants", {
    waitUntil: "domcontentloaded",
  });
  await expect.poll(() => login.initialRouteModuleRequested).toBe(true);
  await page.getByRole("button", { name: "Войти", exact: true }).click();
  await expect(page.locator(".app-shell")).toBeVisible();
  await expect(page).toHaveURL(
    "https://kodex.test/integrations?section=grants",
  );
  expect(login.authorizationCount).toBe(1);
  expect(login.failures).toEqual([]);
  await page.unrouteAll({ behavior: "wait" });
});
