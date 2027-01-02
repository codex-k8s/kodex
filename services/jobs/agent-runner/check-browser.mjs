// Проверка собственного локального HTML из образа. Аргументы, адрес сайта,
// сценарии и файлы сотрудника в страницу не передаются.
import { createServer } from "node:http";
import { once } from "node:events";
import { createHash } from "node:crypto";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require("/opt/kodex/npm-toolchain/node_modules/playwright");
const html = `<!doctype html><title>Kodex QA</title><button>Verify</button>
<output>pending</output><script>
document.querySelector("button").onclick = () => {
  document.querySelector("output").textContent = "verified";
};
</script>`;

async function check() {
  const strict = process.argv[2] === "--require-sandbox";
  if (process.argv.length !== (strict ? 3 : 2)) throw new Error("ARGUMENTS");
  const server = createServer((request, response) => {
    if (request.method !== "GET" || request.url !== "/") {
      response.writeHead(404).end();
      return;
    }
    response.writeHead(200, {
      "Content-Type": "text/html; charset=utf-8",
      "Content-Security-Policy": "default-src 'none'; script-src 'unsafe-inline'",
    });
    response.end(html);
  });
  let browser;
  let stage = "LISTEN";
  try {
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    const url = `http://127.0.0.1:${server.address().port}/`;
    stage = "LAUNCH";
    browser = await chromium.launch({
      executablePath: "/usr/lib/chromium/chromium",
      headless: true,
      timeout: 15000,
      ...(strict ? { chromiumSandbox: true } : {}),
    });
    stage = "DOM";
    const page = await browser.newPage({ serviceWorkers: "block" });
    page.setDefaultTimeout(5000);
    await page.route("**/*", (route) =>
      route.request().url() === url ? route.continue() : route.abort(),
    );
    await page.setContent("<title>DOM</title>");
    if ((await page.title()) !== "DOM") throw new Error(stage);
    stage = "HTTP";
    const response = await page.goto(url);
    if (response?.status() !== 200 || (await page.title()) !== "Kodex QA")
      throw new Error(stage);
    stage = "CLICK";
    await page.locator("button").click();
    if ((await page.locator("output").textContent()) !== "verified")
      throw new Error(stage);
    const digest = createHash("sha256").update(await page.content()).digest("hex");
    console.log(JSON.stringify({
      launch: strict ? "CHROMIUM_SANDBOX" : "PLAYWRIGHT_DEFAULT",
      chromium: browser.version(), http: response.status(), dom: "verified", sha256: digest,
    }));
  } catch (error) {
    const reason = error?.message?.includes("No usable sandbox")
      ? "SANDBOX_UNAVAILABLE"
      : error?.name === "TimeoutError" ? "TIMEOUT" : "FAILED";
    console.error(`Browser check failed: stage=${stage} reason=${reason}`);
    process.exitCode = 1;
  } finally {
    await browser?.close();
    server.close();
    server.closeAllConnections();
  }
}

check().catch(() => {
  console.error("Browser check failed: invalid arguments or cleanup");
  process.exitCode = 1;
});
