import { expect, type Page } from "@playwright/test";
import type { OwnerGate } from "../../src/shared/api/generated/openapi/types.gen";

import { grantOperations } from "./grant-wizard";
import { mattermostMirrorResult } from "./mattermost-posts";

// На отдельной установке разрешаем только указанные доставки нового запуска.
// Сопоставляем адрес и действие с ответом на запрос самой страницы, до клика.
export async function approveTestDeliveries(
  page: Page,
  projectRef: string,
  runRef: string,
  title: string,
  channel: string,
  targets: readonly (readonly [string, string])[],
  resultMarker?: string,
) {
  // Дожидаемся смены документа, чтобы не принять запоздалый ответ
  // предыдущей страницы. Повторять запрос на одобрение нельзя.
  await page.reload({ waitUntil: "commit" });
  const ownerGates = await page.waitForResponse((response) => {
    const url = new URL(response.url());
    return (
      url.origin === new URL(page.url()).origin &&
      url.pathname === "/api/v1/owner-gates" &&
      url.searchParams.get("projectRef") === projectRef &&
      response.request().method() === "GET" &&
      response.ok()
    );
  });
  const payload = (await ownerGates.json()) as { items: OwnerGate[] };
  const gates = payload.items.filter(
    (g) => g.runRef === runRef && g.state === "OPEN",
  );
  expect(gates).toHaveLength(targets.length);
  const approved = new Set<string>();
  const plan = targets.map(([name, operation]) => {
    const matches = gates.filter((g) => {
      const [destination, channelName, capability, task] =
        g.contextSummary.split("\n");
      return (
        g.scopeKind === "PROJECT" &&
        g.projectRef === projectRef &&
        !g.integrationIntent &&
        !g.kubernetesChild &&
        g.allowedDecisions.includes("APPROVE") &&
        g.nextActions.includes("RESOLVE_GATE") &&
        destination === name &&
        channelName === channel &&
        capability === operation &&
        task === title
      );
    });
    if (matches.length !== 1 || !matches[0] || approved.has(matches[0].ref))
      throw new Error("Unexpected delivery approval scope");
    const gate = matches[0];
    approved.add(gate.ref);
    return { gate, name, operation };
  });
  const mirrors = plan.filter(
    ({ operation }) =>
      operation === grantOperations["mattermost.result_mirror"],
  );
  if (mirrors.length !== 1 || !mirrors[0])
    throw new Error("Unexpected Mattermost mirror scope");
  const approvedResult = mattermostMirrorResult(
    mirrors[0].gate.contextSummary,
    resultMarker,
  );
  const decisions = page
    .locator(".run-workspace-toolbar")
    .getByRole("button", { name: "Решения", exact: true });
  await expect(decisions).toBeVisible();
  await decisions.click();
  const entries = page.locator(".gate-dialog article");
  await expect(entries).toHaveCount(plan.length);
  for (const [index, { gate, name, operation }] of plan.entries()) {
    const entry = entries.and(
      page.locator(`[data-gate-ref=${JSON.stringify(gate.ref)}]`),
    );
    await expect(
      entry.getByRole("heading", {
        name: "Подтверждение доставки во внешний канал",
        exact: true,
      }),
    ).toBeVisible();
    for (const field of [name, channel, operation, title])
      await expect(entry).toContainText(field);
    const resolved = page.waitForResponse((response) => {
      const url = new URL(response.url());
      return (
        url.origin === new URL(page.url()).origin &&
        url.pathname ===
          `/api/v1/owner-gates/${encodeURIComponent(gate.ref)}/resolution` &&
        response.request().method() === "POST"
      );
    });
    await entry.getByRole("button", { name: "Одобрить", exact: true }).click();
    expect((await resolved).ok()).toBe(true);
    await expect(entry).toHaveCount(0);
    await expect(entries).toHaveCount(plan.length - index - 1);
  }
  return approvedResult;
}
