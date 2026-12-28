import { expect, type Locator, type Page, type Route } from "@playwright/test";

const policyLabels = {
  NONE: "без согласования",
  HUMAN_EACH_EFFECT: "подтверждать каждое действие",
} as const;

export const grantOperations = {
  "github.read": "Читать репозиторий",
  "mattermost.notifications": "Отправлять уведомления",
  "mattermost.result_mirror": "Зеркалировать результат",
  "mattermost.inbound": "Получать входящие сообщения",
  "mattermost.gate_decisions": "Принимать решения Human Gate",
} as const;

interface GrantTarget {
  connectionName: string;
  connectionRef?: string;
  projectName: string;
  projectRef: string;
  agentName: string;
  agentRef: string;
  capabilityName: string;
  approvalPolicy: keyof typeof policyLabels;
}

interface CandidateChecks {
  denied?: boolean;
  beforeConfirm?: (wizard: Locator, confirm: Locator) => Promise<void>;
}

// Название проверяем отдельно от пояснений и идентификатора. Совпадения
// по части имени, дубли и подмена ссылки запрещают переход к подтверждению.
async function choose(
  page: Page,
  wizard: Locator,
  field: string,
  name: string,
  ref: string | undefined,
  denied?: string,
): Promise<string> {
  await wizard.getByRole("button", { name: field, exact: true }).click();
  const list = page.getByRole("listbox");
  await expect(list).toHaveCount(1);
  const byName = (title: string) =>
    list.getByRole("option").filter({
      has: page.getByText(title, { exact: true }).and(page.locator("strong")),
    });
  if (denied) await expect(byName(denied)).toBeDisabled();
  const option = byName(name);
  if (!(await option.count())) {
    await page
      .locator('input[role="combobox"][aria-expanded="true"]:visible')
      .fill(name);
  }
  await expect(option).toHaveCount(1);
  await expect(option).toBeEnabled();
  const listId = await list.getAttribute("id");
  const optionId = await option.getAttribute("id");
  if (!listId?.endsWith("-listbox") || !optionId)
    throw new Error("Missing grant picker identity");
  const prefix = listId.slice(0, -"-listbox".length) + "-option-";
  const selected = optionId.slice(prefix.length);
  if (
    !optionId.startsWith(prefix) ||
    !selected ||
    (ref !== undefined && selected !== ref)
  )
    throw new Error("Unexpected grant candidate identity");
  // Клик тоже привязываем к ссылке на случай перерисовки списка.
  const pinned = option.and(page.locator(`[id=${JSON.stringify(optionId)}]`));
  await pinned.click();
  return selected;
}

// Выдаём разрешение одному сотруднику на странице /integrations.
// Подтверждение последующих действий человеком остаётся отдельной операцией.
export async function grantCapability(
  page: Page,
  target: GrantTarget,
  checks: CandidateChecks = {},
): Promise<void> {
  const operation = Object.entries(grantOperations).find(
    ([, name]) => name === target.capabilityName,
  );
  if (!operation || !target.projectRef || !target.agentRef)
    throw new Error("Missing exact grant target");
  const [capabilityKey] = operation;
  await page.getByRole("tab", { name: /^Разрешения(?:\s*\d+\+?)?$/ }).click();
  await page
    .getByRole("button", { name: "Выдать разрешения", exact: true })
    .click();
  const wizard = page.getByRole("dialog", {
    name: "Выдать разрешения",
    exact: true,
  });
  const next = wizard.getByRole("button", { name: "Далее", exact: true });
  const connection = await choose(
    page,
    wizard,
    "Подключение",
    target.connectionName,
    target.connectionRef,
    checks.denied ? "Недоступное подключение" : undefined,
  );
  await expect(next).toBeEnabled();
  await next.click();
  await choose(page, wizard, "Проект", target.projectName, target.projectRef);
  await choose(
    page,
    wizard,
    "ИИ-сотрудники",
    target.agentName,
    target.agentRef,
    checks.denied ? "Недоступный получатель" : undefined,
  );
  await page.keyboard.press("Escape");
  await expect(next).toBeEnabled();
  await next.click();
  await choose(page, wizard, "Операция", target.capabilityName, capabilityKey);
  const policy = wizard.locator('select[name$="-approval-policy"]');
  await policy.selectOption({ value: target.approvalPolicy });
  await expect(policy).toHaveValue(target.approvalPolicy);
  await expect(next).toBeEnabled();
  await next.click();
  const confirm = wizard.getByRole("button", {
    name: "Подтвердить",
    exact: true,
  });
  await checks.beforeConfirm?.(wizard, confirm);
  const summary = wizard.locator(".grant-summary dd");
  await expect(summary).toHaveText([
    target.projectName,
    target.connectionName,
    target.capabilityName,
    /\S/,
    policyLabels[target.approvalPolicy],
  ]);
  const row = wizard.locator(".grant-review-results > li");
  await expect(row).toHaveCount(1);
  await expect(row.locator("strong")).toHaveText(target.agentName);
  // Между проверкой и нажатием список может обновиться. До отправки
  // сверяем и сам запрос. Повторная или чужая выдача не уходит на сервер.
  const pattern = "**/api/v1/integration-connections/*/grants";
  let sent = 0;
  const guard = async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const body = request.postDataJSON() as Record<string, unknown> | null;
    if (
      ++sent !== 1 ||
      request.method() !== "POST" ||
      url.origin !== new URL(page.url()).origin ||
      url.pathname !==
        `/api/v1/integration-connections/${encodeURIComponent(connection)}/grants` ||
      !body ||
      Object.keys(body).length !== 4 ||
      body.enabled !== true ||
      body.capabilityKey !== capabilityKey ||
      body.agentRef !== target.agentRef ||
      body.approvalPolicy !== target.approvalPolicy
    ) {
      await route.abort("blockedbyclient");
      throw new Error("Unexpected integration grant request");
    }
    await route.fallback();
  };
  await page.route(pattern, guard);
  try {
    await confirm.click();
    await expect(row.getByText("Выдано", { exact: true })).toBeVisible();
    await expect(confirm).toHaveCount(0);
    expect(sent).toBe(1);
  } finally {
    await page.unroute(pattern, guard);
  }
}
