import { readFileSync } from "node:fs";
import { expect, type Page } from "@playwright/test";
import type { SyntheticSnapshotInstaller } from "./runs-catalog";
import { load, JSON_SCHEMA } from "js-yaml";
import type {
  ManagedConfiguration,
  ManagedConfigurationRevision,
  IntegrationDefinition,
} from "../../src/shared/api/generated/openapi/types.gen";

export async function checkIntegrationPackage(
  page: Page,
  definition: IntegrationDefinition,
  installSnapshot?: SyntheticSnapshotInstaller,
): Promise<void> {
  const source = readFileSync(
    new URL(
      "../../../../../contracts/integrations/v1/definitions/github.yaml",
      import.meta.url,
    ),
    "utf8",
  );
  const initial = load(source, { schema: JSON_SCHEMA }) as Record<
    string,
    unknown
  >;
  let configuration: ManagedConfiguration = {
    ref: "package_synthetic",
    kind: "INTEGRATION_DEFINITION",
    name: "GitHub",
    version: 1,
    managedBy: "UI",
    archived: false,
    nextActions: ["COPY", "ARCHIVE"],
    copyProvenance: {
      origin: "SHIPPED",
      sourceRef: definition.key,
      sourceRevision: definition.definitionVersion,
      sourceVersion: definition.version,
      sourceDigest: definition.digest,
    },
    source: "ui",
    sourceRevision: "1",
    updatedAt: "2026-09-04T11:00:00Z",
  };
  let revision: ManagedConfigurationRevision = {
    ref: "package_revision",
    revision: 1,
    content: source,
    contentFormat: "YAML",
    state: "DRAFT",
    digest: "a".repeat(64),
    validationDiagnostics: [],
    createdAt: configuration.updatedAt,
  };
  let saved: Record<string, unknown> | undefined;
  const previous: ManagedConfigurationRevision[] = [];
  let copies = 0;
  await page.route("**/api/v1/integration-definitions**", (route) =>
    route.fulfill({
      json: {
        items: [{ ...definition, nextActions: ["COPY"] }],
        coreReady: true,
        nextActions: ["CREATE_CONNECTION"],
      },
    }),
  );
  await page.route(
    "**/api/v1/integration-definition-configurations/copies",
    async (route) => {
      expect(route.request().headers()["if-match"]).toBe(
        `"${String(definition.version)}"`,
      );
      expect(route.request().postDataJSON()).toEqual({
        name: "GitHub",
        shipped: {
          key: definition.key,
          definitionVersion: definition.definitionVersion,
          digest: definition.digest,
        },
      });
      copies++;
      await route.fulfill({
        status: 201,
        headers: { ETag: '"1"' },
        json: { configuration, revision },
      });
    },
  );
  await page.route(
    "**/api/v1/managed-configurations/package_synthetic/revisions*",
    async (route) => {
      await route.fulfill({
        json: {
          configuration,
          items: [revision, ...previous],
          total: 1 + previous.length,
        },
      });
    },
  );
  await page.route(
    "**/api/v1/integration-definition-configurations/package_synthetic/revisions/package_revision/saves",
    async (route) => {
      const body = route.request().postDataJSON() as {
        content: string;
        contentFormat: "JSON" | "YAML";
      };
      expect(route.request().headers()["if-match"]).toBe('"1"');
      saved = load(body.content, { schema: JSON_SCHEMA }) as Record<
        string,
        unknown
      >;
      previous.push({ ...revision, state: "DISCARDED" });
      revision = {
        ...revision,
        ref: "package_revision_2",
        revision: 2,
        parentRevisionRef: "package_revision",
        content: body.content,
        contentFormat: body.contentFormat,
      };
      configuration = { ...configuration, version: 2 };
      await route.fulfill({
        headers: { ETag: '"2"' },
        json: { configuration, revision },
      });
    },
  );
  await page.route(
    "**/api/v1/integration-definition-configurations/package_synthetic/revisions/package_revision_2/discard",
    async (route) => {
      expect(route.request().headers()["if-match"]).toBe('"2"');
      revision = { ...revision, state: "DISCARDED" };
      configuration = { ...configuration, version: 3 };
      await route.fulfill({
        headers: { ETag: '"3"' },
        json: { configuration, revision },
      });
    },
  );
  installSnapshot?.("INTEGRATION_CONNECTION", () => ({
    definitions: {
      definitions: [{ ...definition, nextActions: ["COPY"] }],
      coreReady: true,
      nextActions: ["CREATE_CONNECTION"],
      page: {},
    },
  }));
  // Прямая ссылка из помощника не должна открывать импорт по праву просмотра.
  const access = "**/api/v1/administration/access/effective-access/query";
  const deny = async (route: import("@playwright/test").Route) => {
    const { target } = route.request().postDataJSON() as { target: unknown };
    await route.fulfill({
      json: {
        items: [
          {
            target,
            permissionKey: "organization.manage",
            decision: "DENIED",
            explanation: [],
          },
        ],
      },
    });
  };
  await page.route(access, deny);
  const scope = "/configurations/INTEGRATION_DEFINITION";
  await page.goto(scope + "?assistantImportOpen=1");
  await expect(page).toHaveURL(/INTEGRATION_DEFINITION$/);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(
    page.locator(".configuration-catalog header :is(button,a)"),
  ).toHaveCount(0);
  await page.goto(scope + "/new");
  await expect(page.locator("main")).toContainText("Недостаточно прав");
  await expect(page.locator(".configuration-editor")).toHaveCount(0);
  await page.goto(scope + "/package_synthetic");
  await expect(page.locator(".configuration-editor")).toContainText(
    definition.digest,
  );
  await expect(
    page.locator(".configuration-editor").getByRole("button", {
      name: /Опубликовать|Сохранить|Архивировать|Создать копию/,
    }),
  ).toHaveCount(0);
  await page.unroute(access, deny);
  await page.goto("/integrations");
  await page.getByRole("tab", { name: /Каталог/ }).click();
  await page
    .locator(".package-row")
    .getByRole("button", { name: "Создать копию", exact: true })
    .click();
  const copyDialog = page.getByRole("dialog", {
    name: "Создать копию",
    exact: true,
  });
  await expect(copyDialog).toContainText("Поставляется с Kodex");
  await copyDialog
    .getByRole("button", { name: "Создать копию", exact: true })
    .click();
  await expect(page).toHaveURL(
    /configurations\/INTEGRATION_DEFINITION\/package_synthetic/,
  );
  expect(copies).toBe(1);
  await expect(page.locator(".configuration-editor")).toContainText(
    definition.digest,
  );
  const form = page.locator(".configuration-fields");
  await expect(form.getByLabel("Версия API", { exact: true })).toHaveValue(
    "integrations.kodex.io/v1",
  );
  await expect(
    form.getByRole("combobox", { name: "Владелец адаптера", exact: true }),
  ).toHaveValue("integration-gateway");
  const patterns = await form
    .locator("input[pattern]")
    .evaluateAll((elements) =>
      elements.map((element) => {
        const input = element as HTMLInputElement;
        const initial = input.value;
        const pattern = input.pattern;
        // Названия допускают пробелы, управляющий NUL запрещён во всех этих полях.
        new RegExp(pattern, "v");
        input.value = "\u0000";
        const rejectsInvalid =
          !input.checkValidity() && input.validity.patternMismatch;
        input.value = initial;
        return {
          pattern,
          rejectsInvalid,
          acceptsOriginal: input.checkValidity(),
        };
      }),
    );
  const pointer = form.locator("input[name$=requiredInputPaths]").first();
  await expect(pointer).toBeAttached();
  const pointerValidity = await pointer.evaluate((input: HTMLInputElement) => {
    const initial = input.value;
    const validValues = [
      "/repository_full_name",
      "repository_full_name",
      "prefix/repository_full_name",
    ].map((value) => {
      input.value = value;
      return input.checkValidity();
    });
    input.value = initial;
    return validValues;
  });
  expect(pointerValidity).toEqual([true, false, false]);
  expect(patterns.length).toBeGreaterThan(0);
  expect(
    patterns.every((result) => result.rejectsInvalid && result.acceptsOriginal),
  ).toBe(true);
  await form
    .getByRole("textbox", { name: "Описание", exact: true })
    .fill("Synthetic edited description");
  await page
    .getByRole("combobox", { name: "Формат", exact: true })
    .selectOption("JSON");
  await expect(
    form.getByRole("textbox", { name: "Описание", exact: true }),
  ).toHaveValue("Synthetic edited description");
  await page.getByRole("button", { name: "Изменения", exact: true }).click();
  const diff = page.getByRole("dialog", { name: "Изменения", exact: true });
  await expect(diff.locator(".cm-content")).toContainText(
    "Synthetic edited description",
  );
  await diff.getByRole("button", { name: "Закрыть", exact: true }).click();
  await page
    .getByRole("button", { name: "Сохранить черновик", exact: true })
    .click();
  await expect.poll(() => saved).toBeDefined();
  await expect(
    page.getByRole("button", { name: "Сохранить черновик", exact: true }),
  ).toBeDisabled();
  await page.getByRole("button", { name: "История", exact: true }).click();
  const history = page.getByRole("dialog", { name: "История", exact: true });
  await expect(history.locator("[data-state='DISCARDED']")).toHaveCount(1);
  await history.getByRole("button", { name: "Закрыть", exact: true }).click();
  expect(saved).toEqual({
    ...initial,
    spec: {
      ...(initial.spec as Record<string, unknown>),
      description: "Synthetic edited description",
    },
  });
  await expect(
    page.getByRole("status", { name: "Проверка схемы" }),
  ).toHaveCount(0);
  await page
    .getByRole("button", { name: "Отбросить черновик", exact: true })
    .click();
  await page
    .getByRole("dialog", { name: "Отбросить черновик", exact: true })
    .getByRole("button", { name: "Отбросить черновик", exact: true })
    .click();
  await expect(
    page
      .locator(".configuration-editor__toolbar")
      .getByRole("button", { name: "Отбросить черновик", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.locator(".configuration-editor > header [data-state='DISCARDED']"),
  ).toBeVisible();
  await page.route(
    "**/api/v1/integration-definition-configurations/package_synthetic/archive",
    async (route) => {
      expect(route.request().headers()["if-match"]).toBe('"3"');
      configuration = {
        ...configuration,
        version: 4,
        archived: true,
        nextActions: ["COPY"],
      };
      await route.fulfill({
        headers: { ETag: '"4"' },
        json: { configuration },
      });
    },
  );
  await page.getByRole("button", { name: "Архивировать", exact: true }).click();
  await page
    .getByRole("dialog", { name: "Архивировать", exact: true })
    .getByRole("button", { name: "Архивировать", exact: true })
    .click();
  await expect(
    page.getByText("Конфигурация в архиве.", { exact: false }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Сохранить черновик", exact: true }),
  ).toBeDisabled();
  await page.getByRole("button", { name: "История", exact: true }).click();
  await expect(
    page
      .getByRole("dialog", { name: "История", exact: true })
      .locator("[data-state='DISCARDED']"),
  ).toHaveCount(2);
  await page
    .getByRole("dialog", { name: "История", exact: true })
    .getByRole("button", { name: "Закрыть", exact: true })
    .click();
  expect(definition.origin).toBe("SHIPPED");
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
}
