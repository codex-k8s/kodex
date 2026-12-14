import { expect, test, type WebSocketRoute } from "@playwright/test";
import type {
  IntegrationConnection,
  MattermostSubscription,
  PersonalTelegramDestination,
  TelegramSubscription,
  TelegramSubscriptionInput,
  InteractionDeliveryView,
} from "../src/shared/api/generated/openapi/types.gen";
import { isRecord } from "../src/shared/lib/exact-object";
import { handleSyntheticRuntimeRequest } from "./synthetic-runtime-route";
import { installSyntheticCsrf } from "./fixtures/browser-session";

const connection: IntegrationConnection = {
  ref: "int_fixture01",
  version: 5,
  definitionKey: "telegram",
  credentialPolicy: "PROJECT_SHARED",
  name: "Сервисный бот проекта",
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
function subscription(version: number, enabled: boolean): TelegramSubscription {
  return {
    ref: "tgs_fixture01",
    projectRef: "prj_fixture01",
    connectionRef: connection.ref,
    version,
    enabled,
    canManage: true,
    state: enabled ? "ACTIVE" : "DISABLED",
    eventTypes: ["FINISHED", "FAILED", "HUMAN_GATE"],
    scopeDigest: "b".repeat(64),
    botId: 12345678,
    chatDisplay: "…1234",
    topicDisplay: "NONE",
    expiresAt: "2026-11-15T12:00:00Z",
    updatedAt: "2026-11-14T12:00:00Z",
    maxEffects: 25,
    usedEffects: 0,
  };
}

function unconfiguredMattermost(url: URL) {
  if (
    !/^\/api\/v1\/projects\/prj_fixture\d+\/mattermost-subscription$/u.test(
      url.pathname,
    )
  )
    return undefined;
  const audience = url.searchParams.get("audience");
  expect(["PROJECT", "PERSONAL"]).toContain(audience);
  return { audience, canManage: false };
}
const unknown: InteractionDeliveryView = {
  ref: "idl_fixture01",
  version: 4,
  connectionRef: connection.ref,
  runRef: "run_fixture01",
  gateRef: "",
  eventType: "FINISHED",
  state: "UNKNOWN_OUTCOME",
  attempt: 1,
  retryable: false,
  safeErrorCode: "TELEGRAM_OUTCOME_UNKNOWN",
  createdAt: "2026-11-14T12:00:00Z",
  availableAt: "2026-11-14T12:00:00Z",
  completedAt: "2026-11-14T12:01:00Z",
  receiptRef: "",
};

test("WebSocket обновляет подписку и сохраняет черновик редактора Telegram", async ({
  page,
}) => {
  await installSyntheticCsrf(page.context(), "t");
  const failures: string[] = [];
  let version = 1;
  let reads = 0;
  let watches = 0;
  let current: { socket: WebSocketRoute; requestRef: string } | undefined;
  await page.routeWebSocket("**/session/stream*", (socket) => {
    socket.onMessage((wire) => {
      const message: unknown = JSON.parse(String(wire));
      if (!isRecord(message) || typeof message.requestRef !== "string")
        throw new Error("Synthetic realtime message has no request reference");
      if (message.type === "SESSION_RESUME") {
        socket.send(
          JSON.stringify({
            type: "PLATFORM_READY",
            requestRef: message.requestRef,
            streamKind: "PLATFORM",
            streamRef: "PLATFORM",
            cursor: 0,
            availableKinds: [],
          }),
        );
        socket.send(
          JSON.stringify({
            type: "SESSION_READY",
            requestRef: message.requestRef,
            telegramChannelWatch: true,
            streams: [
              { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
            ],
          }),
        );
      } else if (message.type === "WATCH_TELEGRAM_CHANNEL") {
        expect(message).toMatchObject({
          projectRef: "prj_fixture01",
          audience: "PROJECT",
        });
        current = { socket, requestRef: message.requestRef };
        watches++;
        signal(current, "READY");
      }
    });
  });
  function signal(
    watch: NonNullable<typeof current>,
    status: "READY" | "CHANGED",
  ) {
    watch.socket.send(
      JSON.stringify({
        type: "TELEGRAM_CHANNEL_STATUS",
        requestRef: watch.requestRef,
        projectRef: "prj_fixture01",
        audience: "PROJECT",
        status,
      }),
    );
  }
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (
      url.pathname === "/api/v1/session/ticket" &&
      request.method() === "POST"
    )
      return route.fulfill({
        json: {
          ticket: "t".repeat(43),
          expiresAt: new Date(Date.now() + 30000).toISOString(),
        },
      });
    if (request.method() === "GET") {
      if (url.pathname.endsWith("/telegram-subscription")) {
        reads++;
        return route.fulfill({
          json: { subscription: subscription(version, true), canManage: true },
        });
      }
      if (url.pathname.endsWith("/interaction-deliveries"))
        return route.fulfill({ json: { items: [] } });
      if (url.pathname === "/api/v1/integration-connections")
        return route.fulfill({
          json: { items: [connection], nextPageToken: "" },
        });
    }
    if (url.pathname.startsWith("/api/")) {
      failures.push(`Unexpected request ${url.pathname}`);
      return route.abort();
    }
    return route.fulfill({
      response: await route.fetch({
        url: `http://127.0.0.1:43122${url.pathname}${url.search}`,
      }),
    });
  });
  await page.goto("/e2e/fixtures/telegram-notifications.html?watch=1");
  await expect.poll(() => watches).toBe(1);
  const hours = page.getByLabel("Срок, часов (1–168)");
  await expect(hours).toBeEnabled();
  await hours.fill("24");
  const watch = current;
  if (!watch) throw new Error("Synthetic channel watch did not open");
  const before = reads;
  version = 2;
  signal(watch, "CHANGED");
  await expect.poll(() => reads).toBeGreaterThan(before);
  await expect(page.getByRole("alert")).toContainText("Подписка изменилась");
  await expect(
    page.getByRole("button", { name: "Сохранить изменения" }),
  ).toBeDisabled();
  await expect(hours).toHaveValue("24");
  await watch.socket.close();
  await expect.poll(() => watches).toBe(2);
  await expect(hours).toHaveValue("24");
  expect(failures).toEqual([]);
});

test("форма запуска сохраняет общий и личный каналы по проекту и передаёт точный выбор", async ({
  page,
}) => {
  const first = "prj_fixture01";
  const second = "prj_fixture02";
  const sharedRef = "tgs_project_fixture";
  const personalRef = "tgs_owner_fixture";
  const projectMattermostRef = "mnt_project_fixture";
  const personalMattermostRef = "mnt_owner_fixture";
  const failures: string[] = [];
  const launches: unknown[] = [];
  let channelsAvailable = true;
  await installSyntheticCsrf(page.context(), "t");
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    for (const projectRef of [first, second]) {
      if (
        request.method() === "GET" &&
        url.pathname === `/api/v1/projects/${projectRef}`
      ) {
        await route.fulfill({
          json: {
            ref: projectRef,
            version: 1,
            name: "Тестовый проект",
            purpose: "",
            language: "ru",
            lifecycle: "ACTIVE",
            nextActions: ["CREATE_RUN"],
          },
        });
        return;
      }
      if (
        request.method() === "GET" &&
        url.pathname ===
          `/api/v1/projects/${projectRef}/mattermost-subscription`
      ) {
        const audience = url.searchParams.get("audience");
        expect(["PROJECT", "PERSONAL"]).toContain(audience);
        const personal = audience === "PERSONAL";
        const ref = personal ? personalMattermostRef : projectMattermostRef;
        const mattermost: MattermostSubscription = {
          ref,
          projectRef,
          connectionRef: "int_mattermost_fixture",
          version: 1,
          personal,
          enabled: true,
          state: "ACTIVE",
          eventTypes: ["FINISHED"],
          updatedAt: "2026-11-14T12:00:00Z",
        };
        await route.fulfill({
          json: {
            audience,
            canManage: false,
            ...(projectRef === second && {
              subscription: mattermost,
              launchChannels: [{ ref, kind: "MATTERMOST" }],
            }),
          },
        });
        return;
      }
      if (
        request.method() === "GET" &&
        url.pathname === `/api/v1/projects/${projectRef}/telegram-subscription`
      ) {
        expect(url.search).toBe("");
        if (!channelsAvailable) {
          await route.fulfill({ status: 503, json: { title: "Unavailable" } });
          return;
        }
        await route.fulfill({
          json: {
            canManage: false,
            audience: "PROJECT",
            launchChannels: [{ ref: sharedRef, kind: "TELEGRAM" }],
            personalLaunchSelectionSupported: true,
            personalLaunchChannel: { ref: personalRef, kind: "TELEGRAM" },
          },
        });
        return;
      }
    }
    if (
      request.method() === "GET" &&
      url.pathname === "/api/v1/agents/agt_notification_fixture"
    ) {
      await route.fulfill({
        json: {
          ref: "agt_notification_fixture",
          projectRef: first,
          name: "Тестовый сотрудник",
          version: 1,
          purpose: "",
          enabled: true,
          system: false,
          nextActions: ["LAUNCH"],
        },
      });
      return;
    }
    if (
      request.method() === "GET" &&
      url.pathname === `/api/v1/projects/${first}/run-attachment-eligibility`
    ) {
      await route.fulfill({
        json: {
          projectRef: first,
          targetType: "AGENT",
          targetRef: "agt_notification_fixture",
          eligible: false,
          reason: "AGENT_CAPABILITY_REQUIRED",
          digest: "a".repeat(64),
          runVersion: 0,
        },
      });
      return;
    }
    if (request.method() === "POST" && url.pathname === "/api/v1/runs") {
      launches.push(request.postDataJSON());
      await route.fulfill({
        json: {
          projectRef: first,
          ref: "run_notification_fixture",
          version: 1,
        },
      });
      return;
    }
    if (url.pathname.startsWith("/api/")) {
      failures.push(request.method() + " " + url.pathname);
      await route.abort();
      return;
    }
    await route.fulfill({
      response: await route.fetch({
        url: `http://127.0.0.1:43122${url.pathname}${url.search}`,
      }),
    });
  });

  const fixture = "/e2e/fixtures/telegram-notifications.html?launch=";
  await page.goto(fixture + first);
  const files = page.getByRole("region", { name: "Входные файлы" });
  await expect(
    files.getByText("Не всем исполнителям предоставлена возможность «Файлы»."),
  ).toHaveCount(1);
  await expect(files.getByRole("button")).toHaveCount(0);
  const notifications = page.getByRole("region", { name: "Уведомления" });
  const projectTelegram = notifications.getByRole("checkbox", {
    name: "Telegram проекта",
  });
  const personalTelegram = notifications.getByRole("checkbox", {
    name: "Мой Telegram",
  });
  await notifications.getByText("Дополнительные каналы · выбрано 2").click();
  await expect(projectTelegram).toBeChecked();
  await expect(personalTelegram).toBeChecked();
  await projectTelegram.uncheck();
  await page.reload();
  await notifications.getByText("Дополнительные каналы · выбрано 1").click();
  await expect(projectTelegram).not.toBeChecked();
  await expect(personalTelegram).toBeChecked();

  channelsAvailable = false;
  await page.reload();
  await expect(notifications.getByRole("status")).toContainText(
    "Не удалось восстановить выбор каналов",
  );
  await page
    .getByPlaceholder("Опишите результат, ограничения и критерии готовности")
    .fill("Синтетическое задание");
  await expect(
    page.locator("form.new-run-layout button[type=submit]"),
  ).toBeDisabled();
  expect(launches).toEqual([]);
  channelsAvailable = true;
  await notifications.getByRole("button", { name: "Обновить" }).click();
  await notifications.getByText("Дополнительные каналы · выбрано 1").click();
  await expect(projectTelegram).not.toBeChecked();
  await expect(personalTelegram).toBeChecked();

  await page.goto(fixture + second);
  await notifications.getByText("Дополнительные каналы · выбрано 4").click();
  await expect(projectTelegram).toBeChecked();
  await expect(personalTelegram).toBeChecked();
  const projectMattermost = notifications.getByRole("checkbox", {
    name: "Mattermost · канал проекта",
  });
  const personalMattermost = notifications.getByRole("checkbox", {
    name: "Mattermost · личные сообщения",
  });
  await expect(projectMattermost).toBeChecked();
  await expect(personalMattermost).toBeChecked();
  await personalMattermost.uncheck();
  await page.reload();
  await notifications.getByText("Дополнительные каналы · выбрано 3").click();
  await expect(projectMattermost).toBeChecked();
  await expect(personalMattermost).not.toBeChecked();

  await page.goto(fixture + first);
  await notifications.getByText("Дополнительные каналы · выбрано 1").click();
  await expect(personalTelegram).toBeChecked();
  await page
    .getByPlaceholder("Опишите результат, ограничения и критерии готовности")
    .fill("Синтетическое задание");
  await page.locator("form.new-run-layout button[type=submit]").click();
  await expect
    .poll(() => launches)
    .toEqual([
      expect.objectContaining({
        projectRef: first,
        notificationSelection: {
          channelRefs: [personalRef],
          explicitPersonal: true,
        },
      }),
    ]);
  expect(failures).toEqual([]);
});

for (const width of [1440, 390]) {
  for (const ambiguous of [false, true]) {
    test(`synthetic: Telegram project subscription ${String(width)}px ${ambiguous ? "unknown write" : "configure and revoke"}`, async ({
      page,
      context,
    }) => {
      await page.setViewportSize({ width, height: 844 });
      await context.addCookies([
        {
          name: "__Host-kodex-csrf",
          value: "c".repeat(43),
          url: "https://kodex.test",
          secure: true,
          sameSite: "Strict",
        },
      ]);
      const failures: string[] = [];
      const writes: { input: TelegramSubscriptionInput; version?: string }[] =
        [];
      let value: TelegramSubscription | undefined;
      page.on("pageerror", (error) => failures.push(error.message));
      await page.route("**/*", async (route) => {
        const url = new URL(route.request().url());
        if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
        const mattermost = unconfiguredMattermost(url);
        if (mattermost && route.request().method() === "GET")
          return route.fulfill({ json: mattermost });
        if (
          url.pathname ===
          "/api/v1/projects/prj_fixture01/telegram-subscription"
        ) {
          if (route.request().method() === "GET") {
            await route.fulfill({
              json: {
                canManage: true,
                ...(value ? { subscription: value } : {}),
              },
            });
            return;
          }
          expect(route.request().method()).toBe("PUT");
          const input = route
            .request()
            .postDataJSON() as TelegramSubscriptionInput;
          writes.push({
            input,
            version: route.request().headers()["if-match"],
          });
          expect(route.request().headers()["idempotency-key"]).toBeTruthy();
          expect(route.request().headers()["x-csrf-token"]).toBe(
            "c".repeat(43),
          );
          value = subscription((value?.version ?? 0) + 1, input.enabled);
          if (ambiguous) {
            await route.abort("failed");
            return;
          }
          await route.fulfill({
            json: value,
            headers: {
              ETag: `"${String(value.version)}"`,
              "Cache-Control": "no-store",
            },
          });
          return;
        }
        if (url.pathname === "/api/v1/integration-connections") {
          expect(Object.fromEntries(url.searchParams)).toEqual({
            definitionKey: "telegram",
            pageSize: "20",
          });
          await route.fulfill({
            json: { items: [connection], nextPageToken: "" },
          });
          return;
        }
        if (
          url.pathname ===
          "/api/v1/projects/prj_fixture01/interaction-deliveries"
        ) {
          await route.fulfill({ json: { items: [unknown] } });
          return;
        }
        if (url.pathname.startsWith("/api/")) {
          failures.push("Unexpected API");
          await route.abort();
          return;
        }
        await route.fulfill({
          response: await route.fetch({
            url: `http://127.0.0.1:43122${url.pathname}${url.search}`,
          }),
        });
      });
      await page.goto("/e2e/fixtures/telegram-notifications.html");
      await page.getByText("История доставки", { exact: true }).click();
      await expect(
        page.getByText("Исход неизвестен", { exact: true }),
      ).toBeVisible();
      await expect(
        page.getByText(
          "Доставка могла произойти. Автоматического повтора нет, чтобы не создать дубликат. Изменение настройки не отменяет прежнюю отправку.",
        ),
      ).toBeVisible();
      expect(writes).toHaveLength(0);
      await page.getByRole("button", { name: "Сервисное подключение" }).click();
      await page.getByRole("option", { name: connection.name }).click();
      await page.getByLabel("Срок, часов (1–168)").fill("48");
      await page.getByLabel("Лимит уведомлений (1–10 000)").fill("25");
      await page.getByRole("button", { name: "Сохранить канал" }).click();
      await expect.poll(() => writes.length).toBe(1);
      expect(writes[0]).toEqual({
        input: {
          enabled: true,
          connectionRef: connection.ref,
          eventTypes: ["FINISHED", "FAILED", "HUMAN_GATE"],
          durationSeconds: 172800,
          maxEffects: 25,
        },
        version: undefined,
      });
      if (ambiguous) {
        await expect(
          page.getByText("Результат записи не подтверждён.", { exact: false }),
        ).toBeVisible();
        await expect(
          page.getByRole("button", { name: "Сохранить канал" }),
        ).toBeDisabled();
        await page
          .getByRole("button", { name: "Прочитать состояние заново" })
          .click();
        await expect(
          page.getByText("Бот 12345678, чат …1234, тема NONE", { exact: true }),
        ).toBeVisible();
        expect(writes).toHaveLength(1);
      } else {
        await expect(
          page.getByText("Настройка подтверждена сервером.", { exact: true }),
        ).toBeVisible();
        await page.getByRole("button", { name: "Отключить подписку" }).click();
        await expect(
          page.getByText("Отключена", { exact: true }),
        ).toBeVisible();
        expect(writes[1]).toEqual({
          input: { enabled: false },
          version: '"1"',
        });
      }
      await expect(page.locator("body")).not.toContainText(
        "telegramNotifications.",
      );
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth,
        ),
      ).toBe(true);
      await page
        .getByRole("button", { name: "Сменить synthetic owner" })
        .click();
      await expect(
        page.getByText("Бот 12345678, чат …1234, тема NONE", { exact: true }),
      ).toHaveCount(0);
      expect(failures).toEqual([]);
    });
  }
}

test("synthetic: channels create independent project and personal subscriptions without default limits", async ({
  page,
  context,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await context.addCookies([
    {
      name: "__Host-kodex-csrf",
      value: "c".repeat(43),
      url: "https://kodex.test",
      secure: true,
      sameSite: "Strict",
    },
  ]);
  const failures: string[] = [];
  const project = {
    ref: "prj_fixture01",
    name: "Команда уведомлений",
    lifecycle: "ACTIVE",
    nextActions: ["EDIT"],
    activeRunCount: 0,
    pendingGateCount: 0,
  };
  const values = new Map<string, TelegramSubscription>();
  const writes: TelegramSubscriptionInput[] = [];
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    const mattermost = unconfiguredMattermost(url);
    if (mattermost && route.request().method() === "GET")
      return route.fulfill({ json: mattermost });
    if (url.pathname === "/api/v1/projects")
      return route.fulfill({ json: { items: [project] } });
    if (url.pathname === `/api/v1/projects/${project.ref}`)
      return route.fulfill({ json: project });
    if (url.pathname === "/api/v1/integration-connections")
      return route.fulfill({
        json: { items: [connection], nextPageToken: "" },
      });
    const audience =
      url.searchParams.get("audience") === "PERSONAL" ? "PERSONAL" : "PROJECT";
    if (url.pathname.endsWith("/telegram-destination/me"))
      return route.fulfill({ json: {} });
    if (url.pathname.endsWith("/interaction-deliveries"))
      return route.fulfill({ json: { items: [], audience } });
    if (url.pathname.endsWith("/telegram-subscription")) {
      if (route.request().method() === "GET")
        return route.fulfill({
          json: {
            canManage: true,
            audience,
            subscription: values.get(audience),
          },
        });
      const input = route.request().postDataJSON() as TelegramSubscriptionInput;
      writes.push(input);
      expect(route.request().headers()["if-match"]).toBeUndefined();
      const receipt: TelegramSubscription = {
        ...subscription(1, input.enabled),
        ref: `tgs_fixture_${audience}`,
        audience,
        expiresAt: undefined,
        maxEffects: undefined,
      };
      values.set(audience, receipt);
      return route.fulfill({ json: receipt });
    }
    if (url.pathname.startsWith("/api/")) {
      failures.push(`Unexpected request ${url.pathname}`);
      return route.abort();
    }
    return route.fulfill({
      response: await route.fetch({
        url: `http://127.0.0.1:43122${url.pathname}${url.search}`,
      }),
    });
  });
  await page.goto("/e2e/fixtures/telegram-notifications.html?channels=1");
  await expect(page.getByText("Каналы связи ещё не настроены.")).toBeVisible();
  const gap = (selector: string) =>
    page.locator(selector).evaluate((panel) => {
      const header = panel.parentElement?.querySelector(".channels__header");
      return (
        panel.getBoundingClientRect().top -
        (header?.getBoundingClientRect().bottom ?? Infinity)
      );
    });
  expect(await gap(".channels__empty")).toBeGreaterThanOrEqual(12);
  for (const audience of ["Все запуски проекта", "Только мои запуски"]) {
    await page.getByRole("button", { name: "Добавить канал" }).click();
    const dialog = page.getByRole("dialog", { name: "Добавить канал" });
    await dialog.getByRole("button", { name: "Проект" }).click();
    await page.getByRole("option", { name: /Команда уведомлений/ }).click();
    const hours = dialog.getByRole("spinbutton", {
      name: "Срок, часов (1–168)",
    });
    if (audience === "Только мои запуски") {
      await hours.fill("48");
      await dialog.getByRole("radio", { name: audience }).check();
      await expect(hours).toHaveValue("");
      expect(
        await dialog.evaluate(
          (element) => element.scrollWidth - element.clientWidth,
        ),
      ).toBeLessThanOrEqual(1);
      await dialog.getByRole("radio", { name: "Все запуски проекта" }).check();
      await expect(hours).toHaveValue("48");
    }
    await dialog.getByRole("radio", { name: audience }).check();
    await dialog
      .getByRole("button", {
        name:
          audience === "Только мои запуски"
            ? "Бот и чат для уведомлений"
            : "Сервисное подключение",
      })
      .click();
    await page.getByRole("option", { name: connection.name }).click();
    await expect(hours).toHaveValue("");
    await expect(
      dialog.getByRole("spinbutton", { name: "Лимит уведомлений (1–10 000)" }),
    ).toHaveValue("");
    await expect(dialog.locator("select")).toHaveCount(0);
    await dialog.getByRole("button", { name: "Сохранить канал" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(
      page.getByRole("row").filter({ hasText: audience }),
    ).toBeVisible();
    expect(await gap(".channels__table")).toBeGreaterThanOrEqual(12);
  }
  expect([...values.keys()]).toEqual(["PROJECT", "PERSONAL"]);
  expect(writes).toEqual(
    Array.from({ length: 2 }, () => ({
      enabled: true,
      connectionRef: connection.ref,
      eventTypes: ["FINISHED", "FAILED", "HUMAN_GATE"],
    })),
  );
  expect(failures).toEqual([]);
});

test("участник настраивает своего бота в проекте и подписывается после проверки", async ({
  page,
}) => {
  const project = {
    ref: "prj_fixture01",
    name: "Команда уведомлений",
    lifecycle: "ACTIVE",
    nextActions: [],
    activeRunCount: 0,
    pendingGateCount: 0,
  };
  const privateRef = "int_personal_fixture";
  const fakeToken = "1234567:synthetic_fixture_bot_token";
  let destination: PersonalTelegramDestination | undefined;
  let saved: TelegramSubscription | undefined;
  let checks = 0;
  let requested = false;
  let revoked = false;
  const failures: string[] = [];
  await installSyntheticCsrf(page.context(), "t");
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    const mattermost = unconfiguredMattermost(url);
    if (mattermost && route.request().method() === "GET")
      return route.fulfill({ json: mattermost });
    if (url.pathname === "/api/v1/projects")
      return route.fulfill({ json: { items: [project] } });
    if (url.pathname === `/api/v1/projects/${project.ref}`)
      return route.fulfill({ json: project });
    if (url.pathname === "/api/v1/integration-connections")
      return route.fulfill({ json: { items: [], nextPageToken: "" } });
    const audience =
      url.searchParams.get("audience") === "PERSONAL" ? "PERSONAL" : "PROJECT";
    if (url.pathname.endsWith("/interaction-deliveries"))
      return route.fulfill({ json: { items: [], audience } });
    if (url.pathname.endsWith("/telegram-destination/me")) {
      expect(url.pathname).toBe(
        `/api/v1/projects/${project.ref}/telegram-destination/me`,
      );
      expect(url.search).toBe("");
      if (request.method() === "GET") {
        if (destination?.state === "CHECKING" && ++checks >= 2)
          destination = { ...destination, state: "READY", version: 3 };
        return route.fulfill({ json: { destination } });
      }
      if (request.method() === "PUT") {
        expect(requested).toBe(false);
        requested = true;
        expect(request.headers()["idempotency-key"]).toBeTruthy();
        expect(request.headers()["if-match"]).toBeUndefined();
        expect(request.postDataJSON()).toEqual({
          chatId: "1234567",
          botToken: fakeToken,
        });
        destination = {
          connectionRef: privateRef,
          projectRef: project.ref,
          state: "CHECKING",
          version: 2,
          chatId: "1234567",
          credentialConfigured: true,
        };
        return route.fulfill({ json: destination });
      }
      expect(request.method()).toBe("DELETE");
      expect(request.headers()["if-match"]).toBe('"3"');
      if (destination?.state !== "READY")
        throw new Error(
          "The browser revoked an unverified synthetic destination",
        );
      revoked = true;
      destination = {
        ...destination,
        state: "DISABLED",
        version: 4,
        credentialConfigured: false,
      };
      if (saved)
        saved = { ...saved, state: "DISABLED", enabled: false, version: 2 };
      return route.fulfill({ json: destination });
    }
    if (url.pathname.endsWith("/telegram-subscription")) {
      if (request.method() === "GET")
        return route.fulfill({
          json: {
            canManage: audience === "PERSONAL",
            audience,
            subscription: audience === "PERSONAL" ? saved : undefined,
          },
        });
      expect(audience).toBe("PERSONAL");
      expect(destination?.state).toBe("READY");
      expect(request.postDataJSON()).toEqual({
        enabled: true,
        connectionRef: privateRef,
        eventTypes: ["FINISHED", "FAILED", "HUMAN_GATE"],
      });
      saved = {
        ...subscription(1, true),
        audience,
        connectionRef: privateRef,
        expiresAt: undefined,
        maxEffects: undefined,
      };
      return route.fulfill({ json: saved });
    }
    if (url.pathname.startsWith("/api/")) {
      failures.push(`Unexpected request ${url.pathname}`);
      return route.abort();
    }
    return route.fulfill({
      response: await route.fetch({
        url: `http://127.0.0.1:43122${url.pathname}${url.search}`,
      }),
    });
  });
  await page.goto("/e2e/fixtures/telegram-notifications.html?channels=1");
  await page.getByRole("button", { name: "Добавить канал" }).click();
  const dialog = page.getByRole("dialog", { name: "Добавить канал" });
  await dialog.getByRole("button", { name: "Проект" }).click();
  await page.getByRole("option", { name: /Команда уведомлений/ }).click();
  await expect(
    dialog.getByRole("radio", { name: "Все запуски проекта" }),
  ).toBeDisabled();
  await expect(
    dialog.getByRole("radio", { name: "Только мои запуски" }),
  ).toBeChecked();
  const verify = dialog.getByRole("button", { name: "Проверить бота и чат" });
  const enable = dialog.getByRole("button", { name: "Сохранить канал" });
  const token = dialog.getByLabel("Токен бота");
  await expect(token).toHaveAttribute("type", "password");
  await expect(verify).toBeDisabled();
  await expect(enable).toBeDisabled();
  for (const width of [1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    expect(
      await dialog.evaluate(
        (element) => element.scrollWidth - element.clientWidth,
      ),
    ).toBeLessThanOrEqual(1);
    expect(
      await dialog.evaluate((element) => {
        const box = element.getBoundingClientRect();
        return (
          box.left >= 0 && box.right <= innerWidth && box.bottom <= innerHeight
        );
      }),
    ).toBe(true);
  }
  await token.fill(fakeToken);
  await dialog.getByLabel("ID чата").fill("0");
  await expect(verify).toBeDisabled();
  await dialog.getByLabel("ID чата").fill("1234567");
  await verify.click();
  await expect(dialog.getByText("Проверяем доступ бота к чату…")).toBeVisible();
  await expect(enable).toBeDisabled();
  await expect(dialog.getByText("Проверен доступ к чату 1234567.")).toBeVisible(
    { timeout: 15_000 },
  );
  await expect(enable).toBeEnabled();
  await enable.click();
  await expect(
    page.getByRole("row").filter({ hasText: "Только мои запуски" }),
  ).toBeVisible();
  expect(requested).toBe(true);
  await page.getByRole("button", { name: "Настройка канала" }).click();
  const editor = page.getByRole("dialog", { name: "Настройка канала" });
  await editor.getByRole("button", { name: "Изменить бота или чат" }).click();
  await expect(
    editor.getByLabel("Новый токен бота (необязательно)"),
  ).toHaveValue("");
  await expect(editor.getByLabel("ID чата")).toHaveValue("1234567");
  await editor.getByRole("button", { name: "Отключить моего бота" }).click();
  await expect(editor.getByLabel("Токен бота", { exact: true })).toBeVisible();
  expect(revoked).toBe(true);
  expect(failures).toEqual([]);
});
