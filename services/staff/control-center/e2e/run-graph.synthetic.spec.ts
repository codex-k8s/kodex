import { expect, test } from "@playwright/test";

import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";

test("Свёрнутое сообщение не переносит фокус к скрытой ссылке", async ({
  page,
}) => {
  const failures: string[] = [];
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    await forwardSyntheticStaticRequest(route);
  });
  await page.goto("/e2e/fixtures/run-graph.html?messagePreview=1");
  await page.getByRole("button", { name: "Ход работы" }).click();
  const dialog = page.getByRole("dialog", { name: "Ход работы" });
  const preview = dialog.locator(".run-activity-item__message").filter({
    hasText: "Последняя ссылка",
  });
  const toggle = dialog.getByRole("button", { name: "Показать полностью" });
  await expect(preview.getByRole("link")).toHaveCount(0);
  await expect(preview.locator(".markdown-table-wrap")).toHaveAttribute(
    "tabindex",
    "-1",
  );
  await expect(preview.locator("pre")).toHaveAttribute("tabindex", "-1");
  await dialog.getByRole("combobox").focus();
  const copies = dialog.getByRole("button", {
    name: "Скопировать ответ в Markdown",
  });
  const tabLimit = (await copies.count()) + 8;
  for (let step = 0; step < tabLimit; step++) {
    await page.keyboard.press("Tab");
    expect(
      await preview.evaluate((element) =>
        element.contains(document.activeElement),
      ),
    ).toBe(false);
    if (await toggle.evaluate((element) => element === document.activeElement))
      break;
  }
  await expect(toggle).toBeFocused();
  await page.keyboard.press("Enter");
  const collapse = dialog.getByRole("button", { name: "Свернуть" });
  await expect(collapse).toBeFocused();
  await expect(preview.locator(".markdown-table-wrap")).toHaveAttribute(
    "tabindex",
    "0",
  );
  await page.keyboard.press("Tab");
  await expect(
    preview.getByRole("link", { name: "Последняя ссылка" }),
  ).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(collapse).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(toggle).toBeFocused();
  await expect(preview.getByRole("link")).toHaveCount(0);
  expect(failures).toEqual([]);
});

test("Фрагмент чтения запрашивается при раскрытии и исчезает при закрытии", async ({
  page,
}) => {
  const failures: string[] = [];
  let reads = 0;
  const text =
    '<b data-fixture-marker="plain">Строка для проверки</b>\nВторая строка';
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (
      url.pathname ===
      "/api/v1/runs/run_example/events/evt_tool_end/file-read-preview"
    ) {
      expect(route.request().method()).toBe("GET");
      const headers = { "Cache-Control": "no-store" };
      reads++;
      if (reads === 1) {
        await route.fulfill({
          status: 404,
          headers,
          json: { code: "NOT_FOUND", status: 404 },
        });
        return;
      }
      await route.fulfill({
        headers,
        json: { fileName: "заметка.txt", fileRevision: 7, text },
      });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });
  await page.goto("/e2e/fixtures/run-graph.html?fileRead=1");
  await page.getByRole("button", { name: "Ход работы" }).click();
  const dialog = page.getByRole("dialog", { name: "Ход работы" });
  const details = dialog.getByLabel("Подробности: Чтение файла");
  await details.click();
  const open = dialog.getByRole("button", { name: "Показать фрагмент" });
  await expect(open).toBeVisible();
  expect(reads).toBe(0);
  await open.click();
  await expect(
    dialog.getByRole("status").filter({ hasText: "Фрагмент недоступен." }),
  ).toBeVisible();
  await dialog.getByRole("button", { name: "Повторить", exact: true }).click();
  await expect(dialog.getByText("заметка.txt, версия 7")).toBeVisible();
  const excerpt = dialog.getByLabel("Прочитанный фрагмент");
  await expect(excerpt.locator("code")).toHaveText(text);
  await expect(excerpt.locator("[data-fixture-marker]")).toHaveCount(0);
  await dialog.getByRole("button", { name: "Скрыть фрагмент" }).click();
  await expect(excerpt).toHaveCount(0);
  await open.click();
  await expect(excerpt).toBeVisible();
  expect(reads).toBe(3);
  await details.click();
  await expect(excerpt).toHaveCount(0);
  await details.click();
  await expect(open).toBeVisible();
  expect(reads).toBe(3);
  expect(failures).toEqual([]);
});

for (const large of [false, true]) {
  test(`Граф: локальные возвраты, ходы и навигация ${large ? "большой" : "малый"}`, async ({
    page,
  }, testInfo) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.route("**/*", async (route) => {
      const url = new URL(route.request().url());
      if (await handleSyntheticRuntimeRequest(route, url, errors)) return;
      if (url.pathname.startsWith("/api/")) {
        errors.push(`Unexpected request ${url.origin}${url.pathname}`);
        await route.abort();
        return;
      }
      await forwardSyntheticStaticRequest(route);
    });
    await page.goto(`/e2e/fixtures/run-graph.html${large ? "?large=1" : ""}`);
    const toolbar = page.getByRole("toolbar");
    const toolbarBounds = await toolbar.boundingBox();
    expect(
      toolbarBounds &&
        toolbarBounds.x >= 0 &&
        toolbarBounds.x + toolbarBounds.width <= 1440,
    ).toBe(true);
    const expectedNodes = large ? 101 : 5;
    await expect(page.locator(".run-node")).toHaveCount(expectedNodes);
    await expect(
      page.locator('[data-node-ref="coordinator_0"] .run-node__turn'),
    ).toHaveText("· ход 1");
    const callbacks = page.locator(".run-flow-edge--callback_to");
    await expect(callbacks).toHaveCount(large ? 80 : 2);
    expect(
      await callbacks
        .locator("path")
        .evaluateAll((paths) =>
          paths.every(
            (p) =>
              !!p.getAttribute("d") &&
              !/NaN|Infinity/.test(p.getAttribute("d") ?? ""),
          ),
        ),
    ).toBe(true);
    await expect(page.locator('[data-node-type="ROOT_PROCESS"]')).toHaveCount(
      0,
    );
    await expect(
      page.getByRole("button", { name: "Список узлов" }),
    ).toHaveCount(0);
    await page.screenshot({
      path: testInfo.outputPath("run-graph-overview.png"),
    });
    if (!large) {
      const queued = page.locator('.run-node[data-node-ref="coordinator_2"]');
      await queued.focus();
      await queued.press("Enter");
      const nodeDialog = page.getByRole("dialog", {
        name: "Ход работы · Координатор",
      });
      await expect(
        nodeDialog.getByText("Этот узел ещё не начал работу."),
      ).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(queued).toBeFocused();
      const first = page.locator('.run-node[data-node-ref="coordinator_0"]');
      await first.dblclick();
      await expect(
        nodeDialog.getByText("Запись 01", { exact: true }),
      ).toBeVisible();
      await expect(
        nodeDialog.getByText("Запись 02", { exact: true }),
      ).toHaveCount(0);
      await page.keyboard.press("Escape");
      await page.getByRole("button", { name: "Ход работы" }).click();
      const dialog = page.getByRole("dialog", {
        name: "Ход работы",
      });
      await expect(dialog.getByText("Запись 01", { exact: true })).toHaveCount(
        0,
      );
      const log = dialog.getByRole("log");
      const retained = dialog.locator(".run-activity-item").first();
      const retainedText = await retained.textContent();
      expect(retainedText).toBeTruthy();
      const anchor = dialog.locator(".run-activity-item").filter({
        hasText: retainedText ?? "",
      });
      const before = await anchor.evaluate((item) => {
        const log = item.closest('[role="log"]');
        if (!log) throw new Error("Chat log unavailable");
        log.scrollTop = 0;
        return item.getBoundingClientRect().top;
      });
      await expect(
        dialog.getByText("Запись 01", { exact: true }),
      ).toBeVisible();
      await expect
        .poll(async () =>
          Math.abs(((await anchor.boundingBox())?.y ?? Infinity) - before),
        )
        .toBeLessThan(5);
      await expect(
        log.getByRole("button", { name: "Показать более ранние записи" }),
      ).toHaveCount(0);
      const timestamps = await dialog
        .locator(".run-activity-item time")
        .evaluateAll((entries) =>
          entries.map((entry) => entry.getAttribute("datetime")),
        );
      expect(timestamps).toEqual([...timestamps].sort());
      await expect(
        dialog.getByText("catalog.lookup", { exact: true }),
      ).toHaveCount(1);
      await dialog
        .locator('summary[aria-label="Подробности: catalog.lookup"]')
        .click();
      await expect(dialog.locator(".run-tool-code")).toHaveCount(2);
      await expect(dialog.locator(".run-tool-code").first()).toContainText(
        '"query": "report"',
      );
      await expect(dialog.locator(".run-tool-code").last()).toContainText(
        '"matches": 3',
      );
      await expect(
        dialog.getByText("Показана только часть ответа."),
      ).toBeVisible();
      await expect(dialog).not.toContainText(
        /PARAMETER_CANARY|RESULT_CANARY|OMITTED_TAIL/,
      );
      await page.screenshot({
        path: testInfo.outputPath("run-activity-tools.png"),
      });
      await page.keyboard.press("Escape");
    }
    await page.getByRole("button", { name: "Добавить активную ветку" }).click();
    await expect(page.locator(".run-node--active")).toHaveCount(1);
    await expect(page.getByTestId("selection")).toHaveText("live_child");
    await page
      .getByRole("button", { name: "Текущая работа", exact: true })
      .click();
    await expect
      .poll(async () =>
        page
          .locator(".vue-flow__transformationpane")
          .evaluate((el) => new DOMMatrix(getComputedStyle(el).transform).a),
      )
      .toBeGreaterThanOrEqual(0.85);
    await page.screenshot({
      path: testInfo.outputPath(`run-graph-${large ? "large" : "small"}.png`),
    });
    expect(errors).toEqual([]);
  });
}
