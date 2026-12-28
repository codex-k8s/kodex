import { expect, test, type Page } from "@playwright/test";
import { syntheticAssistantRuntimeConfig } from "./fixtures/assistant-runtime-config";
import { forwardSyntheticStaticRequest } from "./synthetic-runtime-route";
import type { RuntimeWebAccess } from "../src/shared/api/generated/openapi/types.gen";
import {
  unavailableInventoryFixture,
  verifiedInventoryFixture,
} from "../src/test-utils/image-inventory-fixture";
const now = "2026-10-04T00:00:00Z",
  digest = "a".repeat(64);
const artifact = {
  ref: "artifact_fixture",
  projectRef: "",
  scopeKind: "ORGANIZATION",
  organizationRef: "org_fixture",
  version: 1,
  recipeRef: "recipe_fixture",
  recipeGeneration: 1,
  buildRef: "build_fixture",
  manifestDigest: `sha256:${digest}`,
  provenanceSha256: digest,
  admissionVerdict: "ACCEPTED",
  promotionState: "PROMOTED",
  promotionRequested: true,
  promotedReference: `example.invalid/assistant@sha256:${digest}`,
  declaredTools: [{ name: "git", version: "2.53" }],
  verifiedToolInventory: verifiedInventoryFixture(digest, digest, ["git"]),
};
const recipe = {
  ref: artifact.recipeRef,
  projectRef: "",
  scopeKind: "ORGANIZATION",
  organizationRef: "org_fixture",
  version: 1,
  name: "Среда помощника",
  roleDefinitionRef: "role_fixture",
  environment: { environmentKey: "standard" },
  generation: 1,
  promotedImageReady: true,
  activeImageArtifactRef: artifact.ref,
  promotedImageReference: artifact.promotedReference,
  state: "ACTIVE",
  sourceAvailable: false,
  nextActions: ["OPEN"],
  createdAt: now,
  updatedAt: now,
};
const resources = {
  cpuRequestMilli: 500,
  cpuLimitMilli: 2000,
  memoryRequestMib: 512,
  memoryLimitMib: 2048,
  ephemeralStorageRequestMib: 512,
  ephemeralStorageLimitMib: 4096,
};
const environment = {
  ref: "environment_fixture",
  scopeKind: "ORGANIZATION",
  organizationRef: "org_fixture",
  projectRef: "",
  version: 2,
  name: "Окружение помощника",
  description:
    "Образ, инструменты и защищённые ресурсы общесистемного помощника",
  state: "ACTIVE",
  ready: true,
  readinessBlockers: [],
  nextActions: ["UPDATE"],
  updatedAt: now,
  currentVersion: {
    ref: "environment_version_fixture",
    version: 2,
    revision: 2,
    createdAt: now,
    digest,
    image: {
      artifactRef: artifact.ref,
      recipeRef: artifact.recipeRef,
      recipeGeneration: 1,
      reference: artifact.promotedReference,
      digest,
    },
    values: [{ name: "APP_MODE", value: "development" }],
    secretDescriptors: [],
    tools: [
      {
        name: "Git",
        command: "git",
        description: "Проверка рабочего дерева",
        usageHint: "status",
      },
    ],
    policy: {
      resources,
      volumes: [],
      network: {
        webAccess: { mode: "NONE", rules: [] } as RuntimeWebAccess,
        denyByDefault: true,
        egress: [
          { destination: "DNS", protocol: "TCP", port: 53 },
          { destination: "DNS", protocol: "UDP", port: 53 },
          { destination: "PROVIDER_PROXY", protocol: "TCP", port: 8084 },
          { destination: "RUNTIME_CALLBACK", protocol: "TCP", port: 8444 },
        ],
      },
      kubernetesAccess: "NONE",
    },
  },
};
async function assistantEnvironmentFixture(
  page: Page,
  assistantEnvironment: typeof environment,
  activeArtifact: typeof artifact | undefined,
) {
  const errors: string[] = [],
    calls: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (["warning", "error"].includes(message.type()))
      errors.push(message.text());
  });
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/config/runtime-config.json")
      return route.fulfill({
        json: syntheticAssistantRuntimeConfig(),
      });
    if (url.pathname === "/api/v1/agents/agent_fixture/runtime-configuration") {
      calls.push(url.pathname);
      return route.fulfill({
        json: {
          configuration: { agentRef: "agent_fixture" },
          environmentBinding: {
            agentRef: "agent_fixture",
            environmentRef: assistantEnvironment.ref,
            versionRef: assistantEnvironment.currentVersion.ref,
          },
          environment: assistantEnvironment,
        },
      });
    }
    if (
      url.pathname ===
      `/api/v1/runtime-environments/${assistantEnvironment.ref}`
    )
      return route.fulfill({ json: assistantEnvironment });
    if (
      url.pathname === "/api/v1/organization/role-image-recipes/recipe_fixture"
    ) {
      calls.push(url.pathname);
      return route.fulfill({
        json: { recipe, builds: [], activeArtifact },
      });
    }
    if (url.pathname.startsWith("/api/"))
      throw new Error(`Unexpected synthetic request ${url.pathname}`);
    await forwardSyntheticStaticRequest(route);
  });
  return { calls, errors };
}

for (const width of [1440, 390])
  for (const locale of ["ru", "en"])
    test(`Общесистемное окружение ${String(width)}px ${locale}`, async ({
      page,
    }, testInfo) => {
      const embedded = width === 390 && locale === "en";
      const assistantEnvironment = embedded
        ? {
            ...environment,
            currentVersion: {
              ...environment.currentVersion,
              policy: {
                ...environment.currentVersion.policy,
                managedWorkspace: true,
              },
            },
          }
        : environment;
      await page.setViewportSize({ width, height: 1000 });
      const { calls, errors } = await assistantEnvironmentFixture(
        page,
        assistantEnvironment,
        artifact,
      );
      await page.goto(
        `/e2e/fixtures/assistant-environment.html?locale=${locale}${embedded ? "&embedded" : ""}`,
      );
      await expect(
        page.locator(".assistant-environment-settings"),
      ).toBeVisible();
      await expect(
        page.locator(".assistant-environment-settings__image"),
      ).toContainText("Среда помощника");
      await expect(page.locator(".environment-draft-actions")).toBeVisible();
      const headerIcon = page.locator(
        ".assistant-environment-settings__general .section-header > svg",
      );
      const iconBounds = await headerIcon.boundingBox();
      expect(iconBounds?.width).toBe(20);
      expect(iconBounds?.height).toBe(20);
      const details = page.locator(".tool-details");
      await expect(details).not.toHaveAttribute("open");
      await details.locator("summary").click();
      await expect(details).toHaveAttribute("open", "");
      await expect(details.locator("textarea").first()).toHaveValue(
        "Проверка рабочего дерева",
      );
      await expect(details.locator("textarea").last()).toHaveValue("status");
      expect(
        (await details.locator("textarea").first().boundingBox())?.height,
      ).toBe(72);
      await details.locator("summary").click();
      await expect(details).not.toHaveAttribute("open");
      await expect(details.locator("textarea").first()).toHaveValue(
        "Проверка рабочего дерева",
      );
      await expect(page.locator(".runtime-resource-links a")).toHaveCount(
        embedded ? 4 : 3,
      );
      const advanced = page.locator(
        ".assistant-environment-settings__advanced",
      );
      await expect(advanced).not.toHaveAttribute("open");
      await advanced.locator(":scope > summary").click();
      await expect(advanced.locator(".runtime-policy-fields")).toBeVisible();
      const webAccessNote = advanced.locator(
        ".web-access-editor .secondary-text",
      );
      await expect(webAccessNote).toContainText(
        locale === "ru"
          ? "Чтение сайтов и скачивание из интернета выключены."
          : "Reading and downloading from public websites is disabled.",
      );
      await webAccessNote.locator("details > summary").click();
      await expect(webAccessNote.locator("details p").first()).toHaveText(
        locale === "ru"
          ? "Эти правила действуют для прямого доступа к сайтам. Команды в рабочей папке не получают сетевой доступ автоматически. Закрытые адреса недоступны."
          : "These rules apply to direct website access. Workspace commands do not automatically get network access. Private addresses are blocked.",
      );
      await expect(webAccessNote.locator("details p").last()).toHaveText(
        locale === "ru"
          ? "Для поиска и чтения через MCP нужны активное подключение и разрешение на действие. Домен сервиса в окружение добавлять не нужно."
          : "MCP search and page reading need an active connection and a grant for the action. The service domain is not required in the environment.",
      );
      expect(
        await webAccessNote.evaluate(
          (note) => note.scrollWidth <= note.clientWidth,
        ),
      ).toBe(true);
      const workspace = advanced.locator('input[name="managed-workspace"]');
      if (embedded) {
        await expect(workspace).toBeChecked();
        await workspace.click();
      }
      await expect(workspace).toHaveCount(0);
      await advanced.locator(":scope > summary").click();
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth,
          ),
        )
        .toBe(true);
      expect(calls).toEqual([
        "/api/v1/agents/agent_fixture/runtime-configuration",
        "/api/v1/organization/role-image-recipes/recipe_fixture",
      ]);
      await page.screenshot({
        path: testInfo.outputPath(
          `assistant-environment-${String(width)}-${locale}.png`,
        ),
        fullPage: true,
      });
      if (embedded) {
        const path = page.getByTestId("resource-route");
        const editorLink = page
          .locator(".runtime-resource-links")
          .getByRole("link", { name: "Assistant environment", exact: true });
        await expect(path).toHaveText("/");
        await editorLink.click();
        await expect(path).toHaveText("/");
        await page
          .getByRole("button", { name: "Разрешить переход к ресурсам" })
          .click();
        await editorLink.click();
        await expect(path).toHaveText("/organization/assistant/environment");
        await expect(editorLink).toHaveCount(0);
      }
      expect(errors).toEqual([]);
    });

test("Окружение сотрудника показывает условия управляемого веб-чтения", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 900 });
  const { errors } = await assistantEnvironmentFixture(
    page,
    {
      ...environment,
      scopeKind: "PROJECT",
      projectRef: "project_fixture",
      currentVersion: {
        ...environment.currentVersion,
        policy: {
          ...environment.currentVersion.policy,
          network: {
            ...environment.currentVersion.policy.network,
            webAccess: {
              mode: "ALLOWLIST_READ_ONLY",
              rules: [
                {
                  domainPattern: "docs.example",
                  protocol: "HTTPS",
                  port: 443,
                  httpMethods: ["GET"],
                },
              ],
            },
          },
        },
      },
    },
    artifact,
  );
  await page.goto("/e2e/fixtures/assistant-environment.html?agent");
  const webRead = page.getByRole("region", {
    name: "Управляемое веб-чтение",
    exact: true,
  });
  await expect(webRead).toContainText("Условия настроены");
  await expect(webRead).toContainText(
    "Адрес и перенаправления проверяются при каждом обращении.",
  );
  await expect(webRead).toContainText(
    "Для помощников прямое чтение недоступно.",
  );
  await expect(page.getByText("docs.example", { exact: true })).toBeVisible();
  await expect(
    page.getByText("HTTPS 443 · GET", { exact: true }),
  ).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
  await expect(page.locator(".environment-catalog")).toHaveCount(0);
  await page.goto("/e2e/fixtures/assistant-environment.html?agent&edit");
  await expect(page.locator(".environment-catalog")).toBeVisible();
  // При раскрытой навигации у формы остаётся меньше половины широкого окна.
  await page.setViewportSize({ width: 1120, height: 760 });
  const panel = page.locator(".environment-layout");
  await panel.evaluate((element) => {
    element.style.width = "530px";
  });
  expect(
    await panel.evaluate(
      (element) => element.scrollWidth <= element.clientWidth,
    ),
  ).toBe(true);
  const current = await page.locator(".environment-current").boundingBox();
  const catalog = await page.locator(".environment-catalog").boundingBox();
  expect(current && catalog && catalog.y >= current.y + current.height).toBe(
    true,
  );
  expect(errors).toEqual([]);
});

for (const { locale, inventory, message } of [
  {
    locale: "ru",
    inventory: unavailableInventoryFixture(),
    message: "У этой ревизии нет проверенного списка программ.",
  },
  {
    locale: "en",
    inventory: { ...artifact.verifiedToolInventory, sha256: "" },
    message: "This revision has invalid verification data.",
  },
  {
    locale: "ru",
    inventory: undefined,
    message: "Этот образ больше не опубликован как актуальный.",
  },
]) {
  test(`Общесистемное окружение сохраняет причину недоступной публикации. ${message}`, async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    const { errors } = await assistantEnvironmentFixture(
      page,
      environment,
      inventory && { ...artifact, verifiedToolInventory: inventory },
    );
    await page.goto(
      `/e2e/fixtures/assistant-environment.html?locale=${locale}`,
    );
    const image = page.locator(".assistant-environment-settings__image");
    await expect(image).toContainText(message);
    const imageLink = image.locator(".image-editor-link");
    await expect(imageLink).toBeVisible();
    await expect(imageLink).toHaveAttribute(
      "href",
      /\/organization\/role-images\/recipe_fixture\?.*environmentImageArtifact=artifact_fixture/,
    );
    await expect(image.locator(".tool-catalog")).toHaveCount(0);
    await expect(image.locator(".tool-details")).toHaveCount(0);
    await expect(
      page.locator(".environment-draft-actions button.button--primary"),
    ).toBeDisabled();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    expect(errors).toEqual([]);
  });
}
