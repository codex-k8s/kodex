import { expect, test } from "@playwright/test";
import { syntheticBrowserSession } from "./fixtures/browser-session";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";

test("глобальный поиск ждёт ответ текущего запроса перед пустым состоянием", async ({
  page,
}) => {
  const failures: string[] = [];
  const searches: string[] = [];
  const session = syntheticBrowserSession();
  const assistant = {
    ref: "assistant_search_fixture",
    version: 1,
    name: "Kodex",
    system: true,
    removable: false,
    corePromptRevision: "1",
    ownerInstructions: "",
    runtimeState: "READY",
    readinessSummary: "",
    nextActions: [],
  };
  const responses: Record<string, unknown> = {
    "/api/v1/session": session,
    "/api/v1/bootstrap": {
      organizationRef: "org_search_fixture",
      initialized: true,
      onboardingComplete: true,
      webOnlyReady: true,
      assistant,
      currentUser: {
        ref: "user_search_fixture",
        displayName: "Тестовый владелец",
      },
      platformRole: "OWNER",
      speechTranscription: { available: false, reason: "STT_NOT_CONFIGURED" },
      nextActions: [],
    },
    "/api/v1/branding": { version: 1, canEdit: true },
    "/api/v1/projects": { items: [], nextActions: [] },
    "/api/v1/system-assistant": assistant,
  };
  const result = {
    kind: "PROJECT",
    ref: "prj_search_fixture",
    projectRef: "prj_search_fixture",
    title: "Найденный проект",
    subtitle: "",
    state: "ACTIVE",
    updatedAt: "2026-12-01T10:00:00Z",
  };
  let releaseResult!: () => void;
  const waitForResult = new Promise<void>((resolve) => {
    releaseResult = resolve;
  });
  await page.routeWebSocket("wss://kodex.test/**", () => {});
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (!url.pathname.startsWith("/api/")) {
      await forwardSyntheticStaticRequest(route);
      return;
    }
    if (request.method() === "GET" && url.pathname === "/api/v1/search") {
      const query = url.searchParams.get("query") ?? "";
      searches.push(query);
      if (query === "Найденный") {
        await waitForResult;
        await route.fulfill({ json: { items: [result], total: 1 } });
      } else {
        expect(query).toBe("Пустой запрос");
        await route.fulfill({ json: { items: [], total: 0 } });
      }
      return;
    }
    if (request.method() === "GET" && Object.hasOwn(responses, url.pathname)) {
      await route.fulfill({
        headers: { etag: '"1"' },
        json: responses[url.pathname],
      });
      return;
    }
    if (
      request.method() === "POST" &&
      url.pathname === "/api/v1/session/ticket"
    ) {
      await route.fulfill({
        json: {
          ticket: "t".repeat(43),
          expiresAt: new Date(Date.now() + 30_000).toISOString(),
        },
        headers: { "Cache-Control": "no-store" },
      });
      return;
    }
    failures.push(request.method() + " " + url.pathname);
    await route.abort();
  });

  await page.goto("/projects");
  await expect(page.getByRole("heading", { name: "Проекты" })).toBeVisible();
  const field = page.locator("#global-search");
  const popup = page.locator("#global-search-results");
  const loading = popup.getByRole("status");
  const empty = popup.getByText("Ничего не найдено");
  await field.fill("Я");
  await expect(popup.getByText("Введите минимум два символа")).toBeVisible();
  expect(searches).toEqual([]);

  const beforeRequest = await field.evaluate((element) => {
    if (!(element instanceof HTMLInputElement))
      throw new Error("Missing search field");
    element.value = "Найденный";
    element.dispatchEvent(new Event("input", { bubbles: true }));
    return Promise.resolve().then(() => ({
      busy: document.querySelector('#global-search-results [role="status"]')
        ?.textContent,
      empty: document
        .querySelector("#global-search-results")
        ?.textContent.includes("Ничего не найдено"),
    }));
  });
  try {
    expect(beforeRequest.busy?.trim()).toBe("Загрузка…");
    expect(beforeRequest.empty).toBe(false);
    await expect.poll(() => searches).toEqual(["Найденный"]);
    await expect(loading).toBeVisible();
    await expect(empty).toHaveCount(0);
  } finally {
    releaseResult();
  }
  await expect(
    popup.getByRole("link", { name: /Найденный проект/ }),
  ).toHaveAttribute("href", "/projects/prj_search_fixture");

  await field.fill("Пустой запрос");
  await field.press("Enter");
  await expect(empty).toBeVisible();
  expect(searches).toEqual(["Найденный", "Пустой запрос"]);
  await field.press("Escape");
  await expect(popup).toHaveCount(0);
  await expect(field).toBeFocused();
  expect(failures).toEqual([]);
});
