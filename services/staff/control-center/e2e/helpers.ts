import { expect, type Locator, type Page } from "@playwright/test";
import type {
  Agent,
  AgentEffectiveCapabilityPage,
  InstructionCommand,
  RevisionImpactPlan,
} from "../src/shared/api/generated/openapi/types.gen";

const retryableProviderTurnResults = new Map([
  ["RUNTIMEPROVIDERUNAVAILABLE", "RUNTIME_PROVIDER_UNAVAILABLE"],
  ["PROVIDERRESULTUNVERIFIABLE", "i18n:PROVIDER_RESULT_UNVERIFIABLE"],
  ["PROVIDERRESULTUNKNOWN", "i18n:PROVIDER_RESULT_UNKNOWN"],
  [
    "PROVIDERRESPONSEINVALIDPROVIDERRESULTUNVERIFIABLE",
    "PROVIDER_RESPONSE_INVALID / i18n:PROVIDER_RESULT_UNVERIFIABLE",
  ],
]);

export type BrowserJsonReadback<T> = {
  readonly body: T;
  readonly status: number;
};

export function retryableProviderResult(
  renderedResult: string,
): string | undefined {
  const normalized = renderedResult
    .normalize("NFKC")
    .replace(/[^A-Za-z]/g, "")
    .toUpperCase();
  return retryableProviderTurnResults.get(normalized);
}

export async function readJsonWithNetworkRetry<T>(
  page: Page,
  path: string,
): Promise<BrowserJsonReadback<T>> {
  if (!path.startsWith("/api/")) {
    throw new Error("Read-only browser JSON path must start with /api/");
  }

  return retryReadOnlyBrowserAction(page, () =>
    page.evaluate(async (requestPath) => {
      const response = await fetch(requestPath);
      const rawBody = await response.text();
      if (!rawBody) {
        throw new Error(
          `Read-only browser JSON response is empty: status=${String(response.status)}`,
        );
      }
      return {
        body: JSON.parse(rawBody) as T,
        status: response.status,
      };
    }, path),
  );
}

export async function retryReadOnlyBrowserAction<T>(
  page: Page,
  action: () => Promise<T>,
): Promise<T> {
  return retryTransientBrowserAction(page, action);
}

export async function retryIdempotentBrowserAction<T>(
  page: Page,
  action: () => Promise<T>,
): Promise<T> {
  return retryTransientBrowserAction(page, action);
}

async function retryTransientBrowserAction<T>(
  page: Page,
  action: () => Promise<T>,
): Promise<T> {
  const retryDelays = [0, 200, 600, 1_500, 3_000];
  for (const [index, delay] of retryDelays.entries()) {
    if (delay > 0) await page.waitForTimeout(delay);
    try {
      return await action();
    } catch (error) {
      if (
        index === retryDelays.length - 1 ||
        !isTransientBrowserFetchFailure(error)
      ) {
        throw error;
      }
    }
  }

  throw new Error("Read-only browser JSON retry budget exhausted");
}

function isTransientBrowserFetchFailure(error: unknown): boolean {
  if (!(error instanceof Error)) return false;
  return /(?:TypeError: Failed to fetch|NetworkError when attempting to fetch resource|Load failed|net::ERR_(?:CONNECTION_RESET|NETWORK_CHANGED|CONNECTION_CLOSED))/.test(
    error.message,
  );
}

export async function gotoWithRetry(
  page: Page,
  url: string,
  options?: Parameters<Page["goto"]>[1],
  requirements: { readonly appShell?: boolean } = {},
): Promise<void> {
  const retryDelays = [0, 200, 600];
  for (const [index, delay] of retryDelays.entries()) {
    if (delay > 0) await page.waitForTimeout(delay);
    try {
      const response = await page.goto(url, options);
      if (!response) {
        throw new Error(
          `Navigation did not return a main document response for ${safeNavigationPath(page.url())}`,
        );
      }
      const contentType = response.headers()["content-type"] ?? "missing";
      if (!response.ok() || !contentType.toLowerCase().includes("text/html")) {
        throw new Error(
          [
            "Main document navigation failed",
            `path=${safeNavigationPath(response.url())}`,
            `status=${String(response.status())}`,
            `content-type=${safeContentType(contentType)}`,
          ].join("; "),
        );
      }
      if (requirements.appShell !== false) {
        await expect(page.locator("#app")).toBeVisible();
        await expect(page.locator("#main-content")).toBeVisible();
        await page.evaluate(
          () =>
            new Promise<void>((resolve) => {
              window.requestAnimationFrame(() =>
                window.requestAnimationFrame(() => resolve()),
              );
            }),
        );
        if (!navigationReachedExpectedPath(url, page.url())) {
          throw new Error(
            `Navigation ended at unexpected path: expected=${requestedNavigationPath(url)} actual=${safeNavigationPath(page.url())}`,
          );
        }
      }
      return;
    } catch (error) {
      const emptyAppShell =
        requirements.appShell !== false && (await hasEmptyAppShell(page));
      const unexpectedPath =
        error instanceof Error &&
        error.message.startsWith("Navigation ended at unexpected path:");
      if (
        index === retryDelays.length - 1 ||
        !(error instanceof Error) ||
        (!error.message.includes("net::ERR_NETWORK_CHANGED") &&
          !emptyAppShell &&
          !unexpectedPath)
      ) {
        throw error;
      }
    }
  }
}

export function navigationReachedExpectedPath(
  requestedURL: string,
  actualURL: string,
): boolean {
  const expected = requestedNavigationPath(requestedURL);
  const actual = safeNavigationPath(actualURL);
  if (expected === "/onboarding") {
    return actual === expected || actual === "/";
  }
  return actual === expected;
}

function requestedNavigationPath(raw: string): string {
  try {
    return new URL(raw, "https://kodex.invalid").pathname.slice(0, 512);
  } catch {
    return "invalid-url";
  }
}

async function hasEmptyAppShell(page: Page): Promise<boolean> {
  const app = page.locator("#app");
  if ((await app.count()) !== 1) return false;
  return app.evaluate((element) => element.childElementCount === 0);
}

function safeNavigationPath(raw: string): string {
  try {
    return new URL(raw).pathname.slice(0, 512);
  } catch {
    return "invalid-url";
  }
}

function safeContentType(value: string): string {
  return value.replace(/[^A-Za-z0-9!#$&^_.+\-/;= ]/g, "?").slice(0, 160);
}

export function routeRef(page: Page, segment: string): string {
  const parts = new URL(page.url()).pathname.split("/").filter(Boolean);
  const index = parts.indexOf(segment);
  const value = index >= 0 ? parts[index + 1] : undefined;
  if (!value) throw new Error(`Route does not contain ${segment} reference`);
  return value;
}

export async function expectPageHeading(
  page: Page,
  name: string | RegExp,
): Promise<void> {
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
}

export function runStatus(page: Page): Locator {
  return page.locator(".page-header__actions .status-badge").first();
}

export async function expectRunState(
  page: Page,
  state: string | RegExp,
  timeout = 600_000,
): Promise<void> {
  await expect(runStatus(page)).toHaveText(state, { timeout });
}

export async function waitForConnected(
  page: Page,
  timeout = 30_000,
): Promise<void> {
  const connection = page.getByRole("status", { name: "Подключено" });
  await expect(connection).toBeVisible({ timeout });
}

export async function createAgent(
  page: Page,
  projectRef: string,
  input: {
    name: string;
    purpose: string;
    role: string;
    instructions: string;
  },
): Promise<string> {
  await gotoWithRetry(page, `/projects/${projectRef}/agents`);
  await page.getByRole("button", { name: "Новый сотрудник" }).first().click();
  const dialog = page.getByRole("dialog", { name: "Новый сотрудник" });
  await dialog.getByLabel("Название").fill(input.name);
  await dialog.getByLabel("Назначение").fill(input.purpose);
  await dialog.getByLabel("Роль и описание").fill(input.role);
  await dialog.getByLabel("Инструкции").fill(input.instructions);
  await dialog.getByRole("button", { name: "Создать", exact: true }).click();
  await expect(page).toHaveURL(/\/agents\/[^/]+$/);
  return routeRef(page, "agents");
}

export async function publishAgent(page: Page): Promise<void> {
  const agentRef = routeRef(page, "agents");
  const readAgent = async () => {
    const response = await readJsonWithNetworkRetry<Agent>(
      page,
      `/api/v1/agents/${encodeURIComponent(agentRef)}`,
    );
    expect(response.status).toBe(200);
    expect(response.body.ref).toBe(agentRef);
    return response.body;
  };
  await page.locator("#agent-tab-instructions").click();
  let agent = await readAgent();
  const validate = page.getByRole("button", { name: "Проверить инструкции" });
  if (agent.draftInstructions && agent.draftInstructions.state !== "VALID") {
    await expect(validate).toBeEnabled();
    const validation = page.waitForResponse(
      (response) =>
        response.request().method() === "POST" &&
        new URL(response.url()).pathname ===
          `/api/v1/agents/${agentRef}/instruction-commands` &&
        (response.request().postDataJSON() as InstructionCommand).action ===
          "VALIDATE",
    );
    await validate.click();
    expect((await validation).status()).toBe(200);
    agent = await readAgent();
  }

  const publish = page.getByRole("button", { name: "Опубликовать инструкции" });
  if (agent.draftInstructions) {
    expect(agent.draftInstructions.state).toBe("VALID");
    await expect(publish).toBeEnabled();
    const prepared = page.waitForResponse(
      (response) =>
        response.request().method() === "POST" &&
        new URL(response.url()).pathname ===
          `/api/v1/agents/${agentRef}/instructions/impact-plans`,
    );
    await publish.click();
    const preparation = await prepared;
    expect(preparation.status()).toBe(200);
    expect(preparation.request().headers()["if-match"]).toBe(
      `"${String(agent.version)}"`,
    );
    const plan = (await preparation.json()) as RevisionImpactPlan;
    expect(plan.kind).toBe("AGENT_INSTRUCTIONS");
    expect(plan.state).toBe("PREPARED");
    expect(plan.sourceRef).toBe(agentRef);
    expect(plan.total).toBe(1);
    expect(plan.sourceVersion).toBe(agent.version);
    expect(plan.draftRef).toBe(agent.draftInstructions.ref);
    expect(plan.draftVersion).toBe(agent.draftInstructions.version);
    const panel = page.locator(".publication-impact");
    await expect(panel).toBeVisible();
    // Этот сценарий применяет инструкции своему Agent, а не всем consumers.
    const consumer = panel.getByRole("checkbox", {
      name: agent.name,
      exact: true,
    });
    await expect(consumer).toBeVisible();
    await consumer.check();
    const publication = page.waitForResponse(
      (response) =>
        response.request().method() === "POST" &&
        new URL(response.url()).pathname ===
          `/api/v1/agents/${agentRef}/instruction-commands` &&
        (response.request().postDataJSON() as InstructionCommand).action ===
          "PUBLISH",
    );
    await panel
      .getByRole("button", {
        name: "Опубликовать и обновить выбранных: 1",
        exact: true,
      })
      .click();
    const response = await publication;
    expect(response.status()).toBe(200);
    const command = response.request().postDataJSON() as InstructionCommand;
    expect(command.planRef).toBe(plan.ref);
    expect(command.selectedItemRefs).toHaveLength(1);
    expect(response.request().headers()["if-match"]).toBe(
      `"${String(plan.sourceVersion)}"`,
    );
    expect(response.request().headers()["idempotency-key"]).toBeTruthy();
    // Chrome может освободить тело уже завершённого mutation response после
    // перерисовки. Авторитетный readback доказывает применённый exact draft.
    await expect
      .poll(async () => (await readAgent()).instructionBinding?.revisionRef)
      .toBe(plan.draftRef);
    const published = await readAgent();
    expect(published.version).toBe(plan.sourceVersion + 1);
    expect(published.instructionBinding).toMatchObject({
      effective: true,
      revisionRef: plan.draftRef,
    });
    const impactDialog = page.getByRole("dialog", {
      name: "План публикации",
      exact: true,
    });
    await impactDialog.getByRole("button", { name: "Закрыть" }).click();
    await expect(impactDialog).toHaveCount(0);
  }
  // При создании сотрудника сервер уже опубликовал инструкции.
  // Во всех случаях проверяем состояние именно его текущей привязки.
  const current = await readAgent();
  expect(current.publishedInstructions?.state).toBe("PUBLISHED");
  expect(current.instructionBinding).toMatchObject({
    effective: true,
    revisionRef: current.publishedInstructions?.ref,
  });
  await expect(
    page.locator(
      "#agent-panel-instructions .instructions-panel__head .status-badge",
    ),
  ).toHaveAttribute("data-state", "PUBLISHED");
}

export async function ensureAgentCapability(
  page: Page,
  projectRef: string,
  agentRef: string,
  capabilityName: string | RegExp,
  requiredKey?: string,
): Promise<void> {
  const agentPath = `/api/v1/agents/${encodeURIComponent(agentRef)}`;
  await gotoWithRetry(page, `/projects/${projectRef}/agents/${agentRef}`);
  await page.locator("#agent-tab-access").click();
  const panel = page.locator("#agent-panel-access");
  if (requiredKey) await panel.getByRole("searchbox").fill(requiredKey);
  const title = page.locator("strong").filter({ hasText: capabilityName });
  const capability = panel
    .locator(".effective-capabilities__row")
    .filter({ has: title })
    .getByRole("checkbox");
  await expect(capability).toHaveCount(1);
  await expect(capability).toBeVisible();
  if (requiredKey) await expect(capability).toHaveValue(`${requiredKey}::`);
  if (!(await capability.isChecked())) {
    const response = page.waitForResponse(
      (candidate) =>
        candidate.request().method() === "POST" &&
        new URL(candidate.url()).pathname === `${agentPath}/commands`,
    );
    await capability.check();
    const result = await response;
    expect(result.ok()).toBe(true);
    if (requiredKey)
      expect(result.request().postDataJSON()).toEqual({
        action: "GRANT_CAPABILITY",
        capabilityKey: requiredKey,
      });
    await expect(panel.getByText("Сохраняем возможность…")).toHaveCount(0);
  }
  await expect(capability).toBeChecked();
  // Для немедленного запуска проверяем фактическую доступность после выдачи.
  // Другие сценарии могут отдельно привязать аккаунт модели следующим шагом.
  if (requiredKey) {
    const readback =
      await readJsonWithNetworkRetry<AgentEffectiveCapabilityPage>(
        page,
        `${agentPath}/effective-capabilities?query=${encodeURIComponent(requiredKey)}`,
      );
    expect(readback.status).toBe(200);
    expect(readback.body).toMatchObject({
      agentRef,
      projectRef,
      runtimeReady: true,
    });
    expect(
      readback.body.items.filter((item) => item.key === requiredKey),
    ).toEqual([
      expect.objectContaining({
        source: "PLATFORM",
        requested: true,
        effective: true,
        reason: "AVAILABLE",
      }),
    ]);
  }
}

export async function launchAgent(page: Page, task: string): Promise<string> {
  let panel = page.locator(".launch-panel");
  if ((await panel.count()) === 0) {
    await page.getByRole("tab", { name: "Профиль сотрудника" }).click();
    panel = page.locator(".launch-panel");
  }
  await expect(panel).toBeVisible();
  await panel.getByLabel("Задание").fill(task);
  await panel.getByRole("button", { name: "Запустить", exact: true }).click();
  await expect(page).toHaveURL(/\/runs\/[^/]+$/);
  return routeRef(page, "runs");
}

export async function waitForTerminalSuccess(page: Page): Promise<void> {
  await page.waitForFunction(
    () => {
      const state = document
        .querySelector(".page-header__actions .status-badge")
        ?.getAttribute("data-state");
      return ["SUCCEEDED", "FAILED", "CANCELLED"].includes(state ?? "");
    },
    undefined,
    { timeout: 600_000 },
  );
  const state = await runStatus(page).getAttribute("data-state");
  expect(
    state,
    `Run reached unexpected terminal state ${state ?? "UNKNOWN"}`,
  ).toBe("SUCCEEDED");
}

export async function assertNoDuplicateGraphNodes(page: Page): Promise<void> {
  const refs = await page
    .getByRole("region", { name: "Граф выполнения" })
    .locator('[role="button"][data-node-ref]')
    .evaluateAll((nodes) =>
      nodes.map((node) => node.getAttribute("data-node-ref") ?? ""),
    );
  expect(refs.every(Boolean)).toBe(true);
  expect(new Set(refs).size).toBe(refs.length);
}

// expectMobileViewport проверяет видимые границы панели и отсутствие горизонтального overflow.
// Конкретный viewport и содержимое остаются обязанностью сценария.
export async function expectMobileViewport(
  page: Page,
  assistant: Locator,
): Promise<void> {
  const bounds = await assistant.boundingBox();
  expect(bounds).not.toBeNull();
  expect(bounds?.x ?? -1).toBeGreaterThanOrEqual(0);
  expect((bounds?.x ?? 390) + (bounds?.width ?? 390)).toBeLessThanOrEqual(391);
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
}
