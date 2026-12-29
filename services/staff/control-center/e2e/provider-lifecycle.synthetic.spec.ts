import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { installSyntheticCsrf } from "./fixtures/browser-session";
import { forwardSyntheticStaticRequest } from "./synthetic-runtime-route";
import { expect, test, type Page, type WebSocketRoute } from "@playwright/test";
import type {
  ProviderAccount,
  ProviderAccountBlocker,
  ProviderAccountQueuedWorkCancellation,
  ProviderDefinition,
  ProviderModelOffer,
  ProviderModelOfferCreate,
  ProviderModelOfferUpdate,
} from "../src/shared/api/generated/openapi/types.gen";

test.afterEach(async ({ page }) => {
  // Только synthetic fixture: исключение страницы не скрывается ожиданием UI.
  expect((await page.pageErrors()).map((error) => error.message)).toEqual([]);
});

test("редакции предложения принадлежат точному аккаунту и сохраняют явный нулевой тариф", async ({
  page,
}) => {
  const accountRef = "pacc_lifecycle";
  const modelId = "synthetic/model-coder";
  const definitionKey = "opencode-openai";
  const fixture = await install(page, false, false, undefined, {
    key: definitionKey,
    modelProbeAvailable: true,
  });
  const digest = "a".repeat(64);
  let exactReads = 0;
  const base = `/api/v1/provider-accounts/${accountRef}/model-offers`;
  let offer: ProviderModelOffer | undefined;
  const writeKeys = new Set<string>();
  await page.route("**/api/v1/model-capabilities?**", async (route) => {
    const query = new URL(route.request().url()).searchParams;
    expect(route.request().method()).toBe("GET");
    expect(query.get("providerAccountRef")).toBe(accountRef);
    expect(query.get("providerDefinitionKey")).toBe(definitionKey);
    const exact = query.has("query");
    if (exact) {
      expect(query.get("query")).toBe(modelId);
      exactReads++;
    }
    const expired = exact && exactReads === 1;
    await route.fulfill({
      json: {
        items: exact
          ? [
              {
                id: modelId,
                providerDefinitionKey: definitionKey,
                reasoningEfforts: [],
                defaultReasoningEffort: "",
                available: true,
                eligibleProviderAccountRefs: [accountRef],
                readinessBlockers: [],
              },
            ]
          : [],
        catalogDigest: digest,
        catalogRevision: `mcat_${digest}`,
        catalogStatus: {
          state: expired ? "EXPIRED" : "READY",
          observedAt: "2000-01-01T00:00:00Z",
          expiresAt: expired ? "2001-01-01T00:00:00Z" : "2099-01-01T00:00:00Z",
          source: "REMOTE_API",
          failure: "NONE",
        },
        total: exact ? 1 : 0,
      },
    });
  });
  await page.route(`**${base}**`, async (route) => {
    const request = route.request();
    if (request.method() === "GET") {
      await route.fulfill({
        json: { items: offer ? [offer] : [], canEdit: true },
      });
      return;
    }
    const key = request.headers()["idempotency-key"];
    expect(key).toBeTruthy();
    expect(writeKeys.has(key ?? "")).toBe(false);
    writeKeys.add(key ?? "");
    if (request.method() === "POST") {
      const input = request.postDataJSON() as ProviderModelOfferCreate;
      expect(input.spec.inputTokens).toBeUndefined();
      expect(input.spec.tariffs[0]).toMatchObject({
        amount: "0",
        direction: "INPUT",
        unit: "MILLION_TOKENS",
      });
      offer = {
        ref: "moffer_fixture_model",
        accountRef,
        providerDefinitionKey: definitionKey,
        version: 1,
        modelId: input.modelId,
        plan: input.plan,
        spec: input.spec,
        archived: false,
        catalogProviderId: "",
        catalogDigest: "",
        createdAt: "2026-09-06T00:00:00Z",
      };
      await route.fulfill({ status: 201, json: offer });
      return;
    }
    if (!offer) throw new Error("Synthetic offer was not created");
    expect(request.method()).toBe("PATCH");
    expect(new URL(request.url()).pathname).toBe(`${base}/${offer.ref}`);
    expect(request.headers()["if-match"]).toBe(`"${String(offer.version)}"`);
    const input = request.postDataJSON() as ProviderModelOfferUpdate;
    offer = { ...offer, ...input, version: offer.version + 1 };
    await route.fulfill({ json: offer });
  });

  await page.goto("/e2e/fixtures/impact.html?kind=provider&realtime=1");
  await page
    .getByRole("button", { name: "Модели аккаунта Учётная запись проверки" })
    .click();
  await expect(
    page.getByRole("button", { name: "Подготовить заявку на провайдера" }),
  ).toHaveCount(0);
  const dialog = page.getByRole("dialog", {
    name: "Модели аккаунта Учётная запись проверки",
  });
  await dialog.getByRole("button", { name: "Добавить вручную" }).click();
  await dialog.getByLabel("ID модели на endpoint").fill(modelId);
  await dialog.getByLabel("Название предложения").fill("Тариф для проверки");
  await dialog
    .getByRole("combobox", { name: "Тарифы", exact: true })
    .selectOption("METERED");
  await dialog.getByLabel("Валюта").fill("USD");
  await dialog.getByRole("button", { name: "Добавить ставку" }).click();
  await dialog.getByLabel("Ставка", { exact: true }).fill("0");
  await dialog.getByRole("button", { name: "Сохранить" }).click();
  await dialog.getByText(/Тариф для проверки.*synthetic\/model-coder/).click();
  await expect(
    dialog.getByText("0 USD / 1 млн токенов", { exact: true }),
  ).toBeVisible();
  await expect(
    dialog.getByText("Модель не допущена для этого аккаунта", { exact: true }),
  ).toBeVisible();
  const checkModel = dialog.getByRole("button", {
    name: "Проверить допуск модели",
  });
  await checkModel.click();
  await expect(
    dialog.getByText("Допуск для этого аккаунта не подтверждён", {
      exact: true,
    }),
  ).toBeVisible();
  await checkModel.click();
  await expect(
    dialog.getByText("Модель допущена для этого аккаунта", { exact: true }),
  ).toBeVisible();
  expect(exactReads).toBe(2);
  expect(fixture.writes).toEqual([]);

  await dialog.getByRole("button", { name: "Проверить вызов модели" }).click();
  await expect(
    dialog.getByText(/Провайдер может списать плату за запрос/),
  ).toBeVisible();
  expect(fixture.writes).toEqual([]);
  await dialog
    .getByRole("button", { name: "Отправить пробный запрос" })
    .click();
  const authorization = page.getByRole("dialog", {
    name: "Авторизация: Учётная запись проверки",
  });
  await expect(
    authorization.getByText(
      `Минимальный запрос к модели ${modelId} с текущими учётными данными`,
    ),
  ).toBeVisible();
  expect(fixture.writes).toHaveLength(1);
  expect(fixture.writes[0]?.body).toEqual({ modelId });
  expect(fixture.writes[0]?.headers["if-match"]).toBe('"7"');
  await expect.poll(fixture.realtimeReady).toBe(true);
  fixture.completeVerification();
  await expect(
    authorization.getByText("Минимальный вызов подтверждён"),
  ).toBeVisible();
  await authorization
    .getByRole("button", { name: "Закрыть", exact: true })
    .last()
    .click();
  await expect(dialog).toBeVisible();
  await dialog.getByText(/Тариф для проверки.*synthetic\/model-coder/).click();

  await dialog
    .getByRole("button", { name: "Проверить сейчас", exact: true })
    .click();
  await expect(dialog).toHaveCount(0);
  await expect(
    authorization.getByText(
      /Проверяется доступность каталога с текущими учётными данными/,
    ),
  ).toBeVisible();
  expect(fixture.writes.map((write) => write.path)).toEqual([
    `/api/v1/provider-accounts/${accountRef}/verification`,
    `/api/v1/provider-accounts/${accountRef}/verification`,
  ]);
  await authorization
    .getByRole("button", { name: "Закрыть", exact: true })
    .last()
    .click();
  await expect(dialog).toBeVisible();
  await dialog.getByText(/Тариф для проверки.*synthetic\/model-coder/).click();
  await dialog.getByRole("button", { name: "Архивировать" }).click();
  await expect.poll(() => offer?.archived).toBe(true);
  await page.reload();
  await page
    .getByRole("button", { name: "Модели аккаунта Учётная запись проверки" })
    .click();
  await dialog.getByText(/Тариф для проверки.*synthetic\/model-coder/).click();
  await expect(dialog.getByText(/Редакция 2.*В архиве/)).toBeVisible();
  expect(writeKeys.size).toBe(2);
  expect(fixture.failures).toEqual([]);
  await page.unrouteAll({ behavior: "wait" });
});

for (const definition of [
  { name: "Z.ai Coding Plan", key: "opencode-zai-coding-plan" },
  {
    name: "свой endpoint OpenAI",
    key: "opencode-openai",
    modelProbeAvailable: false,
  },
  { name: "прежняя проекция OpenAI", key: "opencode-openai" },
]) {
  test(`для профиля «${definition.name}» без подтверждённого допуска используется OpenCode`, async ({
    page,
  }) => {
    const fixture = await install(page, false, false, undefined, definition);
    const offer: ProviderModelOffer = {
      ref: "moffer_probe_fallback",
      accountRef: "pacc_lifecycle",
      providerDefinitionKey: definition.key,
      version: 1,
      modelId: "fixture-model",
      plan: "standard",
      spec: {
        title: "Модель для проверки",
        family: "fixture",
        inputModalities: [],
        outputModalities: [],
        tools: "UNKNOWN",
        structuredOutput: "UNKNOWN",
        streaming: "UNKNOWN",
        reasoningEfforts: [],
        pricingKind: "UNKNOWN",
        currency: "",
        tariffs: [],
      },
      catalogProviderId: "",
      catalogDigest: "",
      archived: false,
      createdAt: "2026-09-06T00:00:00Z",
    };
    await page.route(
      "**/api/v1/provider-accounts/pacc_lifecycle/model-offers",
      (route) => route.fulfill({ json: { items: [offer], canEdit: true } }),
    );
    await page.route("**/api/v1/model-capabilities?**", (route) =>
      route.fulfill({
        json: {
          items: [],
          catalogDigest: "a".repeat(64),
          catalogRevision: `mcat_${"a".repeat(64)}`,
          catalogStatus: { state: "PENDING" },
        },
      }),
    );
    await page.goto("/e2e/fixtures/impact.html?kind=provider");
    await page
      .getByRole("button", { name: "Модели аккаунта Учётная запись проверки" })
      .click();
    const dialog = page.getByRole("dialog", {
      name: "Модели аккаунта Учётная запись проверки",
    });
    await expect(
      dialog.getByText(
        "Прямой запрос для этого профиля недоступен. Для настроенной модели используйте пробный запуск OpenCode.",
      ),
    ).toBeVisible();
    await dialog.getByText(/Модель для проверки.*fixture-model/).click();
    await expect(
      dialog.getByRole("button", { name: "Проверить допуск модели" }),
    ).toBeVisible();
    await expect(
      dialog.getByRole("button", { name: "Проверить вызов модели" }),
    ).toHaveCount(0);
    expect(fixture.writes).toEqual([]);
    expect(fixture.failures).toEqual([]);
    await page.unrouteAll({ behavior: "wait" });
  });
}

async function install(
  page: Page,
  failedDeletion = false,
  deferProviderSnapshot = false,
  creationCandidates?: ProviderDefinition[],
  definitionProfile: Pick<ProviderDefinition, "key" | "modelProbeAvailable"> = {
    key: "opencode-synthetic",
  },
) {
  let account: ProviderAccount = {
    ref: "pacc_lifecycle",
    version: 7,
    maximumConcurrentExecutions: 10,
    definitionKey: definitionProfile.key,
    name: "Учётная запись проверки",
    externalAccountMasked: "fixture",
    state: "AUTHORIZED",
    enabled: true,
    ready: true,
    createdAt: "2026-09-06T00:00:00Z",
    updatedAt: "2026-09-06T00:00:00Z",
    authorization: {
      ref: "authorization_current",
      method: "API_KEY",
      state: "AUTHORIZED",
    },
    nextActions: ["REFRESH_AUTHORIZATION", "CONFIGURE_CREDENTIAL", "DELETE"],
  };
  if (failedDeletion)
    account = {
      ...account,
      state: "DELETING",
      enabled: false,
      ready: false,
      nextActions: [],
      deletion: {
        ref: "pdel_lifecycle",
        version: 2,
        state: "FAILED",
        pendingCleanup: 1,
        requestedAt: "2026-09-06T00:00:00Z",
        safeReason: "CREDENTIAL_CLEANUP_FAILED",
        blockers: [
          { kind: "AGENT", total: 0 },
          { kind: "PROVIDER_POOL", total: 0 },
          { kind: "AUTOMATION", total: 0 },
          { kind: "ACTIVE_TURN", total: 0 },
          { kind: "QUEUED_TURN", total: 0 },
          { kind: "WARM_RUNTIME", total: 0 },
        ],
      },
    };
  const items: ProviderAccountBlocker[] = [
    {
      kind: "AGENT",
      ref: "agent_blocker",
      version: 2,
      name: "Фиксированная политика",
      projectRef: "project_test",
      canCancel: false,
    },
    {
      kind: "PROVIDER_POOL",
      ref: "agent_pool",
      version: 3,
      name: "Взвешенная политика",
      projectRef: "project_test",
      canCancel: false,
    },
    {
      kind: "AUTOMATION",
      ref: "schedule_blocker",
      version: 4,
      name: "Автоматизация",
      projectRef: "project_test",
      canCancel: false,
    },
    {
      kind: "ACTIVE_TURN",
      ref: "run_active",
      version: 5,
      name: "Активное исполнение",
      projectRef: "project_test",
      canCancel: false,
    },
    {
      kind: "QUEUED_TURN",
      ref: "run_queued",
      version: 6,
      name: "Ожидающее исполнение",
      projectRef: "project_test",
      canCancel: true,
    },
    {
      kind: "WARM_RUNTIME",
      ref: "assistant_warm",
      version: 7,
      name: "Рабочая среда",
      canCancel: false,
    },
  ];
  const writes: {
    path: string;
    headers: Record<string, string>;
    body: unknown;
  }[] = [];
  const failures: string[] = [];
  let receipt: ProviderAccountQueuedWorkCancellation | undefined;
  let verificationReads = 0;
  let sessionSocket: WebSocketRoute | undefined;
  let sessionRequestRef = "";
  let platformCursor = 0;
  const providerDefinition: ProviderDefinition = {
    key: definitionProfile.key,
    modelProbeAvailable: definitionProfile.modelProbeAvailable,
    name: "OpenAI",
    description: "Fixture",
    authorizationMethods: ["API_KEY"],
    modelIds: [],
    defaultModelId: "",
    available: true,
    ready: true,
    readinessBlockers: [],
  };
  const providerDefinitions = creationCandidates ?? [providerDefinition];
  const nextActions = creationCandidates ? ["CREATE_CONNECTION"] : [];
  function sendProviderSnapshot(mode: "BOOTSTRAP" | "DELTA"): void {
    sessionSocket?.send(
      JSON.stringify({
        type: "PLATFORM_SNAPSHOT",
        requestRef: sessionRequestRef,
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: platformCursor,
        mode,
        kind: "PROVIDER_ACCOUNT",
        ...(mode === "DELTA" ? { eventName: "PROVIDER_ACCOUNT_CHANGED" } : {}),
        snapshot: {
          catalog: {
            accounts: [account],
            page: { total: 1 },
            nextActions,
            providerDefinitions,
            providerDefinitionsPage: { total: providerDefinitions.length },
            runtimes: [],
          },
        },
      }),
    );
  }
  function completeProviderBootstrap(): void {
    const socket = sessionSocket;
    if (!socket || !sessionRequestRef)
      throw new Error("Provider realtime bootstrap fixture is not ready");
    sendProviderSnapshot("BOOTSTRAP");
    socket.send(
      JSON.stringify({
        type: "PLATFORM_READY",
        requestRef: sessionRequestRef,
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 0,
        availableKinds: ["PROVIDER_ACCOUNT"],
      }),
    );
    socket.send(
      JSON.stringify({
        type: "SESSION_READY",
        requestRef: sessionRequestRef,
        streams: [{ streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 }],
      }),
    );
  }
  await page.routeWebSocket(
    "wss://kodex.test/api/v1/session/stream**",
    (socket) => {
      sessionSocket = socket;
      socket.onMessage((message) => {
        const envelope = JSON.parse(String(message)) as {
          type: string;
          requestRef: string;
        };
        expect(envelope.type).toBe("SESSION_RESUME");
        sessionRequestRef = envelope.requestRef;
        if (!deferProviderSnapshot) completeProviderBootstrap();
      });
    },
  );
  await installSyntheticCsrf(page.context(), "c");
  await page.route("**/*", async (route) => {
    const request = route.request(),
      url = new URL(request.url());
    if (url.origin !== "https://kodex.test") {
      failures.push("Unexpected origin");
      await route.abort();
      return;
    }
    if (url.pathname === "/config/runtime-config.json") {
      await route.fulfill({
        json: {
          revision: "0".repeat(64),
          environment: "synthetic",
          apiBaseUrl: "/",
          realtimeUrl: "https://kodex.test/api/v1",
          requestTimeoutMs: 10000,
          oidc: {
            authority: "https://identity.invalid",
            clientId: "synthetic",
            redirectUri: "/auth/callback",
            postLogoutRedirectUri: "/",
            scope: "openid",
          },
        },
      });
      return;
    }
    if (url.pathname === "/api/v1/session/ticket") {
      await route.fulfill({
        json: { ticket: "t".repeat(43), expiresAt: "2099-01-01T00:00:00Z" },
      });
      return;
    }
    if (url.pathname === "/api/v1/provider-definitions") {
      const filter = url.searchParams.get("query") ?? "";
      await route.fulfill({
        json: {
          items: providerDefinitions.filter(
            (definition) =>
              definition.key.includes(filter) ||
              definition.name.includes(filter),
          ),
          nextPageToken: "",
        },
      });
      return;
    }
    if (url.pathname === "/api/v1/provider-accounts") {
      await route.fulfill({ json: { items: [account], nextActions } });
      return;
    }
    if (
      url.pathname === "/api/v1/provider-route-registrations" &&
      request.method() === "GET"
    ) {
      await route.fulfill({ json: { items: [] } });
      return;
    }
    const prefix = `/api/v1/provider-accounts/${account.ref}`;
    if (url.pathname === prefix && request.method() === "GET") {
      if (account.verification?.state === "PENDING") {
        verificationReads++;
        account = {
          ...account,
          version: account.version + 1,
          verification: {
            ...account.verification,
            state: "VERIFIED",
            completedAt: "2026-09-06T00:01:00Z",
            safeReason: "CREDENTIAL_REACHABILITY_VERIFIED",
          },
        };
      }
      await route.fulfill({ json: account });
      return;
    }
    if (url.pathname === `${prefix}/blockers`) {
      const kind = url.searchParams.get("kind"),
        query = url.searchParams.get("query") ?? "";
      const filtered = failedDeletion
        ? []
        : items.filter(
            (item) =>
              (!kind || kind === item.kind) &&
              item.name.includes(query) &&
              (!receipt || item.kind !== "QUEUED_TURN"),
          );
      await route.fulfill({
        json: {
          items: filtered,
          total: filtered.length,
          hiddenCount: failedDeletion ? 0 : 2,
          accountVersion: account.version,
          deletionIntentVersion: account.deletion?.version ?? 0,
          contextDigest: (receipt ? "b" : "a").repeat(64),
        },
      });
      return;
    }
    if (request.method() !== "GET" && url.pathname.startsWith(prefix)) {
      const headers = request.headers();
      writes.push({
        path: url.pathname,
        headers,
        body: request.postData()
          ? (request.postDataJSON() as unknown)
          : undefined,
      });
      if (
        !headers["idempotency-key"] ||
        headers["x-csrf-token"] !== "c".repeat(43)
      )
        failures.push("Missing mutation boundary");
      if (
        failedDeletion &&
        url.pathname === prefix &&
        request.method() === "DELETE"
      ) {
        if (writes.length === 1) {
          expect(headers["if-match"]).toBe('"8"');
          account = { ...account, version: 9 };
          await route.abort("failed");
          return;
        }
        if (writes.length === 2) {
          expect(headers["if-match"]).toBe('"8"');
          expect(headers["idempotency-key"]).toBe(
            writes[0]?.headers["idempotency-key"],
          );
          await route.fulfill({ json: account });
          return;
        }
        expect(writes).toHaveLength(3);
        expect(headers["if-match"]).toBe('"9"');
        expect(headers["idempotency-key"]).not.toBe(
          writes[0]?.headers["idempotency-key"],
        );
        if (!account.deletion) throw new Error("Deletion fixture is missing");
        account = {
          ...account,
          version: 10,
          state: "DELETED",
          nextActions: [],
          deletion: {
            ...account.deletion,
            version: 3,
            state: "DELETED",
            pendingCleanup: 0,
            safeReason: "ACCOUNT_DELETED",
            completedAt: "2026-09-06T00:00:03Z",
          },
        };
        await route.fulfill({ json: account });
        return;
      }
      if (url.pathname === `${prefix}/queued-work/cancellation`) {
        if (!receipt) {
          expect(headers["if-match"]).toBe('"7"');
          expect(request.postDataJSON()).toEqual({
            selectedRunRefs: ["run_queued"],
            blockersDigest: "a".repeat(64),
          });
          account = { ...account, version: 8 };
          receipt = {
            account,
            outcomes: [{ runRef: "run_queued", outcome: "CANCELLED" }],
          };
          await route.abort("failed");
          return;
        }
        expect(headers["idempotency-key"]).toBe(
          writes[0]?.headers["idempotency-key"],
        );
        expect(headers["if-match"]).toBe('"7"');
        expect(request.postDataJSON()).toEqual(writes[0]?.body);
        await route.fulfill({ json: receipt });
        return;
      }
      if (url.pathname === `${prefix}/verification`) {
        const probe = request.postDataJSON() as { modelId?: string } | null;
        account = {
          ...account,
          version: probe?.modelId ? account.version : account.version + 1,
          verification: {
            ref: "verification_current",
            accountVersion: account.version,
            credentialRevision: 4,
            state: "PENDING",
            scope: probe?.modelId
              ? "MODEL_EXECUTION_PROBE"
              : "CREDENTIALED_CATALOG_REACHABILITY",
            modelId: probe?.modelId,
            requestedAt: "2026-09-06T00:00:01Z",
            safeReason: "VERIFICATION_PENDING",
          },
        };
        await route.fulfill({ json: account });
        return;
      }
      if (url.pathname === `${prefix}/api-key-authorization`) {
        account = {
          ...account,
          version: account.version + 1,
          state: "AUTHORIZED",
          ready: true,
          verification: undefined,
          authorization: {
            ref: "authorization_replacement",
            method: "API_KEY",
            state: "AUTHORIZED",
          },
          nextActions: ["REFRESH_AUTHORIZATION", "DELETE"],
        };
        await route.fulfill({ json: account });
        return;
      }
    }
    if (url.pathname.startsWith("/api/")) {
      failures.push(`Unexpected API ${request.method()} ${url.pathname}`);
      await route.fulfill({ status: 404, json: {} });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });
  return {
    writes,
    failures,
    verificationReads: () => verificationReads,
    realtimeReady: () => Boolean(sessionRequestRef),
    completeProviderBootstrap,
    completeVerification: () => {
      if (!account.verification || !sessionRequestRef)
        throw new Error("Provider realtime verification fixture is not ready");
      account = {
        ...account,
        version: account.verification.modelId
          ? account.version
          : account.version + 1,
        verification: {
          ...account.verification,
          state: "VERIFIED",
          completedAt: "2026-09-06T00:01:00Z",
          safeReason: account.verification.modelId
            ? "MODEL_PROBE_VERIFIED"
            : "CREDENTIAL_REACHABILITY_VERIFIED",
        },
      };
      platformCursor += 1;
      sendProviderSnapshot("DELTA");
    },
    allowDeletion: () => {
      account = { ...account, version: 8, nextActions: ["DELETE"] };
    },
  };
}

test("заявка скачивается без записи аккаунта и отклоняет локальный DNS", async ({
  page,
}) => {
  const fixture = await install(page, false, false, []);
  await page.goto("/e2e/fixtures/impact.html?kind=provider&realtime=1");
  const open = page.getByRole("button", {
    name: "Подготовить заявку на провайдера",
  });
  await open.click();
  const dialog = page.getByRole("dialog", {
    name: "Заявка на новый маршрут провайдера",
  });
  const providerId = dialog.getByLabel("Постоянный ID провайдера");
  const url = dialog.getByLabel("Базовый HTTPS-адрес API");
  await expect(providerId).toBeFocused();
  await providerId.fill("test-managed-provider");
  await url.fill("https://models.example.invalid/v1");
  const submit = dialog.getByRole("button", { name: "Скачать заявку JSON" });
  await submit.click();
  await expect(url).toBeFocused();
  await expect(url).toHaveAttribute("aria-invalid", "true");
  await expect(dialog.getByRole("alert")).toContainText("публичным DNS-именем");

  await url.fill("https://models.example.com/v1");
  await dialog.getByLabel("Точный ID модели").fill("test/model");
  await dialog.getByLabel("Размер контекста в токенах").fill("8192");
  await dialog.getByLabel("Максимум токенов в ответе").fill("512");
  const downloadEvent = page.waitForEvent("download");
  await submit.click();
  const download = await downloadEvent;
  expect(download.suggestedFilename()).toBe(
    "test-managed-provider-registration.json",
  );
  expect(JSON.parse(await readFile(await download.path(), "utf8"))).toEqual({
    schema: "kodex.model-provider-registration/v1",
    provider_id: "test-managed-provider",
    base_url: "https://models.example.com/v1",
    api: "CHAT_COMPLETIONS",
    route_kind: "DIRECT",
    models: [
      {
        id: "test/model",
        context_window_tokens: 8192,
        maximum_output_tokens: 512,
      },
    ],
  });
  expect(fixture.writes).toEqual([]);
  expect(fixture.failures).toEqual([]);
  await page.keyboard.press("Escape");
  await expect(open).toBeFocused();
});

test("публикация заявки проверяется точно и закрепляет определение аккаунта", async ({
  page,
}) => {
  const fixture = await install(page, false, false, []);
  const definitionKey = "opencode-test-publish-request";
  const requestUrl = "/e2e/fixtures/impact.html?kind=provider&realtime=1";
  let result: ProviderDefinition | undefined;
  let readFails = false;
  let held: Promise<void> | undefined;
  let definitionReads = 0;
  let rejectCreate = true;
  let retryCount = 0;
  let heldFinished: (() => void) | undefined;
  const creates: Array<{ input: unknown; key: string | undefined }> = [];
  await page.route("**/api/v1/provider-definitions?**", async (route) => {
    if (
      new URL(route.request().url()).searchParams.get("query") !== definitionKey
    ) {
      await route.fallback();
      return;
    }
    definitionReads++;
    if (held) await held;
    if (readFails) {
      await route.abort("failed");
      return;
    }
    try {
      await route.fulfill({
        json: { items: result ? [result] : [], nextPageToken: "" },
      });
    } finally {
      heldFinished?.();
    }
  });
  await page.route("**/api/v1/provider-accounts", async (route) => {
    if (route.request().method() !== "POST") {
      await route.fallback();
      return;
    }
    creates.push({
      input: route.request().postDataJSON() as unknown,
      key: route.request().headers()["idempotency-key"],
    });
    if (rejectCreate) {
      await route.fulfill({
        status: 412,
        json: {
          status: 412,
          code: "VERSION_OR_STATE_CONFLICT",
          title: "Registration changed",
          retryable: false,
        },
      });
      return;
    }
    const successful: ProviderAccount = {
      ref: "pacc_registration",
      version: 1,
      definitionKey,
      name: "Аккаунт проверенной редакции",
      externalAccountMasked: "",
      state: "PENDING_AUTHORIZATION",
      enabled: true,
      ready: false,
      maximumConcurrentExecutions: 1,
      nextActions: ["CONFIGURE_CREDENTIAL"],
      createdAt: "2026-09-06T00:00:00Z",
      updatedAt: "2026-09-06T00:00:00Z",
    };
    if (retryCount++ === 0) {
      await route.abort("failed");
      return;
    }
    await route.fulfill({ status: 201, json: successful });
  });
  await page.goto(requestUrl);
  const prepare = page.getByRole("button", {
    name: "Подготовить заявку на провайдера",
  });
  async function downloadRegistration(): Promise<string> {
    await prepare.click();
    const dialog = page.getByRole("dialog", {
      name: "Заявка на новый маршрут провайдера",
    });
    await dialog
      .getByLabel("Постоянный ID провайдера")
      .fill("test-publish-request");
    await dialog
      .getByLabel("Базовый HTTPS-адрес API")
      .fill("https://models.example.com/v1");
    await dialog.getByLabel("Точный ID модели").fill("test/model");
    await dialog.getByLabel("Размер контекста в токенах").fill("8192");
    await dialog.getByLabel("Максимум токенов в ответе").fill("4096");
    const pending = page.waitForEvent("download");
    await dialog.getByRole("button", { name: "Скачать заявку JSON" }).click();
    const downloaded = JSON.parse(
      await readFile(await (await pending).path(), "utf8"),
    ) as unknown;
    return createHash("sha256")
      .update(JSON.stringify(downloaded), "utf8")
      .digest("hex");
  }
  const sha256 = await downloadRegistration();
  expect(definitionReads).toBe(0);
  expect(creates).toEqual([]);
  expect(fixture.writes).toEqual([]);
  await page.keyboard.press("Escape");

  const other = await page.context().newPage();
  try {
    await install(other, false, false, []);
    await other.goto(requestUrl);
    await expect(
      other.getByRole("button", { name: "Подготовить заявку на провайдера" }),
    ).toBeVisible();
    await expect(
      other.getByRole("button", { name: "Проверить публикацию" }),
    ).toHaveCount(0);
  } finally {
    await other.close();
  }

  await page.reload();
  const check = page.getByRole("button", { name: "Проверить публикацию" });
  const connect = page.getByRole("button", {
    name: "Подключить аккаунт по заявке",
  });
  await expect(check).toBeVisible();
  expect(definitionReads).toBe(0);
  const saved = await page.evaluate(() => {
    const key = Object.keys(window.sessionStorage).find(
      (candidate) =>
        candidate.startsWith("kodex.tab.") &&
        candidate.includes("organization-provider-accounts"),
    );
    return key ? window.sessionStorage.getItem(key) : null;
  });
  expect(saved).toBe(
    JSON.stringify({ providerId: "test-publish-request", sha256 }),
  );
  async function checkStatus(message: string): Promise<void> {
    await check.click();
    await expect(page.getByText(message, { exact: true })).toBeVisible();
  }
  await checkStatus("Маршрут пока не опубликован.");
  const candidate: ProviderDefinition = {
    key: definitionKey,
    name: "Точное установочное определение",
    description: "",
    authorizationMethods: ["API_KEY"],
    modelIds: ["test/model"],
    defaultModelId: "test/model",
    available: false,
    ready: false,
    readinessBlockers: [],
  };
  result = { ...candidate, registrationSha256: sha256 };
  await checkStatus("Маршрут опубликован, но подключение недоступно.");
  result = { ...candidate, available: true };
  await checkStatus("У опубликованного маршрута отсутствует отпечаток заявки.");
  result = {
    ...candidate,
    available: true,
    registrationSha256: "a".repeat(64),
  };
  await checkStatus("Опубликованная редакция маршрута отличается от заявки.");
  readFails = true;
  await checkStatus("Не удалось проверить публикацию. Повторите проверку.");
  readFails = false;
  await expect(connect).toHaveCount(0);

  result = { ...candidate, available: true, registrationSha256: sha256 };
  await checkStatus("Отпечаток опубликованного маршрута совпал с заявкой.");
  await connect.click();
  const create = page.getByRole("dialog", { name: "Добавить учётную запись" });
  await expect(create.getByText(candidate.name, { exact: true })).toBeVisible();
  await expect(create.getByText(definitionKey, { exact: true })).toBeVisible();
  await expect(create.getByRole("button", { name: "Провайдер" })).toHaveCount(
    0,
  );
  await page.keyboard.press("Escape");
  await expect(create).toHaveCount(0);
  await expect(connect).toBeFocused();
  await connect.click();
  await create.getByLabel("Название").fill("Аккаунт проверенной редакции");
  await create.getByRole("button", { name: "Создать" }).click();
  await expect(
    page.getByText(
      "Маршрут изменился после проверки. Проверьте публикацию ещё раз.",
      { exact: true },
    ),
  ).toBeVisible();
  await expect(
    page.getByText("Registration changed", { exact: true }),
  ).toHaveCount(0);
  await expect(check).toBeFocused();
  expect(creates).toHaveLength(1);
  expect(creates[0]?.input).toEqual({
    definitionKey,
    name: "Аккаунт проверенной редакции",
    expectedRegistrationSha256: sha256,
  });
  let releaseRead!: () => void;
  held = new Promise((resolve) => {
    releaseRead = resolve;
  });
  const heldDone = new Promise<void>((resolve) => {
    heldFinished = resolve;
  });
  const nextRead = definitionReads + 1;
  try {
    await check.click();
    await expect(
      page.getByText("Проверяем опубликованный маршрут…"),
    ).toBeVisible();
    await expect.poll(() => definitionReads).toBe(nextRead);
    await page.getByRole("button", { name: "Убрать заявку" }).click();
  } finally {
    releaseRead();
  }
  await heldDone;
  held = undefined;
  heldFinished = undefined;
  await expect(check).toHaveCount(0);
  await expect(connect).toHaveCount(0);

  expect(await downloadRegistration()).toBe(sha256);
  await page.keyboard.press("Escape");
  await checkStatus("Отпечаток опубликованного маршрута совпал с заявкой.");
  await connect.click();
  rejectCreate = false;
  await create.getByLabel("Название").fill("Аккаунт проверенной редакции");
  await create.getByRole("button", { name: "Создать" }).click();
  await expect(
    page.getByRole("dialog", {
      name: "Авторизация: Аккаунт проверенной редакции",
    }),
  ).toBeVisible();
  expect(creates).toHaveLength(3);
  expect(creates[1]?.input).toEqual(creates[0]?.input);
  expect(creates[2]).toEqual(creates[1]);
  expect(creates[1]?.key).toBeTruthy();
  expect(creates[1]?.key).not.toBe(creates[0]?.key);
  await expect(check).toHaveCount(0);
  expect(fixture.failures).toEqual([]);
});

test("маршрут доступен для подключения до появления рабочей модели", async ({
  page,
}) => {
  const definition: ProviderDefinition = {
    key: "opencode-new-route",
    name: "New route",
    description: "Fixture",
    authorizationMethods: ["API_KEY"],
    modelIds: [],
    defaultModelId: "",
    available: true,
    ready: false,
    readinessBlockers: ["ELIGIBLE_PROVIDER_MODEL_MISSING"],
  };
  const fixture = await install(page, false, false, [
    definition,
    {
      ...definition,
      key: "opencode-disabled",
      available: false,
      readinessBlockers: ["PROVIDER_DISABLED"],
    },
  ]);
  await page.goto("/e2e/fixtures/impact.html?kind=provider&realtime=1");
  const rows = page.locator(".provider-readiness__row");
  const connectable = rows.filter({ hasText: definition.key });
  await expect(connectable).toContainText("Нет модели");
  await expect(connectable).toContainText("Можно подключить аккаунт");
  await expect(connectable).not.toContainText("Недоступно");
  const disabled = rows.filter({ hasText: "opencode-disabled" });
  await expect(disabled).toContainText("Недоступно");
  await expect(disabled).not.toContainText("Можно подключить аккаунт");
  expect(fixture.writes).toEqual([]);
});

test("отправленная заявка переживает reload и требует проверки установленной редакции", async ({
  page,
}) => {
  const fixture = await install(page, false, false, []);
  const providerId = "durable-request";
  const definitionKey = `opencode-${providerId}`;
  const registrationRef = "preg_0123456789ABCDEFGHIJKLMN";
  const registrationURL = "/api/v1/provider-route-registrations";
  let registration:
    | {
        ref: string;
        version: number;
        providerId: string;
        definitionKey: string;
        registrationSha256: string;
        state: string;
        submittedAt: string;
        updatedAt: string;
      }
    | undefined;
  const submissionKeys: (string | undefined)[] = [];
  const cancellationConditions: (string | undefined)[] = [];
  const installed: { definition?: ProviderDefinition } = {};
  await page.route(`**${registrationURL}`, async (route) => {
    if (route.request().method() === "GET") {
      await route.fulfill({
        json: { items: registration ? [registration] : [] },
      });
      return;
    }
    expect(route.request().method()).toBe("POST");
    submissionKeys.push(route.request().headers()["idempotency-key"]);
    const body = route.request().postDataJSON() as unknown;
    expect(body).toEqual({
      schema: "kodex.model-provider-registration/v1",
      provider_id: providerId,
      base_url: "https://models.example.com/v1",
      api: "CHAT_COMPLETIONS",
      route_kind: "DIRECT",
      models: [
        {
          id: "test/model",
          context_window_tokens: 8192,
          maximum_output_tokens: 512,
        },
      ],
    });
    registration ??= {
      ref: registrationRef,
      version: 1,
      providerId,
      definitionKey,
      registrationSha256: createHash("sha256")
        .update(JSON.stringify(body))
        .digest("hex"),
      state: "SUBMITTED",
      submittedAt: "2026-12-14T09:00:00Z",
      updatedAt: "2026-12-14T09:00:00Z",
    };
    if (submissionKeys.length === 1) {
      await route.abort("failed");
      return;
    }
    await route.fulfill({ status: 201, json: { registration } });
  });
  let catalogReads = 0;
  await page.route("**/api/v1/provider-definitions?**", async (route) => {
    if (
      new URL(route.request().url()).searchParams.get("query") !== definitionKey
    ) {
      catalogReads++;
      await route.fallback();
      return;
    }
    await route.fulfill({
      json: { items: installed.definition ? [installed.definition] : [] },
    });
  });
  await page.route(
    `**${registrationURL}/${registrationRef}/cancel`,
    async (route) => {
      expect(route.request().method()).toBe("POST");
      expect(route.request().headers()["idempotency-key"]).toBeTruthy();
      cancellationConditions.push(route.request().headers()["if-match"]);
      if (!registration) throw new Error("Registration receipt missing");
      registration = { ...registration, state: "PUBLISHED", version: 2 };
      await route.fulfill({
        status: 412,
        json: {
          status: 412,
          code: "VERSION_OR_STATE_CONFLICT",
          retryable: true,
        },
      });
    },
  );
  await page.goto("/e2e/fixtures/impact.html?kind=provider&realtime=1");
  await page
    .getByRole("button", { name: "Подготовить заявку на провайдера" })
    .click();
  const dialog = page.getByRole("dialog", {
    name: "Заявка на новый маршрут провайдера",
  });
  await dialog.getByLabel("Постоянный ID провайдера").fill(providerId);
  await dialog
    .getByLabel("Базовый HTTPS-адрес API")
    .fill("https://models.example.com/v1");
  await dialog.getByLabel("Точный ID модели").fill("test/model");
  await dialog.getByLabel("Размер контекста в токенах").fill("8192");
  await dialog.getByLabel("Максимум токенов в ответе").fill("512");
  await dialog.getByRole("button", { name: "Отправить заявку" }).click();
  await expect(dialog).toHaveCount(0);
  expect(submissionKeys).toEqual([expect.any(String), submissionKeys[0]]);
  await page.reload();
  await expect(page.getByText("Заявка отправлена")).toBeVisible();
  await expect(page.getByText(registrationRef, { exact: true })).toBeVisible();
  const cancel = page.getByRole("button", { name: "Отменить заявку" });
  await expect(cancel).toBeVisible();
  const connect = page
    .getByRole("region", { name: "Заявки на маршруты" })
    .getByRole("button", {
      name: "Подключить аккаунт по заявке",
    });
  await expect(connect).toHaveCount(0);
  const readsBeforePublication = catalogReads;
  await cancel.click();
  await expect(cancel).toHaveCount(0);
  await expect.poll(() => catalogReads).toBeGreaterThan(readsBeforePublication);
  expect(cancellationConditions).toEqual(['"1"']);
  if (!registration) throw new Error("Registration receipt missing");
  await connect.click();
  await expect(page.getByText("Маршрут пока не опубликован.")).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  installed.definition = {
    key: definitionKey,
    name: "Проверенный маршрут",
    description: "",
    authorizationMethods: ["API_KEY"],
    modelIds: ["test/model"],
    defaultModelId: "test/model",
    available: true,
    ready: false,
    readinessBlockers: [],
    registrationSha256: registration.registrationSha256,
  };
  await connect.click();
  await expect(
    page
      .getByRole("dialog", { name: "Добавить учётную запись" })
      .getByText(definitionKey, { exact: true }),
  ).toBeVisible();
  expect(fixture.failures).toEqual([]);
});

test("заявка перезаполняет степени и бюджет при смене протокола", async ({
  page,
}) => {
  const fixture = await install(page, false, false, []);
  await page.goto("/e2e/fixtures/impact.html?kind=provider&realtime=1");
  await page
    .getByRole("button", { name: "Подготовить заявку на провайдера" })
    .click();
  const dialog = page.getByRole("dialog", {
    name: "Заявка на новый маршрут провайдера",
  });
  await dialog.getByLabel("Постоянный ID провайдера").fill("test-reasoning");
  await dialog
    .getByLabel("Базовый HTTPS-адрес API")
    .fill("https://models.example.com/v1");
  await dialog.getByLabel("Точный ID модели").fill("test/model");
  await dialog.getByLabel("Размер контекста в токенах").fill("8192");
  await dialog.getByLabel("Максимум токенов в ответе").fill("4096");
  const api = dialog.getByLabel("Протокол API");
  const submit = dialog.getByRole("button", { name: "Скачать заявку JSON" });
  const effort = dialog.getByLabel("Степень рассуждений по умолчанию");
  const image = dialog.getByRole("checkbox", { name: "Принимает изображения" });
  await image.check();
  await api.selectOption("RESPONSES");
  await dialog.getByRole("checkbox", { name: "xhigh", exact: true }).check();
  await dialog.getByRole("checkbox", { name: "low", exact: true }).check();
  await effort.selectOption("xhigh");
  let pending = page.waitForEvent("download");
  await submit.click();
  let download = await pending;
  expect(
    JSON.parse(await readFile(await download.path(), "utf8")),
  ).toMatchObject({
    api: "RESPONSES",
    models: [
      {
        image_input: true,
        reasoning_effort: {
          allowed_efforts: ["low", "xhigh"],
          default_effort: "xhigh",
        },
      },
    ],
  });

  await api.selectOption("CHAT_COMPLETIONS");
  await expect(
    dialog.getByRole("checkbox", { name: "xhigh", exact: true }),
  ).toHaveCount(0);
  await expect(
    dialog.getByRole("checkbox", { name: "low", exact: true }),
  ).toBeChecked();
  await expect(effort).toHaveValue("");
  await submit.click();
  await expect(effort).toBeFocused();
  await expect(effort).toHaveAttribute("aria-invalid", "true");
  await effort.selectOption("low");

  await api.selectOption("MESSAGES");
  await expect(dialog.getByRole("checkbox")).toHaveCount(1);
  await expect(image).toBeChecked();
  const budget = dialog.getByLabel(
    "Бюджет рассуждений в токенах (необязательно)",
  );
  await expect(budget).toHaveAttribute("max", "2048");
  await budget.fill("2049");
  await submit.click();
  await expect(budget).toBeFocused();
  await expect(budget).toHaveAttribute("aria-invalid", "true");
  await budget.fill("2048");
  pending = page.waitForEvent("download");
  await submit.click();
  download = await pending;
  expect(
    JSON.parse(await readFile(await download.path(), "utf8")),
  ).toMatchObject({
    api: "MESSAGES",
    models: [
      {
        id: "test/model",
        context_window_tokens: 8192,
        maximum_output_tokens: 4096,
        thinking_budget_tokens: 2048,
        image_input: true,
      },
    ],
  });
  const messagePayload = JSON.parse(
    await readFile(await download.path(), "utf8"),
  ) as unknown;
  expect(messagePayload).not.toHaveProperty("models.0.reasoning_effort");
  await api.selectOption("RESPONSES");
  await expect(budget).toHaveCount(0);
  await expect(
    dialog.getByRole("checkbox", { name: "low", exact: true }),
  ).not.toBeChecked();
  await api.selectOption("MESSAGES");
  await expect(budget).toHaveValue("");
  expect(fixture.writes).toEqual([]);
  expect(fixture.failures).toEqual([]);
});

test("выбор одноимённых провайдеров сохраняет точный ключ", async ({
  page,
}) => {
  const definition: ProviderDefinition = {
    key: "opencode-synthetic",
    name: "OpenCode",
    description: "OpenCode",
    authorizationMethods: ["API_KEY"],
    modelIds: ["fixture-a"],
    defaultModelId: "fixture-a",
    available: true,
    ready: true,
    readinessBlockers: [],
  };
  const alternate = {
    ...definition,
    key: "opencode-alternative",
    modelIds: ["fixture-b", "fixture-c", "fixture-d"],
    defaultModelId: "",
  };
  const fixture = await install(page, false, false, [definition, alternate]);
  await page.goto("/e2e/fixtures/impact.html?kind=provider&realtime=1");
  const catalog = page.getByRole("table").filter({
    has: page.getByRole("columnheader", { name: "Провайдер" }),
  });
  const primaryRow = catalog
    .getByRole("row")
    .filter({ hasText: "opencode-synthetic" });
  const alternateRow = catalog
    .getByRole("row")
    .filter({ hasText: "opencode-alternative" });
  await expect(primaryRow.getByText("OpenCode", { exact: true })).toHaveCount(
    1,
  );
  await expect(
    primaryRow.getByText("Модель по умолчанию — fixture-a"),
  ).toBeVisible();
  await expect(
    alternateRow.getByText("Модели — fixture-b, fixture-c и ещё 1"),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Обновить список учётных записей" }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "Добавить учётную запись" }).click();
  const dialog = page.getByRole("dialog", { name: "Добавить учётную запись" });
  await dialog
    .getByRole("textbox", { name: "Название" })
    .fill("Проверка выбора");
  const create = dialog.getByRole("button", { name: "Создать", exact: true });
  const provider = dialog.getByRole("button", {
    name: "Провайдер",
    exact: true,
  });
  await expect(create).toBeDisabled();
  await provider.click();
  const chooser = page.getByRole("dialog", { name: "Провайдер", exact: true });
  await expect(
    chooser.getByRole("option", {
      name: "OpenCode · opencode-synthetic Модель по умолчанию — fixture-a",
      exact: true,
    }),
  ).toBeVisible();
  await expect(
    chooser.getByRole("option", {
      name: "OpenCode · opencode-alternative Модели — fixture-b, fixture-c и ещё 1",
      exact: true,
    }),
  ).toBeVisible();
  await chooser.getByRole("combobox").fill("alternative");
  await expect(chooser.getByRole("option")).toHaveCount(1);
  await chooser
    .getByRole("option", {
      name: "OpenCode · opencode-alternative Модели — fixture-b, fixture-c и ещё 1",
      exact: true,
    })
    .click();
  await expect(provider).toContainText("opencode-alternative");
  await expect(create).toBeEnabled();
  await provider.click();
  await expect(
    chooser.getByRole("option", {
      name: "OpenCode · opencode-alternative Модели — fixture-b, fixture-c и ещё 1",
      exact: true,
    }),
  ).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Escape");
  await expect(provider).toBeFocused();
  expect(fixture.failures).toEqual([]);
});

test("ожидание списка учётных записей не выглядит как пустой каталог", async ({
  page,
}) => {
  const fixture = await install(page, false, true);
  // Оба источника ещё ожидаются. Время первого HTTP-ответа не зависит от скорости браузера.
  let releaseAccounts!: () => void;
  const waiting = new Promise<void>((resolve) => {
    releaseAccounts = resolve;
  });
  await page.route(/\/api\/v1\/provider-accounts(?:\?|$)/, async (route) => {
    await waiting;
    await route.fallback();
  });
  await page.goto(
    "/e2e/fixtures/impact.html?kind=provider&realtime=1&providerSnapshot=pending",
  );
  const workspace = page.locator(".providers-workspace");
  await expect(workspace.locator(".skeleton-stack")).toBeVisible();
  await expect(workspace.locator(".empty-state")).toHaveCount(0);
  await expect.poll(fixture.realtimeReady).toBe(true);
  fixture.completeProviderBootstrap();
  releaseAccounts();
  await expect(workspace.locator(".provider-account-row")).toHaveCount(1);
  await expect(workspace.locator(".skeleton-stack")).toHaveCount(0);
  await page.unrouteAll({ behavior: "wait" });
  expect(fixture.failures).toEqual([]);
});

for (const width of [390, 2900]) {
  test(`synthetic: FAILED Delete, server action и отдельный UNKNOWN replay ${String(width)}px`, async ({
    page,
  }) => {
    const fixture = await install(page, true);
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/e2e/fixtures/impact.html?kind=provider");
    await page
      .getByRole("button", { name: "Зависимости и удаление", exact: true })
      .click();
    const dialog = page.getByRole("dialog", {
      name: "Зависимости и удаление",
      exact: true,
    });
    await expect(
      dialog.getByText("Очистка не завершилась", { exact: true }),
    ).toBeVisible();
    const requestDelete = dialog.getByRole("button", {
      name: "Запросить удаление",
      exact: true,
    });
    await expect(requestDelete).toHaveCount(0);
    expect(fixture.writes).toHaveLength(0);
    fixture.allowDeletion();
    await dialog
      .getByRole("button", { name: "Перечитать состояние", exact: true })
      .click();
    await expect(requestDelete).toBeEnabled();
    await requestDelete.click();
    await dialog
      .getByRole("button", { name: "Подтвердить команду", exact: true })
      .click();
    const retry = dialog.getByRole("button", {
      name: "Повторить исходную команду",
      exact: true,
    });
    await expect(retry).toBeVisible();
    await expect(requestDelete).toBeDisabled();
    await page.waitForTimeout(500);
    expect(fixture.writes).toHaveLength(1);
    await retry.click();
    await expect(retry).toHaveCount(0);
    await expect(requestDelete).toBeEnabled();
    expect(fixture.writes).toHaveLength(2);
    await dialog.screenshot({
      path: test.info().outputPath(`provider-failed-${String(width)}.png`),
    });
    await requestDelete.click();
    await dialog
      .getByRole("button", { name: "Подтвердить команду", exact: true })
      .click();
    await expect(
      dialog.getByText("Учётная запись удалена после очистки", { exact: true }),
    ).toBeVisible();
    await expect(requestDelete).toHaveCount(0);
    expect(fixture.writes).toHaveLength(3);
    expect(fixture.failures).toEqual([]);
  });
  test(`synthetic: provider queue selection и exact UNKNOWN recovery ${String(width)}px`, async ({
    page,
  }) => {
    const fixture = await install(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/e2e/fixtures/impact.html?kind=provider");
    await page
      .getByRole("button", { name: "Зависимости и удаление", exact: true })
      .click();
    const dialog = page.getByRole("dialog", {
      name: "Зависимости и удаление",
      exact: true,
    });
    await expect(
      dialog.getByText(
        "Скрытых зависимостей: 2. Они также учитываются сервером при удалении.",
        { exact: true },
      ),
    ).toBeVisible();
    await expect(
      dialog.getByRole("link", { name: "Взвешенная политика", exact: true }),
    ).toHaveAttribute(
      "href",
      "/projects/project_test/agents/agent_pool?tab=runtime",
    );
    await expect(dialog.getByRole("checkbox")).toHaveCount(1);
    await dialog
      .getByRole("combobox", { name: "Вид зависимости", exact: true })
      .selectOption("QUEUED_TURN");
    await dialog.getByRole("checkbox").check();
    await dialog
      .getByRole("button", {
        name: "Отменить выбранные ожидающие Run: 1",
        exact: true,
      })
      .click();
    await dialog
      .getByRole("button", { name: "Подтвердить команду", exact: true })
      .click();
    const retry = dialog.getByRole("button", {
      name: "Повторить исходную команду",
      exact: true,
    });
    await expect(retry).toBeVisible();
    await page.waitForTimeout(500);
    expect(fixture.writes).toHaveLength(1);
    await retry.click();
    await expect(
      dialog.getByText("Выбранный Run 1: Отменён", { exact: true }),
    ).toBeVisible();
    expect(fixture.writes).toHaveLength(2);
    expect(fixture.failures).toEqual([]);
  });
  test(`synthetic: AUTHORIZED provider fresh verification и reauthorization ${String(width)}px`, async ({
    page,
  }) => {
    const fixture = await install(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/e2e/fixtures/impact.html?kind=provider&realtime=1");
    await expect.poll(() => fixture.realtimeReady()).toBe(true);
    await page
      .getByRole("button", { name: "Проверить сейчас", exact: true })
      .click();
    const dialog = page.getByRole("dialog", {
      name: "Авторизация: Учётная запись проверки",
      exact: true,
    });
    await expect(
      dialog.getByText("Проверка текущих учётных данных запрошена", {
        exact: true,
      }),
    ).toBeVisible();
    fixture.completeVerification();
    await expect(
      dialog.getByText("Доступность каталога подтверждена", { exact: true }),
    ).toBeVisible({ timeout: 10000 });
    expect(fixture.verificationReads()).toBe(0);
    expect(fixture.writes).toHaveLength(1);
    await dialog
      .getByRole("button", { name: "Переавторизовать", exact: true })
      .click();
    const credential = dialog.locator('input[name="provider-account-api-key"]');
    await expect(credential).toBeVisible();
    await credential.fill("synthetic-provider-replacement-key");
    await dialog.locator('button[type="submit"]').click();
    await expect(credential).toHaveCount(0);
    expect(fixture.writes[1]?.path).toMatch(/api-key-authorization$/);
    expect(fixture.writes[1]?.body).toEqual({
      apiKey: "synthetic-provider-replacement-key",
    });
    expect(fixture.failures).toEqual([]);
  });
}

test("решение привязано к проверенным адресам и праву на текущую заявку", async ({
  page,
}) => {
  await install(page, false, false, []);
  const path = "/api/v1/provider-route-registrations";
  const ref = "preg_0123456789ABCDEFGHIJKLMN";
  const routeInfo = {
    baseUrl: "https://models.example.com/v1",
    protocol: "CHAT_COMPLETIONS",
    modelIds: ["test/model"],
  };
  const item = {
    ref,
    providerId: "reviewed-model",
    definitionKey: "opencode-reviewed-model",
    registrationSha256: "b".repeat(64),
    version: 1,
    state: "SUBMITTED",
    submittedAt: "2026-12-14T09:00:00Z",
    updatedAt: "2026-12-14T09:00:00Z",
  };
  let canDecide = false;
  let plan = "a".repeat(64);
  let expiry = Date.now() - 10000;
  let state = "SUBMITTED";
  let attempts = 0;
  const receipt = () => ({
    ...item,
    state,
    version: state === "SUBMITTED" ? 1 : 2,
    ...(state === "DECLINED" ? { problemCode: "DECLINED_BY_OPERATOR" } : {}),
    review: {
      ...routeInfo,
      step: state === "SUBMITTED" ? "VERIFIED" : state,
      ...(state === "SUBMITTED"
        ? {
            addresses: ["203.0.113.1/32"],
            expiresAt: new Date(expiry).toISOString(),
            planSha256: plan,
          }
        : state === "DECLINED"
          ? { reasonCode: "DUPLICATE_ROUTE" }
          : {}),
    },
  });
  await page.route("**" + path, async (route) => {
    await route.fulfill({ json: { canDecide, items: [receipt()] } });
  });
  await page.route("**" + path + "/" + ref + "/*", async (route) => {
    const request = route.request();
    expect(request.method()).toBe("POST");
    expect(request.headers()["idempotency-key"]).toBeTruthy();
    expect(request.headers()["if-match"]).toBe('"1"');
    attempts++;
    if (request.url().endsWith("/approve")) {
      expect(request.postDataJSON()).toEqual({ planSha256: plan });
      state = "APPROVED";
    } else {
      expect(request.url()).toContain("/decline");
      expect(request.postDataJSON()).toEqual({ reasonCode: "DUPLICATE_ROUTE" });
      state = "DECLINED";
    }
    await route.fulfill({ json: { registration: receipt() } });
  });
  await page.goto("/e2e/fixtures/impact.html?kind=provider&realtime=1");
  const region = page.getByRole("region", { name: "Заявки на маршруты" });
  const approval = region.getByRole("button", {
    name: "Одобрить",
    exact: true,
  });
  await expect(region.getByText(item.providerId)).toBeVisible();
  await expect(approval).toHaveCount(0);
  canDecide = true;
  await region.getByRole("button", { name: "Обновить заявки" }).click();
  await approval.click();
  const dialog = page.getByRole("dialog", { name: "Проверка маршрута" });
  const approve = dialog.getByRole("button", { name: "Одобрить", exact: true });
  await expect(approve).toBeDisabled();
  await expect(dialog.getByText(/Срок подтверждения истёк/)).toBeVisible();
  expiry = Date.now() + 600000;
  await dialog.getByRole("button", { name: "Обновить заявки" }).click();
  await expect(dialog.getByText("203.0.113.1/32")).toBeVisible();
  await expect(dialog.getByText("test/model")).toBeVisible();
  await expect(approve).toBeDisabled();
  const consent = dialog.getByRole("checkbox");
  await consent.check();
  await expect(approve).toBeEnabled();
  plan = "c".repeat(64);
  await expect(consent).not.toBeChecked({ timeout: 15000 });
  expect(attempts).toBe(0);
  await consent.check();
  await approve.click();
  await expect(dialog).toHaveCount(0);
  await expect(region.getByText(/Одобрена. Маршрут/)).toBeVisible();
  await expect(approval).toHaveCount(0);
  state = "SUBMITTED";
  await page.reload();
  await region.getByRole("button", { name: "Отклонить" }).click();
  const decline = dialog.getByRole("button", { name: "Отклонить" });
  await expect(decline).toBeDisabled();
  await dialog.getByRole("combobox").selectOption("DUPLICATE_ROUTE");
  await decline.click();
  await expect(region.getByText("Такой маршрут уже есть")).toBeVisible();
  await expect(region.getByText("Публикация маршрута отклонена.")).toHaveCount(
    0,
  );
  expect(attempts).toBe(2);
});

for (const width of [320, 390, 1440]) {
  test(`локальный HTTP-провайдер, проверка ключа и модели, ${String(width)}px`, async ({
    page,
  }) => {
    const definitions: ProviderDefinition[] = [];
    const fixture = await install(page, false, false, definitions);
    const path = "/api/v1/provider-route-registrations";
    const ref = "preg_0123456789ABCDEFGHIJKLMN";
    const baseUrl = "http://192.168.10.50:8080/api/v1";
    const accountRef = "pacc_local_test";
    const api = "CHAT_COMPLETIONS";
    const key = "test-only-local-credential";
    let allowed = false;
    let state = "";
    let definitionKey = "";
    let sha256 = "";
    let providerId = "";
    let serverResult = "UNVERIFIED_SOURCE";
    let phase = serverResult;
    let refreshed = false;
    let failProjection = false;
    let releaseRefresh!: () => void;
    const heldRefresh = new Promise<void>((resolve) => {
      releaseRefresh = resolve;
    });
    let writes = 0;
    let checks = 0;
    const consoleErrors: string[] = [];
    page.on("console", (message) => {
      if (message.type() === "error" || message.text().includes(key))
        consoleErrors.push(message.type());
    });
    function receipt() {
      return {
        ref,
        providerId,
        definitionKey,
        registrationSha256: sha256,
        state,
        version: state === "SUBMITTED" ? 1 : state === "APPROVED" ? 2 : 3,
        submittedAt: "2026-12-29T05:10:00Z",
        updatedAt: "2026-12-29T05:10:00Z",
        review: {
          baseUrl,
          protocol: api,
          modelIds: [],
          step: state === "SUBMITTED" ? "VERIFIED" : state,
          ...(state === "SUBMITTED"
            ? {
                addresses: ["192.168.10.50/32"],
                expiresAt: "2099-12-31T23:59:59Z",
                planSha256: "a".repeat(64),
              }
            : {}),
        },
      };
    }
    await page.route("**" + path, async (route) => {
      const req = route.request();
      if (req.method() === "GET") {
        await route.fulfill({
          json: { canDecide: allowed, items: state ? [receipt()] : [] },
        });
        return;
      }
      expect(allowed).toBe(true);
      expect(req.headers()["idempotency-key"]).toBeTruthy();
      const input = req.postDataJSON() as { provider_id: string };
      expect(input).toEqual({
        schema: "kodex.model-provider-registration/v1",
        provider_id: expect.stringMatching(/^local-[a-f0-9]{24}$/),
        base_url: baseUrl,
        api,
        route_kind: "DIRECT",
        probe_mode: "MAX_TOKENS",
        models: [],
      });
      providerId = input.provider_id;
      definitionKey = "opencode-" + providerId;
      sha256 = createHash("sha256").update(JSON.stringify(input)).digest("hex");
      state = "SUBMITTED";
      await route.fulfill({ status: 201, json: { registration: receipt() } });
    });
    await page.route("**" + path + "/" + ref + "/approve", async (route) => {
      expect(route.request().headers()["if-match"]).toBe('"1"');
      expect(route.request().postDataJSON()).toEqual({
        planSha256: "a".repeat(64),
      });
      state = "APPROVED";
      await route.fulfill({ json: { registration: receipt() } });
    });
    let account: ProviderAccount;
    await page.route("**/api/v1/provider-accounts", async (route) => {
      if (route.request().method() !== "POST") return route.fallback();
      expect(state).toBe("PUBLISHED");
      expect(route.request().postDataJSON()).toEqual({
        definitionKey,
        name: baseUrl,
        expectedRegistrationSha256: sha256,
      });
      account = {
        ref: accountRef,
        version: 1,
        definitionKey,
        name: baseUrl,
        externalAccountMasked: "",
        state: "PENDING_AUTHORIZATION",
        enabled: true,
        ready: false,
        maximumConcurrentExecutions: 1,
        nextActions: ["CONFIGURE_CREDENTIAL"],
        createdAt: "2026-12-29T05:10:00Z",
        updatedAt: "2026-12-29T05:10:00Z",
      };
      await route.fulfill({ status: 201, json: account });
    });
    await page.route(
      `**/api/v1/provider-accounts/${accountRef}/api-key-authorization`,
      async (route) => {
        writes++;
        expect(route.request().headers()["if-match"]).toBe('"1"');
        expect(route.request().postDataJSON()).toEqual({ apiKey: key });
        account = {
          ...account,
          version: 2,
          state: "AUTHORIZED",
          nextActions: ["CONFIGURE_CREDENTIAL", "REFRESH_AUTHORIZATION"],
          authorization: {
            state: "AUTHORIZED",
            method: "API_KEY",
            ref: "authorization_local",
          },
        };
        await route.fulfill({ json: account });
      },
    );
    await page.route(
      `**/api/v1/provider-accounts/${accountRef}/verification`,
      async (route) => {
        checks++;
        expect(route.request().headers()["if-match"]).toBe(
          `"${String(account.version)}"`,
        );
        expect(route.request().method()).toBe("POST");
        const probe = route.request().postData() !== null;
        if (probe) {
          expect(route.request().postDataJSON()).toEqual({
            modelId: "llama/test",
          });
          phase = "NONE";
        } else {
          phase = serverResult;
          if (phase === "NONE") {
            await heldRefresh;
            refreshed = true;
            failProjection = true;
          }
        }
        account = {
          ...account,
          nextActions: refreshed
            ? ["CONFIGURE_CREDENTIAL"]
            : account.nextActions,
          version: account.version + 1,
          verification: {
            ref: "pverify_local_" + String(checks),
            accountVersion: account.version,
            credentialRevision: 1,
            state: phase === "NONE" ? "VERIFIED" : "FAILED",
            scope: probe
              ? "MODEL_EXECUTION_PROBE"
              : "CREDENTIALED_CATALOG_REACHABILITY",
            ...(probe ? { modelId: "llama/test" } : {}),
            requestedAt: "2026-12-29T05:10:00Z",
            completedAt: "2026-12-29T05:10:01Z",
            safeReason: probe
              ? "MODEL_PROBE_VERIFIED"
              : refreshed
                ? "CREDENTIAL_REACHABILITY_VERIFIED"
                : "CREDENTIAL_VERIFICATION_FAILED",
          },
        };
        await route.fulfill({ json: account });
      },
    );
    await page.route("**/api/v1/model-capabilities?**", async (route) => {
      const query = new URL(route.request().url()).searchParams;
      expect(query.get("providerAccountRef")).toBe(accountRef);
      expect(query.get("providerDefinitionKey")).toBe(definitionKey);
      if (failProjection) {
        failProjection = false;
        await route.fulfill({ json: { catalogDigest: "invalid" } });
        return;
      }
      const digest = (refreshed ? "e" : "d").repeat(64);
      const ok = phase === "NONE";
      await route.fulfill({
        json: {
          catalogRevision: "mcat_" + digest,
          catalogDigest: digest,
          catalogStatus: {
            state: ok ? "READY" : "FAILED",
            expiresAt: "2099-12-31T23:59:59Z",
            failure: phase,
          },
          items: ok
            ? [
                {
                  providerDefinitionKey: definitionKey,
                  id: "llama/test",
                  available: true,
                  readinessBlockers: [],
                  eligibleProviderAccountRefs: [accountRef],
                  defaultReasoningEffort: "",
                  reasoningEfforts: [],
                  contextWindowTokens: refreshed ? 65536 : 32768,
                  maximumOutputTokens: refreshed ? 8192 : 4096,
                  inputModalities: refreshed
                    ? ["text", "audio"]
                    : ["text", "image"],
                  outputModalities: ["text"],
                },
              ]
            : [],
          total: ok ? 1 : 0,
          nextPageToken: "",
        },
      });
    });
    await page.setViewportSize({ width, height: 820 });
    await page.goto("/e2e/fixtures/impact.html?kind=provider&realtime=1");
    const add = page.getByRole("button", {
      name: "Добавить локального провайдера",
    });
    const refresh = page
      .getByRole("region", { name: "Заявки на маршруты" })
      .getByRole("button", { name: "Обновить заявки" });
    await expect(refresh).toBeEnabled();
    await expect(add).toHaveCount(0);
    allowed = true;
    await refresh.click();
    await add.click();
    const modal = page.getByRole("dialog");
    const password = modal.locator('input[type="password"]');
    await expect(password).toHaveCount(0);
    await expect(
      modal.getByText(/полный адрес каталога с \/api\/v1\/models/),
    ).toBeVisible();
    await modal.getByLabel("Базовый URL").fill(baseUrl + "/models/");
    await modal.getByRole("combobox").selectOption(api);
    const next = modal.getByRole("button", { name: "Проверить адрес" });
    await expect(next).toBeDisabled();
    await modal.getByRole("checkbox").check();
    await next.click();
    await expect(modal.getByText("192.168.10.50/32")).toBeVisible();
    await expect(password).toHaveCount(0);
    await modal.getByRole("checkbox").check();
    await modal.getByRole("button", { name: "Одобрить", exact: true }).click();
    await expect(modal.getByText(/После публикации вы сможете/)).toBeVisible();
    await expect(password).toHaveCount(0);
    definitions.push({
      key: definitionKey,
      localHttp: true,
      name: "Локальный сервер",
      description: "",
      authorizationMethods: ["API_KEY"],
      available: true,
      ready: false,
      modelProbeAvailable: true,
      readinessBlockers: ["MODEL_MISSING"],
      modelIds: [],
      defaultModelId: "",
      registrationSha256: sha256,
    });
    state = "PUBLISHED";
    await modal.getByRole("button", { name: "Обновить заявки" }).click();
    await expect(modal.getByText(/передаются открытым текстом/)).toBeVisible();
    await expect(password).toHaveAttribute("autocomplete", "off");
    await password.fill(key);
    await modal.getByRole("button", { name: "Проверить и подключить" }).click();
    await expect(
      modal.getByText(/не вернул совместимый список моделей/),
    ).toBeVisible();
    await expect(password).toHaveCount(0);
    const updateModels = modal.getByRole("button", {
      name: "Обновить список моделей",
    });
    await expect(
      modal.getByRole("button", { name: "Проверить сейчас" }),
    ).toHaveCount(0);
    for (const [failure, expression] of [
      ["AUTHORIZATION_REJECTED", /Сервер отклонил ключ/],
      ["UNAVAILABLE", /Не удалось подключиться к серверу/],
    ] as const) {
      serverResult = failure;
      await updateModels.click();
      await expect(modal.getByText(expression)).toBeVisible();
    }
    await modal.getByLabel("Точный ID модели").fill("llama/test");
    await expect(
      modal.getByText(/Провайдер может списать плату/),
    ).toBeVisible();
    await modal
      .getByRole("button", { name: "Отправить пробный запрос" })
      .click();
    await expect(
      modal.getByText(/Минимальный вызов подтверждён/),
    ).toBeVisible();
    await expect(modal.getByText(/32768 \/ 4096/)).toBeVisible();
    await expect(modal.getByText(/text, image \/ text/)).toBeVisible();
    expect(
      await modal.evaluate((node) => node.scrollWidth <= node.clientWidth),
    ).toBe(true);
    serverResult = "NONE";
    try {
      await updateModels.click();
      await expect.poll(() => checks).toBe(5);
      await expect(updateModels).toBeDisabled();
      await expect(modal.getByText(/32768 \/ 4096/)).toHaveCount(0);
    } finally {
      releaseRefresh();
    }
    await modal
      .getByRole("button", { name: "Повторить загрузку списка" })
      .click();
    await expect(modal.getByText(/65536 \/ 8192/)).toBeVisible();
    await expect(modal.getByText(/text, audio \/ text/)).toBeVisible();
    await expect(updateModels).toHaveCount(0);
    await expect(modal.getByLabel("Точный ID модели")).toHaveCount(0);
    await modal.getByRole("button", { name: "Переавторизовать" }).click();
    await expect(modal.getByText(/передаются открытым текстом/)).toBeVisible();
    await expect(password).toHaveValue("");
    expect(
      await page.evaluate(
        (token) =>
          [
            document.body.textContent,
            JSON.stringify(sessionStorage),
            JSON.stringify(localStorage),
          ].some((item) => item.includes(token)),
        key,
      ),
    ).toBe(false);
    expect(writes).toBe(1);
    expect(checks).toBe(5);
    expect(consoleErrors).toEqual([]);
    expect(fixture.failures).toEqual([]);
  });
}
