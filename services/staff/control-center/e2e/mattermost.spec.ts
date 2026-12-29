import { randomUUID } from "node:crypto";
import { readFile } from "node:fs/promises";

import { type APIRequestContext, type Page } from "@playwright/test";

import {
  loadE2EEnvironment,
  type MattermostE2EEnvironment,
} from "./environment";
import { expect, test } from "./fixtures";
import { grantCapability, grantOperations } from "./fixtures/grant-wizard";
import { mattermostPosts } from "./fixtures/mattermost-posts";
import { approveTestDeliveries } from "./fixtures/mattermost-approval";
import {
  createAgent,
  ensureAgentCapability,
  expectRunState,
  gotoWithRetry,
  launchAgent,
  publishAgent,
  routeRef,
  waitForTerminalSuccess,
} from "./helpers";

const environment = loadE2EEnvironment();
const mattermost = requireMattermost(environment.mattermost);

const projectName = `${environment.resourcePrefix} — клиентский сервис`;
const agentName = `${environment.resourcePrefix} — менеджер клиентов`;

function requireMattermost(
  value: MattermostE2EEnvironment | undefined,
): MattermostE2EEnvironment {
  if (!value) throw new Error("Mattermost E2E profile is required");
  return value;
}

test("необязательная Mattermost-доставка зеркалирует результат и не меняет core Run при outage", async ({
  page,
  request,
}) => {
  test.skip(environment.checkOnly, "check-only validates discovery and types");
  if (!mattermost.tokenFile)
    throw new Error("Mattermost token file is required");

  const token = (await readFile(mattermost.tokenFile, "utf8")).trim();
  if (!token || token.length > 4096 || /[\r\n]/.test(token)) {
    throw new Error("Mattermost token file must contain one bounded token");
  }

  expect(mattermost.healthyConnectionName).not.toBe(
    mattermost.outageConnectionName,
  );
  const marker = randomUUID();
  const resultMarker = randomUUID();
  const task = `Заказ ${marker}. Подготовь итог, опубликуй файл customer-result.txt и поясни результат.`;
  const projectRef = await createProject(page);
  const agentRef = await createAgent(page, projectRef, {
    name: agentName,
    purpose: "Готовить безопасные итоги для клиентов и сотрудников.",
    role: "Менеджер клиентского сервиса.",
    instructions: `Отвечай по-русски. В начале итогового ответа укажи код ${resultMarker} без изменений. Создай и опубликуй запрошенный текстовый файл.\n\n{{task_message}}`,
  });
  await publishAgent(page);
  await ensureAgentCapability(
    page,
    projectRef,
    agentRef,
    /^Файлы и знания$/,
    "platform.artifact.manage",
  );

  const deliveries = [
    [
      mattermost.healthyConnectionName,
      grantOperations["mattermost.notifications"],
    ],
    [
      mattermost.healthyConnectionName,
      grantOperations["mattermost.result_mirror"],
    ],
    [
      mattermost.outageConnectionName,
      grantOperations["mattermost.notifications"],
    ],
  ] as const;
  for (const [connectionName, capabilityName] of deliveries) {
    await gotoWithRetry(page, "/integrations");
    await grantCapability(page, {
      connectionName,
      projectName,
      agentName,
      capabilityName,
      approvalPolicy: "HUMAN_EACH_EFFECT",
      projectRef,
      agentRef,
    });
  }

  await gotoWithRetry(page, `/projects/${projectRef}/agents/${agentRef}`);
  const runRef = await launchAgent(page, task);
  await waitForTerminalSuccess(page);
  const runTitle = (await page.locator(".page-header h1").innerText()).trim();
  const deliveryTitle = Array.from(runTitle).slice(0, 300).join("");
  expect(deliveryTitle).toContain(marker);
  expect(
    await readPosts(request, token, deliveryTitle, resultMarker, null),
  ).toEqual({
    notifications: 0,
    results: 0,
  });
  const approvedResult = await approveTestDeliveries(
    page,
    projectRef,
    runRef,
    deliveryTitle,
    mattermost.channelName,
    deliveries,
    resultMarker,
  );

  // Завершение необязательной доставки читается при открытии запуска.
  const incident = page.locator(".delivery-notices .incident-row");
  await expect
    .poll(
      async () => {
        await page.reload();
        await expectRunState(page, "Завершён", 15_000);
        return incident.count();
      },
      { timeout: 180_000, intervals: [1_000, 2_000, 5_000] },
    )
    .toBe(1);
  await expect(incident).toContainText(
    /Не удалось доставить сообщение|Исход доставки неизвестен/,
  );
  await expect(incident).toContainText(
    /Повторная попытка доставки|Попытки доставки исчерпаны|Требуется сверить исход доставки/,
  );
  await expect(page.locator(".delivery-notices")).toContainText(
    "Запуск завершён успешно.",
  );
  const expected = { notifications: 1, results: 1 };
  await expect
    .poll(
      () =>
        readPosts(request, token, deliveryTitle, resultMarker, approvedResult),
      {
        timeout: 180_000,
        intervals: [1_000, 2_000, 5_000],
      },
    )
    .toEqual(expected);
  await gotoWithRetry(page, `/projects/${projectRef}/runs/${runRef}?chat=1`);
  await expect(
    page.locator('.result-file__name[title="customer-result.txt"]').first(),
  ).toBeVisible();
  expect(
    await readPosts(
      request,
      token,
      deliveryTitle,
      resultMarker,
      approvedResult,
    ),
  ).toEqual(expected);
});

async function createProject(page: Page): Promise<string> {
  await gotoWithRetry(page, "/projects");
  await page.getByRole("button", { name: "Новый Проект" }).first().click();
  const dialog = page.getByRole("dialog", { name: "Новый Проект" });
  await dialog.getByLabel("Название").fill(projectName);
  await dialog
    .getByLabel("Назначение")
    .fill("Готовить клиентские итоги без обязательной внешней системы.");
  await dialog.getByRole("button", { name: "Создать", exact: true }).click();
  await expect(page).toHaveURL(/\/projects\/[^/]+$/);
  return routeRef(page, "projects");
}

async function readPosts(
  request: APIRequestContext,
  token: string,
  title: string,
  resultMarker: string,
  approvedResult: string | null,
) {
  const headers = { Authorization: `Bearer ${token}` };
  const channelResponse = await request.get(
    `${mattermost.origin}/api/v4/teams/name/${encodeURIComponent(mattermost.teamName)}/channels/name/${encodeURIComponent(mattermost.channelName)}`,
    { headers, maxRedirects: 0 },
  );
  if (!channelResponse.ok()) {
    throw new Error(
      `Mattermost channel lookup failed with HTTP ${String(channelResponse.status())}`,
    );
  }
  const channel = (await channelResponse.json()) as { id?: unknown };
  if (typeof channel.id !== "string" || !channel.id) {
    throw new Error("Mattermost channel lookup returned no channel identity");
  }
  const postsResponse = await request.get(
    `${mattermost.origin}/api/v4/channels/${encodeURIComponent(channel.id)}/posts?per_page=100`,
    { headers, maxRedirects: 0 },
  );
  if (!postsResponse.ok()) {
    throw new Error(
      `Mattermost post read failed with HTTP ${String(postsResponse.status())}`,
    );
  }
  const body = (await postsResponse.json()) as { posts?: unknown };
  return mattermostPosts(
    body.posts,
    channel.id,
    title,
    resultMarker,
    approvedResult,
  );
}
