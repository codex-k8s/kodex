import { expect, test } from "@playwright/test";
import { forwardSyntheticStaticRequest } from "./synthetic-runtime-route";

// Узкое рабочее пространство на широком экране воспроизводит раскрытую боковую панель.
const sizes = [
  [320, 640, 320],
  [390, 844, 390],
  [768, 1024, 524],
  [844, 320, 560],
  [1120, 760, 530],
  [1280, 840, 890],
  [1440, 900, 1080],
  [1920, 1080, 1520],
] as const;

for (const [width, height, available] of sizes) {
  test(`Настройки сохраняют доступ к полям и действиям в окне ${String(width)} × ${String(height)}, панель ${String(available)}`, async ({
    page,
  }) => {
    const failures: string[] = [];
    page.on("pageerror", (error) => failures.push(error.message));
    page.on("console", (event) => {
      if (event.type() === "error" || event.type() === "warning")
        failures.push(event.text());
    });
    await page.route("**/*", forwardSyntheticStaticRequest);
    await page.goto("/e2e/fixtures/settings-layout.html");
    await expect(page.locator(".provider-account-row")).toBeVisible();
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    const content = page.locator("#app");
    const surfaces = page.locator(
      [
        "#app",
        ".page-frame",
        ".page-header__copy",
        ".page-header__actions",
        ".profile-panel",
        ".provider-readiness",
        ".provider-account-list",
        ".package-table-wrap",
        ".connection-table-wrap",
        ".role-image-catalog__table-wrap",
        ".configuration-catalog__list",
        ".access-table",
        ".group-table",
        ".role-table",
        ".binding-table",
        ".effective-form",
      ].join(","),
    );
    await expect(surfaces).toHaveCount(19);
    await page.setViewportSize({ width, height });
    await content.evaluate((element, size) => {
      element.style.width = `${String(size)}px`;
    }, available);
    // В колонке flex-basis задаёт высоту и оставляет пропуск под заголовком.
    const header = page.locator(".page-header__copy");
    await expect(header).toHaveCSS(
      "flex-basis",
      width <= 900 ? "auto" : "240px",
    );
    for (const summary of await page
      .locator(".role-image-lineage summary")
      .all())
      await summary.click();
    const overflow = await surfaces.evaluateAll((nodes) =>
      nodes
        .filter((node) => node.scrollWidth > node.clientWidth + 1)
        .map((node) => node.getAttribute("class") ?? node.id),
    );
    expect(overflow).toEqual([]);
    const openLinks = page.locator(
      "td.role-image-catalog__open a, .configuration-catalog__open-cell a",
    );
    await expect(openLinks).toHaveCount(4);
    for (const link of await openLinks.all()) {
      const box = await link.boundingBox();
      expect(box && box.x >= 0 && box.x + box.width <= available).toBe(true);
      await link.click({ trial: true });
    }
    const label = await page
      .locator(".provider-account-row td[data-label]")
      .first()
      .evaluate((element) => getComputedStyle(element, "::before").content);
    expect(label !== "none" && label !== "normal").toBe(available < 1120);
    const profile = page.locator(".profile-panel__form input:not([type=file])");
    const firstField = await profile.first().boundingBox();
    const purposeField = await profile.nth(1).boundingBox();
    expect(firstField && purposeField && firstField.y < purposeField.y).toBe(
      available < 620,
    );
    for (const selector of [
      ".access-tab",
      ".access-table__actions button",
      ".group-table__row button",
      ".role-table__row button",
      ".binding-row__actions button",
      ".provider-account-row__actions button",
      ".connection-actions button",
      ".package-actions button",
    ]) {
      await page.locator(selector).last().click({ trial: true });
    }
    for (const name of ["Настройки модели", "Настройки подключения"]) {
      await page.getByRole("button", { name, exact: true }).click();
      const dialog = page.getByRole("dialog");
      await expect(dialog).toBeVisible();
      await dialog.getByRole("textbox").fill("Тест");
      await dialog
        .getByRole("button", { name: /^Сохранить настройки/ })
        .click();
      await expect(dialog).toHaveCount(0);
    }
    expect(failures).toEqual([]);
  });
}
