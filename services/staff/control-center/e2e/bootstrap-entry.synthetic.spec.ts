import { expect, test } from "@playwright/test";

test("при обрыве загрузки модуля можно повторить переход без потери адреса беседы", async ({
  page,
}) => {
  const url = "http://127.0.0.1:43122/chats/kodex?chatRoom=room_retry";
  let documents = 0;
  let failedScripts = 0;
  await page.setViewportSize({ width: 320, height: 640 });
  await page.route("**/*", async (route) => {
    const request = route.request();
    if (request.isNavigationRequest()) {
      documents++;
      expect(request.url()).toBe(url);
      if (documents > 1) {
        await route.fulfill({
          contentType: "text/html; charset=utf-8",
          body: "<!doctype html><meta charset=utf-8><main>Повторный вход</main>",
        });
        return;
      }
    }
    if (request.resourceType() === "script") {
      failedScripts++;
      await route.abort("connectionreset");
      return;
    }
    await route.continue();
  });
  await page.goto(url);
  expect(failedScripts).toBeGreaterThan(0);
  const retry = page.getByRole("link", { name: "Повторить загрузку" });
  await expect(retry).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(
    320,
  );
  await retry.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("main")).toHaveText("Повторный вход");
  expect(documents).toBe(2);
  expect(page.url()).toBe(url);
});
