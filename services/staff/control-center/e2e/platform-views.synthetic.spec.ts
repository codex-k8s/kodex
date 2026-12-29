import { expect, test, type Page } from "@playwright/test";
import type { PlatformSnapshotEnvelope } from "../src/shared/api/generated/asyncapi/PlatformSnapshotEnvelope";
import type {
  Agent,
  RuntimeEnvironmentSet,
  BootstrapState,
  Project,
  Workflow,
  SkillBundle,
  AuditEvent,
  EffectiveAccessQuery,
  EffectiveAccessPage,
} from "../src/shared/api/generated/openapi/types.gen";
import {
  installSyntheticCsrf,
  syntheticBrowserSession,
} from "./fixtures/browser-session";
import {
  syntheticCatalogRun,
  syntheticLogicalWork,
} from "./fixtures/catalog-run";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";
import { installEnvironmentFixture } from "./fixtures/environment";
import { geometry } from "./ui-acceptance-browser";

const bootstrap: BootstrapState = {
  organizationRef: "org_views",
  initialized: true,
  onboardingComplete: true,
  webOnlyReady: true,
  speechTranscription: { available: false, reason: "STT_NOT_CONFIGURED" },
  assistant: {
    ref: "assistant_views",
    version: 1,
    name: "Kodex",
    system: true,
    removable: false,
    corePromptRevision: "1",
    ownerInstructions: "",
    runtimeState: "READY",
    readinessSummary: "",
    nextActions: [],
  },
  currentUser: {
    ref: "user_views",
    displayName: "Владелец синтетического рабочего пространства",
  },
  platformRole: "OWNER",
  nextActions: [],
};
const project: Project = {
  ref: "prj_layout_preview",
  version: 1,
  name: "Разработка информационной системы для региональных подразделений и контроль качества материалов",
  purpose: "Проверка длины непрерывной строки " + "документация".repeat(12),
  language: "ru",
  lifecycle: "ACTIVE",
  agentCount: 0,
  workflowCount: 1,
  activeRunCount: 1,
  pendingGateCount: 0,
  integrationState: "DEGRADED",
  updatedAt: "2026-09-04T11:00:00Z",
  lastActivityAt: "2026-09-04T11:00:00Z",
  nextActions: [
    "EDIT",
    "DELETE",
    "CREATE_RUN",
    "CREATE_AGENT",
    "CREATE_WORKFLOW",
    "UPLOAD_ARTIFACT",
  ],
};
const trash: Project = {
  ...project,
  ref: "prj_layout_removed",
  lifecycle: "TRASHED",
  deletedAt: project.updatedAt,
  purgeAfter: "2027-01-03T11:00:00Z",
  nextActions: ["RESTORE", "PURGE"],
};
const workflow: Workflow = {
  ref: "wfl_layout_preview",
  projectRef: project.ref,
  version: 1,
  state: "DRAFT",
  name: "Комплексная проверка материалов перед выпуском и передача отчёта",
  purpose: project.purpose,
  updatedAt: project.updatedAt,
  nextActions: ["EDIT"],
  launchReadiness: {
    allowedToSubmit: false,
    reason: "UNPUBLISHED",
    workflowVersion: 1,
    contextDigest: "0".repeat(64),
    operationalState: "BLOCKED",
  },
  cardSummary: {
    stageCount: 0,
    uniqueAgentCount: 0,
    parallelGroupCount: 0,
    hasHumanGate: false,
    activeRunCount: 0,
    pendingGateCount: 0,
  },
  inputFields: [],
  steps: [],
  validationMessages: [],
};
const skill: SkillBundle = {
  ref: "skill_views",
  projectRef: project.ref,
  version: 1,
  state: "ACTIVE",
  createdAt: project.updatedAt,
  updatedAt: project.updatedAt,
  currentRevision: {
    ref: "skill_revision_views",
    revision: 1,
    state: "PUBLISHED",
    name: workflow.name,
    description: project.purpose,
    files: [],
    diagnostics: [],
    digest: "0".repeat(64),
    scanState: "CLEAN",
    provenance: {
      actorRef: bootstrap.currentUser.ref,
      sourceKind: "USER",
      digest: "0".repeat(64),
      createdAt: project.updatedAt,
    },
  },
};
const audit: AuditEvent = {
  ref: "audit_views",
  projectRef: project.ref,
  initiator: bootstrap.currentUser,
  executor: "USER",
  source: "WEB",
  action: "project.updated",
  resourceType: "PROJECT",
  resourceRef: project.ref,
  resourceName: project.name,
  outcome: "SUCCEEDED",
  safeSummary: "Изменено описание проекта",
  occurredAt: project.updatedAt,
};
const base = `/projects/${project.ref}`;
const run = syntheticCatalogRun(1, project.ref);
const empty = { items: [], total: 0, nextPageToken: "", nextActions: [] };

const agent: Agent = {
  ref: "agent_layout",
  projectRef: project.ref,
  version: 1,
  name: "Главный аналитик региональных подразделений и внутренней документации",
  purpose: project.purpose,
  roleDescription: "Проверка материалов перед выпуском",
  state: "READY",
  enabled: true,
  system: false,
  runtimeRef: "runtime_layout",
  runtimeName: "Основная модель обработки документации",
  runtimeReady: true,
  capabilities: [],
  integrations: [],
  knowledgeArtifactRefs: [],
  nextActions: [],
  updatedAt: project.updatedAt,
};

async function installViews(
  page: Page,
  noProjects: boolean,
  populated = false,
  canCreateProject = true,
) {
  const failures: string[] = [];
  page.on("pageerror", () => failures.push("pageerror"));
  page.on("console", (message) => {
    if (message.type() === "error") failures.push("console");
  });
  page.on("response", (response) => {
    if (response.status() >= 400)
      failures.push(`HTTP ${String(response.status())}`);
  });
  const agents = populated ? [agent] : [];
  const environments: RuntimeEnvironmentSet[] = [];
  if (populated) {
    const { environment } = await installEnvironmentFixture(page, project.ref);
    environment.organizationRef = bootstrap.organizationRef;
    environment.name =
      "Рабочее окружение для автоматизированной проверки пользовательской документации";
    environment.description = project.purpose;
    environment.nextActions = ["UPDATE", "DISABLE", "DELETE"];
    environments.push(environment);
  }
  const agentPage = { ...empty, items: agents, total: agents.length };
  const environmentPage = {
    ...empty,
    items: environments,
    total: environments.length,
  };
  const projects = noProjects ? [] : [project];
  const workflows = noProjects ? [] : [workflow];
  const runs = noProjects ? [] : [run];
  const overview = {
    projectCount: projects.length,
    agentCount: 0,
    activeRunCount: runs.length,
    pendingGateCount: 0,
    activeRuns: runs,
    pendingGates: [],
    recentArtifacts: [],
  };
  const reads: Record<string, unknown> = {
    "/branding": { version: 1 },
    "/bootstrap": bootstrap,
    "/session": syntheticBrowserSession(),
    "/overview": overview,
    "/projects": {
      items: projects,
      nextActions: canCreateProject ? ["CREATE_PROJECT"] : [],
    },
    "/projects/trash": { items: [trash] },
    [base]: project,
    [`${base}/agents`]: agentPage,
    [`${base}/runtime-environments`]: environmentPage,
    "/workflows": { items: workflows, total: workflows.length },
    [`${base}/workflows`]: { items: workflows, total: workflows.length },
    "/runs": {
      items: runs,
      works: runs.map(syntheticLogicalWork),
      total: runs.length,
    },
    "/system-assistant": bootstrap.assistant,
    "/assistant-conversations": empty,
    "/owner-gates": empty,
    "/artifacts": empty,
    "/project-memberships": empty,
    "/agents": agentPage,
    "/schedules": empty,
    "/runtime-environments": environmentPage,
    "/runtime-secrets": empty,
    "/organization/role-image-recipes": empty,
    "/organization/runtime-secrets": empty,
    "/platform-capabilities": empty,
    "/skill-bundles": { items: [skill], total: 1, nextPageToken: "" },
    "/memory-records": empty,
    "/audit-events": { items: [audit], total: 1, nextPageToken: "" },
    [`/workflows/${workflow.ref}`]: workflow,
    "/provider-definitions": empty,
    "/provider-accounts": empty,
    "/role-environments": empty,
    "/vfs/nodes": empty,
    "/managed-configurations": empty,
    ...Object.fromEntries(
      ["runtime-secrets", "schedules", "artifacts", "role-image-recipes"].map(
        (key) => [`${base}/${key}`, empty],
      ),
    ),
  };
  await installSyntheticCsrf(page.context(), "s");
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (!url.pathname.startsWith("/api/"))
      return forwardSyntheticStaticRequest(route);
    const path = url.pathname.slice("/api/v1".length);
    if (request.method() === "POST" && path === "/session/ticket")
      return route.fulfill({
        json: {
          ticket: "t".repeat(43),
          expiresAt: new Date(Date.now() + 30000).toISOString(),
        },
      });
    if (
      request.method() === "POST" &&
      path === "/administration/access/effective-access/query"
    ) {
      const { target, permissionKeys } =
        request.postDataJSON() as EffectiveAccessQuery;
      return route.fulfill({
        json: {
          subject: {
            ...bootstrap.currentUser,
            kind: "USER",
            active: true,
            oidcGroupRefs: [],
          },
          items: permissionKeys.map((permissionKey) => ({
            permissionKey,
            decision: "DENIED",
            target,
            explanation: [],
          })),
          evaluatedAt: project.updatedAt,
        } satisfies EffectiveAccessPage,
      });
    }
    if (request.method() === "GET" && Object.hasOwn(reads, path))
      return route.fulfill({ json: reads[path], headers: { ETag: '"1"' } });
    failures.push(`${request.method()} ${path}`);
    await route.fulfill({
      status: 501,
      json: { code: "UNHANDLED_SYNTHETIC_API" },
    });
  });
  await page.routeWebSocket("**/*", (socket) => {
    socket.onMessage((data) => {
      const input = JSON.parse(String(data)) as {
        type: string;
        requestRef: string;
        projectRef?: string;
      };
      if (input.type !== "SESSION_RESUME") return;
      const snapshots: Array<
        [PlatformSnapshotEnvelope["kind"], PlatformSnapshotEnvelope["snapshot"]]
      > = [
        [
          "PROJECT",
          {
            catalog: {
              projects,
              trashedProjects: [trash],
              trashPage: {},
              page: {},
              nextActions: canCreateProject ? ["CREATE_PROJECT"] : [],
            },
            overview: { overview },
            ...(input.projectRef ? { selectedProject: { project } } : {}),
          },
        ],
        [
          "SYSTEM_ASSISTANT",
          {
            assistant: { assistant: bootstrap.assistant },
            conversations: { conversations: [], page: {} },
          },
        ],
        ["RUN", { catalog: { runs, gates: [], gatesPage: {} } }],
        ["WORKFLOW", { catalog: { workflows, page: {} } }],
        [
          "PROVIDER_ACCOUNT",
          {
            catalog: {
              accounts: [],
              page: {},
              nextActions: [],
              providerDefinitions: [],
              providerDefinitionsPage: {},
              runtimes: [],
            },
          },
        ],
        [
          "MEMBERSHIP",
          {
            catalog: {
              memberships: [],
              page: {},
              nextActions: [],
              permissions: [],
              accessSubjects: [],
              accessSubjectsPage: {},
              oidcGroups: [],
              oidcGroupsPage: {},
              accessRoles: [],
              accessRolesPage: {},
              accessBindings: [],
              accessBindingsPage: {},
            },
          },
        ],
        ["AGENT", { catalog: { agents, page: {} } }],
        ["SCHEDULE", { catalog: { schedules: [], page: {} } }],
        [
          "RUNTIME_ENVIRONMENT",
          {
            catalog: {
              environments,
              roleEnvironments: [],
              runtimes: [],
              page: {},
            },
          },
        ],
        [
          "RUNTIME_SECRET",
          {
            catalog: {
              secrets: [],
              organizationSecrets: [],
              page: {},
              organizationSecretsPage: {},
            },
          },
        ],
        [
          "ROLE_IMAGE_RECIPE",
          {
            catalog: {
              recipes: [],
              roleEnvironments: [],
              organizationRecipes: [],
              page: {},
              organizationRecipesPage: {},
            },
          },
        ],
        ["ARTIFACT", { catalog: { artifacts: [], page: {} } }],
      ];
      const stream = {
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 0,
      } as const;
      for (const [kind, snapshot] of snapshots)
        socket.send(
          JSON.stringify({
            ...stream,
            type: "PLATFORM_SNAPSHOT",
            mode: "BOOTSTRAP",
            requestRef: input.requestRef,
            projectRef: input.projectRef,
            kind,
            snapshot,
          } satisfies PlatformSnapshotEnvelope),
        );
      socket.send(
        JSON.stringify({
          ...stream,
          type: "PLATFORM_READY",
          requestRef: input.requestRef,
          availableKinds: snapshots.map(([kind]) => kind),
        }),
      );
      socket.send(
        JSON.stringify({
          type: "SESSION_READY",
          requestRef: input.requestRef,
          streams: [stream],
        }),
      );
      socket.send(
        JSON.stringify({
          ...stream,
          type: "STREAM_HEARTBEAT",
          serverTime: new Date().toISOString(),
        }),
      );
    });
  });
  return failures;
}
test("Пустой каталог без права создания направляет к администратору", async ({
  page,
}) => {
  const failures = await installViews(page, true, false, false);
  await page.goto("/projects?create=1");
  await expect(page.locator("main")).toContainText("Нет доступных проектов");
  await expect(page.locator("main")).not.toContainText(
    "Создайте первый Проект",
  );
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Новый Проект" })).toHaveCount(
    0,
  );
  expect(failures).toEqual([]);
});

const scenarios = [
  ["/", ".home-project"],
  [`/onboarding?step=model&projectRef=${project.ref}`, ".setup-sidebar"],
  [base + "/agents", ".empty-state"],
  [base + "/agents", ".agent-table__action", "с данными"],
  [base + "/environments", ".environment-row-actions a", "с данными"],
  [base + "/agents?create=1", ".modal form"],
  [base + "/workflows/" + workflow.ref, ".workflow-layout"],
  ["/files?view=skills", ".context-row"],
  ["/files?view=memory", ".context-catalog__empty"],
  [base + "/context/skills/new", ".context-form"],
  ["/context/memory/new", ".context-form"],
  ["/organization/role-images/new", ".image-summary"],
  [base + "/role-images/new", ".image-summary"],
  ["/administration/audit", ".audit-table__row"],
  ["/administration/providers", ".providers-workspace .empty-state"],
  ["/me/model-accounts", ".providers-workspace .empty-state"],
  ["/administration/access", ".access-scope-switch"],
  [base + "/members", ".access-scope-switch"],
  [base + "/environments/new", ".environment-editor"],
  ["/projects", ".project-list__item"],
  ["/", ".home-project-section .workboard-section__empty", "без проектов"],
  ["/projects?trash=1", ".project-list__table--trash .project-list__item"],
  ["/projects?create=1", ".modal form"],
  [base, ".project-workboard__resources"],
  ["/runs", ".run-table__row"],
  [base + "/runs", ".run-table__row"],
  ["/decisions", ".empty-state"],
  ["/agents", ".organization-catalog__empty"],
  ["/workflows", ".organization-catalog__row"],
  ["/members", ".organization-catalog__empty"],
  ["/automations", ".organization-catalog__empty"],
  ["/environments", ".organization-catalog__empty"],
  ["/secrets", ".organization-catalog__empty"],
  [base + "/workflows", ".organization-catalog__row"],
  [base + "/workflows?create=1", ".modal form"],
  [base + "/files", ".files-workspace .empty-state"],
  [base + "/files/trash", ".files-workspace .empty-state"],
  [base + "/automations", ".automations-workspace .empty-state"],
  [base + "/environments", ".environment-state:not([role=status])"],
  [base + "/secrets", ".runtime-secrets .empty-state"],
  ["/organization/secrets", ".runtime-secrets .empty-state"],
  [base + "/role-images", ".catalog-state:not([role=status])"],
  ["/organization/role-images", ".catalog-state:not([role=status])"],
  ["/files", ".vfs-browser__notice:not([role])"],
  ["/configurations/INTEGRATION_DEFINITION", ".configuration-catalog__empty"],
  ["/configurations/PROMPT_TEMPLATE/new", "#managed-project-required"],
  ["/projects", ".page-frame > p:not([role])", "без проектов"],
] as const;
for (const [path, ready, state] of scenarios) {
  test(`Обзор страниц ${path}${state ? " " + state : ""}`, async ({
    page,
  }, testInfo) => {
    const failures = await installViews(
      page,
      state === "без проектов",
      state === "с данными",
    );
    await page.goto(path);
    const measurements = [];
    await expect(page.locator(".page-header h1")).toBeVisible();
    await expect(
      page.locator(".connection-status.realtime-status--success"),
    ).toBeVisible();
    await expect(
      page.locator(ready).first(),
      JSON.stringify(failures),
    ).toBeVisible();
    await expect(page).toHaveURL(new URL(path, page.url()).href);
    for (const width of [390, 768, 1120, 1280, 1440, 1920, 2560, 2900]) {
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
      await page.evaluate(async () => {
        await document.fonts.ready;
        await new Promise<void>((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
        );
      });
      if (state === "с данными") {
        await expect(page.locator(ready)).toBeVisible();
        if (path === base + "/environments") {
          await expect(
            page.locator(".environment-row-actions button:visible"),
          ).toHaveCount(2);
        }
      }
      const metrics = await geometry(page);
      const widths = await page.evaluate(() => {
        const elements = document.querySelectorAll<HTMLElement>(
          [
            ".topbar,.page-frame,.page-header,.page-header__actions,.mobile-tabs",
            ".project-workboard,.home-dashboard,.runs-controls,.setup",
            ".agent-table-wrap,.environment-table-wrap,.environment-row-actions",
            ".modal,.modal__header,.modal__body,.modal__footer",
            "[data-settings-list],[data-row-actions],.vfs-toolbar",
            ".context-toolbar,.context-form,.audit-table,.audit-table__row,.audit-filters",
            ".image-summary,.workflow-layout,.workflow-editor,.environment-editor-layout,.configuration-editor__toolbar",
          ].join(","),
        );
        const overflow = Array.from(elements)
          .filter(
            (el) => el.offsetWidth > 0 && el.scrollWidth > el.clientWidth + 1,
          )
          .map((el) => [el.classList[0], el.scrollWidth - el.clientWidth]);
        for (const action of Array.from(
          document.querySelectorAll<HTMLElement>(
            ".page-header__actions > .button,.agent-table__action,[data-row-actions] .icon-button,.modal__footer .button,.mobile-tabs a",
          ),
        )) {
          const { left, right, width } = action.getBoundingClientRect();
          if (
            width > 0 &&
            (left < -1 || right > document.documentElement.clientWidth + 1)
          ) {
            overflow.push([action.classList[0] ?? action.tagName, left, right]);
          }
        }
        return overflow;
      });
      measurements.push({ width, ...metrics, widths });
    }
    await testInfo.attach("geometry", {
      body: JSON.stringify(measurements),
      contentType: "application/json",
    });
    await page.unrouteAll({ behavior: "wait" });
    expect(failures).toEqual([]);
    expect(
      measurements.filter(
        (item) =>
          item.headings !== 1 ||
          item.alerts ||
          item.untranslated ||
          item.overflow > 1 ||
          item.widths.length,
      ),
    ).toEqual([]);
  });
}

test("Мобильная навигация, действия проекта и возврат фокуса", async ({
  page,
}) => {
  const failures = await installViews(page, false);
  await page.setViewportSize({ width: 390, height: 700 });
  await page.goto("/projects");
  const menu = page.locator('button[aria-controls="primary-navigation"]');
  await menu.click();
  await expect(page.locator("#primary-navigation")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(menu).toBeFocused();
  await expect(page.locator("#primary-navigation")).toBeHidden();
  const create = page.locator(".page-header__actions button.button--primary");
  await create.press("Enter");
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(create).toBeFocused();
  const open = page.locator(`.project-list__actions a[href="${base}"]`);
  await open.click();
  await expect(page.locator(".project-workboard")).toBeVisible();
  await page.locator(".page-header__actions > button.button").click();
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await page.locator('.mobile-tabs a[href="/projects"]').click();
  await page
    .locator(".page-header__actions button:not(.button--primary)")
    .click();
  await expect(
    page.locator(".project-list__table--trash .project-list__actions button"),
  ).toHaveCount(2);
  await page.unrouteAll({ behavior: "wait" });
  expect(failures).toEqual([]);
});

test("обслуживание наблюдает за выпуском без остановки запусков", async ({
  page,
}) => {
  await page.clock.install();
  await installViews(page, false);
  await page.route("**/api/v1/bootstrap", (route) =>
    route.fulfill({
      json: { ...bootstrap, nextActions: ["EDIT"] },
      headers: { ETag: '"1"' },
    }),
  );
  let available = 2;
  let stable = false;
  let reads = 0;
  let writes = 0;
  await page.route("**/api/v1/administration/maintenance", (route) => {
    writes++;
    return route.abort();
  });
  await page.route("**/api/v1/administration", (route) => {
    reads++;
    return route.fulfill({
      json: {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        observedAt: new Date().toISOString(),
        assistant: bootstrap.assistant,
        optionalAdapters: [],
        incidents: [],
        maintenance: {
          enabled: false,
          version: 7,
          changedAt: new Date().toISOString(),
          channelState: "IDLE",
          services: [
            {
              service: "control-plane",
              status: stable ? "READY" : "UNSTABLE",
              desired: 3,
              available,
              minReadySeconds: 10,
            },
          ],
        },
      },
    });
  });
  await page.goto("/administration");
  const services = page.locator(".maintenance-panel .services");
  await services.locator("summary").focus();
  await page.keyboard.press("Enter");
  await expect(services.getByText(/Последняя проверка в/)).toBeVisible();
  await expect(services).toContainText("Доступно реплик 2 · Целевое число 3");
  available = 4;
  await expect(services).toContainText("Доступно реплик 4 · Целевое число 3", {
    timeout: 9500,
  });
  await expect(services).toContainText("Готовность к обновлению · 0 из 5");
  available = 3;
  await expect(services).toContainText("Доступно реплик 3 · Целевое число 3", {
    timeout: 9500,
  });
  await expect(services).toContainText("Число реплик совпало с целью");
  await expect(services).toContainText("Готовность к обновлению · 0 из 5");
  stable = true;
  await page.clock.fastForward(6000);
  await expect(services).toContainText("Готовность к обновлению · 1 из 5");
  await expect(services).not.toContainText("Число реплик совпало с целью");
  await services.locator("summary").click();
  await expect(services.getByText(/Последняя проверка в/)).toBeHidden();
  const after = reads;
  await page.clock.fastForward(6000);
  await expect(services.locator("summary")).toBeVisible();
  expect(reads).toBe(after);
  expect(writes).toBe(0);
  await page.unrouteAll({ behavior: "wait" });
});

test("обслуживание сверяет отдельный канал при сбое и изменении версии", async ({
  page,
}) => {
  await page.clock.install();
  await installViews(page, false);
  let offline = false;
  await page.route("**/api/v1/bootstrap", (route) =>
    offline
      ? route.fulfill({ status: 502, body: "Bad Gateway" })
      : route.fulfill({
          json: { ...bootstrap, nextActions: ["EDIT"] },
          headers: { ETag: '"1"' },
        }),
  );
  let version = 2;
  let reachable = true;
  let allowed = true;
  let stamp = "b".repeat(64);
  const proof = "a".repeat(64);
  await page.route("**/maintenance/v1/check", (route) => {
    expect(route.request().method()).toBe("GET");
    return route.fulfill({
      contentType: "text/plain",
      body: stamp,
      headers: { "content-length": String(stamp.length) },
    });
  });
  await page.route("**/api/v1/administration", (route) => {
    if (!reachable) return route.fulfill({ status: 503, body: "Unavailable" });
    return route.fulfill({
      json: {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        observedAt: new Date().toISOString(),
        assistant: bootstrap.assistant,
        optionalAdapters: [],
        incidents: [],
        maintenance: allowed
          ? {
              enabled: true,
              version,
              changedAt: new Date().toISOString(),
              activeRuns: 0,
              queuedRuns: 0,
              services: [
                {
                  service: "control-api-gateway",
                  status: "READY",
                  desired: 3,
                  available: 3,
                  minReadySeconds: 10,
                },
                {
                  service: "control-plane",
                  status: "UNSTABLE",
                  desired: 2,
                  available: 0,
                  minReadySeconds: 10,
                },
                { service: "secret-broker", status: "UNAVAILABLE" },
                {
                  service: "egress-gateway",
                  status: "INTERVAL",
                  desired: 2,
                  available: 2,
                  minReadySeconds: 0,
                },
                {
                  service: "staff-control-center",
                  status: "STRATEGY",
                  desired: 1,
                  available: 1,
                  minReadySeconds: 10,
                },
              ],
              channelState: "PROBE_REQUIRED",
              channelFingerprint: version === 2 ? proof : "c".repeat(64),
            }
          : undefined,
      },
    });
  });
  await page.goto("/administration");
  const panel = page.locator(".maintenance-panel");
  const refresh = panel.getByRole("button", { name: "Проверить состояние" });
  await expect(panel).toContainText("Связь с сервисом не подтверждена");
  const services = panel.locator(".services");
  await services.locator("summary").focus();
  await page.keyboard.press("Enter");
  await expect(services).toContainText("Готовность к обновлению · 1 из 5");
  await expect(services.getByText("Нет сведений")).toBeVisible();
  await expect(services).toContainText("Доступно реплик 0 · Целевое число 2");
  await expect(services).toContainText("Требуется не менее 10 с");
  await expect(services).toContainText("Проверьте стратегию выпуска");
  stamp = proof;
  await expect(panel).toContainText("Связь подтверждена", { timeout: 9000 });
  reachable = false;
  await refresh.click();
  await expect(panel).toContainText("Сервис отвечает. Основной API недоступен");
  await expect(panel.locator("code")).toHaveCount(0);
  await expect(services).toHaveCount(0);
  reachable = true;
  version = 4;
  await refresh.click();
  await expect(panel).toContainText("Связь с сервисом не подтверждена");
  stamp = "c".repeat(64);
  await page.reload();
  await expect(panel).toContainText("Связь подтверждена");
  offline = true;
  // Разделяем ожидание ответа bootstrap, проверку сервиса и отрисовку результата.
  const unavailable = page.waitForResponse("**/api/v1/bootstrap");
  const directCheck = page.waitForResponse("**/maintenance/v1/check");
  await page.reload();
  expect((await unavailable).status()).toBe(502);
  await expect(
    page.getByRole("heading", { name: "Восстанавливаем связь с Kodex" }),
  ).toBeVisible();
  expect((await directCheck).status()).toBe(200);
  const channel = page.locator(".auth-gate .channel");
  await expect(channel).toContainText(
    "Сервис отвечает. Основной API недоступен",
  );
  await expect(panel).toHaveCount(0);
  await expect(channel.locator("time")).toContainText("Связь проверена в");
  const probe = channel.getByRole("button", {
    name: "Проверить отдельный канал",
  });
  await probe.focus();
  const confirmation = page.waitForResponse("**/maintenance/v1/check");
  await page.keyboard.press("Enter");
  expect((await confirmation).status()).toBe(200);
  await expect(probe).toBeFocused();
  await expect(channel.locator("time")).toBeVisible();
  await channel.evaluate((node) => node.setAttribute("data-check", "same"));
  const retry = page.waitForResponse("**/api/v1/bootstrap");
  await page.clock.fastForward(16000);
  expect((await retry).status()).toBe(502);
  await expect(channel).toHaveAttribute("data-check", "same");
  await expect(panel).toHaveCount(0);
  // Суммарная изоляция дольше десяти минут. Каждый ответ всё ещё
  // подтверждает точное окно, но не открывает административные данные.
  for (const delay of [310000, 330000]) {
    const time = channel.locator("time");
    const previous = await time.getAttribute("datetime");
    await page.clock.fastForward(delay);
    await expect(time).not.toHaveAttribute("datetime", previous ?? "");
    await expect(channel).toBeVisible();
    await expect(panel).toHaveCount(0);
  }
  await page.reload();
  await expect(channel).toBeVisible();
  stamp = "d".repeat(64);
  await page.clock.fastForward(11000);
  await expect(channel).toHaveCount(0);
  // После длительной потери связи старая отметка не оживает.
  stamp = "c".repeat(64);
  await page.clock.fastForward(610000);
  await expect
    .poll(() =>
      page.evaluate(() => sessionStorage.getItem("kodex.maintenance.check")),
    )
    .toBeNull();
  await expect(channel).toHaveCount(0);
  await expect(panel).toHaveCount(0);
  offline = false;
  await page.clock.fastForward(16000);
  await expect(panel).toContainText("Связь подтверждена");
  allowed = false;
  await refresh.click();
  await expect(panel).toHaveCount(0);
  offline = true;
  await page.reload();
  await expect(page.locator(".auth-gate")).toBeVisible();
  expect(
    await page.evaluate(() =>
      sessionStorage.getItem("kodex.maintenance.check"),
    ),
  ).toBeNull();
  await expect(page.locator(".auth-gate .channel")).toHaveCount(0);
  await page.unrouteAll({ behavior: "wait" });
});

test("обслуживание переживает недоступность шлюза без повторной записи", async ({
  page,
}) => {
  await installViews(page, false);
  await page.route("**/api/v1/bootstrap", (route) =>
    route.fulfill({
      json: { ...bootstrap, nextActions: ["EDIT"] },
      headers: { ETag: '"1"' },
    }),
  );
  let writes = 0;
  let reads = 0;
  let unavailable = false;
  let authorized = true;
  await page.route("**/api/v1/administration/maintenance", async (route) => {
    writes++;
    unavailable = true;
    await route.abort("connectionreset");
  });
  await page.route("**/api/v1/administration", async (route) => {
    reads++;
    if (unavailable) return route.fulfill({ status: 502, body: "Bad Gateway" });
    return route.fulfill({
      json: {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        observedAt: new Date().toISOString(),
        assistant: bootstrap.assistant,
        optionalAdapters: [],
        incidents: [],
        maintenance: !authorized
          ? undefined
          : {
              enabled: writes > 0,
              version: writes ? 2 : 1,
              changedAt: new Date().toISOString(),
              activeRuns: 3,
              queuedRuns: 6,
            },
      },
    });
  });
  await page.goto("/administration");
  const panel = page.locator(".maintenance-panel");
  const enable = panel.getByRole("button", { name: "Включить обслуживание" });
  await expect(enable).toBeVisible();
  await expect(panel.locator("dd")).toHaveText(["3", "6"]);
  await enable.click();
  await expect(page.getByRole("dialog")).toContainText(
    "выполняется запусков — 3, в очереди — 6",
  );
  await page.keyboard.press("Escape");
  await expect(enable).toBeVisible();
  expect(writes).toBe(0);
  await enable.click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Включить обслуживание" })
    .click();
  await expect(panel).toContainText("Состояние не подтверждено");
  await expect(panel).not.toContainText("Новые запуски доступны");
  await expect(enable).toHaveCount(0);
  await expect(panel.locator("code")).toHaveCount(0);
  const staleReads = reads;
  unavailable = false;
  await expect(panel).toContainText("Новые запуски приостановлены", {
    timeout: 10000,
  });
  expect(reads).toBeGreaterThan(staleReads);
  expect(writes).toBe(1);
  await expect(panel.locator("code")).toHaveText("2");
  await page.reload();
  await expect(
    panel.getByRole("button", { name: "Выключить обслуживание" }),
  ).toBeVisible();
  await expect(
    page.locator(".connection-status.realtime-status--success"),
  ).toBeVisible();
  authorized = false;
  await panel.getByRole("button", { name: "Выключить обслуживание" }).click();
  await expect(panel).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await page.unrouteAll({ behavior: "wait" });
  expect(writes).toBe(1);
});

test("администрирование восстанавливается после недоступности шлюза при открытии", async ({
  page,
}) => {
  await installViews(page, false);
  let ready = false;
  let writes = 0;
  let administrationReads = 0;
  await page.route("**/api/v1/bootstrap", (route) =>
    ready
      ? route.fulfill({
          json: { ...bootstrap, nextActions: ["EDIT"] },
          headers: { ETag: '"1"' },
        })
      : route.fulfill({ status: 502, body: "Bad Gateway" }),
  );
  await page.route("**/api/v1/administration/maintenance", (route) => {
    writes++;
    return route.abort();
  });
  await page.route("**/api/v1/administration", (route) => {
    administrationReads++;
    return route.fulfill({
      json: {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        observedAt: new Date().toISOString(),
        assistant: bootstrap.assistant,
        optionalAdapters: [],
        incidents: [],
        maintenance: {
          enabled: true,
          version: 4,
          changedAt: new Date().toISOString(),
          activeRuns: 0,
          queuedRuns: 2,
        },
      },
    });
  });
  await page.goto("/administration");
  await expect(page.getByText(/Каждые 15 секунд проверяем связь/)).toBeVisible({
    timeout: 10000,
  });
  // Другая вкладка продлила тот же сеанс, пока здесь нет bootstrap.
  const neighbor = await page.context().newPage();
  await neighbor.route("https://kodex.test/notice", (route) =>
    route.fulfill({ contentType: "text/html", body: "<title>Kodex</title>" }),
  );
  await neighbor.goto("https://kodex.test/notice");
  await page.evaluate(() => {
    const observer = new BroadcastChannel("kodex.session");
    observer.onmessage = () => {
      document.body.dataset.renewed = "received";
      observer.close();
    };
  });
  await neighbor.evaluate(() => {
    const channel = new BroadcastChannel("kodex.session");
    const completedAt = Date.now();
    channel.postMessage({
      type: "session-renewed",
      revision: 1,
      completedAt,
      nextRenewalAt: completedAt + 60000,
    });
    channel.close();
  });
  await expect(page.locator("body")).toHaveAttribute(
    "data-renewed",
    "received",
  );
  await neighbor.close();
  await expect(page.locator(".auth-gate")).toBeVisible();
  expect(administrationReads).toBe(0);
  await expect(page.locator(".maintenance-panel")).toHaveCount(0);
  ready = true;
  await expect(page.locator(".maintenance-panel")).toContainText(
    "Новые запуски приостановлены",
    { timeout: 22000 },
  );
  await expect(
    page.locator(".connection-status.realtime-status--success"),
  ).toBeVisible();
  expect(administrationReads).toBeGreaterThan(0);
  expect(writes).toBe(0);
  await page.unrouteAll({ behavior: "wait" });
});

test("копия базы требует свежего подтверждения и восстанавливает прогресс без повторной команды", async ({
  page,
}) => {
  await installViews(page, false);
  await page.route("**/api/v1/bootstrap", (route) =>
    route.fulfill({
      json: { ...bootstrap, nextActions: ["EDIT"] },
      headers: { ETag: '"1"' },
    }),
  );
  const targetSha256 = "a".repeat(64);
  await page.clock.install();
  const offerDeadline = new Date(Date.now() + 120000).toISOString();
  const archiveSha256 = "b".repeat(64);
  let step = "READY",
    version = 1,
    authorized = true;
  let disconnected = false;
  let channelReads = 0;
  let stamp = "c".repeat(64);
  await page.route("**/maintenance/v1/check", (route) => {
    channelReads++;
    expect(route.request().method()).toBe("GET");
    return route.fulfill({
      contentType: "text/plain",
      body: stamp,
      headers: { "content-length": "64" },
    });
  });
  let writes = 0;
  await page.route("**/api/v1/administration", (route) =>
    disconnected
      ? route.fulfill({ status: 503, body: "Unavailable" })
      : route.fulfill({
          json: {
            profile: "WEB_ONLY",
            coreReady: true,
            coreSummary: "",
            observedAt: new Date().toISOString(),
            assistant: bootstrap.assistant,
            optionalAdapters: [],
            incidents: [],
            maintenance: {
              enabled: true,
              channelState: "PROBE_REQUIRED",
              channelFingerprint: "c".repeat(64),
              version: 7,
              changedAt: new Date().toISOString(),
              backup: authorized
                ? {
                    version,
                    step,
                    targetSha256,
                    offeredUntil: offerDeadline,
                    problem: ["UNCONFIRMED", "FAILED"].includes(step)
                      ? "RECEIPT_REQUIRED"
                      : undefined,
                    updatedAt: new Date().toISOString(),
                    rehearsalUntil: offerDeadline,
                    action:
                      step === "READY"
                        ? undefined
                        : step === "TESTING"
                          ? "TEST_LATEST"
                          : "CREATE_AND_TEST",
                    ...(step === "SUCCEEDED"
                      ? { archiveBytes: 123456, archiveSha256 }
                      : {}),
                  }
                : undefined,
            },
          },
        }),
  );
  await page.route("**/api/v1/administration/backups", (route) => {
    writes++;
    expect(route.request().method()).toBe("POST");
    if (writes === 2) {
      expect(route.request().postDataJSON()).toEqual({
        action: "TEST_LATEST",
        targetSha256,
      });
      expect(route.request().headers()["if-match"]).toBe('"4"');
      step = "TESTING";
      return route.fulfill({ status: 202, json: { version: ++version } });
    }
    expect(route.request().postDataJSON()).toEqual({
      action: "CREATE_AND_TEST",
      targetSha256,
    });
    expect(route.request().headers()["if-match"]).toBe('"2"');
    expect(route.request().headers()["idempotency-key"]).toBeTruthy();
    version++;
    disconnected = true;
    stamp = "d".repeat(64);
    step = "CREATING";
    return route.abort();
  });
  await page.goto("/administration");
  const panel = page.locator(".maintenance-panel .backup");
  await expect(page.locator(".maintenance-panel")).toContainText(
    "Связь подтверждена",
  );
  await panel.locator("summary").focus();
  await page.keyboard.press("Enter");
  const create = panel.getByRole("button", {
    name: "Создать и проверить восстановление",
  });
  const dialog = page.getByRole("dialog");
  await create.click();
  await expect(dialog).toContainText(targetSha256);
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  version++;
  await create.click();
  await expect(page.locator(".maintenance-panel")).toContainText(
    "Предложение изменилось",
  );
  await expect(dialog).toHaveCount(0);
  expect(writes).toBe(0);
  await create.click();
  await dialog
    .getByRole("button", { name: "Создать и проверить восстановление" })
    .click();
  const control = page.locator(".maintenance-panel");
  await expect(control).toContainText(
    "проверим результат без повторной отправки",
  );
  await expect(control).toContainText("Связь с обоими сервисами потеряна");
  await expect(panel).toHaveCount(0);
  await expect(control).not.toContainText("Связь с сервером прервалась");
  await expect(control).not.toContainText("Функция временно недоступна");
  const oldReads = channelReads;
  stamp = "c".repeat(64);
  const separate = control.getByRole("button", {
    name: "Проверить отдельный канал",
  });
  await separate.focus();
  await page.keyboard.press("Enter");
  await expect(control).toContainText(
    "Сервис отвечает. Основной API недоступен",
  );
  expect(channelReads).toBe(oldReads + 1);
  expect(writes).toBe(1);
  disconnected = false;
  await control
    .getByRole("button", { name: "Проверить состояние", exact: true })
    .click();
  await expect(control).not.toContainText(
    "проверим результат без повторной отправки",
  );
  await expect(panel).toContainText("Создаём архив");
  await page.reload();
  await expect(panel).toContainText("Создаём архив");
  step = "SUCCEEDED";
  version++;
  await page.clock.fastForward(6000);
  await expect(panel.locator("summary")).toHaveAccessibleName(
    "Резервная копия базы · Готово",
  );
  await panel.locator("summary").click();
  await expect(panel).toContainText(archiveSha256);
  await expect(panel).toContainText("С пробным восстановлением");
  const trialName = "Проверить сохранённую копию";
  const trial = panel.getByRole("button", { name: trialName });
  await trial.click();
  await expect(dialog).toContainText(archiveSha256);
  await expect(dialog).toContainText("123456");
  await expect(dialog).toContainText("Рабочая база останется без изменений");
  await expect(dialog).not.toContainText("появится новый архив");
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  expect(writes).toBe(1);
  // Если во время подтверждения исчезло право, старый архив больше не показываем.
  await trial.click();
  await expect(dialog).toContainText(archiveSha256);
  authorized = false;
  await page.clock.fastForward(11000);
  await expect(panel).toHaveCount(0);
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText(archiveSha256);
  expect(writes).toBe(1);
  authorized = true;
  await page.reload();
  await panel.locator("summary").click();
  await expect(trial).toBeEnabled();

  // Подтверждение на фоне незавершённого опроса ждёт его результата.
  await trial.click();
  await expect(dialog).toContainText(archiveSha256);
  let release!: () => void;
  const response = new Promise<void>((complete) => {
    release = complete;
  });
  const held = new Promise<void>((started) => {
    void page.route(
      "**/api/v1/administration",
      async (route) => {
        started();
        await response;
        await route.fallback();
      },
      { times: 1 },
    );
  });
  await page.clock.fastForward(11000);
  await held;
  await dialog.getByRole("button", { name: trialName }).click();
  expect(writes).toBe(1);
  release();
  await expect(panel).toContainText("Проверяем восстановление");
  await expect(trial).toHaveCount(0);
  const checkBackup = page
    .locator(".maintenance-panel")
    .getByRole("button", { name: "Проверить состояние", exact: true });
  step = "UNCONFIRMED";
  version++;
  await checkBackup.click();
  await expect(panel).toContainText("Требуется сверка");
  await expect(create).toHaveCount(0);
  step = "FAILED";
  version++;
  await checkBackup.click();
  await expect(panel).toContainText("Срок сверки истёк");
  await create.click();
  await expect(dialog).toContainText("Архив мог сохраниться");
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await page.clock.fastForward(121000);
  await expect(panel).toContainText("Исполнитель не подтвердил готовность");
  await expect(create).toHaveCount(0);
  authorized = false;
  await page
    .getByRole("button", { name: "Проверить состояние", exact: true })
    .click();
  await expect(panel).toHaveCount(0);
  await expect(dialog).toHaveCount(0);
  expect(writes).toBe(2);
});

test("обслуживание отменяет запоздалый фоновый вход при восстановлении отдельного канала", async ({
  page,
}) => {
  await page.clock.install();
  await installViews(page, false);
  const proof = "b".repeat(64);
  await page.addInitScript((fingerprint) => {
    sessionStorage.setItem(
      "kodex.maintenance.check",
      String(Date.now()) + "." + fingerprint,
    );
    sessionStorage.setItem("kodex.maintenance.preferred", fingerprint);
  }, proof);
  let available = false;
  await page.route("**/maintenance/v1/check", (route) =>
    route.fulfill({
      contentType: "text/plain",
      body: proof,
      headers: { "content-length": "64" },
    }),
  );
  await page.route("**/maintenance/api/v1/administration", (route) =>
    available
      ? route.fulfill({
          json: {
            profile: "WEB_ONLY",
            coreReady: true,
            coreSummary: "",
            assistant: bootstrap.assistant,
            optionalAdapters: [],
            incidents: [],
            observedAt: new Date().toISOString(),
            releaseUpdate: { status: "NOT_CHECKED" },
            maintenance: {
              enabled: true,
              version: 4,
              channelState: "PROBE_REQUIRED",
              channelFingerprint: proof,
              changedAt: new Date().toISOString(),
            },
          },
        })
      : route.fulfill({ status: 503, body: "Unavailable" }),
  );
  let release!: () => void;
  const pending = new Promise<void>((complete) => {
    release = complete;
  });
  await page.route("**/api/v1/bootstrap", async (route) => {
    await pending;
    await route.fulfill({
      json: { ...bootstrap, nextActions: ["EDIT"] },
      headers: { ETag: '"1"' },
    });
  });
  await page.goto("/administration");
  await expect(
    page.getByText(/для проверки прав нужен работающий шлюз/),
  ).toBeVisible();
  const started = page.waitForRequest("**/api/v1/bootstrap");
  await page.clock.fastForward(15100);
  await started;
  available = true;
  const aborted = page.waitForEvent(
    "requestfailed",
    (request) => new URL(request.url()).pathname === "/api/v1/bootstrap",
  );
  try {
    await page
      .getByRole("button", { name: "Проверить отдельный канал" })
      .click();
    const recovery = page.locator(".auth-gate .recovery");
    await expect(recovery).toBeVisible();
    await recovery.getByText("Проверить файлы релиза", { exact: true }).click();
    await recovery.getByLabel("Ожидаемый тег").fill("v0.1.0-prealpha.8");
    await aborted;
  } finally {
    release();
  }
  await page.clock.fastForward(16000);
  await expect(page.getByLabel("Ожидаемый тег")).toHaveValue(
    "v0.1.0-prealpha.8",
  );
  await expect(page.locator(".maintenance-panel")).toHaveCount(0);
});

test("обслуживание через отдельный сервис проверяет сеанс и не повторяет запись", async ({
  page,
}) => {
  await page.clock.install();
  await installViews(page, false);
  let bootOffline = false;
  let relayStatus = 200;
  let release: { status: string } | undefined = { status: "NOT_CHECKED" };
  await page.route("**/api/v1/bootstrap", (route) =>
    bootOffline
      ? route.fulfill({ status: 502, body: "Bad Gateway" })
      : route.fulfill({
          json: { ...bootstrap, nextActions: ["EDIT"] },
          headers: { ETag: '"1"' },
        }),
  );
  const proof = "d".repeat(64);
  const targetSha256 = "e".repeat(64);
  const now = new Date().toISOString();
  let primary = 200;
  let differentPlan = false;
  let allowed = true;
  let writes = 0;
  let reads = 0;
  let completed = false;
  let backupVersion = 1;
  const archive = "a".repeat(64);
  await page.route("**/maintenance/v1/check", (route) =>
    route.fulfill({
      contentType: "text/plain",
      body: proof,
      headers: { "content-length": "64" },
    }),
  );
  await page.route("**/api/v1/administration", (route) => {
    const viaService = new URL(route.request().url()).pathname.startsWith(
      "/maintenance/",
    );
    if (viaService) {
      reads++;
      if (relayStatus !== 200)
        return route.fulfill({ status: relayStatus, body: "Forbidden" });
    } else if (primary !== 200)
      return route.fulfill({ status: primary, body: "Unavailable" });
    return route.fulfill({
      json: {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        observedAt: now,
        assistant: bootstrap.assistant,
        optionalAdapters: [],
        incidents: [],
        releaseUpdate: release,
        maintenance: {
          enabled: true,
          channelState: "PROBE_REQUIRED",
          channelFingerprint: proof,
          version: 9,
          changedAt: now,
          backup: allowed
            ? {
                version: backupVersion,
                step: completed ? "SUCCEEDED" : writes ? "CREATING" : "READY",
                archiveSha256: completed ? archive : undefined,
                archiveBytes: completed ? 93123 : undefined,
                rehearsalUntil: completed
                  ? new Date(Date.now() + 120000).toISOString()
                  : undefined,
                targetSha256:
                  !viaService && differentPlan ? "f".repeat(64) : targetSha256,
                action:
                  writes === 2
                    ? "TEST_LATEST"
                    : writes
                      ? "CREATE_AND_TEST"
                      : undefined,
                offeredUntil: new Date(Date.now() + 120000).toISOString(),
                updatedAt: now,
              }
            : undefined,
        },
      },
    });
  });
  await page.route("**/api/v1/administration/backups", (route) => {
    writes++;
    expect(new URL(route.request().url()).pathname).toBe(
      "/maintenance/api/v1/administration/backups",
    );
    expect(route.request().headers()["x-kodex-maintenance-window"]).toBe(proof);
    expect(route.request().headers()["if-match"]).toBe(
      '"' + String(backupVersion++) + '"',
    );
    expect(route.request().postDataJSON()).toEqual({
      action: writes === 1 ? "CREATE_AND_TEST" : "TEST_LATEST",
      targetSha256,
    });
    expect(route.request().headers()["x-csrf-token"]).toBeTruthy();
    expect(route.request().headers()["idempotency-key"]).toBeTruthy();
    return route.abort("connectionreset");
  });
  await page.goto("/administration");
  const panel = page.locator(".maintenance-panel");
  const transfer = panel.getByRole("button", {
    name: "Перейти на сервис обслуживания",
  });
  const main = panel.getByRole("button", {
    name: "Вернуться на основной канал",
  });
  await transfer.focus();
  await page.keyboard.press("Enter");
  await expect(main).toBeVisible();
  expect(reads).toBeGreaterThan(0);
  await expect(
    panel.getByRole("button", { name: "Выключить обслуживание" }),
  ).toHaveCount(0);
  // Отдельная проверка связи продолжает отвечать даже при остановленном API.
  // До первого успешного чтения нельзя предлагать недоступный маршрут.
  primary = 502;
  relayStatus = 502;
  const check = panel.getByRole("button", {
    name: "Проверить состояние",
    exact: true,
  });
  await check.click();
  await expect(panel).toContainText("Сервис отвечает. Основной API недоступен");
  await expect(panel).not.toContainText(
    "Сейчас панель работает через основной API",
  );
  await expect(panel).not.toContainText(
    "Проверьте состояние через основной канал",
  );
  await expect(panel.locator(".backup")).toHaveCount(0);
  expect(writes).toBe(0);
  primary = 200;
  relayStatus = 200;
  await check.click();
  await expect(panel).toContainText(
    "Сейчас панель работает через основной API",
  );
  await expect(transfer).toBeVisible();
  await transfer.click();
  await expect(main).toBeVisible();
  // При сбое возврата повторно подтверждаем доступ на рабочем канале.
  primary = 502;
  const beforeRetry = reads;
  await main.click();
  await expect(panel).toContainText("Основной канал пока не подтвердил");
  expect(reads).toBeGreaterThan(beforeRetry);
  primary = 200;
  differentPlan = true;
  await main.click();
  await expect(main).toBeEnabled();
  await expect(panel).toContainText("Основной канал пока не подтвердил");
  differentPlan = false;
  await page.clock.fastForward(11000);
  await expect(main).toBeVisible();
  expect(writes).toBe(0);
  // После явной передачи вкладка запрашивает состояние сразу через сервис.
  const calls: string[] = [];
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (path === "/api/v1/session" || path === "/api/v1/bootstrap")
      calls.push(path);
  });
  const previousReads = reads;
  await page.reload();
  const resumed = page.locator(".auth-gate .recovery");
  await expect(resumed).toHaveAccessibleName("Сервис обслуживания");
  expect(reads).toBeGreaterThan(previousReads);
  expect(calls).toEqual([]);
  // Выбор файлов не теряется при очередной сверке того же окна.
  const bundle = resumed.locator(".release-bundle");
  await bundle.getByText("Проверить файлы релиза", { exact: true }).click();
  const manual = bundle.getByLabel("Ожидаемый тег");
  await manual.fill("v0.1.0-prealpha.8");
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
  // Работающая отдельная панель не должна исчезнуть при первом фоновом
  // опросе основного API, пока оператор подтверждает действие.
  const resumedAction = "Создать и проверить восстановление";
  const back = page.getByRole("button", {
    name: "Вернуться на основной канал",
  });
  await expect(page.getByText(/Каждые 15 секунд/)).toHaveCount(0);
  await page.clock.fastForward(10000);
  await expect(resumed).toBeVisible();
  await expect(manual).toHaveValue("v0.1.0-prealpha.8");
  release = { status: "INVALID" };
  await page.clock.fastForward(11000);
  await expect(bundle).toHaveCount(0);
  await expect(resumed).toBeVisible();
  release = { status: "NOT_CHECKED" };
  await page.clock.fastForward(11000);
  await bundle.getByText("Проверить файлы релиза", { exact: true }).click();
  await expect(manual).toHaveValue("");
  release = undefined;
  await page.clock.fastForward(11000);
  await expect(bundle).toHaveCount(0);
  await page.setViewportSize({ width: 1280, height: 840 });
  await resumed.getByRole("button", { name: resumedAction }).click();
  await expect(page.getByRole("dialog")).toContainText(targetSha256);
  await expect(back).toBeDisabled();
  await page.clock.fastForward(6000);
  await expect(page.getByRole("dialog")).toContainText(targetSha256);
  await expect(resumed).toBeVisible();
  expect(calls).toEqual([]);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(writes).toBe(0);
  await expect(
    page.getByText("Сервис отвечает. Основной API недоступен."),
  ).toHaveCount(0);
  primary = 502;
  const returnNotice = page.getByText(/Основной канал пока не подтвердил/);
  await back.click();
  await expect(returnNotice).toBeVisible();
  await expect(resumed).toBeVisible();
  expect(calls).toEqual([]);
  primary = 200;
  differentPlan = true;
  await back.click();
  await expect(back).toBeEnabled();
  await expect(returnNotice).toBeVisible();
  await expect(resumed).toBeVisible();
  expect(calls).toEqual([]);
  expect(writes).toBe(0);
  differentPlan = false;
  await back.click();
  await expect(transfer).toBeVisible();
  expect(calls.sort()).toEqual(["/api/v1/bootstrap", "/api/v1/session"]);
  primary = 502;
  const refresh = panel.getByRole("button", { name: "Проверить состояние" });
  await refresh.click();
  await expect(main).toBeVisible();
  await panel.locator(".backup summary").click();
  const label = "Создать и проверить восстановление";
  await panel.getByRole("button", { name: label }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(targetSha256);
  await dialog.getByRole("button", { name: label }).click();
  await expect(panel.locator(".backup summary")).toContainText("Создаём архив");
  await page.reload();
  await expect(main).toBeVisible();
  await expect(panel.locator(".backup summary")).toContainText("Создаём архив");
  bootOffline = true;
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  const recovery = page.locator(".auth-gate .recovery");
  await expect(recovery).toHaveAccessibleName("Сервис обслуживания");
  await expect(recovery).toContainText("Создаём архив");
  await expect(recovery.locator("button, input")).toHaveCount(0);
  await expect(panel).toHaveCount(0);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
  await page.clock.fastForward(7000);
  await expect(recovery).toContainText("Создаём архив");
  backupVersion++;
  completed = true;
  await page.clock.fastForward(5000);
  const retry = recovery.getByRole("button", {
    name: "Проверить сохранённую копию",
  });
  await retry.click();
  await expect(dialog).toContainText(archive);
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  expect(writes).toBe(1);
  await retry.click();
  await dialog
    .getByRole("button", { name: "Проверить сохранённую копию" })
    .click();
  await expect(recovery).toContainText("Проверка сохранённой копии");
  await expect(recovery).not.toContainText("Заявка не подтверждена");
  expect(writes).toBe(2);
  await retry.click();
  await expect(dialog).toContainText(archive);
  relayStatus = 403;
  await page.clock.fastForward(11000);
  await expect(dialog).toHaveCount(0);
  await expect(recovery).toHaveCount(0);
  await expect(
    page.getByText(
      /Не удалось подтвердить доступ к операциям. До проверки сеанса команды недоступны/,
    ),
  ).toBeVisible();
  await expect
    .poll(() =>
      page.evaluate(() => sessionStorage.getItem("kodex.maintenance.check")),
    )
    .toBeNull();
  expect(writes).toBe(2);
  backupVersion++;
  completed = false;
  bootOffline = false;
  relayStatus = 200;
  primary = 200;
  await page.clock.fastForward(16000);
  await expect(transfer).toBeVisible();
  await expect(panel.locator(".backup summary")).toContainText("Создаём архив");
  await page.setViewportSize({ width: 1280, height: 840 });
  primary = 502;
  allowed = false;
  await refresh.click();
  await expect(panel.locator(".backup")).toHaveCount(0);
  primary = 200;
  await refresh.click();
  await expect(transfer).toBeVisible();
  const before = reads;
  primary = 403;
  await refresh.click();
  await expect(transfer).toHaveCount(0);
  expect(reads).toBe(before);
  expect(writes).toBe(2);
});

test("обслуживание из текущей вкладки переходит на сервис после проверки окна", async ({
  page,
}) => {
  await page.clock.install();
  await installViews(page, false);
  await page.route("**/api/v1/bootstrap", (route) =>
    route.fulfill({
      json: { ...bootstrap, nextActions: ["EDIT"] },
      headers: { ETag: '"1"' },
    }),
  );
  const proof = "1".repeat(64);
  let stamp = "2".repeat(64);
  let version = 1;
  let reads = 0;
  let writes = 0;
  await page.route("**/maintenance/v1/check", (route) =>
    route.fulfill({
      contentType: "text/plain",
      body: stamp,
      headers: { "content-length": "64" },
    }),
  );
  await page.route("**/api/v1/administration/maintenance", (route) => {
    expect(new URL(route.request().url()).pathname).toBe(
      "/api/v1/administration/maintenance",
    );
    expect(route.request().headers()["if-match"]).toBe(
      '"' + String(version) + '"',
    );
    expect(route.request().postDataJSON()).toEqual({
      enabled: version % 2 === 1,
    });
    writes++;
    return route.fulfill({ json: { version: ++version } });
  });
  await page.route("**/api/v1/administration", (route) => {
    if (new URL(route.request().url()).pathname.startsWith("/maintenance/")) {
      reads++;
      if (reads === 1)
        return route.fulfill({
          status: 429,
          headers: { "Retry-After": "30" },
          json: {
            status: 429,
            code: "RATE_LIMITED",
            title: "Rate limited",
            type: "urn:kodex:problem:rate_limited",
            retryable: true,
          },
        });
    }
    const enabled = version % 2 === 0;
    return route.fulfill({
      json: {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        observedAt: new Date().toISOString(),
        assistant: bootstrap.assistant,
        optionalAdapters: [],
        incidents: [],
        maintenance: {
          enabled,
          version,
          changedAt: new Date().toISOString(),
          activeRuns: 0,
          queuedRuns: 0,
          channelState: enabled ? "PROBE_REQUIRED" : "IDLE",
          channelFingerprint: enabled ? proof : undefined,
        },
      },
    });
  });
  await page.goto("/administration");
  const panel = page.locator(".maintenance-panel");
  const enable = "Включить обслуживание";
  const resume = "Выключить обслуживание";
  const main = panel.getByRole("button", {
    name: "Вернуться на основной канал",
  });
  async function toggle(name: string) {
    await panel.getByRole("button", { name }).click();
    await page.getByRole("dialog").getByRole("button", { name }).click();
  }
  await toggle(enable);
  await expect(panel).toContainText("Связь с сервисом не подтверждена");
  expect(reads).toBe(0);
  stamp = proof;
  await page.clock.fastForward(5000);
  await expect(panel).toContainText("Сервер ограничил частоту запросов");
  await expect(
    panel.getByRole("button", { name: "Проверить состояние" }),
  ).toBeDisabled();
  await page.clock.fastForward(15000);
  expect(reads).toBe(1);
  await page.clock.fastForward(16000);
  await expect(main).toBeVisible();
  expect(reads).toBe(2);
  expect(writes).toBe(1);
  await main.click();
  await expect(panel.getByRole("button", { name: resume })).toBeVisible();
  await page.clock.fastForward(12000);
  await toggle(resume);
  await expect(panel.getByRole("button", { name: enable })).toBeVisible();
  expect(writes).toBe(2);
  // Пока сервис запускался, другой оператор открыл следующее окно.
  stamp = "3".repeat(64);
  await toggle(enable);
  await expect(panel).toContainText("Связь с сервисом не подтверждена");
  const previous = reads;
  version += 2;
  await panel.getByRole("button", { name: "Проверить состояние" }).click();
  await expect(panel.locator("code")).toHaveText("6");
  stamp = proof;
  await page.clock.fastForward(5000);
  await expect(
    panel.getByRole("button", { name: "Перейти на сервис обслуживания" }),
  ).toBeVisible();
  expect(reads).toBe(previous);
  expect(writes).toBe(3);
});

test("готовность служб требует подтверждения неизменного плана и сверяет потерянный ответ", async ({
  page,
}) => {
  await installViews(page, false);
  await page.route("**/api/v1/bootstrap", (route) =>
    route.fulfill({
      json: { ...bootstrap, nextActions: ["EDIT"] },
      headers: { ETag: '"1"' },
    }),
  );
  const now = new Date().toISOString();
  let granted = false;
  let duplicate = false;
  let version = 1;
  let writes = 0;
  let phase = "READY";
  const digest = "a".repeat(64);
  const admin = "**/api/v1/administration";
  await page.route(admin, (route) =>
    route.fulfill({
      json: {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        observedAt: now,
        assistant: bootstrap.assistant,
        optionalAdapters: [],
        incidents: [],
        maintenance: {
          enabled: false,
          activeRuns: 0,
          queuedRuns: 0,
          version: 9,
          changedAt: now,
          services: [
            "control-api-gateway",
            "control-plane",
            "secret-broker",
            "egress-gateway",
            duplicate ? "secret-broker" : "staff-control-center",
          ].map((service, index) => {
            const change = index === 0 && phase !== "SUCCEEDED";
            return {
              service,
              status: change ? "INTERVAL" : "READY",
              desired: 2,
              available: 2,
              minReadySeconds: change ? 0 : 10,
            };
          }),
          availability: granted
            ? {
                version,
                step: phase,
                updatedAt: now,
                offeredUntil: new Date(Date.now() + 90000).toISOString(),
                planSha256: digest,
                changes: [
                  {
                    service: "control-api-gateway",
                    beforeSeconds: 0,
                    afterSeconds: 10,
                    status: phase === "SUCCEEDED" ? "VERIFIED" : "PENDING",
                  },
                ],
              }
            : undefined,
        },
      },
    }),
  );
  await page.route(admin + "/availability", (route) => {
    expect(route.request().method()).toBe("POST");
    expect(route.request().postDataJSON()).toEqual({ planSha256: digest });
    expect(route.request().headers()["if-match"]).toBe('"2"');
    expect(route.request().headers()["idempotency-key"]).toBeTruthy();
    expect(route.request().headers()["x-csrf-token"]).toBeTruthy();
    writes++;
    version++;
    phase = "REQUESTED";
    return route.abort("connectionreset");
  });
  await page.goto("/administration");
  const panel = page.locator(".maintenance-panel");
  const services = panel.locator(".services");
  const action = "Применить план готовности";
  const apply = services.getByRole("button", { name: action });
  await services.locator("summary").click();
  await expect(services).toContainText("Требуется не менее 10 с");
  await expect(apply).toHaveCount(0);
  granted = true;
  const refresh = panel.getByRole("button", { name: "Проверить состояние" });
  duplicate = true;
  await refresh.click();
  await expect(services.locator(".preparation")).toBeVisible();
  await expect(apply).toHaveCount(0);
  duplicate = false;
  await refresh.click();
  await apply.focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("Шлюз API · 0 → 10 с");
  await expect(dialog).toContainText(digest);
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await apply.click();
  await expect(dialog).toBeVisible();
  version = 2;
  await dialog.getByRole("button", { name: action }).click();
  await expect(services).toContainText("Проверьте план ещё раз");
  expect(writes).toBe(0);
  await page.setViewportSize({ width: 390, height: 844 });
  await apply.click();
  await expect(dialog).toContainText(digest);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
  await dialog.getByRole("button", { name: action }).click();
  await expect(services).toContainText("Ожидаем исполнителя установки");
  await expect(apply).toHaveCount(0);
  await page.reload();
  await services.locator("summary").click();
  await expect(services).toContainText("Ожидаем исполнителя установки");
  version++;
  phase = "SUCCEEDED";
  await refresh.click();
  await expect(services).toContainText("Настройки готовности подтверждены");
  await expect(services).toContainText("5 из 5");
  granted = false;
  await refresh.click();
  await expect(services.locator(".preparation")).toHaveCount(0);
  expect(writes).toBe(1);
});
test("окно обслуживания отклоняет устаревшие сведения после разрыва и перезагрузки", async ({
  page,
}) => {
  await page.clock.install();
  await installViews(page, false);
  const proof = "b".repeat(64);
  const now = new Date().toISOString();
  let version = 4;
  let disconnected = false;
  let writes = 0;
  let reads = 0;
  await page.route("**/api/v1/bootstrap", (route) =>
    route.fulfill({
      json: { ...bootstrap, nextActions: ["EDIT"] },
      headers: { ETag: '"1"' },
    }),
  );
  await page.route("**/maintenance/v1/check", (route) =>
    route.fulfill({
      contentType: "text/plain",
      body: proof,
      headers: { "content-length": "64" },
    }),
  );
  await page.route("**/api/v1/administration/backups", (route) => {
    writes++;
    return route.abort();
  });
  await page.route("**/api/v1/administration", (route) => {
    reads++;
    if (disconnected)
      return route.fulfill({ status: 502, body: "Bad Gateway" });
    return route.fulfill({
      json: {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        observedAt: now,
        assistant: bootstrap.assistant,
        optionalAdapters: [],
        incidents: [],
        maintenance: {
          enabled: true,
          channelState: "PROBE_REQUIRED",
          channelFingerprint: proof,
          version: 19,
          changedAt: now,
          backup: {
            version,
            step: version < 4 ? "READY" : "CREATING",
            action: version < 4 ? undefined : "CREATE_AND_TEST",
            targetSha256: "e".repeat(64),
            offeredUntil: new Date(Date.now() + 120000).toISOString(),
            updatedAt: now,
          },
        },
      },
    });
  });
  await page.goto("/administration");
  const panel = page.locator(".maintenance-panel");
  await panel
    .getByRole("button", { name: "Перейти на сервис обслуживания" })
    .click();
  await expect(
    panel.getByRole("button", { name: "Вернуться на основной канал" }),
  ).toBeVisible();
  await expect(panel.locator(".backup summary")).toContainText("Создаём архив");
  disconnected = true;
  await page.reload();
  const unavailable = page.getByText(/До проверки сеанса команды недоступны/);
  await expect(unavailable).toContainText("нужен работающий шлюз API");
  const attempts = reads;
  version = 3;
  disconnected = false;
  await page.reload();
  await expect.poll(() => reads).toBeGreaterThan(attempts);
  await expect(unavailable).toBeVisible({ timeout: 3500 });
  await expect(unavailable).not.toContainText("нужен работающий шлюз API");
  await expect(
    page.getByRole("button", { name: "Создать и проверить восстановление" }),
  ).toHaveCount(0);
  version = 4;
  await page.clock.fastForward(11000);
  await expect(page.locator(".auth-gate .recovery")).toContainText(
    "Создаём архив",
  );
  expect(writes).toBe(0);
});

test("обычная вкладка после остановки шлюза сама проверяет сеанс без команд обслуживания", async ({
  page,
}) => {
  await page.clock.install();
  await installViews(page, false);
  let available = false;
  const unexpected: string[] = [];
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (
      path.startsWith("/maintenance/") ||
      (!available && path.startsWith("/api/") && request.method() !== "GET")
    )
      unexpected.push(path);
  });
  await page.route("**/api/v1/bootstrap", (route) =>
    available
      ? route.fulfill({ json: bootstrap, headers: { ETag: '"1"' } })
      : route.fulfill({ status: 502, body: "Bad Gateway" }),
  );
  await page.goto("/projects");
  await expect(page.locator(".auth-gate")).toContainText("15 секунд", {
    timeout: 10000,
  });
  const failed = page.waitForResponse("**/api/v1/bootstrap");
  await page.clock.fastForward(16000);
  expect((await failed).status()).toBe(502);
  await expect(page.locator(".auth-gate")).toBeVisible();
  available = true;
  const recovery = page.waitForResponse("**/api/v1/bootstrap");
  await page.clock.fastForward(16000);
  expect((await recovery).status()).toBe(200);
  await expect(page.locator(".project-list__actions").first()).toBeVisible();
  await expect(page.locator(".auth-gate")).toHaveCount(0);
  expect(unexpected).toEqual([]);
});

test("выход в соседней вкладке отменяет запоздалое восстановление после сбоя шлюза", async ({
  page,
  context,
}) => {
  await page.clock.install();
  await installViews(page, false);
  let failed = true;
  let closed = false;
  let reads = 0;
  let release!: () => void;
  const delayed = new Promise<void>((resolve) => {
    release = resolve;
  });
  const protectedReads: string[] = [];
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (
      [
        "/api/v1/session/ticket",
        "/api/v1/projects",
        "/api/v1/overview",
      ].includes(path)
    )
      protectedReads.push(path);
  });
  await page.route("**/api/v1/bootstrap", async (route) => {
    if (failed) return route.fulfill({ status: 502, body: "Bad Gateway" });
    reads++;
    if (closed) return route.fulfill({ status: 401, body: "Unauthorized" });
    await delayed;
    return route.fulfill({ json: bootstrap, headers: { ETag: '"1"' } });
  });
  await page.goto("/projects");
  const gate = page.locator(".auth-gate");
  await expect(gate).toContainText("15 секунд", { timeout: 10000 });
  const other = await context.newPage();
  await other.route("**/exit", (route) =>
    route.fulfill({
      contentType: "text/html",
      body: "<!doctype html><title>Exit</title>",
    }),
  );
  await other.goto("/exit");
  await page.bringToFront();
  failed = false;
  const session = page.waitForResponse("**/api/v1/session");
  await page.clock.fastForward(16000);
  expect((await session).status()).toBe(200);
  await expect.poll(() => reads).toBe(1);
  // Соседняя вкладка сообщает о завершении DELETE через общее хранилище.
  // Ответ на прежнее чтение доставляется строго после этого события.
  await page.evaluate(() => {
    window.addEventListener("storage", (event) => {
      if (event.key === "kodex.session.logout" && event.newValue)
        document.body.dataset.sawLogout = "yes";
    });
  });
  closed = true;
  await other.evaluate(() => {
    const key = "kodex.session.logout";
    localStorage.setItem(key, String(Date.now()));
    localStorage.removeItem(key);
  });
  await expect(page.locator("body")).toHaveAttribute("data-saw-logout", "yes");
  const previous = page.waitForResponse("**/api/v1/bootstrap");
  release();
  expect((await previous).status()).toBe(200);
  await expect
    .poll(async () => {
      await page.clock.fastForward(16000);
      return protectedReads.length
        ? "authenticated"
        : reads > 1
          ? "rechecked"
          : "waiting";
    })
    .toBe("rechecked");
  await expect(gate).toBeVisible();
  expect(protectedReads).toEqual([]);
});
