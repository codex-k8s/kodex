import { createHash } from "node:crypto";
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
// Метка локального файла в этом тесте не зависит от версии миграции поставки.
const syntheticHead = 20000101000100;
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
  let platform: { socket: WebSocketRoute; requestRef: string } | undefined;
  const snapshots: boolean[] = [];
  let latest = report;
  let subscriptions = 0;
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
      data.includes("release-manifest.json") ||
      data.includes("installation-release.json") ||
      data.includes(String(syntheticHead)) ||
      data.includes("e".repeat(64))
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
      const { type, requestRef, platformSnapshotRequired } = JSON.parse(
        String(data),
      ) as {
        type: string;
        requestRef: string;
        platformSnapshotRequired: boolean;
      };
      if (type === "SESSION_RESUME") {
        platform = { socket, requestRef };
        snapshots.push(platformSnapshotRequired);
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
            ...(platformSnapshotRequired ? { availableKinds: [] } : {}),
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
        subscriptions++;
        send(latest);
      }
    });
  });
  function send(next: ReleaseUpdateStatus | "UNAVAILABLE" | null) {
    if (!watch) throw new Error("Missing release subscription");
    if (next && next !== "UNAVAILABLE") latest = next;
    watch.socket.send(
      JSON.stringify({
        type: "RELEASE_UPDATE_WATCH_STATUS",
        requestRef: watch.requestRef,
        ...(next && next !== "UNAVAILABLE"
          ? { outcome: "READY", report: next }
          : { outcome: next ?? "FORBIDDEN" }),
      }),
    );
  }
  async function restart(code: 1012 | 1000 = 1012) {
    if (!watch) throw new Error("Missing release subscription");
    await watch.socket.close({
      code,
      reason: code === 1000 ? "" : "SYNTHETIC_SERVER_RESTART",
    });
  }
  function platformUnavailable() {
    if (!platform) throw new Error("Missing platform subscription");
    platform.socket.send(
      JSON.stringify({
        type: "STREAM_PROBLEM",
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        requestRef: platform.requestRef,
        cursor: 0,
        status: 503,
        code: "PLATFORM_UNAVAILABLE",
        title: "Недоступно",
        retryable: true,
      }),
    );
  }
  return {
    failures,
    send,
    watching: () => Boolean(watch),
    restart,
    platformUnavailable,
    snapshots,
    subscriptions: () => subscriptions,
    report,
  };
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
  await expect(panel.locator(".release-images")).toHaveCount(0);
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
  await panel.getByText("Выбрать старший тег из файла").click();
  const tags = panel.getByLabel("Список тегов");
  await tags.setInputFiles({
    name: "tags.json",
    mimeType: "application/json",
    buffer: Buffer.from(
      JSON.stringify(["v2.0.0-rc.2", tag, "v2.0.0-rc.10", "v3.0.0-beta.1"]),
    ),
  });
  const useTag = panel.getByRole("button", { name: "Подставить тег" });
  await expect(useTag).toContainText(tag);
  await panel.getByLabel("Канал для списка тегов").selectOption("rc");
  await expect(useTag).toContainText("v2.0.0-rc.10");
  await panel.getByLabel("Канал для списка тегов").selectOption("stable");
  await useTag.click();
  await expect(manual).toHaveValue(tag);
  await expect(tags).toHaveValue("");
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

// WebKit может выдать другой объект File при повторном обращении к FileList.
// Задерживаем только первое чтение синтетического файла до действия пользователя.
async function delayRead(page: Page, name: string, fail: boolean) {
  await page.evaluate(
    ({ name, fail }) => {
      let firstRead = true;
      File.prototype.arrayBuffer = function (this: File) {
        if (!firstRead || this.name !== name)
          return Blob.prototype.arrayBuffer.call(this);
        firstRead = false;
        return new Promise<ArrayBuffer>((resolve, reject) => {
          window.addEventListener(
            "release-test-read",
            () => {
              if (fail) reject(new Error("Late file failure"));
              else resolve(Blob.prototype.arrayBuffer.call(this));
            },
            { once: true },
          );
        });
      };
    },
    { name, fail },
  );
}
async function completeRead(page: Page) {
  await page.evaluate(async () => {
    window.dispatchEvent(new Event("release-test-read"));
    await new Promise((resolve) => window.setTimeout(resolve, 0));
  });
}

test("отмена исключает возврат запоздалой ошибки и разрешает повторную проверку", async ({
  page,
}) => {
  const { failures, watching } = await install(page);
  await page.goto("/administration");
  await expect.poll(watching).toBe(true);
  const panel = page.locator(".release-bundle");
  await panel.locator(":scope > summary").click();
  const sha = panel.getByLabel("Коммит тега");
  const selection = panel.getByLabel("Три файла релиза");
  await sha.fill(sourceSHA);
  await selection.setInputFiles(files);
  await delayRead(page, "release-manifest.json", true);
  const button = panel.getByRole("button", {
    name: "Проверить подпись и файлы",
  });
  await button.click();
  await expect(button).toBeDisabled();
  const cancel = panel.getByRole("button", { name: "Отменить" });
  await expect(cancel).toBeVisible();
  await cancel.click();
  await completeRead(page);
  await expect(panel.getByRole("alert")).toHaveCount(0);
  await expect(sha).toHaveValue("");
  await expect(selection).toHaveValue("");
  await sha.fill(sourceSHA);
  await selection.setInputFiles(files);
  await button.click();
  await expect(panel.getByRole("alert")).toContainText(
    "Подпись издателя не подтверждена",
  );
  await panel.locator(":scope > summary").click();
  await expect(selection).toHaveValue("");
  await expect(sha).toHaveValue("");
  expect(failures).toEqual([]);
});

test("снимок установки читается локально и перестаёт действовать при смене отчёта", async ({
  page,
}) => {
  const { failures, send, watching } = await install(page);
  await page.goto("/administration");
  await expect.poll(watching).toBe(true);
  const panel = page.locator(".release-bundle");
  await panel.getByText("Проверить файлы релиза", { exact: true }).click();
  const comparison = panel.locator(".installation-check");
  const open = comparison.locator("summary");
  await open.click();
  const input = comparison.getByLabel("Снимок установки", { exact: true });
  const read = comparison.getByRole("button", { name: "Прочитать снимок" });
  const table = comparison.getByRole("table");
  const error = comparison.getByRole("alert");
  const file = (current: string | null) => ({
    name: "installation-release.json",
    mimeType: "application/json",
    buffer: Buffer.from(
      JSON.stringify(
        {
          profile: "web-only",
          tag: current,
          schemaHeads: {
            "control-plane": syntheticHead,
            "internal-rpc-authority": 11,
            "email-bridge": 3,
          },
        },
        null,
        2,
      ) + "\n",
    ),
  });
  await read.click();
  await expect(error).toContainText("Проверьте имя и формат");
  await input.setInputFiles(file("v1.2.1"));
  await read.click();
  await expect(error).toContainText("расходятся с отчётом");
  const installed = file("v1.2.2");
  await input.setInputFiles(installed);
  const expected = comparison.getByLabel("Ожидаемый SHA-256 снимка");
  await expected.fill("e".repeat(64));
  await read.click();
  await expect(error).toContainText("отличается от ожидаемого");
  await expect(table).toHaveCount(0);
  await expected.fill(
    createHash("sha256").update(installed.buffer).digest("hex"),
  );
  await read.click();
  await expect(comparison).toContainText("SHA-256 снимка совпал");
  await expect(table).toContainText("v1.2.2");
  await expect(table).toContainText(String(syntheticHead));
  await expect(panel.locator(".release-previous, .release-output")).toHaveCount(
    0,
  );
  await expect(comparison.locator("code")).toHaveText(
    createHash("sha256").update(installed.buffer).digest("hex"),
  );
  await expect(comparison.getByRole("status")).toContainText(
    "Прочитан локальный снимок",
  );
  await page.setViewportSize({ width: 360, height: 800 });
  await expect
    .poll(() =>
      comparison.evaluate(
        (element) => element.scrollWidth - element.clientWidth,
      ),
    )
    .toBeLessThanOrEqual(1);
  send({ status: "NOT_CHECKED" });
  await expect(panel.getByRole("status")).toContainText("Отчёт изменился");
  await expect(table).toHaveCount(0);
  await open.click();
  await expect(input).toHaveValue("");
  await expect(expected).toHaveValue("");
  await input.setInputFiles(file(null));
  await expect(
    panel.getByText("Отчёт изменился", { exact: false }),
  ).toHaveCount(0);
  await read.click();
  await expect(table).toContainText("Неизвестен");
  await expect(comparison).toContainText("без актуального отчёта");
  await comparison.getByRole("button", { name: "Очистить снимок" }).click();
  await expect(input).toHaveValue("");
  await expect(table).toHaveCount(0);
  await delayRead(page, installed.name, false);
  await input.setInputFiles(installed);
  await read.click();
  await expect(read).toBeDisabled();
  await comparison.getByRole("button", { name: "Отменить сверку" }).click();
  await completeRead(page);
  await expect(table).toHaveCount(0);
  await expect(input).toHaveValue("");
  await input.setInputFiles(installed);
  await read.click();
  await expect(table).toBeVisible();
  send(null);
  await expect(panel).toHaveCount(0);
  expect(failures).toEqual([]);
});

test("ручной выбор скрыт при обрыве связи, возвращается после разрешённого ответа и стирается при отзыве", async ({
  page,
}) => {
  const {
    watching,
    failures,
    send,
    subscriptions,
    restart,
    platformUnavailable,
    snapshots,
  } = await install(page);
  await page.goto("/administration");
  await expect.poll(watching).toBe(true);
  const local = { status: "NOT_CHECKED" } as const;
  send(local);
  const panel = page.locator(".release-bundle");
  await panel.locator(":scope > summary").click();
  const manual = panel.getByLabel("Ожидаемый тег");
  const source = panel.getByLabel("Коммит тега");
  const selected = panel.getByLabel("Три файла релиза");
  const snapshot = panel.locator(".installation-check");
  const snapshotFile = snapshot.getByLabel("Снимок установки", { exact: true });
  await manual.fill("v0.1.0-beta.1");
  await source.fill(sourceSHA);
  await selected.setInputFiles(files);
  await snapshot.locator("summary").click();
  await snapshotFile.setInputFiles({
    name: "installation-release.json",
    mimeType: "application/json",
    buffer: Buffer.from(
      JSON.stringify({
        profile: "web-only",
        tag: null,
        schemaHeads: {
          "control-plane": syntheticHead,
          "internal-rpc-authority": 11,
          "email-bridge": 3,
        },
      }),
    ),
  });
  await snapshot.getByRole("button", { name: "Прочитать снимок" }).click();
  await expect(snapshot.getByRole("table")).toContainText(
    String(syntheticHead),
  );
  async function retained() {
    await expect(manual).toBeVisible();
    await expect(manual).toHaveValue("v0.1.0-beta.1");
    await expect(source).toHaveValue(sourceSHA);
    await expect(selected).toHaveValue(/release-manifest\.json$/u);
    await expect(snapshotFile).toHaveValue(/installation-release\.json$/u);
    await expect(snapshot.getByRole("table")).toContainText(
      String(syntheticHead),
    );
  }
  const pause = page.getByText("Данные скрыты до повторной проверки доступа", {
    exact: false,
  });
  send("UNAVAILABLE");
  await expect(pause).toBeVisible();
  await expect(panel).toHaveCount(0);
  await expect(page.getByText(String(syntheticHead))).toHaveCount(0);
  send(local);
  await retained();
  await restart();
  await expect.poll(subscriptions, { timeout: 10000 }).toBe(2);
  await retained();
  await restart(1000);
  await expect(pause).toBeVisible();
  await expect.poll(subscriptions, { timeout: 10000 }).toBe(3);
  await retained();
  platformUnavailable();
  await expect(pause).toBeVisible();
  await expect.poll(subscriptions, { timeout: 10000 }).toBe(4);
  await retained();
  expect(snapshots).toEqual([true, false, false, true]);
  send("UNAVAILABLE");
  await expect(pause).toBeVisible();
  send(null);
  await expect(pause).toHaveCount(0);
  await expect(panel).toHaveCount(0);
  send(local);
  await panel.locator(":scope > summary").click();
  await expect(manual).toHaveValue("");
  await expect(source).toHaveValue("");
  await expect(selected).toHaveValue("");
  await snapshot.locator("summary").click();
  await expect(snapshotFile).toHaveValue("");
  await expect(snapshot.getByRole("table")).toHaveCount(0);
  expect(failures).toEqual([]);
});

test("нет возврата полей из защищённого отчёта после временной недоступности", async ({
  page,
}) => {
  const { watching, failures, send, report } = await install(page);
  await page.goto("/administration");
  await expect.poll(watching).toBe(true);
  const panel = page.locator(".release-bundle");
  const toggle = panel.locator(":scope > summary");
  await toggle.click();
  const source = panel.getByLabel("Коммит тега");
  await expect(panel.getByText(tag, { exact: true })).toBeVisible();
  await source.fill(sourceSHA);
  send("UNAVAILABLE");
  await expect(
    page.getByText("Когда появится новый отчёт", { exact: false }),
  ).toBeVisible();
  await expect(page.getByText(tag, { exact: true })).toHaveCount(0);
  await expect(panel).toHaveCount(0);
  send(report);
  await toggle.click();
  await expect(source).toHaveValue("");
  await expect(panel.getByText(tag, { exact: true })).toBeVisible();
  expect(failures).toEqual([]);
});
