import { expect, test, type Page, type WebSocketRoute } from "@playwright/test";
import type {
  BootstrapState,
  ReleaseUpdateStatus,
} from "../src/shared/api/generated/openapi/types.gen";
import {
  installSyntheticCsrf,
  syntheticBrowserSession,
} from "./fixtures/browser-session";
import {
  handleSyntheticRuntimeRequest,
  forwardSyntheticStaticRequest,
} from "./synthetic-runtime-route";

const sourceSHA = "a".repeat(40);
const marker = "synthetic-local-bundle-only";
const tag = "v1.2.3";
const files = [
  {
    name: "release-manifest.json",
    mimeType: "application/json",
    buffer: Buffer.from(JSON.stringify({ marker })),
  },
  {
    name: "release-manifest.sig",
    mimeType: "application/octet-stream",
    buffer: Buffer.alloc(64, 7),
  },
  {
    name: "release-lock.json",
    mimeType: "application/json",
    buffer: Buffer.from("{}"),
  },
];
async function install(page: Page, allowed = true) {
  const bootstrap: BootstrapState = {
    organizationRef: "org_release",
    initialized: true,
    onboardingComplete: true,
    webOnlyReady: true,
    speechTranscription: { available: false, reason: "STT_NOT_CONFIGURED" },
    assistant: {
      ref: "assistant_release",
      version: 1,
      name: "Kodex",
      system: true,
      removable: false,
      corePromptRevision: "1",
      ownerInstructions: "",
      runtimeState: "READY",
      readinessSummary: "",
      nextActions: [],
    },
    currentUser: { ref: "user_release", displayName: "Пользователь" },
    platformRole: "OWNER",
    nextActions: allowed ? ["EDIT"] : [],
  };
  const report: ReleaseUpdateStatus = {
    status: "SAME_SCHEMA_CANDIDATE",
    channel: "stable",
    currentTag: "v1.2.2",
    candidateTag: tag,
    checkedAt: new Date(Date.now() - 10_000).toISOString(),
  };
  const failures: string[] = [];
  let watch: { socket: WebSocketRoute; requestRef: string } | undefined;
  const reads: Record<string, unknown> = {
    "/branding": { version: 1 },
    "/session": syntheticBrowserSession(),
    "/bootstrap": bootstrap,
    "/system-assistant": bootstrap.assistant,
    "/assistant-conversations": { items: [] },
    "/projects": { items: [], nextActions: [] },
    ...(allowed
      ? {
          "/administration": {
            profile: "WEB_ONLY",
            coreReady: true,
            coreSummary: "",
            observedAt: report.checkedAt,
            assistant: bootstrap.assistant,
            optionalAdapters: [],
            incidents: [],
            releaseUpdate: report,
          },
        }
      : {}),
  };
  function localInput(data: string) {
    if (
      data.includes(marker) ||
      data.includes(sourceSHA) ||
      data.includes("release-manifest.json")
    )
      failures.push("Unexpected release data");
  }
  page.on("pageerror", () => failures.push("Page error"));
  page.on("console", (msg) => {
    localInput(msg.text());
    if (msg.type() === "error") failures.push("Console error");
  });
  await installSyntheticCsrf(page.context(), "s");
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    localInput(request.url() + (request.postData() ?? ""));
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (!url.pathname.startsWith("/api/"))
      return forwardSyntheticStaticRequest(route);
    const path = url.pathname.slice("/api/v1".length);
    if (request.method() === "POST" && path === "/session/ticket")
      return route.fulfill({
        json: {
          ticket: "t".repeat(43),
          expiresAt: new Date(Date.now() + 30000).toISOString(),
        },
      });
    if (request.method() === "GET" && Object.hasOwn(reads, path))
      return route.fulfill({ json: reads[path], headers: { ETag: '"1"' } });
    failures.push(request.method() + " " + path);
    return route.fulfill({
      status: 501,
      json: { code: "UNHANDLED_SYNTHETIC_API" },
    });
  });
  await page.routeWebSocket("**/*", (socket) => {
    socket.onMessage((data) => {
      localInput(String(data));
      const { type, requestRef } = JSON.parse(String(data)) as {
        type: string;
        requestRef: string;
      };
      if (type === "SESSION_RESUME") {
        const stream = {
          streamKind: "PLATFORM",
          streamRef: "PLATFORM",
          cursor: 0,
        };
        socket.send(
          JSON.stringify({
            ...stream,
            type: "PLATFORM_READY",
            requestRef,
            availableKinds: [],
          }),
        );
        socket.send(
          JSON.stringify({
            type: "SESSION_READY",
            requestRef,
            releaseUpdateWatch: true,
            streams: [stream],
          }),
        );
      }
      if (type === "WATCH_RELEASE_UPDATE") {
        if (!allowed) failures.push("Unexpected release subscription");
        watch = { socket, requestRef };
        send(report);
      }
    });
  });
  function send(next: ReleaseUpdateStatus | null) {
    if (!watch) throw new Error("Missing release subscription");
    watch.socket.send(
      JSON.stringify({
        type: "RELEASE_UPDATE_WATCH_STATUS",
        requestRef: watch.requestRef,
        ...(next
          ? { outcome: "READY", report: next }
          : { outcome: "FORBIDDEN" }),
      }),
    );
  }
  return { failures, send, watching: () => Boolean(watch) };
}

test("подпись проверяется локально, отчёт и права обновляются в открытой вкладке", async ({
  page,
}) => {
  const { failures, send, watching } = await install(page);
  await page.goto("/administration");
  await expect.poll(watching).toBe(true);
  const panel = page.locator(".release-bundle");
  await panel.getByText("Проверить файлы релиза", { exact: true }).click();
  await expect(panel.getByText(tag, { exact: true })).toBeVisible();
  const sha = panel.getByLabel("Коммит тега");
  const selection = panel.getByLabel("Три файла релиза");
  const check = panel.getByRole("button", {
    name: "Проверить подпись и файлы",
  });
  const alert = panel.getByRole("alert");
  await check.click();
  await expect(alert).toContainText("Проверьте точное имя тега");
  await sha.fill(sourceSHA);
  await selection.setInputFiles(files.slice(1));
  await check.click();
  await expect(alert).toContainText("Проверьте имена");
  await selection.setInputFiles(files);
  await check.click();
  await expect(alert).toContainText("Подпись издателя не подтверждена");
  await page.setViewportSize({ width: 360, height: 800 });
  await expect
    .poll(() =>
      panel.evaluate((element) => element.scrollWidth - element.clientWidth),
    )
    .toBeLessThanOrEqual(1);
  send({
    status: "STALE_CHECK",
    channel: "stable",
    checkedAt: new Date(Date.now() - 7300000).toISOString(),
  });
  await expect(panel.getByRole("status")).toContainText("Отчёт изменился");
  await expect(sha).toHaveValue("");
  await expect(selection).toHaveValue("");
  await expect(alert).toHaveCount(0);
  const manual = panel.getByLabel("Ожидаемый тег");
  await manual.fill(tag);
  await sha.fill(sourceSHA);
  await selection.setInputFiles(files);
  await check.click();
  await expect(alert).toContainText("Подпись издателя не подтверждена");
  await panel.getByRole("button", { name: "Сбросить" }).click();
  await expect(manual).toHaveValue("");
  await expect(selection).toHaveValue("");
  await expect(alert).toHaveCount(0);
  send(null);
  await expect(panel).toHaveCount(0);
  expect(failures).toEqual([]);
});

test("нет проверки и подписки без права управления организацией", async ({
  page,
}) => {
  const { failures } = await install(page, false);
  await page.goto("/administration");
  await expect(
    page.getByText("Недостаточно прав", { exact: true }),
  ).toBeVisible();
  await expect(page.locator(".release-bundle")).toHaveCount(0);
  expect(failures).toEqual([]);
});

test("отмена исключает возврат запоздалой ошибки и разрешает повторную проверку", async ({
  page,
}) => {
  const { failures, watching } = await install(page);
  await page.goto("/administration");
  await expect.poll(watching).toBe(true);
  const panel = page.locator(".release-bundle");
  await panel.locator("summary").click();
  const sha = panel.getByLabel("Коммит тега");
  const selection = panel.getByLabel("Три файла релиза");
  await sha.fill(sourceSHA);
  await selection.setInputFiles(files);
  // Задерживаем чтение одного синтетического файла до действия пользователя.
  await page.evaluate(() => {
    // WebKit может выдать другой объект File при повторном обращении к FileList.
    let firstRead = true;
    File.prototype.arrayBuffer = function (this: File) {
      if (!firstRead || this.name !== "release-manifest.json")
        return Blob.prototype.arrayBuffer.call(this);
      firstRead = false;
      return new Promise<ArrayBuffer>((_, reject) => {
        window.addEventListener(
          "release-test-read",
          () => reject(new Error("Late file failure")),
          { once: true },
        );
      });
    };
  });
  const button = panel.getByRole("button", {
    name: "Проверить подпись и файлы",
  });
  await button.click();
  await expect(button).toBeDisabled();
  const cancel = panel.getByRole("button", { name: "Отменить" });
  await expect(cancel).toBeVisible();
  await cancel.click();
  await page.evaluate(async () => {
    window.dispatchEvent(new Event("release-test-read"));
    await new Promise((resolve) => window.setTimeout(resolve, 0));
  });
  await expect(panel.getByRole("alert")).toHaveCount(0);
  await expect(sha).toHaveValue("");
  await expect(selection).toHaveValue("");
  await sha.fill(sourceSHA);
  await selection.setInputFiles(files);
  await button.click();
  await expect(panel.getByRole("alert")).toContainText(
    "Подпись издателя не подтверждена",
  );
  await panel.locator("summary").click();
  await expect(selection).toHaveValue("");
  await expect(sha).toHaveValue("");
  expect(failures).toEqual([]);
});
