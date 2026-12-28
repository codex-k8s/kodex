import { expect, test } from "@playwright/test";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";

for (const width of [390, 768, 1280, 1440, 1920, 2560, 2900]) {
  for (const locale of ["ru", "en"]) {
    test(`Интерфейс MVP: ${String(width)}px ${locale}`, async ({ page }) => {
      await page.setViewportSize({ width, height: 1000 });
      const failures: string[] = [];
      page.on("pageerror", (error) => failures.push(error.message));
      await page.route("**/*", async (route) => {
        const url = new URL(route.request().url());
        if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
        if (url.pathname === "/api" || url.pathname.startsWith("/api/")) {
          failures.push(`Unexpected request ${url.pathname}`);
          await route.abort();
          return;
        }
        await forwardSyntheticStaticRequest(route);
      });
      await page.goto(`/e2e/fixtures/ui-proof.html?locale=${locale}`);
      await expect(page.locator("[data-history-requests]")).toHaveText("0");
      await page.locator(".async-picker__trigger").click();
      const options = page.locator(".async-picker__options:visible");
      await expect(options.getByRole("option")).toHaveCount(30);
      await options.evaluate((element) => {
        element.scrollTop = element.scrollHeight;
      });
      await expect(page.locator("[data-picker-requests]")).toHaveText("2");
      // После получения второй части виртуальный список оставляет в DOM только видимые строки.
      await expect(options.getByRole("option").first()).toHaveAttribute(
        "aria-setsize",
        "60",
      );
      await options.evaluate((element) => {
        element.scrollTop = element.scrollHeight;
      });
      await expect(
        options.locator('[role="option"][aria-posinset="60"]'),
      ).toBeInViewport();
      await expect(page.locator("[data-picker-requests]")).toHaveText("2");
      await page.keyboard.press("Escape");
      await expect(page.locator(".async-picker__trigger")).toBeFocused();
      const launcher = page.locator(
        "#ui-proof-assistant-launcher .assistant-fab",
      );
      await expect(launcher).toHaveCSS("position", "static");
      await launcher.click();
      const dialog = page.locator("#assistant-workspace");
      await expect(dialog).toBeVisible();
      const geometry = await dialog.boundingBox();
      if (!geometry) throw new Error("Missing dialog geometry");
      expect(geometry.width).toBeGreaterThan(width * 0.9);
      expect(geometry.x).toBeGreaterThanOrEqual(0);
      expect(geometry.x + geometry.width).toBeLessThanOrEqual(width + 1);
      if (width <= 1000)
        await dialog.locator(".assistant-history__toggle").click();
      const history = page.locator(
        width <= 1000
          ? ".assistant-history__menu"
          : ".assistant-conversation-sidebar",
      );
      await history.evaluate((element) => {
        element.scrollTop = element.scrollHeight;
      });
      await expect(page.locator("[data-history-requests]")).toHaveText("1");
      if (width <= 1000) await page.keyboard.press("Escape");
      await dialog.locator(".assistant-context-strip").click();
      await expect(dialog.locator(".overlay-panel")).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(dialog.locator(".overlay-panel")).toHaveCount(0);
      await expect(dialog).toBeVisible();
      await expect(dialog.locator(".assistant-context-strip")).toBeFocused();
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth,
          ),
        )
        .toBe(true);
      await dialog
        .getByRole("button", {
          name: locale === "ru" ? "Закрыть" : "Close",
          exact: true,
        })
        .click();
      await expect(dialog).toHaveCount(0);
      await expect(launcher).toBeFocused();
      expect(failures).toEqual([]);
    });
  }
}
