import { installSyntheticCsrf } from "./fixtures/browser-session";
import { handleSyntheticRuntimeRequest } from "./synthetic-runtime-route";
import { expect, test, type WebSocketRoute } from "@playwright/test";
import { browserHTTPConsoleStatus } from "./synthetic-diagnostics";
import type {
  ManagedConfiguration,
  ManagedConfigurationRevision,
} from "../src/shared/api/generated/openapi/types.gen";

for (const width of [390, 2900]) {
  test(`synthetic: Git source recovery и серверная история ${String(width)}px`, async ({
    page,
    context,
  }, testInfo) => {
    await page.setViewportSize({ width, height: 900 });
    const failures: string[] = [];
    let expectedUnavailableResponses = 0;
    const unavailableURL =
      "https://kodex.test/api/v1/role-image-configurations/configuration/git-source";
    page.on("response", (response) => {
      if (response.url() === unavailableURL && response.status() === 503)
        expectedUnavailableResponses++;
    });
    page.on("pageerror", (error) => failures.push(error.message));
    page.on("console", (message) => {
      if (
        message.type() === "error" &&
        browserHTTPConsoleStatus(message.text()) === 503 &&
        message.location().url === unavailableURL
      )
        return;
      if (["warning", "error"].includes(message.type()))
        failures.push(message.text());
    });
    await installSyntheticCsrf(context, "s");
    let revision: ManagedConfigurationRevision = {
      sourceAvailable: true,
      ref: "revision_published",
      revision: 2,
      state: "PUBLISHED",
      contentFormat: "JSON",
      content: "{}",
      digest: "c".repeat(64),
      validationDiagnostics: [],
      createdAt: "2026-09-05T00:00:00Z",
    };
    let configuration: ManagedConfiguration = {
      sourceEditable: true,
      ref: "configuration",
      version: 8,
      kind: "ROLE_IMAGE",
      name: "Образ из Git",
      managedBy: "UI",
      archived: false,
      nextActions: [],
      source: "UI",
      sourceRevision: "",
      currentRevision: revision,
      updatedAt: revision.createdAt,
    };
    let historyReads = 0;
    let writeBackHistoryReads = 0;
    let sessionSocket: WebSocketRoute | undefined;
    let sessionRequestRef = "";
    const attempts: { key?: string; version?: string; body: unknown }[] = [];
    function sendSourceSnapshot(mode: "BOOTSTRAP" | "DELTA"): void {
      const { currentRevision, ...summary } = configuration;
      sessionSocket?.send(
        JSON.stringify({
          type: "PLATFORM_SNAPSHOT",
          requestRef: sessionRequestRef,
          streamKind: "PLATFORM",
          streamRef: "PLATFORM",
          cursor: mode === "DELTA" ? 1 : 0,
          mode,
          kind: "MANAGED_CONFIGURATION",
          ...(mode === "DELTA"
            ? { eventName: "MANAGED_CONFIGURATION_CHANGED" }
            : {}),
          snapshot: {
            catalog: {
              managedConfigurations: [
                {
                  ...summary,
                  ...(currentRevision
                    ? {
                        currentRevision: {
                          ref: currentRevision.ref,
                          revision: currentRevision.revision,
                          digest: currentRevision.digest,
                          state: currentRevision.state,
                        },
                      }
                    : {}),
                },
              ],
              managedConfigurationPages: [{ kind: "ROLE_IMAGE", total: 1 }],
            },
          },
        }),
      );
    }
    await page.routeWebSocket(
      "wss://kodex.test/api/v1/session/stream**",
      (socket) => {
        sessionSocket = socket;
        socket.onMessage((message) => {
          const envelope = JSON.parse(String(message)) as {
            type: string;
            requestRef: string;
          };
          expect(envelope.type).toBe("SESSION_RESUME");
          sessionRequestRef = envelope.requestRef;
          sendSourceSnapshot("BOOTSTRAP");
          socket.send(
            JSON.stringify({
              type: "PLATFORM_READY",
              requestRef: sessionRequestRef,
              streamKind: "PLATFORM",
              streamRef: "PLATFORM",
              cursor: 0,
              availableKinds: ["MANAGED_CONFIGURATION"],
            }),
          );
          socket.send(
            JSON.stringify({
              type: "SESSION_READY",
              requestRef: sessionRequestRef,
              streams: [
                { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
              ],
            }),
          );
        });
      },
    );
    await page.route("**/*", async (route) => {
      const url = new URL(route.request().url());
      if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
      if (url.pathname === "/api/v1/session/ticket") {
        await route.fulfill({
          json: { ticket: "t".repeat(43), expiresAt: "2099-01-01T00:00:00Z" },
        });
        return;
      }
      if (
        url.pathname ===
        "/api/v1/managed-configurations/configuration/git-write-backs"
      ) {
        expect(route.request().method()).toBe("GET");
        writeBackHistoryReads++;
        await route.fulfill({
          json: { items: [], total: 0, nextPageToken: "" },
        });
        return;
      }
      if (
        url.pathname ===
        "/api/v1/managed-configurations/configuration/revisions"
      ) {
        historyReads += 1;
        await route.fulfill({
          json: { configuration, items: [revision], total: 1 },
        });
        return;
      }
      if (url.pathname === "/api/v1/integration-connections") {
        await route.fulfill({
          json: {
            items: [
              {
                ref: "connection",
                version: 12,
                name: "GitHub synthetic",
                definitionKey: "github",
              },
            ],
            total: 1,
          },
        });
        return;
      }
      if (url.pathname === "/api/v1/integration-connections/connection") {
        await route.fulfill({
          json: {
            ref: "connection",
            version: 12,
            name: "GitHub synthetic",
            definitionKey: "github",
          },
        });
        return;
      }
      if (
        url.pathname ===
        "/api/v1/role-image-configurations/configuration/git-source"
      ) {
        attempts.push({
          key: route.request().headers()["idempotency-key"],
          version: route.request().headers()["if-match"],
          body: route.request().postDataJSON() as unknown,
        });
        configuration = {
          ...configuration,
          version: 9,
          managedBy: "GIT",
          source: "source",
          gitSource: {
            ref: "source",
            version: 2,
            generation: 1,
            connectionRef: "connection",
            providerKey: "github",
            repositoryRef: "owner/repo",
            refName: "main",
            path: "image.yaml",
            state: "QUEUED",
          },
        };
        if (attempts.length <= 3) {
          await route.fulfill({
            status: 503,
            json: {
              type: "about:blank",
              status: 503,
              code: "UNAVAILABLE",
              title: "Synthetic unavailable",
            },
          });
          return;
        }
        await route.fulfill({ json: configuration, headers: { ETag: '"9"' } });
        return;
      }
      if (url.pathname.startsWith("/api/")) {
        failures.push(`Unexpected API ${url.pathname}`);
        await route.fulfill({ status: 404, json: {} });
        return;
      }
      const response = await route.fetch({
        url: `http://127.0.0.1:43122${url.pathname}${url.search}`,
      });
      await route.fulfill({ response });
    });
    await page.goto("/e2e/fixtures/impact.html?kind=git&realtime=1");
    await page
      .getByRole("button", { name: "Подключить источник Git", exact: true })
      .click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText(
      "закрывает сохранённый неопубликованный черновик",
    );
    await dialog
      .getByRole("button", { name: "Соединение", exact: true })
      .click();
    await page.getByRole("option", { name: /GitHub synthetic/ }).click();
    await dialog.getByLabel("Репозиторий", { exact: true }).fill("owner/repo");
    const gitRef = dialog.getByLabel("Ветка, тег или коммит", { exact: true });
    await expect(gitRef).toHaveAccessibleDescription(/полный SHA коммита/);
    await gitRef.fill("main");
    await dialog
      .getByLabel("Путь документа", { exact: true })
      .fill("image.yaml");
    await dialog
      .getByRole("button", { name: "Подключить источник Git", exact: true })
      .click();
    await expect.poll(() => attempts.length).toBe(3);
    await expect(
      page.getByText("Исход команды не подтверждён.", { exact: false }),
    ).toBeVisible();
    sessionRequestRef = "";
    await page.reload();
    await page
      .getByRole("button", { name: "Повторить исходную команду", exact: true })
      .click();
    await expect.poll(() => attempts.length).toBe(4);
    await expect(
      page.getByRole("button", {
        name: "Запросить синхронизацию",
        exact: true,
      }),
    ).toBeEnabled();
    await expect.poll(() => sessionRequestRef).not.toBe("");
    if (!configuration.gitSource)
      throw new Error("Git source preview is missing");
    const readsBeforePublication = historyReads;
    revision = {
      ...revision,
      ref: "revision_git_published",
      revision: 3,
      digest: "d".repeat(64),
    };
    configuration = {
      ...configuration,
      version: 10,
      currentRevision: revision,
      gitSource: {
        ...configuration.gitSource,
        version: 3,
        state: "READY",
        acceptedCommitSha: "a".repeat(40),
        acceptedContentSha256: "b".repeat(64),
        acceptedRevisionRef: revision.ref,
        syncedAt: revision.createdAt,
      },
      sourceRevision: "a".repeat(40),
    };
    sendSourceSnapshot("DELTA");
    await expect(page.locator(".git-source-panel")).toContainText("READY");
    await expect
      .poll(() => historyReads)
      .toBeGreaterThan(readsBeforePublication);
    expect(attempts).toHaveLength(4);
    expect(new Set(attempts.map((attempt) => attempt.key)).size).toBe(1);
    expect(attempts.every((attempt) => attempt.version === '"8"')).toBe(true);
    expect(attempts[3]?.body).toEqual({
      connectionRef: "connection",
      expectedConnectionVersion: 12,
      repositoryRef: "owner/repo",
      refName: "main",
      path: "image.yaml",
      contentFormat: "YAML",
    });
    await expect.poll(() => writeBackHistoryReads).toBeGreaterThan(0);
    await expect(page.locator(".git-source-panel")).toContainText(
      "b".repeat(64),
    );
    await expect(
      page.getByRole("button", { name: "Отсоединить от Git", exact: true }),
    ).toBeEnabled();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
    await page.screenshot({
      path: testInfo.outputPath("git-source-ready.png"),
      fullPage: true,
    });
    expect(expectedUnavailableResponses).toBe(3);
    expect(failures).toEqual([]);
  });
}
