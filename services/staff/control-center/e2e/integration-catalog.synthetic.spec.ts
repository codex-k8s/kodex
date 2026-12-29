import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { strToU8, zipSync } from "fflate";
import { load, JSON_SCHEMA } from "js-yaml";
import { installSyntheticCsrf } from "./fixtures/browser-session";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";
import type {
  ManagedConfiguration,
  ManagedConfigurationGitSource,
} from "../src/shared/api/generated/openapi/types.gen";

const commit = "a".repeat(40);
const indexName = "kodex-catalog.v1.json";
const pkg = "api/package.json";
const metadata = {
  key: "openapi-mcp",
  version: "1.1.1",
  path: pkg,
  sha256: "c".repeat(64),
};
const catalog = {
  ref: "mcswork_index",
  commitSha: commit,
  rawContentSha256: "b".repeat(64),
  entries: [metadata],
};
function observe(page: Page) {
  const failures: string[] = [];
  page.on("pageerror", (error) => failures.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") failures.push(message.text());
  });
  page.on("requestfailed", (request) => {
    if (request.url().includes("/api/"))
      failures.push(request.method() + " failed");
  });
  return failures;
}
for (const width of [390, 1280]) {
  test(`synthetic: выбор версии и ручная проверка Git-каталога после отказа доступа, ${String(width)}`, async ({
    page,
    context,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await installSyntheticCsrf(context, "s");
    const failures = observe(page);
    const connection = {
      ref: "conn_fixture",
      version: 11,
      name: "Проверенный GitHub",
      definitionKey: "github",
      state: "CONNECTED",
      credentialsConfigured: true,
      credentialPolicy: "PROJECT_SHARED",
      publicConfiguration: { owner: "example", repository: "market" },
    };
    let source: ManagedConfigurationGitSource = {
      ref: "source_fixture",
      generation: 1,
      version: 2,
      connectionRef: connection.ref,
      repositoryRef: "example/market",
      providerKey: "github",
      refName: commit,
      path: indexName,
      state: "SYNC_BLOCKED",
      failureCode: "ACCESS_DENIED",
      previewConfigurationVersion: 9,
      catalog,
    };
    const configuration: ManagedConfiguration = {
      ref: "configuration",
      version: 9,
      kind: "INTEGRATION_DEFINITION",
      name: "Каталог",
      managedBy: "UI",
      source: "control-center",
      sourceRevision: "",
      archived: false,
      updatedAt: "2026-09-05T00:00:00Z",
      nextActions: [],
    };
    const requests: unknown[] = [];
    await page.route("**/*", async (route) => {
      const url = new URL(route.request().url());
      if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
      if (
        url.pathname ===
        "/api/v1/managed-configurations/configuration/revisions"
      ) {
        await route.fulfill({
          json: {
            configuration: { ...configuration, gitSource: source },
            items: configuration.currentRevision
              ? [configuration.currentRevision]
              : [],
            total: configuration.currentRevision ? 1 : 0,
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
      if (
        url.pathname ===
        "/api/v1/integration-connections/" + connection.ref
      ) {
        await route.fulfill({ json: connection });
        return;
      }
      if (
        url.pathname ===
        "/api/v1/integration-definition-configurations/configuration/git-source"
      ) {
        const select = requests.length > 0;
        requests.push(route.request().postDataJSON());
        const version = ++configuration.version;
        source = {
          ...source,
          generation: source.generation + 1,
          version: source.version + 1,
          path: select ? pkg : indexName,
          failureCode: undefined,
          state: "QUEUED",
          previewConfigurationVersion: version,
        };
        await route.fulfill({
          json: { ...configuration, gitSource: source },
          headers: { ETag: JSON.stringify(String(version)) },
        });
        return;
      }
      if (url.pathname.startsWith("/api/")) {
        failures.push(url.pathname);
        await route.fulfill({ status: 404, json: {} });
        return;
      }
      await forwardSyntheticStaticRequest(route);
    });
    await page.goto("/e2e/fixtures/impact.html?kind=integration-git");
    const panel = page.getByRole("region", { name: "Источник Git" });
    const review = panel.getByRole("button", {
      name: "Проверить выбранный пакет",
    });
    await expect(panel).toContainText(
      "Сохранённый каталог доступен для чтения",
    );
    await expect(panel).toContainText(connection.name);
    await panel.getByLabel("Пакет и версия").selectOption(pkg);
    await expect(review).toBeDisabled();
    await panel.getByRole("button", { name: "Обновить каталог" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByLabel("SHA коммита", { exact: true })).toHaveValue(
      commit,
    );
    await dialog.getByRole("button", { name: "Проверить каталог" }).click();
    await expect(panel).toContainText("Ожидает проверки");
    const input = {
      connectionRef: connection.ref,
      expectedConnectionVersion: 11,
      refName: commit,
      repositoryRef: "example/market",
      contentFormat: "JSON",
      previewOnly: true,
    };
    expect(requests).toEqual([{ ...input, path: indexName }]);
    source = {
      ...source,
      state: "PREVIEW_READY",
      catalog: { ...catalog, ref: "mcswork_fresh" },
    };
    await page.reload();
    await expect(panel).toContainText("Каталог проверен");
    await panel.getByLabel("Пакет и версия").selectOption(pkg);
    await expect(panel).toContainText(metadata.sha256);
    await expect(
      page.getByRole("button", { name: "Опубликовать из Git" }),
    ).toHaveCount(0);
    await expect
      .poll(() =>
        page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      )
      .toBe(true);
    await review.click();
    await expect(panel).toContainText("Ожидает проверки");
    expect(requests[1]).toEqual({
      ...input,
      path: pkg,
      catalogRef: "mcswork_fresh",
    });
    configuration.version++;
    configuration.managedBy = "GIT";
    configuration.source = source.ref;
    configuration.sourceRevision = commit;
    configuration.currentRevision = {
      ref: "revision_published",
      revision: 1,
      state: "PUBLISHED",
      contentFormat: "JSON",
      content: "{}",
      digest: "d".repeat(64),
      validationDiagnostics: [],
      createdAt: configuration.updatedAt,
    };
    source = {
      ...source,
      version: source.version + 1,
      state: "SYNC_BLOCKED",
      failureCode: "ACCESS_DENIED",
      previewConfigurationVersion: undefined,
      acceptedCommitSha: commit,
      acceptedContentSha256: metadata.sha256,
      acceptedRevisionRef: configuration.currentRevision.ref,
      syncedAt: configuration.updatedAt,
    };
    await page.reload();
    await panel.getByText("Каталог на момент публикации").click();
    const history = panel.locator("details");
    await expect(history).toContainText(metadata.version);
    await expect(history).toContainText(metadata.sha256);
    await expect(history).toContainText(catalog.rawContentSha256);
    await expect(review).toHaveCount(0);
    await expect(history.getByRole("button")).toHaveCount(0);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    expect(requests).toHaveLength(2);
    expect(failures).toEqual([]);
  });
  test(`synthetic: сверка индекса Git ZIP до заполнения независимой копии, ${String(width)}`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    const failures = observe(page);
    const artifact = JSON.stringify(
      load(
        readFileSync(
          new URL(
            "../../../../contracts/integrations/v1/definitions/openapi-mcp.yaml",
            import.meta.url,
          ),
          "utf8",
        ),
        { schema: JSON_SCHEMA },
      ),
    );
    const digest = (data: string) =>
      createHash("sha256").update(data).digest("hex");
    const index = JSON.stringify({
      schema: "kodex.integration-catalog/v1",
      entries: [{ ...metadata, sha256: digest(artifact) }],
    });
    const zip = zipSync({
      [indexName]: strToU8(index),
      [pkg]: strToU8(artifact),
    });
    const buffer = Buffer.concat([zip, Buffer.from(commit)]);
    buffer.writeUInt16LE(commit.length, zip.length - 2);
    await page.route("**/*", async (route) => {
      const url = new URL(route.request().url());
      if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
      if (url.pathname.startsWith("/api/")) {
        failures.push(url.pathname);
        await route.fulfill({ status: 404, json: {} });
        return;
      }
      await forwardSyntheticStaticRequest(route);
    });
    await page.goto("/e2e/fixtures/impact.html?kind=integration-create");
    await page.locator('input[accept^=".zip"]').setInputFiles({
      name: "synthetic.zip",
      mimeType: "application/zip",
      buffer,
    });
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel(/Ожидаемый SHA коммита/).fill(commit);
    await dialog.getByLabel("SHA-256 файла каталога").fill(digest(index));
    await dialog.getByRole("button", { name: "Проверить каталог" }).click();
    await dialog.getByLabel("Пакет и версия").selectOption(pkg);
    await dialog.getByRole("button", { name: "Проверить пакет" }).click();
    await expect(dialog).toContainText(digest(artifact));
    await expect(dialog).toContainText(pkg);
    await dialog.getByRole("button", { name: "Заполнить редактор" }).click();
    await expect(page.getByText(/Пакет добавлен в редактор/)).toBeVisible();
    expect(failures).toEqual([]);
  });
}
