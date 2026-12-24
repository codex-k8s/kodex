import { expect, test, type WebSocketRoute } from "@playwright/test";
import { installSyntheticCsrf } from "./fixtures/browser-session";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";
import type {
  ManagedConfiguration,
  ManagedConfigurationGitSource,
  ManagedConfigurationRevision,
} from "../src/shared/api/generated/openapi/types.gen";

test("synthetic: предпросмотр Git показывает действия до отдельной публикации", async ({
  page,
  context,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await installSyntheticCsrf(context, "s");

  const failures: string[] = [];
  page.on("pageerror", (error) => failures.push(error.message));
  const commit = "a".repeat(40);
  const oldRevision: ManagedConfigurationRevision = {
    ref: "revision_previous",
    revision: 1,
    state: "PUBLISHED",
    contentFormat: "JSON",
    content: "{}",
    digest: "e".repeat(64),
    validationDiagnostics: [],
    createdAt: "2026-09-05T00:00:00Z",
  };
  let configuration: ManagedConfiguration = {
    ref: "configuration",
    version: 8,
    kind: "INTEGRATION_DEFINITION",
    name: "Проверка Git",
    archived: false,
    nextActions: [],
    managedBy: "UI",
    source: "control-center",
    sourceRevision: "",
    currentRevision: oldRevision,
    updatedAt: oldRevision.createdAt,
  };
  const source: ManagedConfigurationGitSource = {
    ref: "source_fixture",
    version: 1,
    generation: 1,
    connectionRef: "connection_fixture",
    providerKey: "github",
    repositoryRef: "example/repository",
    refName: commit,
    path: "integration.yaml",
    state: "QUEUED",
    previewConfigurationVersion: 9,
  };
  let previewRequests = 0;
  let applyRequests = 0;
  let socket: WebSocketRoute | undefined;
  let requestRef = "";
  let readCount = 0;
  function sendConfiguration(mode: "BOOTSTRAP" | "DELTA"): void {
    const { gitSource, currentRevision, ...summary } = configuration;
    void gitSource;
    void currentRevision;
    socket?.send(
      JSON.stringify({
        type: "PLATFORM_SNAPSHOT",
        requestRef,
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        kind: "MANAGED_CONFIGURATION",
        cursor: mode === "BOOTSTRAP" ? 0 : 1,
        mode,
        ...(mode === "DELTA"
          ? { eventName: "MANAGED_CONFIGURATION_CHANGED" }
          : {}),
        snapshot: {
          catalog: {
            managedConfigurations: [
              {
                ...summary,
                currentRevision: {
                  ref: oldRevision.ref,
                  revision: oldRevision.revision,
                  digest: oldRevision.digest,
                  state: oldRevision.state,
                },
              },
            ],
            managedConfigurationPages: [
              { kind: "INTEGRATION_DEFINITION", total: 1 },
            ],
          },
        },
      }),
    );
  }
  await page.routeWebSocket(
    "wss://kodex.test/api/v1/session/stream**",
    (ws) => {
      socket = ws;
      ws.onMessage((message) => {
        const envelope = JSON.parse(String(message)) as { requestRef: string };
        requestRef = envelope.requestRef;
        sendConfiguration("BOOTSTRAP");
        ws.send(
          JSON.stringify({
            type: "PLATFORM_READY",
            requestRef,
            streamKind: "PLATFORM",
            streamRef: "PLATFORM",
            cursor: 0,
            availableKinds: ["MANAGED_CONFIGURATION"],
          }),
        );
        ws.send(
          JSON.stringify({
            type: "SESSION_READY",
            requestRef,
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
    const connection = {
      ref: source.connectionRef,
      version: 12,
      name: "Рабочее подключение",
      publicConfiguration: { owner: "example", repository: "repository" },
      definitionKey: "github",
      state: "CONNECTED",
      credentialPolicy: "PROJECT_SHARED",
      credentialsConfigured: true,
    };
    if (url.pathname === "/api/v1/integration-connections") {
      const disconnected = {
        ...connection,
        ref: "connection_disconnected",
        name: "GitHub без подключения",
        state: "NOT_CONNECTED",
        credentialsConfigured: false,
      };
      await route.fulfill({
        json: { items: [connection, disconnected], total: 2 },
      });
      return;
    }
    if (url.pathname === `/api/v1/integration-connections/${connection.ref}`) {
      await route.fulfill({ json: connection });
      return;
    }
    if (
      url.pathname === "/api/v1/managed-configurations/configuration/revisions"
    ) {
      readCount++;
      await route.fulfill({
        json: {
          configuration,
          items: [configuration.currentRevision],
          total: 1,
        },
      });
      return;
    }
    if (
      url.pathname ===
      "/api/v1/managed-configurations/configuration/git-write-backs"
    ) {
      await route.fulfill({ json: { items: [], total: 0 } });
      return;
    }
    const sourcePath =
      "/api/v1/integration-definition-configurations/configuration/git-source";
    if (url.pathname === sourcePath) {
      previewRequests++;
      expect(route.request().headers()["if-match"]).toBe('"8"');
      expect(route.request().postDataJSON()).toEqual({
        connectionRef: connection.ref,
        expectedConnectionVersion: connection.version,
        repositoryRef: source.repositoryRef,
        refName: commit,
        path: source.path,
        contentFormat: "YAML",
        previewOnly: true,
      });
      configuration = { ...configuration, version: 9, gitSource: source };
      await route.fulfill({ json: configuration, headers: { ETag: '"9"' } });
      return;
    }
    if (
      url.pathname === `${sourcePath}/preview/mcswork_preview_fixture/apply`
    ) {
      applyRequests++;
      expect(route.request().headers()["if-match"]).toBe('"9"');
      const published: ManagedConfigurationRevision = {
        ...oldRevision,
        ref: "revision_reviewed",
        revision: 2,
        digest: "c".repeat(64),
      };
      configuration = {
        ...configuration,
        version: 11,
        managedBy: "GIT",
        source: source.ref,
        sourceRevision: commit,
        currentRevision: published,
        gitSource: {
          ...source,
          version: 3,
          state: "READY",
          previewConfigurationVersion: undefined,
          acceptedCommitSha: commit,
          acceptedContentSha256: "b".repeat(64),
          acceptedRevisionRef: published.ref,
          syncedAt: published.createdAt,
        },
      };
      await route.fulfill({ json: configuration, headers: { ETag: '"11"' } });
      return;
    }
    if (url.pathname.startsWith("/api/")) {
      failures.push(`Unexpected API ${url.pathname}`);
      await route.fulfill({ status: 404, json: {} });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });

  await page.goto("/e2e/fixtures/impact.html?kind=integration-git&realtime=1");
  const button = "Проверить определение из Git";
  await page.getByRole("button", { name: button, exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Соединение" }).click();
  const selectedConnection = page.getByRole("option", {
    name: /Рабочее подключение/,
  });
  await expect(selectedConnection).toBeEnabled();
  await expect(
    page.getByRole("option", { name: /GitHub без подключения/ }),
  ).toBeDisabled();
  await selectedConnection.click();
  await dialog
    .getByLabel("Репозиторий", { exact: true })
    .fill(source.repositoryRef);
  await dialog.getByLabel("Путь документа", { exact: true }).fill(source.path);
  const sha = dialog.getByLabel("SHA коммита", { exact: true });
  await expect(sha).toHaveAccessibleDescription(/40 символов/);
  await sha.fill("main");
  await expect(dialog.getByRole("button", { name: button })).toBeDisabled();
  await sha.fill(commit);
  await dialog.getByRole("button", { name: button }).click();
  await expect(
    page.getByText("Ожидает проверки", { exact: true }),
  ).toBeVisible();
  expect(previewRequests).toBe(1);
  expect(applyRequests).toBe(0);
  expect(configuration.currentRevision?.ref).toBe(oldRevision.ref);
  await expect.poll(() => requestRef).not.toBe("");
  const readsBeforeCompletion = readCount;
  configuration = {
    ...configuration,
    gitSource: {
      ...source,
      version: 2,
      state: "PREVIEW_READY",
      preview: {
        ref: "mcswork_preview_fixture",
        commitSha: commit,
        rawContentSha256: "b".repeat(64),
        canonicalContentSha256: "c".repeat(64),
        packageKey: "github",
        packageVersion: "1.0.0",
        requiredConfigurationFields: ["repository"],
        credentialKind: "TOKEN",
        credentialKey: "token",
        operations: [
          {
            key: "github.issue.create",
            risk: "WRITE",
            resourceScope: "GITHUB_REPOSITORY",
            approvalPolicy: "HUMAN_EACH_EFFECT",
          },
        ],
      },
    },
  };
  sendConfiguration("DELTA");
  const preview = page.getByRole("region", { name: "Проверенное определение" });
  await expect(preview).toBeVisible();
  await expect.poll(() => readCount).toBeGreaterThan(readsBeforeCompletion);
  const operation = preview.getByRole("row", { name: /github.issue.create/ });
  await expect(operation).toContainText("подтверждать каждое действие");
  await expect(operation).toContainText("Репозиторий GitHub");
  expect(applyRequests).toBe(0);
  await expect
    .poll(() =>
      page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    )
    .toBe(true);
  await preview.getByRole("button", { name: "Опубликовать из Git" }).click();
  await expect(preview).toHaveCount(0);
  await expect(
    page.getByRole("region", { name: "Источник Git" }),
  ).toContainText("revision_reviewed");
  expect(applyRequests).toBe(1);
  expect(failures).toEqual([]);
});

test("synthetic: ошибка учётных данных ведёт к доступному подключению", async ({
  page,
}) => {
  const failures: string[] = [];
  page.on("pageerror", (error) => failures.push(error.message));
  const connectionRef = "connection_fixture";
  const configuration: ManagedConfiguration = {
    ref: "configuration",
    version: 3,
    kind: "INTEGRATION_DEFINITION",
    name: "Проверка Git",
    archived: false,
    nextActions: [],
    managedBy: "UI",
    source: "control-center",
    sourceRevision: "",
    updatedAt: "2026-09-05T00:00:00Z",
    gitSource: {
      ref: "source_fixture",
      version: 2,
      generation: 1,
      connectionRef,
      providerKey: "github",
      repositoryRef: "example/repository",
      refName: "a".repeat(40),
      path: "integration.yaml",
      state: "SYNC_BLOCKED",
      failureCode: "CREDENTIAL_REJECTED",
      previewConfigurationVersion: 3,
    },
  };
  let canReadConnection = true;
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (
      url.pathname === "/api/v1/managed-configurations/configuration/revisions"
    ) {
      await route.fulfill({ json: { configuration, items: [], total: 0 } });
      return;
    }
    if (url.pathname === `/api/v1/integration-connections/${connectionRef}`) {
      if (!canReadConnection) {
        await route.fulfill({ status: 403, json: { status: 403 } });
        return;
      }
      await route.fulfill({
        json: {
          ref: connectionRef,
          version: 12,
          name: "Рабочее подключение",
          publicConfiguration: { owner: "example", repository: "repository" },
          definitionKey: "github",
        },
      });
      return;
    }
    if (url.pathname.startsWith("/api/")) {
      failures.push(`Unexpected API ${url.pathname}`);
      await route.fulfill({ status: 404, json: {} });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });

  await page.goto("/e2e/fixtures/impact.html?kind=integration-git");
  const sourcePanel = page.getByRole("region", { name: "Источник Git" });
  const link = sourcePanel.getByRole("link", { name: "Рабочее подключение" });
  await expect(sourcePanel).toContainText(
    "Учётные данные подключения не прошли проверку",
  );
  await expect(link).toHaveAttribute(
    "href",
    `/integrations?connectionRef=${connectionRef}`,
  );
  await expect(sourcePanel).not.toContainText(connectionRef);
  await expect(
    page.getByRole("button", { name: "Опубликовать из Git" }),
  ).toHaveCount(0);

  canReadConnection = false;
  await page.reload();
  await expect(sourcePanel).toContainText("Сведения о подключении недоступны");
  await expect(sourcePanel).not.toContainText(connectionRef);
  await expect(link).toHaveCount(0);
  expect(failures).toEqual([]);
});
