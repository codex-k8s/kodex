import { syntheticNetworkJournal } from "./synthetic-network-journal";
import { syntheticRuntimeConfig } from "./synthetic-runtime-route";
import {
  syntheticJourneyProfiles,
  includesJourneySection,
  expectedJourneyDiagnostics,
} from "./synthetic-journey-profile";
import { observeSyntheticAssetCancellation } from "./synthetic-asset-cancellation";
import { expect, type Request } from "@playwright/test";
import {
  browserHTTPConsoleStatus,
  expectedSyntheticHTTPFailure,
  isFirefoxAvailabilityBodyAbortAdvisory,
  isFirefoxBounceTrackerAdvisory,
  isFirefoxScrollAdvisory,
  isWebKitFontAdvisory,
  isCompletedChromiumTicketTerminal,
  isConfirmedSyntheticCancellation,
  matchesConfirmedFirefoxAvailabilityBodyAborts,
  validFirefoxBounceTrackerAdvisoryCount,
} from "./synthetic-diagnostics";
import { prepareSyntheticMicrophone } from "./synthetic-microphone";
import { SyntheticFetchCorrelator } from "./synthetic-fetch-correlator";
import {
  installSyntheticAbortObserver,
  syntheticFetchIDHeader,
} from "./synthetic-abort-observer";
import { test } from "./fixtures/browser-diagnostics";
import { installEnvironmentFixture } from "./fixtures/environment";
import { installProviderFixture } from "./fixtures/providers";
import { checkSecretEditor } from "./fixtures/secrets";
import { checkInteractionIdentities } from "./fixtures/interaction-identities";
import { checkContextResources } from "./fixtures/context-resources";
import { checkIntegrationPackage } from "./fixtures/integration-package";
import { checkIntegrationOperationApprovals } from "./fixtures/integration-operation-approvals";
import { checkEmailEffects } from "./fixtures/email-effects";
import { checkGrantCandidates } from "./fixtures/grant-candidates";
import { syntheticCatalogRun } from "./fixtures/catalog-run";
import {
  checkRunsCatalog,
  type SyntheticSnapshotInstaller,
  type SyntheticSnapshotReader,
} from "./fixtures/runs-catalog";
import { checkOrganizationCatalog } from "./fixtures/organization-catalog";
import { checkFileSelection } from "./fixtures/file-selection";
import { checkAssistantHistory } from "./fixtures/assistant-history";
import { expectAssistantConversationActions } from "./assistant-readiness";
import { checkHomeResults } from "./fixtures/home-results";
import { checkResumableSessions } from "./fixtures/resumable-sessions";
import {
  installSyntheticCsrf,
  syntheticBrowserSession,
} from "./fixtures/browser-session";
import type { PlatformSnapshotEnvelope } from "../src/shared/api/generated/asyncapi/PlatformSnapshotEnvelope";
import {
  checkRoleImageCatalog,
  checkRoleImageHistory,
} from "./fixtures/role-images";
import { checkWorkflowEditor } from "./fixtures/workflow";
import { checkEffectiveCapabilities } from "./fixtures/effective-capabilities";
import type {
  ManagedConfiguration,
  ManagedConfigurationRevision,
  ManagedConfigurationSummary,
  VfsNode,
  BootstrapState,
  Overview,
  Project,
  SystemAssistant,
  IntegrationDefinition,
  IntegrationConnection,
  EffectiveAccessPage,
  EffectiveAccessQuery,
  RuntimeEnvironmentSet,
  RevisionImpactPlan,
  RevisionImpactPage,
  Agent,
  Run,
  Workflow,
} from "../src/shared/api/generated/openapi/types.gen";

const assistant: SystemAssistant = {
  ref: "assistant_synthetic",
  version: 1,
  name: "Kodex",
  system: true,
  removable: false,
  corePromptRevision: "1",
  ownerInstructions: "",
  runtimeState: "READY",
  readinessSummary: "",
  nextActions: [],
};
const systemAssistantAgent: Agent = {
  ref: assistant.ref,
  version: assistant.version,
  projectRef: "project_system",
  name: assistant.name,
  purpose: "Помощь с работой в платформе",
  roleDescription: "Системный помощник",
  state: "READY",
  enabled: true,
  system: true,
  runtimeRef: "runtime_synthetic",
  runtimeName: "Системный runtime",
  runtimeReady: true,
  capabilities: [],
  integrations: [],
  knowledgeArtifactRefs: [],
  updatedAt: "2026-09-04T11:00:00Z",
  nextActions: [],
};
const bootstrap: BootstrapState = {
  organizationRef: "org_synthetic",
  speechTranscription: { available: false, reason: "STT_NOT_CONFIGURED" },
  initialized: true,
  onboardingComplete: true,
  webOnlyReady: true,
  assistant,
  currentUser: { ref: "user_synthetic", displayName: "Тестовый владелец" },
  platformRole: "OWNER",
  nextActions: [],
};
const projects: Project[] = Array.from({ length: 8 }, (_, index) => ({
  ref: `project_synthetic_${String(index)}`,
  version: 1,
  name:
    index === 0
      ? "Проект с длинным названием для проверки адаптивной вёрстки"
      : `Проект ${String(index + 1)}`,
  purpose: "Документы и согласование",
  language: "ru",
  lifecycle: "ACTIVE",
  agentCount: 3,
  integrationState: "NONE",
  workflowCount: 2,
  activeRunCount: 0,
  pendingGateCount: 0,
  updatedAt: index === 0 ? "2026-09-04T11:00:00Z" : "2026-09-04T10:00:00Z",
  nextActions: [
    ...(index === 0 ? (["EDIT", "CREATE_SECRET"] as const) : []),
    "CREATE_RUN",
    "CREATE_AGENT",
    "CREATE_WORKFLOW",
    "UPLOAD_ARTIFACT",
  ],
}));
const overview: Overview = {
  projectCount: projects.length,
  agentCount: 24,
  activeRunCount: 0,
  pendingGateCount: 0,
  activeRuns: [],
  pendingGates: [],
  recentArtifacts: [],
};
const integration: IntegrationDefinition = {
  version: 1,
  nextActions: [],
  connectionCount: 0,
  healthyConnectionCount: 0,
  key: "github",
  name: "GitHub",
  description: "Репозитории и задачи",
  category: "source-control",
  builtIn: true,
  available: true,
  schemaVersion: "integrations.kodex.io/v1",
  definitionVersion: "1.1.0",
  origin: "SHIPPED",
  digest: "a".repeat(64),
  adapter: "GITHUB",
  adapterOwner: "integration-gateway",
  executionRoute: "MANAGED_MCP",
  adapterReadiness: "READY",
  configurationFields: [
    {
      key: "owner",
      label: "Организация",
      help: "",
      valueType: "TEXT",
      required: true,
      maximumLength: 100,
    },
    {
      key: "repository",
      label: "Репозиторий",
      help: "",
      valueType: "TEXT",
      required: true,
      maximumLength: 100,
    },
  ],
  capabilities: [
    {
      key: "github.repository.read",
      name: "Чтение репозитория",
      description: "Чтение разрешённого репозитория",
      risk: "READ",
      approvalRequired: false,
      operation: "github.repository.read",
      approvalPolicy: "NONE",
      allowedApprovalPolicies: ["NONE"],
      resourceKind: "GITHUB_REPOSITORY",
      inputFields: [],
    },
  ],
};

const journals = new WeakMap<
  import("@playwright/test").Page,
  ReturnType<typeof syntheticNetworkJournal>
>();
// Каждый вариант имеет собственные context, fixtures и каталог доказательств.
test.describe.configure({ mode: "parallel" });
test.afterEach(async ({ page }) => {
  await journals.get(page)?.finish();
});

const integrationNavigationProfiles = [
  { width: 1440, height: 900 },
  { width: 390, height: 844 },
].map(({ width, height }) => ({
  width,
  height,
  part: "PROVIDERS_INTEGRATIONS" as const,
  title: `synthetic: навигация интеграций ${String(width)}px`,
  integrationCheck: "navigation" as const,
}));

for (const { width, height, part, title, integrationCheck } of [
  ...syntheticJourneyProfiles().map((profile) => ({
    ...profile,
    integrationCheck: undefined,
  })),
  ...integrationNavigationProfiles,
  ...integrationNavigationProfiles.map((profile) => ({
    ...profile,
    title: `synthetic: разрешения Mattermost ${String(profile.width)}px`,
    integrationCheck: "grants" as const,
  })),
]) {
  test(title, async ({ context, page, browserName }, testInfo) => {
    const includes = (section: Exclude<typeof part, "ALL">) =>
      includesJourneySection(part, section);
    // Полный обход последовательно проверяет более двадцати экранов.
    // Ожидания отдельных шагов задаются отдельно.
    test.setTimeout(part === "ALL" ? 300_000 : 120_000);
    if (width === 1440 || width === 390)
      await prepareSyntheticMicrophone(
        page,
        context,
        browserName,
        "https://kodex.test",
        testInfo.project.metadata.voiceRecorder === "fixture"
          ? "fixture"
          : "native",
      );
    const failures: string[] = [];
    let snapshotConflictDiagnostics = 0;
    let publicationTimeoutDiagnostics = 0;
    let inspectorFailureDiagnostics = 0;
    let firefoxBounceTrackerAdvisories = 0;
    let firefoxAvailabilityBodyAbortAdvisories = 0;
    let expectedInspectorFailure: 404 | 503 | undefined;
    let sessionVersion = 1;
    let sessionRenewals = 0;
    let sessionResumes = 0;
    let releaseInitialHomeCatalogs!: () => void;
    const initialHomeCatalogs = new Promise<void>((resolve) => {
      releaseInitialHomeCatalogs = resolve;
    });
    if (!includes("CORE_ENV")) releaseInitialHomeCatalogs();
    if (width === 1440 && includes("CORE_ENV")) await page.clock.install();
    await page.setViewportSize({ width, height });
    page.on("pageerror", (error) => failures.push(error.message));
    page.on("response", (response) => {
      const kind = expectedSyntheticHTTPFailure(
        response.url(),
        response.status(),
        expectedInspectorFailure,
      );
      if (kind === "snapshot") snapshotConflictDiagnostics++;
      if (kind === "publication") publicationTimeoutDiagnostics++;
      if (kind === "inspector") inspectorFailureDiagnostics++;
    });
    page.on("console", (message) => {
      if (
        message.text() === "Service Worker registration blocked by Playwright"
      )
        return;
      if (isFirefoxScrollAdvisory(browserName, message.text())) {
        testInfo.annotations.push({
          type: "browser-advisory",
          description: "FIREFOX_SCROLL_LINKED_POSITIONING",
        });
        return;
      }
      const location = message.location();
      if (
        isFirefoxAvailabilityBodyAbortAdvisory(
          browserName,
          message.type(),
          location.url,
          location.lineNumber,
          location.columnNumber,
          message.text(),
        )
      ) {
        firefoxAvailabilityBodyAbortAdvisories++;
        return;
      }
      if (
        isFirefoxBounceTrackerAdvisory(
          browserName,
          message.type(),
          location.url,
          location.lineNumber,
          location.columnNumber,
          message.text(),
        )
      ) {
        firefoxBounceTrackerAdvisories++;
        return;
      }
      if (isWebKitFontAdvisory(browserName, message.text())) {
        testInfo.annotations.push({
          type: "browser-advisory",
          description: "WEBKIT_UNUSED_FONT_PRELOAD; performance NOT RUN",
        });
        return;
      }
      const status = browserHTTPConsoleStatus(message.text());
      if (
        message.type() === "error" &&
        status &&
        expectedSyntheticHTTPFailure(
          message.location().url,
          status,
          expectedInspectorFailure,
        )
      )
        return;
      if (message.type() === "error" || message.type() === "warning")
        failures.push(message.text());
    });
    const networkJournal = syntheticNetworkJournal(page, testInfo);
    const assets = await observeSyntheticAssetCancellation(page, browserName);
    journals.set(page, networkJournal);
    const pendingRequests = new Map<Request, string>();
    const cancelledRequests = new WeakSet<Request>();
    const failedRequests: Array<{
      request: Request;
      changedRoute: boolean;
      code: string;
    }> = [];
    const bootstrapRequests: Request[] = [];
    const inspectorRequests: Request[] = [];
    const fetches = new SyntheticFetchCorrelator<Request>();
    await installSyntheticAbortObserver(page, (event) => {
      fetches.observe(event);
      networkJournal.record(`fetch-${event.phase}`, {
        identity: event.id,
        path: new URL(event.url).pathname,
        signalGeneration: event.signalGeneration ?? 0,
        signalAborted: event.signalAborted ?? false,
        reasonClass: event.reasonClass ?? "UNKNOWN",
      });
    });
    const cancelInspectorRequests = () => {
      for (const request of pendingRequests.keys())
        if (
          /^https:\/\/kodex\.test\/api\/v1\/runtime-environments\/environment_synthetic\/(agents|readiness)$/.test(
            request.url(),
          )
        )
          cancelledRequests.add(request);
    };
    const navigate = page.goto.bind(page);
    page.goto = (...args: Parameters<typeof navigate>) => {
      // Явный переход сценария отменяет только уже существующее поколение запросов.
      for (const request of pendingRequests.keys())
        cancelledRequests.add(request);
      networkJournal.record("navigation-intent", { kind: "goto" });
      fetches.navigationStarted();
      return navigate(...args);
    };
    const reload = page.reload.bind(page);
    page.reload = (...args: Parameters<typeof reload>) => {
      // Reload оставляет URL прежним; unload всё равно отменяет текущее поколение.
      for (const request of pendingRequests.keys())
        cancelledRequests.add(request);
      networkJournal.record("navigation-intent", { kind: "reload" });
      fetches.navigationStarted();
      return reload(...args);
    };
    page.on("request", (request) => {
      pendingRequests.set(request, page.url());
      if (request.resourceType() === "fetch") {
        fetches.request(
          request,
          request.url(),
          request.headers()[syntheticFetchIDHeader],
        );
        if (
          request.method() === "GET" &&
          new URL(request.url()).pathname === "/api/v1/bootstrap"
        )
          bootstrapRequests.push(request);
        if (
          request.method() === "GET" &&
          /^https:\/\/kodex\.test\/api\/v1\/runtime-environments\/environment_synthetic\/(agents|readiness)$/.test(
            request.url(),
          )
        )
          inspectorRequests.push(request);
      }
    });
    page.on("requestfinished", (request) => {
      pendingRequests.delete(request);
      fetches.terminal(request);
    });
    page.on("response", (response) => {
      if (
        response.status() === 404 &&
        /^https:\/\/kodex\.test\/api\/v1\/runtime-environments\/environment_synthetic\/(agents|readiness)$/.test(
          response.url(),
        )
      )
        cancelInspectorRequests();
    });
    page.on("requestfailed", (request) => {
      failedRequests.push({
        request,
        changedRoute:
          pendingRequests.has(request) &&
          pendingRequests.get(request) !== page.url(),
        code: request.failure()?.errorText ?? "UNKNOWN",
      });
      // Binding AbortSignal может прийти после network event. Проверка — в конце,
      // при этом неизвестный исход не становится успешным по истечению времени.
      pendingRequests.delete(request);
      fetches.terminal(request);
    });
    await installSyntheticCsrf(context, "s");
    await context.route("**/*", async (route) => {
      const url = new URL(route.request().url());
      if (
        url.pathname === "/api/v1/runs" &&
        (url.searchParams.has("states") ||
          url.searchParams.get("resumableSessionsOnly") === "true")
      )
        await initialHomeCatalogs;
      if (url.origin !== "https://kodex.test") {
        failures.push(`Unexpected origin: ${url.origin}`);
        await route.abort();
        return;
      }
      if (url.pathname === "/config/runtime-config.json") {
        await route.fulfill({
          json: syntheticRuntimeConfig(),
        });
        return;
      }
      if (
        url.pathname === "/api/v1/session" &&
        ["PUT", "GET"].includes(route.request().method())
      ) {
        if (route.request().method() === "PUT") {
          expect(route.request().headers()["x-csrf-token"]).toBeTruthy();
          expect(route.request().headers()["authorization"]).toBeUndefined();
          sessionVersion++;
          sessionRenewals++;
        }
        await route.fulfill({
          json: syntheticBrowserSession({
            version: sessionVersion,
            ...(width === 390 && sessionRenewals === 0
              ? { renewAfter: new Date(Date.now() + 1500).toISOString() }
              : {}),
          }),
        });
        return;
      }
      if (
        url.pathname ===
          "/api/v1/administration/access/effective-access/query" &&
        route.request().method() === "POST"
      ) {
        expect(route.request().headers()["x-csrf-token"]).toBeTruthy();
        const query = route.request().postDataJSON() as EffectiveAccessQuery;
        const { target } = query;
        const scope =
          target.kind === "ORGANIZATION" &&
          target.resourceKind === "ORGANIZATION" &&
          target.resourceRef === bootstrap.organizationRef &&
          !target.projectRef;
        await route.fulfill({
          json: {
            subject: {
              ...bootstrap.currentUser,
              kind: "USER",
              active: true,
              oidcGroupRefs: [],
            },
            items: query.permissionKeys.map((permissionKey) => ({
              permissionKey,
              decision:
                scope && permissionKey === "organization.manage"
                  ? "ALLOWED"
                  : "DENIED",
              target,
              explanation: [],
            })),
            evaluatedAt: "2026-09-04T11:00:00Z",
          } satisfies EffectiveAccessPage,
        });
        return;
      }
      const responses: Record<string, unknown> = {
        ...Object.fromEntries(
          projects.map((project) => [
            `/api/v1/projects/${project.ref}`,
            project,
          ]),
        ),
        ...Object.fromEntries(
          projects.map((project) => [
            `/api/v1/projects/${project.ref}/telegram-subscription`,
            url.searchParams.get("audience") === "PERSONAL"
              ? { canManage: true, audience: "PERSONAL" }
              : { canManage: project.nextActions.includes("EDIT") },
          ]),
        ),
        ...Object.fromEntries(
          projects.map((project) => [
            `/api/v1/projects/${project.ref}/mattermost-subscription`,
            { audience: url.searchParams.get("audience"), canManage: false },
          ]),
        ),
        "/api/v1/branding": { version: 1 },
        "/api/v1/me/integration-approval-consents": { items: [] },
        "/api/v1/me/integration-connections": { items: [] },
        "/api/v1/personal-email-mailboxes": { items: [] },
        "/api/v1/bootstrap": bootstrap,
        "/api/v1/overview": overview,
        "/api/v1/projects": {
          items: projects,
          nextActions: ["CREATE_PROJECT"],
        },
        "/api/v1/runs": { items: [], total: 0, nextActions: [] },
        "/api/v1/artifacts": { items: [], total: 0 },
        "/api/v1/owner-gates": { items: [], total: 0, nextPageToken: "" },
        "/api/v1/system-assistant": assistant,
        [`/api/v1/agents/${systemAssistantAgent.ref}`]: systemAssistantAgent,
        "/api/v1/assistant-conversations": { items: [] },
      };
      if (
        url.pathname === "/api/v1/session/ticket" &&
        route.request().method() === "POST"
      ) {
        const identity =
          route.request().headers()[syntheticFetchIDHeader] ?? "";
        networkJournal.record("ticket-fulfill-begin", { identity });
        try {
          await route.fulfill({
            json: {
              ticket: "t".repeat(43),
              expiresAt: new Date(Date.now() + 30_000).toISOString(),
            },
            headers: {
              "Cache-Control": "no-store",
              [syntheticFetchIDHeader]: identity,
            },
          });
          networkJournal.record("ticket-fulfill-resolved", { identity });
        } catch (error) {
          networkJournal.record("ticket-fulfill-rejected", {
            identity,
            reasonClass: error instanceof Error ? error.name : "UNKNOWN",
          });
          throw error;
        }
        return;
      }
      if (url.pathname in responses && route.request().method() === "GET") {
        const identity =
          route.request().headers()[syntheticFetchIDHeader] ?? "";
        await route.fulfill({
          json: responses[url.pathname],
          headers: {
            ETag: '"1"',
            [syntheticFetchIDHeader]: identity,
          },
        });
        return;
      }
      if (url.pathname.startsWith("/api/")) {
        failures.push(
          `Unhandled API: ${route.request().method()} ${url.pathname}`,
        );
        await route.fulfill({
          status: 501,
          json: { code: "UNHANDLED_SYNTHETIC_API" },
        });
        return;
      }
      const response = await route.fetch({
        url: `http://127.0.0.1:43122${url.pathname}${url.search}`,
        maxRetries: route.request().method() === "GET" ? 2 : 0,
        timeout: 15000,
      });
      if (!response.ok())
        failures.push(`Asset: ${url.pathname} ${String(response.status())}`);
      await route.fulfill({ response });
    });
    let invalidateAgents:
      | ((agents: Agent[], projectRef?: string, workflows?: Workflow[]) => void)
      | undefined;
    let invalidateRuns: ((runs: Run[], projectRef: string) => void) | undefined;
    let invalidateConnections:
      | ((connections: IntegrationConnection[]) => void)
      | undefined;
    let sendSpeechHeartbeat:
      | ((speech: BootstrapState["speechTranscription"], now: number) => void)
      | undefined;
    let managedCatalog: ManagedConfigurationSummary[] = [];
    let integrationCatalogReady = false;
    const integrationDefinitions = {
      items: [integration],
      coreReady: true,
      nextActions: ["CREATE_CONNECTION" as const],
    };
    const integrationConnections = {
      items: [],
      nextActions: [],
      nextPageToken: "",
    };
    const installIntegrationBase = async () => {
      await page.route("**/api/v1/integration-definitions**", (route) => {
        const query = new URL(route.request().url()).searchParams.get("query");
        return route.fulfill({
          json:
            query === "pull requests"
              ? { ...integrationDefinitions, items: [] }
              : integrationDefinitions,
        });
      });
      await page.route("**/api/v1/integration-connections**", (route) =>
        route.fulfill({ json: integrationConnections }),
      );
      integrationCatalogReady = true;
    };
    if (part === "PROVIDERS_INTEGRATIONS") await installIntegrationBase();
    const catalogReaders = new Map<
      PlatformSnapshotEnvelope["kind"],
      SyntheticSnapshotReader[]
    >();
    const installSnapshot: SyntheticSnapshotInstaller = (kind, read) => {
      // Части integration snapshot принадлежат разным HTTP fixtures.
      catalogReaders.set(
        kind,
        kind === "INTEGRATION_CONNECTION"
          ? [...(catalogReaders.get(kind) ?? []), read]
          : [read],
      );
    };
    const providers = await installProviderFixture(page, installSnapshot);
    await context.routeWebSocket("**/*", (socket) => {
      socket.onMessage((message) => {
        const input = JSON.parse(String(message)) as {
          type: string;
          requestRef: string;
          projectRef?: string;
        };
        if (input.type === "SESSION_RESUME") {
          sessionResumes++;
          let invalidationCursor = 0;
          sendSpeechHeartbeat = (speechTranscription, now) => {
            socket.send(
              JSON.stringify({
                type: "STREAM_HEARTBEAT",
                streamKind: "PLATFORM",
                streamRef: "PLATFORM",
                cursor: invalidationCursor,
                serverTime: new Date(now).toISOString(),
                speechTranscription,
              }),
            );
          };
          const sendSnapshot = (envelope: PlatformSnapshotEnvelope) =>
            socket.send(JSON.stringify(envelope));
          const integrationSnapshot =
            (): PlatformSnapshotEnvelope["snapshot"] => {
              const snapshot: PlatformSnapshotEnvelope["snapshot"] = {
                definitions: {
                  definitions: integrationDefinitions.items,
                  coreReady: integrationDefinitions.coreReady,
                  nextActions: integrationDefinitions.nextActions,
                  page: {},
                },
                connections: {
                  connections: integrationConnections.items,
                  nextActions: integrationConnections.nextActions,
                  page: {
                    nextPageToken: integrationConnections.nextPageToken,
                  },
                },
              };
              for (const read of catalogReaders.get("INTEGRATION_CONNECTION") ??
                []) {
                const value = read(input.projectRef);
                if (value !== undefined) Object.assign(snapshot, value);
              }
              return snapshot;
            };
          invalidateAgents = (agents, projectRef, workflows) => {
            sendSnapshot({
              type: "PLATFORM_SNAPSHOT",
              requestRef: input.requestRef,
              streamKind: "PLATFORM",
              streamRef: "PLATFORM",
              cursor: ++invalidationCursor,
              eventName: "AGENT_CHANGED",
              kind: "AGENT",
              projectRef,
              mode: "DELTA",
              snapshot: {
                catalog: {
                  agents,
                  page: {},
                },
              },
            });
            if (workflows)
              sendSnapshot({
                type: "PLATFORM_SNAPSHOT",
                requestRef: input.requestRef,
                streamKind: "PLATFORM",
                streamRef: "PLATFORM",
                cursor: ++invalidationCursor,
                eventName: "WORKFLOW_CHANGED",
                kind: "WORKFLOW",
                projectRef,
                mode: "DELTA",
                snapshot: { catalog: { workflows, page: {} } },
              });
          };
          invalidateRuns = (runs, projectRef) =>
            sendSnapshot({
              type: "PLATFORM_SNAPSHOT",
              requestRef: input.requestRef,
              streamKind: "PLATFORM",
              streamRef: "PLATFORM",
              cursor: ++invalidationCursor,
              eventName: "RUN_CHANGED",
              kind: "RUN",
              projectRef,
              mode: "DELTA",
              snapshot: { catalog: { runs, gates: [], gatesPage: {} } },
            });
          invalidateConnections = (connections) =>
            sendSnapshot({
              type: "PLATFORM_SNAPSHOT",
              requestRef: input.requestRef,
              streamKind: "PLATFORM",
              streamRef: "PLATFORM",
              cursor: ++invalidationCursor,
              eventName: "INTEGRATION_CONNECTION_CHANGED",
              kind: "INTEGRATION_CONNECTION",
              projectRef: input.projectRef,
              mode: "DELTA",
              snapshot: {
                ...integrationSnapshot(),
                connections: { connections, nextActions: [], page: {} },
              },
            });
          const snapshots: Array<
            [
              PlatformSnapshotEnvelope["kind"],
              PlatformSnapshotEnvelope["snapshot"],
            ]
          > = [
            [
              "PROJECT",
              {
                catalog: {
                  projects: projects.slice(0, 6),
                  nextActions: ["CREATE_PROJECT"],
                  page: { nextPageToken: "projects_next" },
                },
                overview: { overview },
              },
            ],
            [
              "SYSTEM_ASSISTANT",
              {
                assistant: { assistant },
                conversations: { conversations: [], page: {} },
              },
            ],
            ["RUN", { catalog: { runs: [], gates: [], gatesPage: {} } }],
            [
              "MANAGED_CONFIGURATION",
              {
                catalog: {
                  managedConfigurations: managedCatalog.filter(
                    (item) => item.projectRef === input.projectRef,
                  ),
                  managedConfigurationPages: [
                    {
                      kind: "PROMPT_TEMPLATE",
                      total: managedCatalog.filter(
                        (item) => item.projectRef === input.projectRef,
                      ).length,
                    },
                  ],
                },
              },
            ],
          ];
          if (integrationCatalogReady)
            snapshots.push(["INTEGRATION_CONNECTION", integrationSnapshot()]);
          for (const [kind, readers] of catalogReaders) {
            const values = readers
              .map((read) => read(input.projectRef))
              .filter((value) => value !== undefined);
            if (!values.length) continue;
            const existing = snapshots.find(([current]) => current === kind);
            const snapshot = Object.assign(
              {},
              kind === "INTEGRATION_CONNECTION"
                ? integrationSnapshot()
                : existing?.[1],
              ...values,
            ) as PlatformSnapshotEnvelope["snapshot"];
            if (existing) existing[1] = snapshot;
            else snapshots.push([kind, snapshot]);
          }
          for (const [kind, snapshot] of snapshots)
            sendSnapshot({
              type: "PLATFORM_SNAPSHOT",
              requestRef: input.requestRef,
              streamKind: "PLATFORM",
              streamRef: "PLATFORM",
              cursor: 0,
              mode: "BOOTSTRAP",
              kind,
              projectRef: input.projectRef,
              snapshot,
            });
          socket.send(
            JSON.stringify({
              type: "PLATFORM_READY",
              requestRef: input.requestRef,
              streamKind: "PLATFORM",
              streamRef: "PLATFORM",
              cursor: 0,
              availableKinds: snapshots.map(([kind]) => kind),
            }),
          );
          socket.send(
            JSON.stringify({
              type: "SESSION_READY",
              requestRef: input.requestRef,
              streams: [
                { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
              ],
            }),
          );
          socket.send(
            JSON.stringify({
              type: "STREAM_HEARTBEAT",
              streamKind: "PLATFORM",
              streamRef: "PLATFORM",
              cursor: 0,
              serverTime: new Date().toISOString(),
            }),
          );
        }
      });
    });
    const projectQueries: string[] = [];
    await page.route("**/api/v1/projects?**", async (route) => {
      const url = new URL(route.request().url());
      const query = url.searchParams.get("query") ?? "";
      projectQueries.push(query);
      const matches = projects.filter((project) =>
        project.name.includes(query),
      );
      const more = url.searchParams.get("pageToken") === "projects_next";
      await route.fulfill({
        json: {
          items: more ? matches.slice(6) : matches.slice(0, 6),
          nextPageToken:
            !more && matches.length > 6 ? "projects_next" : undefined,
          nextActions: ["CREATE_PROJECT"],
        },
      });
    });
    let contextEnvironment: RuntimeEnvironmentSet | undefined;
    if (part === "WORKFLOW_CONTEXT") {
      contextEnvironment = (
        await installEnvironmentFixture(
          page,
          projects[0]?.ref ?? "project_synthetic_0",
          installSnapshot,
        )
      ).environment;
    }
    await page.goto("/");
    await expect(page.locator("main h1")).toBeVisible();
    if (width === 1440 && part === "CORE_ENV") {
      const profile = page.getByRole("button", {
        name: "Тестовый владелец, роль: Владелец",
      });
      const panel = page.getByRole("dialog", { name: /Тестовый владелец/ });
      const russian = panel.getByRole("button", { name: "Русский" });
      await profile.focus();
      await page.keyboard.press("Enter");
      await expect(russian).toBeFocused();
      await expect(russian).toHaveAttribute("aria-pressed", "true");
      await page.keyboard.press("Tab");
      await expect(
        panel.getByRole("button", { name: "English" }),
      ).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(
        panel.getByRole("link", { name: "Мои аккаунты моделей" }),
      ).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(panel.getByRole("button", { name: "Выйти" })).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(panel).toBeHidden();
      const modes = page.getByRole("group", { name: "Режим навигации" });
      const platformMode = modes.getByRole("button", {
        name: "Платформа",
        exact: true,
      });
      const chatMode = modes.getByRole("button", { name: "Чаты", exact: true });
      await expect(platformMode).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(chatMode).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(
        page
          .getByRole("navigation", { name: "Основная навигация" })
          .getByRole("link", { name: "Главная", exact: true }),
      ).toBeFocused();
      await page.keyboard.press("Shift+Tab");
      await expect(chatMode).toBeFocused();
      await page.keyboard.press("Shift+Tab");
      await expect(platformMode).toBeFocused();
      await page.keyboard.press("Shift+Tab");
      await expect(profile).toBeFocused();
      await page.keyboard.press("Enter");
      await expect(russian).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(panel).toBeHidden();
      await expect(profile).toBeFocused();
    }
    await expect(page.locator("header .realtime-status")).toHaveAttribute(
      "data-presentation-state",
      "live",
    );
    if (width === 390) {
      await expect.poll(() => sessionRenewals).toBe(1);
      await expect.poll(() => sessionResumes).toBe(2);
      await expect(page.locator("header .realtime-status")).toHaveAttribute(
        "data-presentation-state",
        "live",
      );
    }
    if (integrationCheck === "grants") {
      const project = projects[0];
      if (!project) throw new Error("Missing synthetic project");
      for (const key of [
        "github.read",
        "mattermost.notifications",
        "mattermost.result_mirror",
      ] as const) {
        await checkGrantCandidates(
          page,
          project.ref,
          installSnapshot,
          undefined,
          key,
        );
      }
      expect(failures).toEqual([]);
      return;
    }
    if (integrationCheck === "navigation") {
      const project = projects[0];
      if (!project) throw new Error("Missing synthetic project");
      let subscriptionReads = 0;
      let telegramActive = false;
      let extraChannel = false;
      await page.route("**/api/v1/integration-connections**", (route) =>
        new URL(route.request().url()).searchParams.get("definitionKey") ===
        "telegram"
          ? route.fulfill({
              json: { items: [], nextPageToken: "", nextActions: [] },
            })
          : route.fallback(),
      );
      await page.route(
        `**/api/v1/projects/${project.ref}/telegram-subscription`,
        async (route) => {
          expect(route.request().method()).toBe("GET");
          subscriptionReads++;
          if (
            new URL(route.request().url()).searchParams.get("audience") ===
            "PERSONAL"
          ) {
            await route.fulfill({
              json: { canManage: true, audience: "PERSONAL" },
            });
            return;
          }
          await route.fulfill({
            json: {
              canManage: true,
              personalLaunchSelectionSupported: true,
              launchChannels: telegramActive
                ? [{ ref: "tgs_navigation", kind: "TELEGRAM" }]
                : [],
              ...(telegramActive &&
                extraChannel && {
                  personalLaunchChannel: {
                    ref: "tgs_personal_fixture",
                    kind: "TELEGRAM",
                    displayName: "Личный Telegram",
                  },
                }),
              ...(telegramActive && {
                subscription: {
                  ref: "tgs_navigation",
                  projectRef: project.ref,
                  connectionRef: "int_navigation",
                  version: 1,
                  enabled: true,
                  state: "ACTIVE",
                  eventTypes: ["FINISHED"],
                  scopeDigest: "a".repeat(64),
                  botId: 12345678,
                  chatDisplay: "…1234",
                  topicDisplay: "NONE",
                  expiresAt: "2030-01-02T00:00:00Z",
                  updatedAt: "2030-01-01T00:00:00Z",
                  maxEffects: 1,
                  usedEffects: 0,
                  canManage: true,
                },
              }),
            },
          });
        },
      );
      await page.route(
        `**/api/v1/projects/${project.ref}/interaction-deliveries**`,
        (route) => route.fulfill({ json: { items: [] } }),
      );
      await page.goto(`/projects/${project.ref}`);
      const telegram = page.getByRole("heading", {
        name: "Уведомления в Telegram",
        exact: true,
      });
      const channels = page.getByRole("link", {
        name: "Каналы связи",
        exact: true,
      });
      await expect(channels).toBeVisible();
      await expect(telegram).toHaveCount(0);
      expect(subscriptionReads).toBe(0);
      await channels.click();
      await expect(
        page.getByRole("tab", { name: "Каналы связи", selected: true }),
      ).toBeVisible();
      await expect(
        page
          .getByRole("tablist", { name: "Разделы интеграций" })
          .getByText("Ожидают решения", { exact: true }),
      ).toHaveCount(0);
      const channelsPanel = page.getByRole("region", {
        name: "Каналы связи",
        exact: true,
      });
      await expect(channelsPanel).toBeVisible();
      await expect(
        channelsPanel.getByText("Каналы связи ещё не настроены.", {
          exact: true,
        }),
      ).toBeVisible();
      await expect(telegram).toHaveCount(0);
      await channelsPanel
        .getByRole("button", { name: "Добавить канал", exact: true })
        .click();
      const channelDialog = page.getByRole("dialog", {
        name: "Добавить канал",
        exact: true,
      });
      await expect(
        channelDialog.getByRole("radio", {
          name: "Все запуски проекта",
          exact: true,
        }),
      ).toBeChecked();
      await expect(
        channelDialog.getByRole("radio", {
          name: "Только мои запуски",
          exact: true,
        }),
      ).toBeEnabled();
      await expect(
        channelDialog.getByRole("link", {
          name: "Настроить подключение Telegram",
          exact: true,
        }),
      ).toBeVisible();
      await expect(
        channelDialog.getByRole("button", {
          name: "Сохранить канал",
          exact: true,
        }),
      ).toBeDisabled();
      await page.keyboard.press("Escape");
      await expect(channelDialog).toHaveCount(0);
      expect(subscriptionReads).toBeGreaterThan(0);

      await page.goto(`/projects/${project.ref}/runs/new`);
      const notifications = page.getByRole("region", { name: "Уведомления" });
      await expect(notifications.getByRole("status")).toContainText(
        "Только Control Center",
      );
      const channelLink = notifications.getByRole("link", {
        name: "Настроить уведомления",
      });
      await expect(channelLink).toHaveAttribute(
        "href",
        `/integrations?section=communications&projectRef=${project.ref}`,
      );
      await expect(channelLink).toHaveAttribute("target", "_blank");
      const task = page.getByPlaceholder(
        "Опишите результат, ограничения и критерии готовности",
      );
      await task.fill("Черновик задачи");
      telegramActive = true;
      await page.evaluate(() => window.dispatchEvent(new Event("focus")));
      const onlyControlCenter = notifications.getByRole("radio", {
        name: "Только Control Center",
      });
      const withTelegram = notifications.getByRole("radio", {
        name: "Control Center + Telegram",
      });
      await expect(withTelegram).toBeChecked();
      await onlyControlCenter.check();
      await expect(task).toHaveValue("Черновик задачи");
      await page.reload();
      await expect(onlyControlCenter).toBeChecked();
      await task.fill("Черновик задачи");
      await withTelegram.check();
      await expect(task).toHaveValue("Черновик задачи");
      await expect(
        page
          .getByRole("definition")
          .filter({ hasText: "Control Center + Telegram" }),
      ).toBeVisible();
      await page.reload();
      await expect(withTelegram).toBeChecked();

      extraChannel = true;
      await page.evaluate(() => window.dispatchEvent(new Event("focus")));
      await notifications
        .getByText("Дополнительные каналы · выбрано 1")
        .click();
      await expect(
        notifications.getByRole("checkbox", {
          name: "Telegram проекта",
          exact: true,
        }),
      ).toBeChecked();
      await notifications
        .getByRole("checkbox", { name: "Личный Telegram" })
        .check();
      await expect(
        notifications.getByText("Дополнительные каналы · выбрано 2"),
      ).toBeVisible();

      await notifications
        .getByRole("checkbox", { name: "Личный Telegram", exact: true })
        .uncheck();
      await notifications
        .getByRole("checkbox", { name: "Telegram проекта", exact: true })
        .uncheck();
      await expect(
        notifications.getByText("Дополнительные каналы · выбрано 0"),
      ).toBeVisible();

      const launchOnlyProject = projects[1];
      if (!launchOnlyProject) throw new Error("Missing launch-only project");
      await page.route(
        `**/api/v1/projects/${launchOnlyProject.ref}/telegram-subscription**`,
        (route) =>
          route.fulfill({
            json:
              new URL(route.request().url()).searchParams.get("audience") ===
              "PERSONAL"
                ? { canManage: true, audience: "PERSONAL" }
                : {
                    canManage: false,
                    personalLaunchSelectionSupported: true,
                    launchChannels: [
                      { ref: "tgs_navigation", kind: "TELEGRAM" },
                    ],
                  },
          }),
      );
      await page.route(
        `**/api/v1/projects/${launchOnlyProject.ref}/telegram-destination/me`,
        (route) => route.fulfill({ json: {} }),
      );
      await page.route(
        `**/api/v1/projects/${launchOnlyProject.ref}/interaction-deliveries**`,
        (route) =>
          route.fulfill({
            json: {
              items: [],
              audience:
                new URL(route.request().url()).searchParams.get("audience") ===
                "PERSONAL"
                  ? "PERSONAL"
                  : "PROJECT",
            },
          }),
      );
      await page.goto(`/projects/${launchOnlyProject.ref}/runs/new`);
      await expect(withTelegram).toBeChecked();
      const personalSettingsPath = `/integrations?section=communications&projectRef=${launchOnlyProject.ref}`;
      await expect(channelLink).toHaveAttribute("href", personalSettingsPath);
      await page.goto(personalSettingsPath);
      await channelsPanel
        .getByRole("button", { name: "Добавить канал", exact: true })
        .click();
      await expect(
        channelDialog.getByRole("radio", {
          name: "Только мои запуски",
          exact: true,
        }),
      ).toBeChecked();
      await expect(
        channelDialog.getByRole("radio", {
          name: "Все запуски проекта",
          exact: true,
        }),
      ).toBeDisabled();
      await expect(
        channelDialog.getByRole("textbox", { name: "ID чата", exact: true }),
      ).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(channelDialog).toHaveCount(0);

      const kubernetesRun = syntheticCatalogRun(144, project.ref);
      const kubeNode = {
        ref: "nod_kubernetes_navigation",
        runRef: kubernetesRun.ref,
        type: "AGENT_EXECUTION",
        state: "QUEUED",
        displayName: "Синтетическая сессия",
        attempt: 1,
        artifactRefs: [],
        childRunRefs: [],
        createdAt: kubernetesRun.createdAt,
        nextActions: [],
      };
      await page.route(`**/api/v1/runs/${kubernetesRun.ref}/graph`, (route) =>
        route.fulfill({
          json: {
            run: kubernetesRun,
            graph: {
              runRef: kubernetesRun.ref,
              sequence: 0,
              revision: 1,
              nodes: [kubeNode],
              edges: [],
            },
          },
        }),
      );
      const kubernetesRequests: string[] = [];
      await page.route(
        `**/api/v1/runs/${kubernetesRun.ref}/nodes/**/kubernetes-*`,
        (route) => {
          const request = route.request();
          kubernetesRequests.push(new URL(request.url()).pathname);
          expect(request.method()).toBe("GET");
          return route.fulfill({ json: { items: [], nextPageToken: "" } });
        },
      );
      await page.goto(
        `/integrations?kubernetesRunRef=${kubernetesRun.ref}&kubernetesNodeRef=unbound_node`,
      );
      await expect(
        page.getByText("Сессия этого запуска недоступна."),
      ).toBeVisible();
      expect(kubernetesRequests).toEqual([]);
      await page.goto(
        `/integrations?kubernetesRunRef=${kubernetesRun.ref}&kubernetesNodeRef=${kubeNode.ref}`,
      );
      const operations = page.getByTestId("integration-kubernetes-operations");
      await expect(operations.getByTestId("kubernetes-tools")).toBeVisible();
      await expect(
        operations.getByTestId("kubernetes-stream-input"),
      ).toBeVisible();
      await expect.poll(() => kubernetesRequests.length).toBeGreaterThan(0);
      expect(
        kubernetesRequests.every((path) =>
          path.includes(`/nodes/${kubeNode.ref}/`),
        ),
      ).toBe(true);
      return;
    }
    if (!includes("CORE_ENV")) {
      await expect(
        page.locator(".home-project-section .home-project"),
      ).toHaveCount(4);
      await expect(
        page.locator(".home-attention-section .home-attention__skeleton"),
      ).toHaveCount(0);
    }
    if (includes("CORE_ENV")) {
      await expect(
        page.getByText(projects[0]?.name ?? "", { exact: true }).first(),
      ).toBeVisible();
      // Ждём именно карточки секции Проектов: глобальный текст первого проекта
      // может появиться раньше готовности самой интерактивной секции.
      await expect(
        page.locator(".home-project-section .home-project"),
      ).toHaveCount(4);
      await expect(
        page.locator(".home-project-section .home-project h3"),
      ).toHaveText(
        [projects[0], projects[1], projects[2], projects[3]].map(
          (project) => project?.name ?? "",
        ),
      );
      const allProjects = page
        .locator(".home-project-section")
        .getByRole("link", { name: "Все проекты", exact: true });
      await expect(allProjects).toHaveAttribute("href", "/projects");
      releaseInitialHomeCatalogs();
      await expect(allProjects).toBeVisible();
      await expect(
        page.locator(".home-attention-section .home-attention__skeleton"),
      ).toHaveCount(0);
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= window.innerWidth,
          ),
        )
        .toBe(true);
      await page.screenshot({
        path: testInfo.outputPath(`home-${String(width)}.png`),
        fullPage: true,
      });
      await page
        .getByRole("button", { name: "Новый запуск", exact: true })
        .click();
      const homeProjects = page.getByRole("dialog", {
        name: "Выберите Проект",
        exact: true,
      });
      await homeProjects
        .getByRole("button", { name: "Выберите Проект", exact: true })
        .click();
      const projectOptions = page.getByRole("option");
      await expect(projectOptions).toHaveCount(8);
      await expect(projectOptions.locator("strong")).toHaveText(
        projects.map((project) => project.name),
      );
      await page.getByRole("combobox").fill("Проект 2");
      await expect(projectOptions).toHaveCount(1);
      await expect(projectOptions).toContainText("Проект 2");
      await page.getByRole("combobox").fill("");
      await expect(projectOptions).toHaveCount(8);
      await expect(projectOptions.locator("strong")).toHaveText(
        projects.map((project) => project.name),
      );
      await page.getByRole("combobox").press("Escape");
      await homeProjects
        .getByRole("button", { name: "Закрыть", exact: true })
        .click();
      await page
        .getByRole("button", { name: "Открыть Kodex", exact: true })
        .click();
      await expect(
        page.getByRole("dialog", { name: "Kodex", exact: true }),
      ).toBeVisible();
      await expectAssistantConversationActions(
        page.getByRole("dialog", { name: "Kodex", exact: true }),
        false,
      );
      const assistantGeometry = await page
        .locator("#assistant-workspace")
        .evaluate((element) => {
          const rect = element.getBoundingClientRect();
          // На телефоне панель занимает всю доступную ширину без системной полосы прокрутки.
          const viewport =
            innerWidth <= 720
              ? document.documentElement.clientWidth
              : innerWidth;
          return {
            width: rect.width / viewport,
            height: rect.height / innerHeight,
            horizontalMarginDifference: Math.abs(
              rect.left - (viewport - rect.right),
            ),
            verticalMarginDifference: Math.abs(
              rect.top - (innerHeight - rect.bottom),
            ),
            headerHeight: element
              .querySelector(".assistant-drawer__header")
              ?.getBoundingClientRect().height,
          };
        });
      const expectedFraction = width <= 720 ? 1 : 0.92;
      expect(assistantGeometry.width).toBeCloseTo(expectedFraction, 2);
      expect(assistantGeometry.height).toBeCloseTo(expectedFraction, 2);
      expect(assistantGeometry.horizontalMarginDifference).toBeLessThan(2);
      expect(assistantGeometry.verticalMarginDifference).toBeLessThan(2);
      if (width <= 720) {
        expect(assistantGeometry.headerHeight).toBeGreaterThanOrEqual(72);
        expect(assistantGeometry.headerHeight).toBeLessThan(132);
        await expect(
          page
            .getByRole("dialog", { name: "Kodex", exact: true })
            .getByRole("button", { name: "Закрыть", exact: true }),
        ).toBeInViewport();
      } else {
        expect(assistantGeometry.headerHeight).toBe(72);
      }
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= window.innerWidth,
          ),
        )
        .toBe(true);
      await page.screenshot({
        path: testInfo.outputPath(`assistant-${String(width)}.png`),
        fullPage: true,
      });
      await page
        .getByRole("dialog", { name: "Kodex", exact: true })
        .getByRole("button", { name: "Закрыть", exact: true })
        .click();
      let configuration: ManagedConfiguration = {
        ref: "configuration_synthetic",
        version: 1,
        kind: "PROMPT_TEMPLATE",
        projectRef: projects[0]?.ref,
        name: "Шаблон",
        managedBy: "UI",
        archived: false,
        nextActions: [],
        source: "ui",
        sourceRevision: "1",
        updatedAt: "2026-09-04T11:00:00Z",
      };
      let revision: ManagedConfigurationRevision = {
        ref: "revision_synthetic",
        revision: 1,
        state: "DRAFT",
        contentFormat: "TEXT",
        content: "",
        digest: "a".repeat(64),
        validationDiagnostics: [],
        createdAt: configuration.updatedAt,
      };
      const commands: string[] = [];
      let promptPlan: RevisionImpactPlan | undefined;
      let firstPromptPublicationKey: string | undefined;
      const draftHistory: ManagedConfigurationRevision[] = [];
      await page.route("**/api/v1/**", async (route) => {
        const path = new URL(route.request().url()).pathname;
        const method = route.request().method();
        if (path === "/api/v1/revision-impact-plans/prompt_plan_synthetic") {
          if (!promptPlan) throw new Error("Prompt plan was not prepared");
          const report: RevisionImpactPage = {
            plan: promptPlan,
            total: 1,
            items: [
              {
                ref: "prompt_item_synthetic",
                scopeKind: "PROJECT",
                organizationRef: "org_synthetic",
                projectRef: projects[0]?.ref ?? "project_synthetic",
                consumerKind: "AGENT",
                consumerRef: "agent_prompt_consumer",
                consumerVersion: 2,
                bindingRef: "prompt_binding",
                bindingVersion: 3,
                sourceRevisionRef: "previous_prompt",
                outcome:
                  promptPlan.state === "APPLIED" ? "CONFLICT" : "PENDING",
              },
            ],
          };
          await route.fulfill({ json: report });
          return;
        }
        if (
          path.endsWith("/impact-plans") &&
          path.startsWith("/api/v1/prompt-template-configurations/")
        ) {
          expect(method).toBe("POST");
          expect(route.request().headers()["if-match"]).toBe(
            `"${String(configuration.version)}"`,
          );
          expect(revision.state).toBe("VALID");
          promptPlan = {
            ref: "prompt_plan_synthetic",
            version: 1,
            kind: "PROMPT_TEMPLATE",
            sourceRef: configuration.ref,
            sourceVersion: configuration.version,
            draftRef: revision.ref,
            draftVersion: revision.revision,
            targetDigest: revision.digest,
            digest: "plan-digest",
            total: 2,
            state: "PREPARED",
            createdAt: "2026-09-06T00:00:00Z",
            expiresAt: "2099-09-06T00:00:00Z",
          };
          commands.push("prepare");
          await route.fulfill({ json: promptPlan });
          return;
        }
        if (
          path === "/api/v1/prompt-template-configurations/drafts" &&
          method === "POST"
        ) {
          const body = route.request().postDataJSON() as {
            name: string;
            content: string;
            configurationRef?: string;
            projectRef?: string;
          };
          expect(body.configurationRef).toBeUndefined();
          expect(body.projectRef).toBe(projects[0]?.ref);
          expect(body.content).toBe("Проверить документы");
          configuration = { ...configuration, name: body.name };
          revision = { ...revision, content: body.content };
          commands.push("create");
          await route.fulfill({
            status: 201,
            json: { configuration, revision },
          });
          return;
        }
        if (
          path ===
          `/api/v1/managed-configurations/${configuration.ref}/revisions`
        ) {
          await route.fulfill({
            json: {
              configuration,
              items: [revision, ...draftHistory],
              total: 1 + draftHistory.length,
            },
          });
          return;
        }
        const base = `/api/v1/prompt-template-configurations/${configuration.ref}/revisions/${revision.ref}`;
        if (path === `${base}/saves`) {
          expect(route.request().headers()["if-match"]).toBe(
            `"${String(configuration.version)}"`,
          );
          const body = route.request().postDataJSON() as {
            content: string;
            contentFormat: string;
          };
          expect(body.contentFormat).toBe("TEXT");
          draftHistory.unshift({ ...revision, state: "DISCARDED" });
          revision = {
            ...revision,
            ref: `${revision.ref}_next`,
            parentRevisionRef: revision.ref,
            revision: revision.revision + 1,
            content: body.content,
            state: "DRAFT",
          };
          configuration = {
            ...configuration,
            version: configuration.version + 1,
          };
          commands.push("save");
          await route.fulfill({
            headers: { ETag: `"${String(configuration.version)}"` },
            json: { configuration, revision },
          });
          return;
        }
        if (path === `${base}/validation` || path === `${base}/publication`) {
          expect(route.request().headers()["if-match"]).toBe(
            `"${String(configuration.version)}"`,
          );
          expect(route.request().headers()["idempotency-key"]).toMatch(
            /^[0-9a-f-]{36}$/,
          );
          const publishing = path.endsWith("publication");
          if (publishing) {
            if (!promptPlan)
              throw new Error("Prompt publication requires prepared plan");
            expect(route.request().postDataJSON()).toEqual({
              planRef: promptPlan.ref,
              selectedItemRefs: ["prompt_item_synthetic"],
            });
            const key = route.request().headers()["idempotency-key"];
            if (!firstPromptPublicationKey) {
              firstPromptPublicationKey = key;
              commands.push("publish-unknown");
              await route.fulfill({
                status: 504,
                json: {
                  type: "about:blank",
                  title: "Gateway Timeout",
                  status: 504,
                },
              });
              return;
            }
            expect(key).toBe(firstPromptPublicationKey);
            promptPlan = {
              ...promptPlan,
              state: "APPLIED",
              version: 2,
              publishedRevisionRef: revision.ref,
            };
          }
          expect(revision.state).toBe(publishing ? "VALID" : "DRAFT");
          revision = { ...revision, state: publishing ? "PUBLISHED" : "VALID" };
          configuration = {
            ...configuration,
            version: configuration.version + 1,
            ...(publishing ? { currentRevision: revision } : {}),
          };
          commands.push(publishing ? "publish" : "validate");
          await route.fulfill({
            json: {
              configuration,
              revision,
              ...(publishing ? { plan: promptPlan } : {}),
            },
          });
          return;
        }
        await route.fallback();
      });
      await page.goto("/configurations/PROMPT_TEMPLATE/new");
      const savePromptDraft = page.getByRole("button", {
        name: "Сохранить черновик",
        exact: true,
      });
      await expect(savePromptDraft).toBeDisabled();
      await expect(savePromptDraft).toHaveAttribute(
        "aria-describedby",
        "managed-project-required",
      );
      await expect(
        page.getByText(
          "Выберите проект. Шаблон промпта и конфигурация образа роли создаются только в выбранном проекте.",
          { exact: true },
        ),
      ).toBeVisible();
      await page
        .locator("#main-content")
        .getByRole("button", { name: "Проект", exact: true })
        .click();
      await page
        .getByRole("option")
        .filter({ hasText: projects[0]?.name ?? "" })
        .click();
      await expect(page).toHaveURL(
        new RegExp(
          `/configurations/PROMPT_TEMPLATE/new\\?projectRef=${String(projects[0]?.ref)}$`,
        ),
      );
      await page.getByLabel("Название", { exact: true }).fill("Шаблон");
      await page
        .getByRole("textbox", { name: "Содержимое", exact: true })
        .fill("Проверить документы");
      await expect(savePromptDraft).toBeEnabled();
      await page
        .getByRole("button", { name: "Сохранить черновик", exact: true })
        .click();
      await expect(page).toHaveURL(
        new RegExp(
          `/configurations/PROMPT_TEMPLATE/configuration_synthetic\\?projectRef=${String(projects[0]?.ref)}$`,
        ),
      );
      await page
        .getByRole("textbox", { name: "Содержимое", exact: true })
        .fill("");
      await page
        .getByRole("button", { name: "Сохранить черновик", exact: true })
        .click();
      await expect.poll(() => revision.content).toBe("");
      await expect(
        page.getByRole("button", { name: "Сохранить черновик", exact: true }),
      ).toBeDisabled();
      await page
        .getByRole("textbox", { name: "Содержимое", exact: true })
        .fill("Проверить документы");
      await page
        .getByRole("button", { name: "Сохранить черновик", exact: true })
        .click();
      await expect.poll(() => revision.revision).toBe(3);
      await expect(
        page.getByRole("button", { name: "Опубликовать", exact: true }),
      ).toBeDisabled();
      await page
        .getByRole("button", { name: "Проверить", exact: true })
        .click();
      await expect(
        page.getByRole("button", { name: "Опубликовать", exact: true }),
      ).toBeEnabled();
      await page
        .getByRole("button", { name: "Опубликовать", exact: true })
        .click();
      const promptPlanDialog = page.getByRole("dialog", {
        name: "План публикации",
        exact: true,
      });
      await expect(
        promptPlanDialog.getByText("В исходном плане: 2", { exact: true }),
      ).toBeVisible();
      await promptPlanDialog
        .getByRole("checkbox", { name: "agent_prompt_consumer", exact: true })
        .check();
      await promptPlanDialog
        .getByRole("button", {
          name: "Опубликовать и обновить выбранных: 1",
          exact: true,
        })
        .click();
      await promptPlanDialog
        .getByRole("button", { name: "Повторить исходный запрос", exact: true })
        .click();
      await expect(
        promptPlanDialog.locator('[data-state="CONFLICT"]'),
      ).toBeVisible();
      await promptPlanDialog
        .getByRole("button", { name: "Закрыть", exact: true })
        .click();
      await expect(
        page.locator(".configuration-editor [data-state='PUBLISHED']"),
      ).toBeVisible();
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= window.innerWidth,
          ),
        )
        .toBe(true);
      await page.screenshot({
        path: testInfo.outputPath(`configuration-${String(width)}.png`),
        fullPage: true,
      });
      expect(commands).toEqual([
        "create",
        "save",
        "save",
        "validate",
        "prepare",
        "publish-unknown",
        "publish",
      ]);
      const summaries: ManagedConfigurationSummary[] = Array.from(
        { length: 8 },
        (_, index) => ({
          ref: `configuration_${String(index)}`,
          version: 1,
          kind: "PROMPT_TEMPLATE",
          projectRef: projects[0]?.ref,
          name: `Шаблон ${String(index + 1)}`,
          managedBy: index === 0 ? "GIT" : "UI",
          archived: false,
          nextActions: [],
          source: index === 0 ? "repository/templates/summary.txt" : "ui",
          sourceRevision: "revision-1",
          updatedAt: "2026-09-04T11:00:00Z",
          currentRevision: {
            ref: `revision_${String(index)}`,
            revision: 1,
            state: "PUBLISHED",
            digest: "b".repeat(64),
          },
        }),
      );
      managedCatalog = summaries;
      const rootNodes: VfsNode[] = projects.map((project) => ({
        ref: `node_${project.ref}`,
        path: `/projects/${project.ref}`,
        parentPath: "/projects",
        name: project.name,
        kind: "PROJECT",
        directory: true,
        projectRef: project.ref,
        entityRef: project.ref,
        runRef: "",
        sizeBytes: 0,
        digest: "",
        modifiedAt: project.updatedAt,
        version: 0,
        revisionRef: "",
        revision: 0,
        lifecycleState: "ACTIVE",
        scanState: "",
        resourceKind: "",
        selectable: false,
        selectionReason: "DIRECTORY",
        nextActions: [],
      }));
      const vfsRequests: string[] = [];
      await page.route("**/api/v1/**", async (route) => {
        const url = new URL(route.request().url());
        if (url.pathname === "/api/v1/managed-configurations") {
          expect(url.searchParams.get("kind")).toBe("PROMPT_TEMPLATE");
          expect(url.searchParams.get("projectRef")).toBe(projects[0]?.ref);
          const query = url.searchParams.get("query") ?? "";
          const items = summaries.filter((item) => item.name.includes(query));
          await route.fulfill({ json: { items, total: items.length } });
          return;
        }
        if (url.pathname === "/api/v1/vfs/nodes") {
          const path = url.searchParams.get("path");
          vfsRequests.push(path ?? "");
          const first = rootNodes[0];
          const items =
            path === "/projects"
              ? rootNodes
              : first && path === first.path
                ? [
                    {
                      ...first,
                      ref: "folder_runs",
                      path: `${first.path}/runs`,
                      parentPath: first.path,
                      kind: "DIRECTORY",
                      name: "Запуски",
                      entityRef: "",
                    },
                  ]
                : [];
          await route.fulfill({
            json: { items, total: items.length, nextPageToken: "" },
          });
          return;
        }
        if (url.pathname === "/api/v1/vfs/search") {
          expect(url.searchParams.get("query")).toBe("Проект 2");
          await route.fulfill({
            json: { items: [rootNodes[1]], total: 1, nextPageToken: "" },
          });
          return;
        }
        await route.fallback();
      });
      await page.goto(
        `/configurations/PROMPT_TEMPLATE?projectRef=${String(projects[0]?.ref)}`,
      );
      await expect(page.locator(".configuration-catalog__row")).toHaveCount(8);
      const catalog = page.locator(".configuration-catalog");
      await expect(
        catalog.locator(".configuration-catalog__identity strong"),
      ).toHaveText(summaries.map((item) => item.name));
      await catalog.getByRole("searchbox").fill("Шаблон 8");
      await expect(catalog.locator(".configuration-catalog__row")).toHaveCount(
        1,
      );
      await expect(
        catalog.locator(".configuration-catalog__row"),
      ).toContainText("Шаблон 8");
      await page.screenshot({
        path: testInfo.outputPath(`catalog-${String(width)}.png`),
        fullPage: true,
      });
      await page.goto("/files");
      await expect(page.locator(".vfs-row")).toHaveCount(8);
      await expect(page.locator(".vfs-inspector")).toHaveCount(0);
      await page.locator(".vfs-row").first().click();
      await expect(page.locator(".vfs-inspector")).toHaveCount(0);
      await expect(page.locator(".vfs-row")).toHaveCount(1);
      await expect(page.locator(".vfs-row")).toContainText("Запуски");
      expect(vfsRequests).toContain(rootNodes[0]?.path);
      await page.getByRole("button", { name: "Назад", exact: true }).click();
      await expect(page.locator(".vfs-row")).toHaveCount(8);
      await page
        .getByRole("searchbox", { name: "Найти файл", exact: true })
        .fill("Проект 2");
      await expect(page.locator(".vfs-row")).toHaveCount(1);
      await page.locator(".vfs-row").click();
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= window.innerWidth,
          ),
        )
        .toBe(true);
      await page.screenshot({
        path: testInfo.outputPath(`vfs-${String(width)}.png`),
        fullPage: true,
      });
      await page.goto("/projects");
      const projectRows = page.locator(".project-list__item");
      await expect(projectRows.first()).toBeVisible();
      // У карточек первая страница выше окна. Доходим до границы подгрузки следующей страницы.
      await page.locator(".projects-list-sentinel").scrollIntoViewIfNeeded();
      await expect(projectRows).toHaveCount(projects.length);
      await expect(
        page.locator(".project-list__identity > div > a"),
      ).toHaveText(projects.map((project) => project.name));
      // Каталог использует штатный query route; отдельной expansion-модалки больше нет.
      await page.goto(`/projects?q=${encodeURIComponent("Проект 2")}`);
      await expect(page.locator(".project-list__item")).toHaveCount(1);
      await expect(page.locator(".project-list__item")).toContainText(
        "Проект 2",
      );
      expect(projectQueries).toContain("Проект 2");
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth,
        ),
      ).toBe(true);
      await page.screenshot({
        path: testInfo.outputPath(`projects-${String(width)}.png`),
        fullPage: true,
      });
      await installIntegrationBase();
      await page.goto("/integrations");
      await page.getByRole("tab", { name: /Каталог/ }).click();
      const card = page.locator(".package-row");
      await expect(card).toHaveCount(1);
      const description =
        "Репозитории, задачи, pull requests и проверки GitHub в выбранной области доступа.";
      await expect(card.locator(".package-description")).toHaveText(
        description,
      );
      const search = page.getByRole("searchbox", { name: /Найти пакет/ });
      const localizedSearch = page.waitForResponse(
        (response) =>
          new URL(response.url()).searchParams.get("query") === "pull requests",
      );
      await search.fill("pull requests");
      await localizedSearch;
      await expect(card).toHaveCount(1);
      await expect(card.locator(".package-description")).toHaveText(
        description,
      );
      await search.clear();
      await expect(card).toHaveCount(1);
      const beforeDetails = await card.boundingBox();
      await card
        .getByRole("button", { name: "Подробнее", exact: true })
        .click();
      await expect(page.getByRole("dialog")).toContainText("GITHUB_REPOSITORY");
      await expect(page.getByRole("dialog")).toContainText(description);
      const afterDetails = await card.boundingBox();
      if (!beforeDetails || !afterDetails)
        throw new Error("Missing card geometry");
      expect(
        [
          beforeDetails.width,
          beforeDetails.height,
          afterDetails.width,
          afterDetails.height,
        ].every(Number.isFinite),
      ).toBe(true);
      expect(afterDetails.width).toBeCloseTo(beforeDetails.width, 2);
      expect(afterDetails.height).toBeCloseTo(beforeDetails.height, 2);
      await page
        .getByRole("dialog", { name: "GitHub", exact: true })
        .getByRole("button", { name: "Добавить подключение", exact: true })
        .click();
      const connection = page.getByRole("dialog", {
        name: "Подключить GitHub",
        exact: true,
      });
      await expect(connection).toBeVisible();
      await expect(connection).toContainText(description);
      const owner = connection.getByRole("textbox", {
        name: "Владелец репозитория",
        exact: true,
      });
      await expect(owner).toHaveAccessibleDescription(
        "Введите имя владельца или организации.",
      );
      await owner.fill("synthetic-owner");
      await expect(owner).toHaveValue("synthetic-owner");
      await expect(
        connection.getByLabel("Название", { exact: true }),
      ).toHaveValue("GitHub");

      const repository = connection.getByRole("textbox", {
        name: "Репозиторий",
        exact: true,
      });
      await expect(repository).toHaveAccessibleDescription(
        "Введите имя репозитория.",
      );
      await repository.fill("synthetic-repository");
      await connection
        .getByRole("button", { name: "YAML", exact: true })
        .click();
      await expect(connection.locator(".cm-content")).toContainText(
        "owner: synthetic-owner",
      );
      await connection
        .getByRole("button", { name: "Форма", exact: true })
        .click();
      await expect(repository).toHaveValue("synthetic-repository");
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth,
        ),
      ).toBe(true);
      await page.screenshot({
        path: testInfo.outputPath(`integration-${String(width)}.png`),
        fullPage: true,
      });
      {
        const projectRef = projects[0]?.ref ?? "project_synthetic_0";
        const fixture = await installEnvironmentFixture(
          page,
          projectRef,
          installSnapshot,
        );
        const openEnvironmentActions = async () => {
          const actions = page.locator(".environment-secondary-actions");
          if (
            !(await actions.evaluate((element) => element.hasAttribute("open")))
          )
            await actions.locator("summary").click();
        };
        contextEnvironment = fixture.environment;
        await page.goto(`/projects/${projectRef}/environments/new`);
        const saveDraft = page.getByRole("button", {
          name: "Сохранить черновик",
          exact: true,
        });
        await expect(saveDraft).toBeEnabled();
        const compactSections = page.locator(".environment-section-select");
        const selectTimeouts = async () => {
          if (await compactSections.isVisible()) {
            await compactSections.selectOption("timeouts");
          } else {
            await page.locator("#environment-tab-policy").click();
            await page.getByRole("tab", { name: "Сроки", exact: true }).click();
          }
          await page
            .locator(".timeout-group summary")
            .filter({ hasText: "Выполнение" })
            .click();
        };
        const selectGeneral = async () => {
          if (await compactSections.isVisible())
            await compactSections.selectOption("GENERAL");
          else await page.locator("#environment-tab-general").click();
        };
        const firstFragment = page.getByLabel("Ожидание первого фрагмента", {
          exact: true,
        });
        const idle = page.getByLabel("Пауза между фрагментами", {
          exact: true,
        });
        await selectTimeouts();
        await expect(firstFragment).toHaveValue("");
        await expect(idle).toHaveValue("");
        await expect(
          page
            .locator(".timeout-group")
            .filter({ hasText: "Ожидание первого фрагмента" }),
        ).toContainText("900 с");
        await firstFragment.fill("31");
        await idle.fill("17");
        expect(
          await page.evaluate(
            () => document.documentElement.scrollWidth <= window.innerWidth,
          ),
        ).toBe(true);
        await selectGeneral();
        await saveDraft.click();
        await expect(page).toHaveURL(/draftRef=draft_synthetic_environment/);
        await expect(page.locator(".environment-draft-state")).toContainText(
          "Новое окружение: опубликованной базы нет",
        );
        await expect(
          page.locator(".environment-draft-state time"),
        ).toHaveAttribute("datetime", "2026-09-05T00:00:00Z");
        expect(fixture.events).not.toContain("publish");
        await page
          .getByRole("button", { name: "Проверить", exact: true })
          .click();
        await expect(page.locator(".environment-draft-state")).toContainText(
          "Окружение не прошло проверку",
        );
        await expect(
          page.locator(".environment-draft-state time"),
        ).toHaveAttribute("datetime", "2026-09-05T00:00:00Z");
        await expect(
          page.getByRole("button", { name: "Опубликовать", exact: true }),
        ).toBeDisabled();
        await page
          .getByLabel("Название", { exact: true })
          .fill("Незавершённое окружение");
        await saveDraft.click();
        await page.reload();
        await expect(page.getByLabel("Название", { exact: true })).toHaveValue(
          "Незавершённое окружение",
        );
        await expect(
          page.locator(".environment-draft-state time"),
        ).toHaveAttribute("datetime", "2026-09-05T00:05:00Z");
        await selectTimeouts();
        await expect(firstFragment).toHaveValue("31");
        await expect(idle).toHaveValue("17");
        await selectGeneral();
        await page
          .getByLabel("Название", { exact: true })
          .fill("Изменения перед выходом");
        await openEnvironmentActions();
        await page.getByRole("link", { name: "Отмена", exact: true }).click();
        await page
          .getByRole("dialog")
          .getByRole("button", { name: "Остаться", exact: true })
          .click();
        await expect(page.getByLabel("Название", { exact: true })).toHaveValue(
          "Изменения перед выходом",
        );
        const savedDraftUrl = page.url();
        await openEnvironmentActions();
        await page.getByRole("link", { name: "Отмена", exact: true }).click();
        await page
          .getByRole("dialog")
          .getByRole("button", { name: "Сохранить и выйти", exact: true })
          .click();
        await expect(page).toHaveURL(
          new RegExp(`/projects/${projectRef}/environments$`),
        );
        await expect(page.locator(".environment-name")).toHaveCount(1);
        await expect(page.locator(".environment-inspector")).toHaveCount(0);
        expect(fixture.events).not.toContain("readiness");
        await page.locator(".environment-name").click();
        await expect(page.locator(".environment-inspector")).toBeVisible();
        await expect
          .poll(() => fixture.events.includes("readiness"))
          .toBe(true);
        cancelInspectorRequests();
        await page.locator(".environment-name").click();
        await expect(page.locator(".environment-inspector")).toHaveCount(0);
        await expect(page.locator(".environment-name")).toHaveCount(1);
        await expect(page.locator(".environment-name")).toContainText(
          fixture.environment.name,
        );
        await page.goto(savedDraftUrl);
        await expect(page.getByLabel("Название", { exact: true })).toHaveValue(
          "Изменения перед выходом",
        );
        await page.getByLabel("Название", { exact: true }).fill("Не сохранять");
        await openEnvironmentActions();
        await page.getByRole("link", { name: "Отмена", exact: true }).click();
        await page
          .getByRole("dialog")
          .getByRole("button", { name: "Выйти без сохранения", exact: true })
          .click();
        await expect(page).toHaveURL(
          new RegExp(`/projects/${projectRef}/environments$`),
        );
        await page.goto(savedDraftUrl);
        await expect(page.getByLabel("Название", { exact: true })).toHaveValue(
          "Изменения перед выходом",
        );
        await openEnvironmentActions();
        await page
          .getByRole("button", { name: "Удалить черновик", exact: true })
          .click();
        await page
          .getByRole("dialog")
          .getByRole("button", { name: "Удалить черновик", exact: true })
          .click();
        await expect(page).not.toHaveURL(/draftRef=/);
        expect(fixture.events).toContain("discard");
        await page.goto(
          `/projects/${projectRef}/environments/new?draftRef=${fixture.preparedRef}`,
        );
        await expect(page.getByLabel("Название", { exact: true })).toHaveValue(
          "Окружение synthetic",
        );
        await page
          .getByRole("button", { name: "Проверить", exact: true })
          .click();
        await expect(
          page.getByRole("button", { name: "Опубликовать", exact: true }),
        ).toBeEnabled();
        await page
          .getByRole("button", { name: "Опубликовать", exact: true })
          .click();
        const environmentPlan = page.getByRole("dialog", {
          name: "План публикации",
          exact: true,
        });
        await environmentPlan
          .getByRole("button", {
            name: "Опубликовать и обновить выбранных: 0",
            exact: true,
          })
          .click();
        await environmentPlan
          .getByRole("button", { name: "Обновить", exact: true })
          .click();
        await expect(
          environmentPlan.locator('[data-state="APPLIED"]'),
        ).toBeVisible();
        await environmentPlan
          .getByRole("button", { name: "Закрыть", exact: true })
          .click();
        await page.getByRole("link", { name: "Открыть", exact: true }).click();
        await expect(page).toHaveURL(
          new RegExp(
            `/projects/${projectRef}/environments/environment_synthetic$`,
          ),
        );
        expect(
          fixture.events.filter((event) => event === "publish"),
        ).toHaveLength(1);
        expect(fixture.events).toContain("environment-readback");
        const openSection = async (section: string) => {
          await expect(
            page.getByRole("tabpanel", { name: /.+/ }).first(),
          ).toBeVisible();
          const menu = page.getByRole("combobox", {
            name: "Разделы редактора окружения",
          });
          if (await menu.isVisible()) {
            await menu.selectOption({
              label: section === "Ресурсы и доступ" ? "Команды" : section,
            });
          } else {
            await page.getByRole("tab", { name: section, exact: true }).click();
          }
        };
        await openSection("История");
        await page
          .getByRole("button", { name: "Влияние ревизии", exact: true })
          .click();
        const environmentImpact = page.getByRole("dialog", {
          name: "Перепривязка окружения",
          exact: true,
        });
        await environmentImpact.getByRole("checkbox").check();
        await environmentImpact
          .getByRole("button", {
            name: "Перепривязать выбранные: 1",
            exact: true,
          })
          .click();
        await expect(
          environmentImpact.locator(".impact-receipt"),
        ).toContainText("agent_impact_synthetic");
        expect(
          fixture.events.filter((event) => event === "rebind"),
        ).toHaveLength(1);
        await page.screenshot({
          path: testInfo.outputPath(`environment-impact-${String(width)}.png`),
          fullPage: false,
        });
        await environmentImpact
          .getByRole("button", { name: "Закрыть", exact: true })
          .last()
          .click();
        expect(fixture.failures).toEqual([]);
        expect(
          await page.evaluate(
            () => document.documentElement.scrollWidth <= window.innerWidth,
          ),
        ).toBe(true);
        await page.screenshot({
          path: testInfo.outputPath(`environment-${String(width)}.png`),
          fullPage: true,
        });
        await expect(
          page.getByRole("button", {
            name: "Добавить переменную",
            exact: true,
          }),
        ).toHaveCount(0);
        for (const section of [
          "Образ и инструменты",
          "Переменные",
          "Секреты",
          "Ресурсы и доступ",
          "Готовность",
        ]) {
          await openSection(section);
          await expect(
            page.getByRole("tabpanel", { name: section, exact: true }),
          ).toBeVisible();
          await expect(
            page.getByRole("button", {
              name: "Добавить переменную",
              exact: true,
            }),
          ).toHaveCount(section === "Переменные" ? 1 : 0);
          expect(
            await page.evaluate(
              () => document.documentElement.scrollWidth <= window.innerWidth,
            ),
          ).toBe(true);
          await page.screenshot({
            path: testInfo.outputPath(
              `environment-${String(width)}-${section}.png`,
            ),
            fullPage: true,
          });
        }
        for (const [endpoint, status] of [
          ["readiness", 404],
          ["agents", 404],
          ["readiness", 503],
        ] as const) {
          fixture.setInspectorFailure(undefined);
          await page.goto(`/projects/${projectRef}/environments`);
          const selectEnvironment = page.locator(".environment-name").first();
          await selectEnvironment.click();
          const inspector = page.locator(".environment-inspector");
          await expect(
            inspector.locator(".environment-lifecycle .status-badge"),
          ).toHaveText("Готов");
          cancelInspectorRequests();
          await selectEnvironment.click();
          await expect(inspector).toHaveCount(0);
          const beforeLists = fixture.events.filter(
            (event) => event === "list",
          ).length;
          const beforeDiagnostics = inspectorFailureDiagnostics;
          fixture.setInspectorFailure({ endpoint, status });
          expectedInspectorFailure = status;
          await selectEnvironment.click();
          if (status === 404) {
            await expect(inspector).toHaveCount(0);
            await expect(
              page.locator(".environment-table tbody tr"),
            ).toHaveCount(0);
            expect(
              fixture.events.filter((event) => event === "list"),
            ).toHaveLength(beforeLists + 1);
          } else {
            await expect(inspector).toBeVisible();
            await expect(
              inspector.locator(".environment-lifecycle .status-badge"),
            ).toHaveCount(0);
            await expect(
              page.locator(".environment-table tbody tr"),
            ).toHaveCount(1);
            expect(
              fixture.events.filter((event) => event === "list"),
            ).toHaveLength(beforeLists);
          }
          await expect
            .poll(() => inspectorFailureDiagnostics)
            .toBe(beforeDiagnostics + 1);
          expectedInspectorFailure = undefined;
        }
        fixture.setInspectorFailure(undefined);
      }
    }
    if (width === 1440 && includes("CORE_ENV")) {
      let speechAvailable = true;
      let grants = 0;
      let transcriptions = 0;
      await page.route("**/api/v1/bootstrap", async (route) => {
        grants += 1;
        await route.fulfill({
          headers: { ETag: '"1"' },
          json: {
            ...bootstrap,
            speechTranscription: speechAvailable
              ? {
                  available: true,
                  reason: "READY",
                  validUntil: new Date(Date.now() + 30_000).toISOString(),
                }
              : { available: false, reason: "STT_PERMISSION_DENIED" },
          },
        });
      });
      await page.route("**/api/v1/speech/transcriptions", async (route) => {
        transcriptions += 1;
        expect(route.request().method()).toBe("POST");
        expect(new URL(route.request().url()).search).toBe("");
        expect(route.request().headers()["x-kodex-project-id"]).toBeUndefined();
        expect(route.request().headers()["content-type"]).toContain(
          "multipart/form-data; boundary=",
        );
        await route.fulfill({ json: { text: "Диктовка" } });
      });
      await page.goto("/configurations/PROMPT_TEMPLATE/new");
      await expect(page.locator("header .realtime-status")).toHaveAttribute(
        "data-presentation-state",
        "live",
      );
      const voice = page.locator(".configuration-editor .voice-input");
      await expect(voice.locator("button")).toHaveCount(1);
      const prompt = page.getByRole("textbox", {
        name: "Содержимое",
        exact: true,
      });
      await prompt.focus();
      await voice.locator("button").click();
      await expect(voice).toHaveAttribute("data-state", "recording");
      await page.waitForTimeout(350);
      await voice
        .getByRole("button", { name: "Завершить и распознать", exact: true })
        .click();
      await expect(prompt).toHaveText("Диктовка");
      await prompt.press("Control+z");
      await expect(prompt).toHaveText("");
      await voice.locator("button").click();
      await expect(voice).toHaveAttribute("data-state", "recording");
      const grantReads = grants;
      for (let renewal = 0; renewal < 3; renewal += 1) {
        await page.clock.fastForward(15_000);
        const now = await page.evaluate(() => Date.now());
        if (!sendSpeechHeartbeat)
          throw new Error("Missing speech heartbeat fixture");
        sendSpeechHeartbeat(
          {
            available: true,
            reason: "READY",
            validUntil: new Date(now + 30_000).toISOString(),
          },
          now,
        );
        await expect(voice).toHaveAttribute("data-state", "recording");
      }
      expect(grants).toBe(grantReads);
      speechAvailable = false;
      if (!sendSpeechHeartbeat)
        throw new Error("Missing speech heartbeat fixture");
      sendSpeechHeartbeat(
        { available: false, reason: "STT_PERMISSION_DENIED" },
        await page.evaluate(() => Date.now()),
      );
      await expect(voice.locator("button")).toHaveCount(0);
      await expect(voice).toHaveAttribute("data-state", "idle");
      expect(transcriptions).toBe(1);
      await expect(
        page.getByRole("textbox", { name: "Содержимое", exact: true }),
      ).toHaveText("");
    }
    if (width !== 900 && includes("PROVIDERS_INTEGRATIONS")) {
      await page.goto("/administration/providers");
      await page
        .getByRole("button", { name: "Добавить учётную запись", exact: true })
        .click();
      const createName = page
        .getByRole("dialog")
        .getByLabel("Название", { exact: true });
      await expect(createName).toBeFocused();
      await createName.fill("Проверка устройства synthetic");
      await page
        .getByRole("dialog")
        .getByRole("button", { name: "Провайдер", exact: true })
        .click();
      await page.getByRole("option", { name: /OpenAI/ }).click();
      await page
        .getByRole("dialog")
        .getByRole("button", { name: "Создать", exact: true })
        .click();
      let authorization = page.getByRole("dialog", {
        name: "Авторизация: Проверка устройства synthetic",
        exact: true,
      });
      await authorization
        .getByRole("button", { name: "Получить код", exact: true })
        .click();
      await expect(authorization.locator(".device-code")).toContainText(
        "SYNTHETIC-CODE",
      );
      await authorization
        .getByRole("button", { name: "Проверить сейчас", exact: true })
        .click();
      await expect(
        authorization.getByRole("button", {
          name: "Переавторизовать",
          exact: true,
        }),
      ).toBeVisible();
      expect(providers.events).toContain("poll");
      expect(providers.events).not.toContain("verify");
      const requestsBefore = providers.events.filter(
        (event) => event === "poll",
      ).length;
      await authorization
        .getByRole("button", { name: "Переавторизовать", exact: true })
        .click();
      await expect(authorization.locator(".device-code")).toContainText(
        "SYNTHETIC-CODE",
      );
      await authorization
        .getByRole("button", { name: "Закрыть", exact: true })
        .last()
        .click();
      await expect(authorization).toHaveCount(0);
      // Закрытие окна не отменяет pending device flow. Он завершается одним
      // штатным refresh, после terminal AUTHORIZED повторного polling нет.
      await expect
        .poll(() => providers.events.filter((event) => event === "poll").length)
        .toBe(requestsBefore + 1);
      await expect(
        page
          .getByRole("row")
          .filter({ hasText: "Проверка устройства synthetic" })
          .getByText("Авторизация подтверждена", { exact: true }),
      ).toBeVisible();
      await page.waitForTimeout(4200);
      expect(providers.events.filter((event) => event === "poll")).toHaveLength(
        requestsBefore + 1,
      );
      expect(providers.events).not.toContain("verify");
      await page
        .getByRole("button", { name: "Добавить учётную запись", exact: true })
        .click();
      await page
        .getByRole("dialog")
        .getByLabel("Название", { exact: true })
        .fill("API synthetic");
      await page
        .getByRole("dialog")
        .getByRole("button", { name: "Создать", exact: true })
        .click();
      authorization = page.getByRole("dialog", {
        name: "Авторизация: API synthetic",
        exact: true,
      });
      await authorization
        .getByRole("tab", { name: "API key", exact: true })
        .click();
      await authorization
        .locator('input[type="password"]')
        .fill("synthetic-input-not-a-credential");
      await expect(authorization.locator(".voice-input-button")).toHaveCount(0);
      await authorization
        .getByRole("button", { name: "Авторизовать", exact: true })
        .click();
      await expect(authorization.locator('input[type="password"]')).toHaveCount(
        0,
      );
      await authorization
        .getByRole("button", { name: "Удалить", exact: true })
        .click();
      const deletion = page.getByRole("dialog", {
        name: "Зависимости и удаление",
        exact: true,
      });
      await deletion
        .getByRole("button", { name: "Запросить удаление", exact: true })
        .click();
      await deletion
        .getByRole("button", { name: "Подтвердить команду", exact: true })
        .click();
      await expect(
        deletion.getByText("Очистка в очереди", { exact: true }),
      ).toBeVisible();
      // Завершение cleanup fixture материализуется exact owner-read, а не
      // доменным polling: используем штатное явное перечитывание состояния.
      await deletion
        .getByRole("button", { name: "Перечитать состояние", exact: true })
        .click();
      await expect(
        deletion.getByText("Учётная запись удалена после очистки", {
          exact: true,
        }),
      ).toBeVisible();
      expect(providers.events).toContain("deleted-readback");
      await deletion
        .getByRole("button", { name: "Закрыть", exact: true })
        .last()
        .click();
      expect(providers.events).toContain("reauthorize");
      expect(providers.events).toContain("api-key");
      expect(providers.events).toContain("delete");
      expect(providers.failures).toEqual([]);
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth,
        ),
      ).toBe(true);
      await page.screenshot({
        path: testInfo.outputPath(`providers-${String(width)}.png`),
        fullPage: true,
      });
    }
    if (width !== 900) {
      const project = projects[0];
      if (!project) throw new Error("Missing synthetic project");
      if (includes("PROVIDERS_INTEGRATIONS")) {
        await checkSecretEditor(
          page,
          project.ref,
          testInfo.outputPath(`secret-draft-${String(width)}.png`),
          installSnapshot,
        );
        await page.screenshot({
          path: testInfo.outputPath(`secrets-${String(width)}.png`),
          fullPage: true,
        });
        await checkInteractionIdentities(page, installSnapshot);
        await page.screenshot({
          path: testInfo.outputPath(
            `interaction-identities-${String(width)}.png`,
          ),
          fullPage: true,
        });
      }
      if (includes("WORKFLOW_CONTEXT")) {
        const recipe = await checkRoleImageCatalog(
          page,
          project.ref,
          installSnapshot,
        );
        await page.screenshot({
          path: testInfo.outputPath(`role-images-${String(width)}.png`),
          fullPage: true,
        });
        await checkRoleImageHistory(page, recipe);
        await page.screenshot({
          path: testInfo.outputPath(`role-image-history-${String(width)}.png`),
          fullPage: true,
        });
        await checkWorkflowEditor(
          page,
          project.ref,
          width === 1440 || width === 390 ? bootstrap : undefined,
          async () => {
            await page.screenshot({
              path: testInfo.outputPath(
                `workflow-unpublished-${String(width)}.png`,
              ),
              fullPage: true,
            });
          },
          installSnapshot,
        );
        await page.screenshot({
          path: testInfo.outputPath(`workflow-${String(width)}.png`),
          fullPage: true,
        });
        if (width === 390 || width === 2900) {
          await checkEffectiveCapabilities(page, project.ref, installSnapshot);
          await page.screenshot({
            path: testInfo.outputPath(
              `effective-capabilities-${String(width)}.png`,
            ),
            fullPage: true,
          });
        }
        if (!contextEnvironment)
          throw new Error("Missing synthetic context environment");
        await checkContextResources(
          page,
          project.ref,
          contextEnvironment,
          async (name) => {
            await page.screenshot({
              path: testInfo.outputPath(`${name}-${String(width)}.png`),
              fullPage: false,
            });
          },
          testInfo,
        );
        await page.screenshot({
          path: testInfo.outputPath(`context-${String(width)}.png`),
          fullPage: true,
        });
      }
      if (includes("PROVIDERS_INTEGRATIONS")) {
        await checkIntegrationOperationApprovals(
          page,
          integration,
          installSnapshot,
          (connections) => {
            if (!invalidateConnections)
              throw new Error("Missing connection invalidation fixture");
            invalidateConnections(connections);
          },
        );
        await checkIntegrationPackage(page, integration, installSnapshot);
        await page.evaluate(() => window.scrollTo(0, 0));
        await page.screenshot({
          path: testInfo.outputPath(`integration-package-${String(width)}.png`),
          fullPage: true,
        });
        await checkEmailEffects(
          page,
          async () => {
            await page.screenshot({
              path: testInfo.outputPath(`email-effect-${String(width)}.png`),
              fullPage: false,
            });
          },
          installSnapshot,
          width === 1440,
        );
        await checkGrantCandidates(
          page,
          project.ref,
          installSnapshot,
          (connections) => {
            if (!invalidateConnections)
              throw new Error("Missing connection invalidation fixture");
            invalidateConnections(connections);
          },
        );
      }
    }
    const catalogProject = projects[0];
    if (!catalogProject) throw new Error("Missing synthetic project");
    if (includes("CATALOGS")) {
      await checkRunsCatalog(
        page,
        catalogProject.ref,
        async () => {
          await page.screenshot({
            path: testInfo.outputPath(`runs-catalog-${String(width)}.png`),
            fullPage: false,
          });
        },
        (runs) => {
          if (!invalidateRuns)
            throw new Error("Missing synthetic platform stream");
          invalidateRuns(runs, catalogProject.ref);
        },
        installSnapshot,
      );
      await checkOrganizationCatalog(
        page,
        projects,
        (agents, projectRef, workflows) => {
          if (!invalidateAgents)
            throw new Error("Missing synthetic platform stream");
          invalidateAgents(agents, projectRef, workflows);
        },
        async () => {
          await page.screenshot({
            path: testInfo.outputPath(
              `organization-catalog-${String(width)}.png`,
            ),
            fullPage: false,
          });
        },
        installSnapshot,
      );
      await expect(page.locator("header .realtime-status")).toHaveAttribute(
        "data-presentation-state",
        "live",
      );
    }
    if (includes("FILES_HISTORY")) {
      await page.route("**/api/v1/vfs/nodes?**", async (route) => {
        const query = new URL(route.request().url()).searchParams;
        expect(query.get("projectRef")).toBe(catalogProject.ref);
        await route.fulfill({
          json: { items: [], total: 0, nextPageToken: "" },
        });
      });
      if (width === 1440 || width === 390 || width === 768 || width === 2900)
        await checkFileSelection(
          page,
          catalogProject.ref,
          async (name = "file-selection") => {
            await page.screenshot({
              path: testInfo.outputPath(`${name}-${String(width)}.png`),
              fullPage: name === "file-selection",
            });
          },
        );
      if (width === 1440 || width === 390 || width === 768)
        await checkAssistantHistory(
          page,
          catalogProject.ref,
          assistant,
          installSnapshot,
        );
      if (width === 2900 || width === 390 || width === 768)
        await checkHomeResults(
          page,
          catalogProject.ref,
          async () => {
            await page.screenshot({
              path: testInfo.outputPath(`home-results-${String(width)}.png`),
              fullPage: false,
            });
          },
          installSnapshot,
        );
      if (width === 2900 || width === 390 || width === 768)
        await checkResumableSessions(
          page,
          catalogProject.ref,
          async () => {
            await page.screenshot({
              path: testInfo.outputPath(
                `resumable-sessions-${String(width)}.png`,
              ),
              fullPage: false,
            });
          },
          installSnapshot,
        );
    }
    const diagnostics = expectedJourneyDiagnostics(part, width);
    expect(snapshotConflictDiagnostics).toBe(diagnostics.snapshotConflicts);
    expect(publicationTimeoutDiagnostics).toBe(diagnostics.publicationTimeouts);
    for (const { request, changedRoute, code } of failedRequests) {
      const explicitCancellation =
        cancelledRequests.has(request) ||
        fetches.cancelled(request) ||
        assets.confirmed(request);
      if (
        isCompletedChromiumTicketTerminal(
          browserName,
          code,
          request.method(),
          request.resourceType(),
          new URL(request.url()).pathname,
          fetches.bodyCompleted(request),
        )
      ) {
        testInfo.annotations.push({
          type: "request-completed-before-browser-terminal",
          description: code,
        });
        continue;
      }
      if (
        isConfirmedSyntheticCancellation(
          browserName,
          code,
          changedRoute || explicitCancellation,
        )
      )
        testInfo.annotations.push({
          type: "request-cancelled",
          description: `${code}; ${changedRoute ? "route changed" : "explicit navigation/inspector/AbortSignal generation"}`,
        });
      else
        failures.push(
          `Failed request: ${new URL(request.url()).pathname}; code=${code}; routeChanged=${String(changedRoute)}; cancelled=${String(explicitCancellation)}; type=${request.resourceType()}; method=${request.method()}; ${fetches.describe(request)}`,
        );
    }
    if (
      !validFirefoxBounceTrackerAdvisoryCount(
        browserName,
        firefoxBounceTrackerAdvisories,
      )
    )
      failures.push(
        `Firefox bounce tracker advisory count rejected: actual=${String(firefoxBounceTrackerAdvisories)}`,
      );
    if (firefoxBounceTrackerAdvisories > 0)
      testInfo.annotations.push({
        type: "browser-advisory",
        description: `FIREFOX_BOUNCE_TRACKER_IDENTITY_INVALID; count=${String(firefoxBounceTrackerAdvisories)}`,
      });
    const expectedFirefoxAvailabilityBodyAbortAdvisories =
      browserName === "firefox"
        ? [
            ...bootstrapRequests,
            ...inspectorRequests.filter((request) =>
              cancelledRequests.has(request),
            ),
          ].filter((request) => fetches.bodyAbortConfirmed(request)).length
        : 0;
    if (
      !matchesConfirmedFirefoxAvailabilityBodyAborts(
        browserName,
        firefoxAvailabilityBodyAbortAdvisories,
        expectedFirefoxAvailabilityBodyAbortAdvisories,
      )
    )
      failures.push(
        `Firefox availability body abort advisory count mismatch: expected=${String(expectedFirefoxAvailabilityBodyAbortAdvisories)} actual=${String(firefoxAvailabilityBodyAbortAdvisories)}`,
      );
    if (firefoxAvailabilityBodyAbortAdvisories > 0)
      testInfo.annotations.push({
        type: "browser-advisory",
        description: `FIREFOX_AVAILABILITY_BODY_ABORT; count=${String(firefoxAvailabilityBodyAbortAdvisories)}`,
      });
    expect(failures).toEqual([]);
  });
}
