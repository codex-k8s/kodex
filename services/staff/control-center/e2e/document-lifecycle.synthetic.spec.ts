import { expect, test } from "@playwright/test";
import { createServer } from "node:http";
import { readFile, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import type {
  BootstrapState,
  ListAssistantConversationsResponse,
  ListIntegrationConnectionsResponse,
  ListIntegrationDefinitionsResponse,
  ListOwnerGatesResponse,
  Overview,
  ProjectPage,
  RunPage,
  SystemAssistant,
} from "../src/shared/api/generated/openapi/types.gen";
import { installReadNetworkObserver } from "./ui-read-network";
import {
  PageErrorDiagnostics,
  installPageErrorDiagnostics,
} from "./page-error-diagnostics";

const projectsPath = "/projects?q=synthetic";
const assistant: SystemAssistant = {
  ref: "agt_document_fixture",
  version: 1,
  name: "Synthetic Kodex",
  system: true,
  removable: false,
  corePromptRevision: "synthetic",
  ownerInstructions: "",
  runtimeState: "READY",
  readinessSummary: "Synthetic",
  nextActions: [],
};
const bootstrap: BootstrapState = {
  organizationRef: "org_document_fixture",
  currentUser: { ref: "usr_document_fixture", displayName: "Synthetic owner" },
  initialized: true,
  onboardingComplete: true,
  webOnlyReady: true,
  platformRole: "OWNER",
  assistant,
  nextActions: [],
  speechTranscription: { available: false, reason: "STT_DISABLED" },
};
const projectPage: ProjectPage = {
  items: Array.from({ length: 6 }, (_, index) => ({
    ref: `prj_document_fixture_${String(index)}`,
    name: `Synthetic project ${String(index + 1)}`,
    purpose: "Synthetic",
    language: "ru",
    lifecycle: "ACTIVE",
    version: 1,
    integrationState: "READY",
    agentCount: 0,
    workflowCount: 0,
    activeRunCount: 0,
    pendingGateCount: 0,
    updatedAt: "2026-01-01T00:00:00Z",
    nextActions: [],
  })),
  nextActions: ["CREATE_PROJECT"],
};
const reloadReads = {
  "/api/v1/bootstrap": bootstrap,
  "/api/v1/overview": {
    projectCount: projectPage.items.length,
    agentCount: 0,
    activeRunCount: 0,
    pendingGateCount: 0,
    activeRuns: [],
    pendingGates: [],
    recentArtifacts: [],
  } satisfies Overview,
  "/api/v1/runs": { items: [], total: 0 } satisfies RunPage,
  "/api/v1/owner-gates": {
    items: [],
    nextPageToken: "",
    total: 0,
  } satisfies ListOwnerGatesResponse,
  "/api/v1/integration-definitions": {
    items: [],
    nextPageToken: "",
    coreReady: true,
    nextActions: [],
  } satisfies ListIntegrationDefinitionsResponse,
  "/api/v1/integration-connections": {
    items: [],
    nextPageToken: "",
  } satisfies ListIntegrationConnectionsResponse,
  "/api/v1/system-assistant": assistant,
  "/api/v1/assistant-conversations": {
    items: [],
  } satisfies ListAssistantConversationsResponse,
};

async function fixture(mode: "ready" | "http" | "contract" | "cors" = "ready") {
  const root = resolve("dist-document-lifecycle");
  const reads: Record<string, number> = {};
  const unexpected: string[] = [];
  const foreign = createServer((_request, response) => {
    response.end("{}");
  });
  await new Promise<void>((resolve) => foreign.listen(0, "127.0.0.1", resolve));
  const foreignAddress = foreign.address();
  if (!foreignAddress || typeof foreignAddress === "string")
    throw new Error("Missing fixture port");
  const server = createServer((request, response) => {
    const url = new URL(request.url ?? "/", "http://fixture.invalid");
    if (/^\/null-body\/(204|205|304)$/.test(url.pathname)) {
      response.writeHead(Number(url.pathname.split("/").pop()));
      response.end();
      return;
    }
    if (url.pathname.startsWith("/api/v1/")) {
      const projects = url.pathname === "/api/v1/projects";
      const body = projects
        ? url.searchParams.get("query") === "synthetic"
          ? projectPage
          : undefined
        : Object.hasOwn(reloadReads, url.pathname)
          ? reloadReads[url.pathname as keyof typeof reloadReads]
          : undefined;
      if (request.method !== "GET" || body === undefined) {
        unexpected.push(`${request.method ?? "unknown"} ${url.pathname}`);
        response.writeHead(404);
        response.end();
        return;
      }
      reads[url.pathname] = (reads[url.pathname] ?? 0) + 1;
      const overview = url.pathname === "/api/v1/overview";
      if (overview && mode === "cors") {
        response.writeHead(302, {
          Location: `http://127.0.0.1:${String(foreignAddress.port)}/`,
        });
        response.end();
        return;
      }
      setTimeout(
        () => {
          const denied = overview && mode === "http";
          response.writeHead(denied ? 403 : 200, {
            "Content-Type": "application/json",
          });
          const payload = denied
            ? { code: "ACCESS_DENIED", status: 403 }
            : overview && mode === "contract"
              ? {}
              : body;
          response.end(JSON.stringify(payload));
        },
        projects ? 180 : 10,
      );
      return;
    }
    if (
      url.pathname.startsWith("/assets/") &&
      /^\/assets\/[a-zA-Z0-9._-]+$/.test(url.pathname)
    ) {
      void readFile(resolve(root, `.${url.pathname}`)).then(
        (data) => {
          response.writeHead(200, {
            "Content-Type": url.pathname.endsWith(".css")
              ? "text/css"
              : "application/javascript",
          });
          response.end(data);
        },
        () => {
          response.writeHead(404);
          response.end();
        },
      );
      return;
    }
    setTimeout(
      () => {
        void readFile(
          resolve(root, "e2e/fixtures/document-lifecycle.html"),
        ).then(
          (data) => {
            response.writeHead(200, { "Content-Type": "text/html" });
            response.end(data);
          },
          () => {
            response.writeHead(404);
            response.end();
          },
        );
      },
      url.pathname === "/" ? 1800 : 0,
    );
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (!address || typeof address === "string")
    throw new Error("Missing fixture port");
  return {
    origin: `http://127.0.0.1:${String(address.port)}`,
    reads,
    unexpected,
    close: async () => {
      server.closeAllConnections();
      foreign.closeAllConnections();
      await Promise.all([
        new Promise<void>((resolve) => server.close(() => resolve())),
        new Promise<void>((resolve) => foreign.close(() => resolve())),
      ]);
    },
  };
}

test("document lifetime preserves null-body responses", async ({ page }) => {
  const server = await fixture();
  try {
    await page.goto(`${server.origin}/projects`);
    await page.locator("#null-body").click();
    await expect(page.locator("#null-body-result")).toHaveText("pass");
  } finally {
    await page.close();
    await server.close();
  }
});

for (const observer of [false, true]) {
  test(`document lifecycle: delayed Projects → close → locale, observer=${String(observer)}`, async ({
    page,
  }, testInfo) => {
    const server = await fixture();
    const errors = new PageErrorDiagnostics(server.origin);
    installPageErrorDiagnostics(page, errors, 0);
    if (observer) await installReadNetworkObserver(page, server.origin);
    try {
      await page.setViewportSize({ width: 390, height: 900 });
      await page.goto(`${server.origin}${projectsPath}`);
      await expect(page.locator(".project-list__item")).toHaveCount(6);
      const trigger = page.getByRole("button", { name: "Новый Проект" });
      await trigger.click();
      const dialog = page.getByRole("dialog", { name: "Новый Проект" });
      await expect(dialog.getByRole("textbox").first()).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(dialog).toHaveCount(0);
      await expect(trigger).toBeFocused();
      await page.locator("#arm").click();
      await expect(page.locator("#result")).toHaveText("armed");
      await page.goto(`${server.origin}/?q=synthetic`, {
        waitUntil: "domcontentloaded",
      });
      await page.setViewportSize({ width: 1440, height: 900 });
      await page.locator("#locale").click();
      await expect(page.locator("html")).toHaveAttribute("lang", "en");
      await expect(page.locator(".project-list__item")).toHaveCount(6);
      const safePath = testInfo.outputPath("page-errors-safe.json");
      await writeFile(safePath, JSON.stringify(errors.snapshot()), {
        mode: 0o600,
        flag: "wx",
      });
      await testInfo.attach("page-errors-safe", {
        path: safePath,
        contentType: "application/json",
      });
      expect(errors.snapshot().total).toBe(0);
      expect(server.reads).toEqual({ "/api/v1/projects": 2 });
      expect(server.unexpected).toEqual([]);
      await page.close();
    } finally {
      await server.close();
    }
  });
}

test("document lifecycle: отмена ухода не возобновляет старый resync; trusted input открывает новый", async ({
  page,
}) => {
  const server = await fixture();
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.name));
  try {
    await page.goto(`${server.origin}${projectsPath}`);
    await expect(page.locator(".project-list__item")).toHaveCount(6);
    await page.locator("#arm").click();
    await page.evaluate(() =>
      window.addEventListener("beforeunload", (event) =>
        event.preventDefault(),
      ),
    );
    let dismissed = 0;
    page.on("dialog", async (dialog) => {
      dismissed++;
      await dialog.dismiss();
    });
    await page.close({ runBeforeUnload: true });
    await expect.poll(() => dismissed).toBe(1);
    await expect(page.locator("#result")).toHaveText("cancelled");
    expect(server.reads).toEqual({ "/api/v1/projects": 1 });
    await page.dispatchEvent("#resume", "pointerdown");
    await page.dispatchEvent("#resume", "click");
    await expect(page.locator("#result")).toHaveText("cancelled");
    expect(server.reads).toEqual({ "/api/v1/projects": 1 });
    await page.locator("#resume").click();
    await expect(page.locator("#result")).toHaveText("ready");
    await expect(page.locator(".project-list__item")).toHaveCount(6);
    expect(server.reads).toEqual({
      ...Object.fromEntries(
        Object.keys(reloadReads).map((route) => [route, 1]),
      ),
      "/api/v1/projects": 2,
    });
    expect(server.unexpected).toEqual([]);
    expect(errors).toEqual([]);
    await page.close();
  } finally {
    await server.close();
  }
});

for (const mode of ["http", "contract", "cors"] as const) {
  test(`document lifecycle: настоящая ${mode} ошибка остаётся видимой`, async ({
    page,
  }) => {
    const server = await fixture(mode);
    try {
      await page.goto(`${server.origin}${projectsPath}`);
      await expect(page.locator(".project-list__item")).toHaveCount(6);
      await page.locator("#resume").click();
      // CORS проходит шесть разрешённых read attempts: 10.3s задержек + HTTP.
      await expect(page.locator("#result")).toHaveText("error", {
        timeout: mode === "cors" ? 15_000 : 5_000,
      });
      await expect(page.getByRole("alert")).toBeVisible();
      expect(server.reads["/api/v1/overview"]).toBe(mode === "cors" ? 6 : 1);
      expect(server.reads["/api/v1/projects"]).toBe(1);
      expect(server.unexpected).toEqual([]);
      await page.close();
    } finally {
      await server.close();
    }
  });
}
