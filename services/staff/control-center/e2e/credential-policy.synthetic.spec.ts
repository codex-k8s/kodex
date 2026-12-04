import { expect, test, type Page } from "@playwright/test";
import type { IntegrationConnection } from "../src/shared/api/generated/openapi/types.gen";
import { policyConnection } from "./fixtures/credential-policy-data";
import { installSyntheticCsrf } from "./fixtures/browser-session";
import { handleSyntheticRuntimeRequest } from "./synthetic-runtime-route";

async function setup(
  page: Page,
  lostResponse = false,
  state: IntegrationConnection["state"] = "DISABLED",
  readonly = false,
  table = false,
) {
  let current: IntegrationConnection = {
    ...structuredClone(policyConnection),
    state,
  };
  let writes = 0;
  const failures: string[] = [];
  page.on("pageerror", (error) => failures.push(error.message));
  await installSyntheticCsrf(page.context(), "p");
  await page.route("**/*", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const connectionPath = `/api/v1/integration-connections/${policyConnection.ref}`;
    if (path === connectionPath && request.method() === "GET") {
      await route.fulfill({ status: 200, json: current });
      return;
    }
    if (
      path === `${connectionPath}/credential-policy` &&
      request.method() === "PUT"
    ) {
      writes++;
      expect(request.headers()["if-match"]).toBe(
        `"${String(current.version)}"`,
      );
      expect(request.headers()["x-csrf-token"]).toBeTruthy();
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      const body: unknown = request.postDataJSON();
      expect(body).toEqual({
        policy: writes === 1 ? "INITIATOR_REQUIRED" : "PROJECT_SHARED",
      });
      current = {
        ...current,
        version: current.version + 1,
        credentialPolicy:
          writes === 1 ? "INITIATOR_REQUIRED" : "PROJECT_SHARED",
      };
      if (lostResponse) await route.abort("failed");
      else await route.fulfill({ status: 200, json: current });
      return;
    }
    if (
      await handleSyntheticRuntimeRequest(
        route,
        new URL(request.url()),
        failures,
      )
    )
      return;
    if (path.startsWith("/api/")) {
      failures.push(`Unexpected synthetic API: ${request.method()} ${path}`);
      await route.abort("failed");
    } else
      await route.fulfill({
        response: await route.fetch({
          url: `http://127.0.0.1:43122${path}${new URL(request.url()).search}`,
        }),
      });
  });
  await page.goto(
    `/e2e/fixtures/credential-policy.html${table ? "?table" : readonly ? "?readonly" : ""}`,
  );
  const observed = {
    writes: () => writes,
    failures,
    publishState: async (state: IntegrationConnection["state"]) => {
      current = { ...current, state, version: current.version + 1 };
      await page.evaluate((snapshot) => {
        document.dispatchEvent(
          new CustomEvent("credential-policy-snapshot", { detail: snapshot }),
        );
      }, current);
    },
  };
  if (readonly || table) return observed;
  await page.getByRole("button", { name: "Выбрать режим ключа" }).click();
  await expect(
    page.getByRole("combobox", { name: "Чей ключ использовать" }),
  ).toHaveValue("PROJECT_SHARED");
  return observed;
}

test("состояние и действия подключения помещаются на узком десктопе", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const observed = await setup(page, false, "NOT_CONNECTED", false, true);
  const table = page.locator(".connection-table-wrap");
  const compactStatus = table.locator(
    '[data-state="NOT_CONNECTED"] .status-badge__label',
  );
  await expect(compactStatus).toHaveText("Не подключено");
  const layout = await table.evaluate((element) => {
    const status = element.querySelector(
      '[data-state="NOT_CONNECTED"] .status-badge__label',
    );
    if (!status || !status.firstChild) throw new Error("Missing status");
    const statusText = document.createRange();
    statusText.selectNodeContents(status);
    return {
      overflow: element.scrollWidth - element.clientWidth,
      lines: statusText.getClientRects().length,
    };
  });
  const tableBox = await table.boundingBox();
  if (!tableBox) throw new Error("Missing table geometry");
  const actions = await table
    .locator(".connection-actions button:visible")
    .all();
  expect(actions.length).toBeGreaterThan(0);
  for (const action of actions) {
    const box = await action.boundingBox();
    if (!box) throw new Error("Missing action geometry");
    expect(box.x + box.width).toBeLessThanOrEqual(tableBox.x + tableBox.width);
  }
  expect(layout.overflow).toBeLessThanOrEqual(1);
  expect(layout.lines).toBe(1);
  await expect(
    table.locator('[data-state="DEGRADED"].status-badge--message'),
  ).toHaveText("Требует внимания");
  expect(observed.failures).toEqual([]);
});

test("режим общего/личного ключа меняется явной командой без переноса секретов", async ({
  page,
}) => {
  const observed = await setup(page);
  const selection = page.getByRole("combobox", {
    name: "Чей ключ использовать",
  });
  await selection.selectOption("INITIATOR_REQUIRED");
  await page.getByRole("button", { name: "Сохранить режим" }).click();
  await expect(
    page.getByText("Режим сохранён.", { exact: false }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "Открыть «Мои подключения»" }),
  ).toHaveAttribute("href", "/integrations?connections=mine");
  await page.screenshot({
    path: test.info().outputPath("credential-policy.png"),
  });
  await selection.selectOption("PROJECT_SHARED");
  await page.getByRole("button", { name: "Сохранить режим" }).click();
  await expect(selection).toHaveValue("PROJECT_SHARED");
  await expect(
    page.getByRole("button", { name: "Сохранить режим" }),
  ).toBeDisabled();
  expect(observed.writes()).toBe(2);
  expect(await page.locator('input[type="password"]').count()).toBe(0);
  expect(observed.failures).toEqual([]);
});

test("диалог в ячейке таблицы переносит текст и разделяет действия", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const observed = await setup(page);
  const dialog = page.getByRole("dialog", { name: "Чей ключ использовать" });
  const body = dialog.locator(".modal__body");
  const save = dialog.getByRole("button", { name: "Сохранить режим" });
  const cancel = dialog.getByRole("button", { name: "Отмена" });

  expect(
    await body.evaluate((element) => element.scrollWidth - element.clientWidth),
  ).toBeLessThanOrEqual(1);
  const [bodyBox, selectBox, cancelBox, saveBox] = await Promise.all([
    body.boundingBox(),
    dialog.getByRole("combobox").boundingBox(),
    cancel.boundingBox(),
    save.boundingBox(),
  ]);
  if (!bodyBox || !selectBox || !cancelBox || !saveBox)
    throw new Error("Missing dialog layout measurement");
  expect(selectBox.x + selectBox.width).toBeLessThanOrEqual(
    bodyBox.x + bodyBox.width,
  );
  expect(saveBox.x - (cancelBox.x + cancelBox.width)).toBeGreaterThanOrEqual(8);
  await expect(
    dialog.getByRole("button", { name: "Проверить состояние" }),
  ).toHaveCount(0);
  expect(observed.failures).toEqual([]);
});

test("обновление строки не закрывает диалог и пересчитывает доступность сохранения", async ({
  page,
}) => {
  const observed = await setup(page);
  const dialog = page.getByRole("dialog", { name: "Чей ключ использовать" });
  const selection = dialog.getByRole("combobox");
  await selection.selectOption("INITIATOR_REQUIRED");
  await observed.publishState("CONNECTED");
  await expect(selection).toBeDisabled();
  await expect(selection).toHaveValue("INITIATOR_REQUIRED");
  await expect(
    dialog.getByText("Для смены режима отключите подключение", {
      exact: false,
    }),
  ).toBeVisible();
  expect(observed.writes()).toBe(0);
  expect(observed.failures).toEqual([]);
});

test("без серверного EDIT режим ключа недоступен и запросов записи нет", async ({
  page,
}) => {
  const observed = await setup(page, false, "DISABLED", true);
  await expect(
    page.getByRole("heading", { name: "Режим ключей synthetic подключения" }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Выбрать режим ключа" }),
  ).toHaveCount(0);
  await expect(page.getByRole("combobox")).toHaveCount(0);
  expect(observed.writes()).toBe(0);
  expect(observed.failures).toEqual([]);
});

test("потерянный ответ требует readback и не повторяет запись", async ({
  page,
}) => {
  const observed = await setup(page, true);
  await page.getByRole("combobox").selectOption("INITIATOR_REQUIRED");
  await page.getByRole("button", { name: "Сохранить режим" }).click();
  await expect(
    page.getByText(
      "Состояние подключения нужно подтвердить перед сохранением.",
      { exact: false },
    ),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Сохранить режим" }),
  ).toBeDisabled();
  expect(observed.writes()).toBe(1);
  await page.getByRole("button", { name: "Проверить состояние" }).click();
  await expect(page.getByRole("combobox")).toHaveValue("INITIATOR_REQUIRED");
  await expect(
    page.getByText(
      "Состояние подключения нужно подтвердить перед сохранением.",
      { exact: false },
    ),
  ).toHaveCount(0);
  expect(observed.writes()).toBe(1);
  expect(observed.failures).toEqual([]);
});

test("fresh enabled состояние блокирует смену до любых записей", async ({
  page,
}) => {
  const observed = await setup(page, false, "CONNECTED");
  await expect(page.getByRole("combobox")).toBeDisabled();
  await expect(
    page.getByText("Для смены режима отключите подключение", { exact: false }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Сохранить режим" }),
  ).toBeDisabled();
  expect(observed.writes()).toBe(0);
  expect(observed.failures).toEqual([]);
});
