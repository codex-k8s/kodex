import { createDeferred } from "@/test-utils/create-deferred";
import { createPinia, setActivePinia } from "pinia";
import { nextTick, ref } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type {
  AdministrationState,
  Agent,
  Artifact,
  BootstrapState,
  AuditEvent,
  IntegrationConnection,
  IntegrationDefinition,
  OwnerGate,
  Project,
  ProjectPage,
  Run,
  RunInput,
  RunPage,
  RunEvent,
  RunWorkspace,
  SearchResult,
  SearchResultPage,
} from "@/shared/api/generated/openapi/types.gen";
import { selectedProjectRef, selectProjectRef } from "@/shared/project-context";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import { homeFailedRuns } from "@/features/home/model";
import type {
  AssistantConversation,
  SystemAssistant,
} from "@/shared/api/generated/openapi/types.gen";

const listProjectsMock = vi.hoisted(() => vi.fn());
const updateOwnerInstructionsMock = vi.hoisted(() => vi.fn());
const updateProjectMock = vi.hoisted(() =>
  vi.fn<
    typeof import("@/shared/api/generated/openapi/sdk.gen").updateProject
  >(),
);
const getOverviewMock = vi.hoisted(() => vi.fn());
const getAdministrationMock = vi.hoisted(() => vi.fn());
const listOwnerGatesMock = vi.hoisted(() => vi.fn());
const searchPlatformMock = vi.hoisted(() => vi.fn());
const listAuditEventsMock = vi.hoisted(() => vi.fn());
const getRunMock = vi.hoisted(() => vi.fn());
const getRunGraphMock = vi.hoisted(() => vi.fn());
const listRunEventsMock = vi.hoisted(() => vi.fn());
const listRunsMock = vi.hoisted(() => vi.fn());
const commandRunMock = vi.hoisted(() =>
  vi.fn<typeof import("@/shared/api/generated/openapi/sdk.gen").commandRun>(),
);
const createRunMock = vi.hoisted(() =>
  vi.fn<typeof import("@/shared/api/generated/openapi/sdk.gen").createRun>(),
);
const listAgentInstructionVersionsMock = vi.hoisted(() => vi.fn());
const downloadArtifactMock = vi.hoisted(() => vi.fn());
const changeArtifactBindingMock = vi.hoisted(() =>
  vi.fn<
    typeof import("@/shared/api/generated/openapi/sdk.gen").changeArtifactBinding
  >(),
);
const listAgentsMock = vi.hoisted(() => vi.fn());
const getAgentMock = vi.hoisted(() => vi.fn());
const getArtifactMock = vi.hoisted(() =>
  vi.fn<typeof import("@/shared/api/generated/openapi/sdk.gen").getArtifact>(),
);
const getArtifactImpactMock = vi.hoisted(() =>
  vi.fn<
    typeof import("@/shared/api/generated/openapi/sdk.gen").getArtifactImpact
  >(),
);
const deleteArtifactMock = vi.hoisted(() =>
  vi.fn<
    typeof import("@/shared/api/generated/openapi/sdk.gen").deleteArtifact
  >(),
);
const createIntegrationConnectionMock = vi.hoisted(() => vi.fn());
const configureIntegrationConnectionCredentialMock = vi.hoisted(() => vi.fn());
const updateIntegrationConnectionMock = vi.hoisted(() =>
  vi.fn<
    typeof import("@/shared/api/generated/openapi/sdk.gen").updateIntegrationConnection
  >(),
);
const deleteIntegrationConnectionMock = vi.hoisted(() =>
  vi.fn<
    typeof import("@/shared/api/generated/openapi/sdk.gen").deleteIntegrationConnection
  >(),
);
const listIntegrationDefinitionsMock = vi.hoisted(() => vi.fn());
const listIntegrationConnectionsMock = vi.hoisted(() => vi.fn());
const uploadArtifactMock = vi.hoisted(() =>
  vi.fn<
    typeof import("@/shared/api/generated/openapi/sdk.gen").uploadArtifact
  >(),
);
const uploadOrganizationArtifactMock = vi.hoisted(() =>
  vi.fn<
    typeof import("@/shared/api/generated/openapi/sdk.gen").uploadOrganizationArtifact
  >(),
);

vi.mock("@/shared/api/generated/openapi/sdk.gen", async (importOriginal) => ({
  ...(await importOriginal<
    typeof import("@/shared/api/generated/openapi/sdk.gen")
  >()),
  listProjects: listProjectsMock,
  updateProject: updateProjectMock,
  updateSystemAssistantOwnerInstructions: updateOwnerInstructionsMock,
  getOverview: getOverviewMock,
  getAdministration: getAdministrationMock,
  listOwnerGates: listOwnerGatesMock,
  searchPlatform: searchPlatformMock,
  listAuditEvents: listAuditEventsMock,
  getRun: getRunMock,
  getRunGraph: getRunGraphMock,
  listRunEvents: listRunEventsMock,
  listRuns: listRunsMock,
  commandRun: commandRunMock,
  createRun: createRunMock,
  listAgentInstructionVersions: listAgentInstructionVersionsMock,
  downloadArtifact: downloadArtifactMock,
  changeArtifactBinding: changeArtifactBindingMock,
  listAgents: listAgentsMock,
  getAgent: getAgentMock,
  getArtifact: getArtifactMock,
  getArtifactImpact: getArtifactImpactMock,
  deleteArtifact: deleteArtifactMock,
  createIntegrationConnection: createIntegrationConnectionMock,
  configureIntegrationConnectionCredential:
    configureIntegrationConnectionCredentialMock,
  updateIntegrationConnection: updateIntegrationConnectionMock,
  deleteIntegrationConnection: deleteIntegrationConnectionMock,
  listIntegrationDefinitions: listIntegrationDefinitionsMock,
  listIntegrationConnections: listIntegrationConnectionsMock,
  uploadArtifact: uploadArtifactMock,
  uploadOrganizationArtifact: uploadOrganizationArtifactMock,
}));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (parent?: AbortSignal) =>
    parent ?? new AbortController().signal,
}));

import {
  usePlatformStore,
  watchSupportOverview,
} from "@/features/platform/store";

function project(ref: string, version = 1): Project {
  return {
    ref,
    version,
    name: ref,
    purpose: "Рабочий Проект",
    language: "ru",
    lifecycle: "ACTIVE",
    agentCount: 0,
    integrationState: "NONE",
    workflowCount: 0,
    activeRunCount: 0,
    pendingGateCount: 0,
    updatedAt: "2026-08-23T00:00:00Z",
    nextActions: [],
  };
}

function ownerGate(): OwnerGate {
  return {
    ref: "gate_synthetic",
    version: 1,
    scopeKind: "PROJECT",
    organizationRef: "org_synthetic",
    projectRef: "project_synthetic",
    runRef: "run_synthetic",
    nodeRef: "node_synthetic",
    title: "Проверка",
    contextSummary: "Тестовое решение",
    consequencesSummary: "Последствия проверяются отдельно",
    requestedBy: { ref: "user_synthetic", displayName: "Тестовый владелец" },
    state: "OPEN",
    allowedDecisions: ["APPROVE"],
    openedAt: "2026-09-26T00:00:00Z",
    decisionConsequences: [],
    nextActions: [],
  };
}

function response(
  items: Project[],
  nextActions: ProjectPage["nextActions"] = [],
): {
  data: ProjectPage;
  response: Response;
} {
  return {
    data: { items, nextActions },
    response: new Response(null, { status: 200 }),
  };
}

function deferred<T>(): {
  promise: Promise<T>;
  resolve: (value: T) => void;
} {
  const { promise, resolve } = createDeferred<T>();
  return { promise, resolve };
}

function searchResponse(
  items: SearchResult[],
  nextPageToken?: string,
  total = items.length,
): {
  data: SearchResultPage;
  response: Response;
} {
  return {
    data: { items, total, ...(nextPageToken ? { nextPageToken } : {}) },
    response: new Response(null, { status: 200 }),
  };
}

function searchResult(ref: string): SearchResult {
  return {
    kind: "PROJECT",
    ref,
    projectRef: ref,
    title: ref,
    subtitle: "Search result",
    state: "ACTIVE",
    updatedAt: "2026-08-23T00:00:00Z",
  };
}

function run(sequence: number): Run {
  return {
    ref: "run_consistent01",
    rootRunRef: "run_consistent01",
    projectRef: "project_owner",
    sessionRef: "session_consistent01",
    target: {
      type: "AGENT",
      ref: "agent_owner",
      displayName: "Координатор",
      version: 1,
    },
    title: "Согласованный запуск",
    titleSource: "USER_EDITED",
    activitySummary: "Выполняется согласованный запуск",
    source: "CONTROL_CENTER",
    initiator: { ref: "user_owner", displayName: "Владелец" },
    state: sequence >= 2 ? "WAITING_HUMAN" : "RUNNING",
    attempt: 1,
    version: sequence,
    graphRevision: sequence,
    lastEventSequence: sequence,
    usage: {
      totalTokens: 0,
      inputTokens: 0,
      cachedInputTokens: 0,
      cacheWriteInputTokens: 0,
      outputTokens: 0,
      reasoningOutputTokens: 0,
      modelContextWindow: 0,
    },
    artifactRefs: [],
    gateRefs: [],
    incidents: [],
    createdAt: "2026-08-23T00:00:00Z",
    nextActions: [],
  };
}

function runEvent(sequence: number): RunEvent {
  return {
    ref: `event_${String(sequence).padStart(8, "0")}`,
    runRef: "run_consistent01",
    sequence,
    type: "RUN_STATE_CHANGED",
    summary: "Состояние изменено",
    occurredAt: "2026-08-23T00:00:00Z",
    graphRevision: sequence,
    run: {
      ref: "run_consistent01",
      version: sequence,
      state: sequence >= 2 ? "WAITING_HUMAN" : "RUNNING",
      graphRevision: sequence,
      lastEventSequence: sequence,
      usage: {
        totalTokens: 0,
        inputTokens: 0,
        cachedInputTokens: 0,
        cacheWriteInputTokens: 0,
        outputTokens: 0,
        reasoningOutputTokens: 0,
        modelContextWindow: 0,
      },
      artifactRefs: [],
      gateRefs: [],
      nextActions: [],
    },
  };
}

function transcriptWorkspace(sequence: number): RunWorkspace {
  const value = run(sequence);
  value.sessionReadiness = {
    sessionRef: value.sessionRef,
    storageState: "LIVE",
    reason: "NO_SESSION_BLOCKER",
  };
  return {
    run: value,
    graph: {
      runRef: value.ref,
      revision: sequence,
      sequence,
      nodes: [],
      edges: [],
    },
  };
}

function integrationConnection(
  version: number,
  credentialsConfigured = false,
): IntegrationConnection {
  return {
    ref: "connection_github",
    version,
    definitionKey: "github",
    name: "Основная организация",
    state: credentialsConfigured ? "CONNECTED" : "NOT_CONNECTED",
    credentialPolicy: "PROJECT_SHARED",
    credentialsConfigured,
    credentialsHint: credentialsConfigured ? "••••••••" : "Не настроены",
    capabilities: [],
    grants: [],
    nextActions: [],
    definitionVersion: "1.0.0",
    definitionDigest: "sha256:definition",
    publicConfiguration: { organization: "codex-k8s" },
  };
}

function integrationDefinition(): IntegrationDefinition {
  return {
    key: "github",
    name: "GitHub",
    description: "Репозитории и задачи",
    category: "source-control",
    builtIn: true,
    version: 1,
    nextActions: [],
    connectionCount: 0,
    healthyConnectionCount: 0,
    available: true,
    capabilities: [],
    configurationFields: [],
    schemaVersion: "integrations.kodex.io/v1",
    definitionVersion: "1.0.0",
    origin: "SHIPPED",
    digest: "a".repeat(64),
    adapter: "GITHUB",
    adapterOwner: "integration-gateway",
    executionRoute: "MANAGED_MCP",
    adapterReadiness: "READY",
  };
}

function artifact(ref: string, projectRef?: string): Artifact {
  return {
    ref,
    currentRevisionRef: `arv_fixture_${ref}`,
    version: 1,
    ...(projectRef ? { projectRef } : {}),
    fileName: `${ref}.txt`,
    mediaType: "text/plain",
    sizeBytes: 7,
    digest: `sha256:${"a".repeat(64)}`,
    scanState: "CLEAN",
    source: "INTERACTION_ATTACHMENT",
    revision: 1,
    lifecycleState: "ACTIVE",
    agentBindings: [],
    previewAvailable: true,
    createdAt: "2026-08-29T00:00:00Z",
    nextActions: [],
  };
}

function auditEvent(ref: string, occurredAt: string): AuditEvent {
  return {
    ref,
    projectRef: "project_sales",
    initiator: { ref: "user_owner", displayName: "Владелец" },
    executor: "CONTROL_CENTER",
    source: "CONTROL_CENTER",
    action: "schedule.create",
    resourceType: "SCHEDULE",
    resourceRef: "schedule_quarterly",
    resourceName: "Квартальный отчёт",
    outcome: "SUCCEEDED",
    safeSummary: "Автоматизация создана",
    occurredAt,
  };
}

describe("platform store", () => {
  it.each([false, true])(
    "не засчитывает ответ со старой версией окна или операции как подтверждение канала (%s)",
    async (separate) => {
      vi.stubGlobal("window", {
        location: { origin: "https://control.example" },
      });
      const store = usePlatformStore();
      const now = "2026-12-22T00:00:00Z";
      const proof = "1".repeat(64);
      const maintenance = {
        enabled: true,
        version: 7,
        changedAt: now,
        channelFingerprint: proof,
        channelState: "PROBE_REQUIRED",
        backup: {
          version: 12,
          action: "CREATE",
          targetSha256: proof,
          step: "SUCCEEDED",
          archiveSha256: proof,
          offeredUntil: now,
          updatedAt: now,
        },
        availability: {
          version: 5,
          planSha256: proof,
          step: "APPLYING",
          changes: [],
          offeredUntil: now,
          updatedAt: now,
        },
      } satisfies NonNullable<AdministrationState["maintenance"]>;
      store.administration = {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        assistant: { ref: "ast_fixture" } as SystemAssistant,
        optionalAdapters: [],
        incidents: [],
        observedAt: now,
        maintenance,
      };
      for (const change of [
        { version: 6 },
        { channelFingerprint: "2".repeat(64) },
        { backup: { ...maintenance.backup, version: 11 } },
        { backup: { ...maintenance.backup, archiveSha256: "2".repeat(64) } },
        { availability: { ...maintenance.availability, version: 4 } },
        {
          availability: {
            ...maintenance.availability,
            planSha256: "2".repeat(64),
          },
        },
      ]) {
        getAdministrationMock.mockResolvedValueOnce({
          data: { maintenance: { ...maintenance, ...change } },
          response: new Response(null, { status: 200 }),
        });
        await expect(store.refreshMaintenance(separate)).rejects.toMatchObject({
          code: "MAINTENANCE_READ_MISMATCH",
        });
        expect(store.administration.maintenance).toEqual(maintenance);
        expect(store.administrationViaService).toBe(false);
      }
      // Отключение полномочий удаляет данные сразу.
      getAdministrationMock.mockResolvedValueOnce({
        data: {
          maintenance: {
            ...maintenance,
            backup: undefined,
            availability: undefined,
          },
        },
        response: new Response(null, { status: 200 }),
      });
      await store.refreshMaintenance(separate);
      expect(store.administrationViaService).toBe(separate);
      expect(store.administration.maintenance?.backup).toBeUndefined();
      expect(store.administration.maintenance?.availability).toBeUndefined();
    },
  );

  it.each([false, true])(
    "после 403 закрывает всю панель и игнорирует запоздавший ответ (резерв %s)",
    async (separate) => {
      vi.stubGlobal("window", { location: { origin: "https://kodex.test" } });
      const store = usePlatformStore();
      const previous: AdministrationState = {
        profile: "WEB_ONLY",
        coreReady: true,
        coreSummary: "",
        assistant: { ref: "ast_fixture" } as SystemAssistant,
        optionalAdapters: [],
        incidents: [],
        observedAt: "2026-12-05T00:00:00Z",
      };
      const late = deferred<{
        data: AdministrationState;
        response: Response;
      }>();
      store.administration = previous;
      store.administrationViaService = separate;
      getAdministrationMock
        .mockReturnValueOnce(late.promise)
        .mockResolvedValueOnce({
          error: {
            status: 403,
            code: "ACCESS_DENIED",
            correlationId: "forbidden",
          },
          response: new Response(null, { status: 403 }),
        });
      const loading = store.loadAdministration();
      await expect(store.refreshMaintenance(separate)).rejects.toMatchObject({
        status: 403,
      });
      expect(store.administration).toBeUndefined();
      expect(store.administrationViaService).toBe(false);
      expect(store.problems.administration?.kind).toBe("forbidden");
      late.resolve({
        data: previous,
        response: new Response(null, { status: 200 }),
      });
      await loading;
      expect(store.administration).toBeUndefined();
      vi.unstubAllGlobals();
    },
  );

  it("запоздавшая загрузка не восстанавливает карточку после отзыва доступа", async () => {
    const store = usePlatformStore();
    const previous: AdministrationState = {
      profile: "WEB_ONLY",
      coreReady: true,
      coreSummary: "",
      assistant: { ref: "ast_fixture" } as SystemAssistant,
      optionalAdapters: [],
      incidents: [],
      observedAt: "2026-12-05T00:00:00Z",
      maintenance: {
        enabled: true,
        version: 2,
        changedAt: "2026-12-05T00:00:00Z",
      },
    };
    const late = deferred<{ data: AdministrationState; response: Response }>();
    store.administration = previous;
    getAdministrationMock
      .mockReturnValueOnce(late.promise)
      .mockResolvedValueOnce({
        data: { ...previous, maintenance: undefined },
        response: new Response(null, { status: 200 }),
      });

    const loading = store.loadAdministration();
    await store.refreshMaintenance();
    expect(store.administration.maintenance).toBeUndefined();
    late.resolve({
      data: previous,
      response: new Response(null, { status: 200 }),
    });
    await loading;
    expect(store.administration.maintenance).toBeUndefined();
  });

  it("сохраняет дополнение к версии, открытой в редакторе, и не откатывает более новую проекцию", async () => {
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const store = usePlatformStore();
    const draft = { ref: "ast_fixture", version: 3 };
    const newest = { ...draft, version: 5, ownerInstructions: "Новее" };
    store.assistant = newest as SystemAssistant;
    updateOwnerInstructionsMock.mockResolvedValueOnce({
      data: { ...draft, version: 4, ownerInstructions: "Изменено" },
      response: new Response(null, { status: 200 }),
    });

    await store.updateAssistantInstructions("Изменено", draft);
    expect(updateOwnerInstructionsMock.mock.calls[0]?.[0]).toMatchObject({
      headers: { "If-Match": '"3"' },
    });
    expect(store.assistant).toEqual(newest);
    await expect(
      store.updateAssistantInstructions("Изменено", {
        ...draft,
        ref: "ast_other",
      }),
    ).rejects.toMatchObject({ kind: "conflict" });
    expect(updateOwnerInstructionsMock).toHaveBeenCalledTimes(1);
  });

  it.each(["current", "newer", "removed"] as const)(
    "подтверждает метаданные проекта, сохраняя актуальную проекцию (%s)",
    async (projectionState) => {
      vi.stubGlobal("document", {
        cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
      });
      const store = usePlatformStore();
      const before: Project = {
        ...project("prj_metadata01", 3),
        agentCount: 5,
        pendingGateCount: 4,
        nextActions: ["OPEN", "EDIT", "CREATE_RUN"],
      };
      const newest: Project = {
        ...before,
        name: "Изменено в другом окне",
        version: 5,
        nextActions: ["OPEN"],
      };
      if (projectionState !== "removed")
        store.projects[before.ref] =
          projectionState === "newer" ? newest : before;
      const fields = {
        name: "Новое название",
        purpose: "Новая цель",
        language: "en" as const,
      };
      const response: Project = {
        ...project(before.ref, 4),
        ...fields,
        updatedAt: "2026-12-01T10:00:00Z",
        nextActions: ["OPEN", "EDIT"],
      };
      updateProjectMock.mockResolvedValue({
        data: response,
        error: undefined,
        request: new Request(
          "https://kodex.test/api/v1/projects/prj_metadata01",
        ),
        response: new Response(null, { status: 200 }),
      });

      await store.saveProject(fields, before);

      expect(updateProjectMock).toHaveBeenCalledTimes(1);
      expect(updateProjectMock.mock.calls[0]?.[0]).toMatchObject({
        path: { projectRef: before.ref },
        body: fields,
        headers: { "If-Match": '"3"' },
      });
      const expected = {
        current: {
          ...before,
          ...fields,
          version: response.version,
          updatedAt: response.updatedAt,
        },
        newer: newest,
        removed: undefined,
      };
      expect(store.projects[before.ref]).toEqual(expected[projectionState]);
    },
  );

  it("заменяет страницу после purge, сохраняя SYSTEM ошибки и detail cache", () => {
    const store = usePlatformStore();
    selectProjectRef(undefined);
    store.bootstrap = { organizationRef: "org_synthetic" } as BootstrapState;
    const system: Run = {
      ...run(1),
      ref: "run_system01",
      rootRunRef: "run_system01",
      projectRef: undefined,
      state: "FAILED",
      source: "SYSTEM_ASSISTANT",
      target: { ...run(1).target, type: "SYSTEM_ASSISTANT" },
      assistantPin: {
        scope: "SYSTEM",
        organizationRef: "org_synthetic",
        conversationRef: "cnv_system01",
        assistantRef: "agent_owner",
      },
    };
    const failed: Run = { ...run(1), state: "FAILED" };
    const resumable: Run = {
      ...run(1),
      ref: "run_resumable01",
      state: "SUCCEEDED",
      nextActions: ["ADD_TURN"],
    };
    const applyPage = (values: Run[], nextPageToken?: string) =>
      store.applyPlatformSnapshot("RUN", undefined, {
        catalog: {
          runs: values,
          gates: [],
          gatesPage: {},
          page: { nextPageToken },
          total: nextPageToken ? 50 : values.length,
        },
      });
    applyPage([system, failed, resumable]);
    expect(homeFailedRuns(store.realtimeRunList)).toHaveLength(2);

    applyPage([system]);

    expect(
      homeFailedRuns(store.realtimeRunList).map((item) => item.ref),
    ).toEqual([system.ref]);
    expect(
      store.realtimeRunList.filter((item) =>
        item.nextActions.includes("ADD_TURN"),
      ),
    ).toEqual([]);
    expect(store.runs[resumable.ref]).toEqual(resumable);
    expect(store.runs[failed.ref]).toEqual(failed);

    applyPage([system], "next-page");
    expect(store.realtimeRunList.map((item) => item.ref)).toEqual([system.ref]);
    expect(store.runs[resumable.ref]).toEqual(resumable);

    applyPage([]);
    expect(store.realtimeRunList).toEqual([]);
    expect(store.runs[system.ref]).toEqual(system);
    store.clearOwnerState();
    expect(store.realtimeRunList).toEqual([]);
    expect(store.runs).toEqual({});
  });

  it("закрывает очередь и сбрасывает курсор при потере доступа к запускам", () => {
    const store = usePlatformStore();
    selectProjectRef(undefined);
    const gate = ownerGate();
    store.gates[gate.ref] = gate;
    store.ownerGateNextPageToken = "next";
    store.pendingGateCount = 1;
    store.applyRealtimeAvailability([], undefined);
    expect(store.gateList).toEqual([]);
    expect(store.ownerGateNextPageToken).toBeUndefined();
    expect(store.pendingGateCount).toBeUndefined();
  });

  it("обновляет выдачу файлов даже при прежнем размере и курсоре после переподключения", () => {
    const store = usePlatformStore();
    const scope = "prj_warehouse";
    selectProjectRef(scope);
    const page = { total: 102, page: { nextPageToken: "unchanged" } };
    store.markRealtimeSnapshot("ARTIFACT", scope, page);
    const first = store.realtimeSnapshot("ARTIFACT", scope);
    store.markRealtimeSnapshot("ARTIFACT", scope, page);
    const second = store.realtimeSnapshot("ARTIFACT", scope);
    expect(second?.artifactGeneration).toBeGreaterThan(
      first?.artifactGeneration ?? 0,
    );
    store.applyRealtimeAvailability([], scope);
    expect(store.realtimeSnapshot("ARTIFACT", scope)).toBeUndefined();
    store.markRealtimeSnapshot("ARTIFACT", scope, page);
    expect(
      store.realtimeSnapshot("ARTIFACT", scope)?.artifactGeneration,
    ).toBeGreaterThan(second?.artifactGeneration ?? 0);
  });

  it("unavailable помощника очищает page cache и rejoin scope", () => {
    const store = usePlatformStore();
    selectProjectRef(undefined);
    store.assistant = { ref: "ast_fixture" } as SystemAssistant;
    store.conversations.cnv_fixture = {
      ref: "cnv_fixture",
    } as AssistantConversation;
    store.assistantConversationNextPageToken = "ws-next";
    store.assistantRealtimeScopeKey = "";
    store.markRealtimeSnapshot("SYSTEM_ASSISTANT", undefined);
    store.applyRealtimeAvailability([], undefined);
    expect(store.assistant).toBeUndefined();
    expect(store.conversations).toEqual({});
    expect(store.assistantConversationNextPageToken).toBeUndefined();
    expect(store.assistantRealtimeScopeKey).toBeUndefined();
    expect(store.realtimeSnapshot("SYSTEM_ASSISTANT")).toBeUndefined();
  });
  it("не принимает чужой assistant pin через RUN или overview realtime cache", async () => {
    const store = usePlatformStore();
    const invalid: Run = {
      ...run(1),
      source: "SYSTEM_ASSISTANT",
      target: { ...run(1).target, type: "SYSTEM_ASSISTANT" },
      assistantPin: {
        scope: "PROJECT",
        organizationRef: "org_foreign",
        projectRef: "project_owner",
        profileRef: "asstp_fixture",
        conversationRef: "cnv_fixture",
        assistantRef: "agent_owner",
      },
    };
    expect(() =>
      store.applyPlatformSnapshot("RUN", undefined, {
        catalog: { runs: [invalid], gates: [] },
      }),
    ).toThrow("pin");
    expect(() =>
      store.applyPlatformSnapshot("AGENT", undefined, {
        catalog: { agents: [] },
        overview: {
          overview: {
            activeRuns: [invalid],
            pendingGates: [],
            recentArtifacts: [],
          },
        },
      }),
    ).toThrow("pin");
    getOverviewMock.mockResolvedValue({
      data: { activeRuns: [invalid], pendingGates: [], recentArtifacts: [] },
      error: undefined,
      response: new Response(null, { status: 200 }),
    });
    await store.loadOverview();
    expect(store.problems.overview).toBeDefined();
    expect(store.runs).toEqual({});
    expect(store.overview).toBeUndefined();
  });
  it("при подтверждении режима обновляет только открытый обзор текущего пользователя и проекта", async () => {
    const store = usePlatformStore();
    if (!store.bootstrap) throw new Error("Missing session fixture");
    const ready = ref(false);
    const projectRef = ref<string>();
    const visible = ref(true);
    const full = vi.spyOn(store, "refreshSupportOverview").mockResolvedValue();
    const update = vi.spyOn(store, "loadOverview").mockResolvedValue();
    const stop = watchSupportOverview(ready, projectRef, () => visible.value);
    try {
      ready.value = true;
      await nextTick();
      expect(full).not.toHaveBeenCalled();
      store.bootstrap.supportViewRef = "view_active";
      await nextTick();
      expect(full).toHaveBeenCalledWith(undefined);
      store.refreshSupportData("view_previous");
      await nextTick();
      expect(update).not.toHaveBeenCalled();
      store.refreshSupportData("view_active");
      await nextTick();
      expect(update).toHaveBeenCalledWith(undefined);
      visible.value = false;
      await nextTick();
      store.refreshSupportData("view_active");
      await nextTick();
      expect(update).toHaveBeenCalledTimes(1);
      projectRef.value = "project_synthetic";
      await nextTick();
      expect(full).toHaveBeenLastCalledWith(projectRef.value);
      visible.value = true;
      await nextTick();
      expect(update).toHaveBeenLastCalledWith(projectRef.value);
      store.refreshSupportData("view_active");
      await nextTick();
      expect(update).toHaveBeenCalledTimes(3);
      expect(full).toHaveBeenCalledTimes(2);
    } finally {
      stop();
    }
  });

  it.each([undefined, "project_synthetic"])(
    "проверяет недавние файлы режима просмотра в области %s отдельно от кэша и отклоняет поздний ответ",
    async (scope) => {
      const store = usePlatformStore();
      if (!store.bootstrap) throw new Error("Missing session fixture");
      store.bootstrap.supportViewRef = "view_active";
      selectProjectRef(scope);
      const previous = artifact("art_private", "project_synthetic");
      const shared = artifact("art_shared", "project_synthetic");
      const response = (recentArtifacts: Artifact[]) => ({
        data: { activeRuns: [], pendingGates: [], recentArtifacts },
        response: new Response(null, { status: 200 }),
      });
      const late = deferred<ReturnType<typeof response>>();
      getOverviewMock
        .mockResolvedValueOnce(response([previous, shared]))
        .mockReturnValueOnce(late.promise)
        .mockResolvedValueOnce(response([shared]));
      await store.loadOverview(scope);
      const old = store.loadOverview(scope);
      expect(store.overview?.recentArtifacts).toEqual([previous, shared]);
      await store.loadOverview(scope);
      late.resolve(response([previous, shared]));
      await old;
      expect(store.overview?.recentArtifacts).toEqual([shared]);
      expect(store.artifacts[previous.ref]).toBeUndefined();
      expect(getOverviewMock).toHaveBeenLastCalledWith(
        expect.objectContaining({
          query: scope ? { projectRef: scope } : {},
          cache: "no-store",
        }),
      );
      getOverviewMock.mockResolvedValueOnce({
        error: { status: 403, code: "FORBIDDEN", retryable: false },
        response: new Response(null, { status: 403 }),
      });
      await store.loadOverview(scope);
      expect(store.problems.overview).toBeDefined();
      expect(store.overview).toBeUndefined();
    },
  );

  it.each(["view", "project"])(
    "не применяет задержанный обзор при смене %s без следующего запроса",
    async (change) => {
      const store = usePlatformStore();
      if (!store.bootstrap) throw new Error("Missing session fixture");
      store.bootstrap.supportViewRef = "view_active";
      const late = deferred<unknown>();
      getOverviewMock.mockReturnValueOnce(late.promise);
      const old = store.loadOverview();
      if (change === "project") selectProjectRef("project_new");
      else store.bootstrap.supportViewRef = "view_new";
      late.resolve({
        data: {
          activeRuns: [],
          pendingGates: [],
          recentArtifacts: [artifact("art_private")],
        },
        response: new Response(null, { status: 200 }),
      });
      await old;
      expect(store.overview).toBeUndefined();
      expect(store.artifacts).toEqual({});
    },
  );

  describe("точность createdAt файла", () => {
    const projectRef = "project_synthetic";
    const second = "2027-01-01T14:59:18";
    const original: Artifact = {
      ...artifact("art_time", projectRef),
      createdAt: second + ".99594Z",
      nextActions: ["DOWNLOAD"],
    };
    const incoming = { ...original, createdAt: second + ".995940Z" };
    it.each([undefined, projectRef])(
      "сохраняет объект в каталоге %s между эквивалентными снимками, но не через удаление",
      (scope) => {
        selectProjectRef(scope);
        const store = usePlatformStore();
        const apply = (artifacts: Artifact[]) =>
          store.applyPlatformSnapshot("ARTIFACT", scope, {
            catalog: { artifacts },
          });
        const other = artifact("art_second", projectRef);
        apply([original, other]);
        const first = store.artifacts[original.ref];
        expect(first).toBeDefined();
        apply([other, incoming]);
        expect(store.artifacts[original.ref]).toBe(first);
        expect(first?.createdAt).toBe(second + ".99594Z");
        expect(incoming.createdAt).toBe(second + ".995940Z");
        apply([other]);
        expect(store.artifacts[original.ref]).toBeUndefined();
        apply([other, { ...incoming }]);
        expect(store.artifacts[original.ref]).not.toBe(first);
      },
    );

    it("сверяет обзор и адресное чтение с кэшем без переписывания ответов", async () => {
      const store = usePlatformStore();
      store.artifacts[original.ref] = original;
      const first = store.artifacts[original.ref];
      const active = run(1);
      const apply = (createdAt: string) =>
        store.applyPlatformSnapshot("PROJECT", undefined, {
          catalog: { projects: [], nextActions: [] },
          overview: {
            overview: {
              activeRuns: [{ ...active, createdAt }],
              pendingGates: [],
              recentArtifacts: [incoming],
            },
          },
        });
      apply(original.createdAt);
      expect(store.overview?.recentArtifacts[0]?.createdAt).toBe(
        incoming.createdAt,
      );
      expect(store.artifacts[original.ref]).toBe(first);
      const firstRun = store.runs[active.ref];
      apply(incoming.createdAt);
      expect(store.runs[active.ref]).not.toBe(firstRun);
      getArtifactMock.mockResolvedValueOnce({
        data: incoming,
        error: undefined,
        request: new Request("https://kodex.test/api/v1/artifacts/art_time"),
        response: new Response(null, { status: 200 }),
      });
      expect(await store.readArtifact(original.ref)).toBe(incoming);
      expect(store.artifacts[original.ref]).toBe(first);
    });

    it.each([
      ["2027-01-01T14:59:18.524070Z", "2027-01-01T14:59:18.52407Z", true],
      ["2024-02-29T23:59:59Z", "2024-02-29T23:59:59.000000000Z", true],
      [second + ".12345678Z", second + ".123456780Z", true],
      [second + ".123456780Z", second + ".123456781Z", false],
      [second + ".123456Z", second + ".123457Z", false],
      [second + ".1Z", second + ".1000000000Z", false],
      [second + ".1Z", second + ".100+00:00", false],
      [second + ".1Z", second + ".10Z\n", false],
      [second + ".1z", second + ".10z", false],
      ["2027-02-29T14:59:18.1Z", "2027-02-29T14:59:18.10Z", false],
      ["2027-01-01T24:00:00.1Z", "2027-01-01T24:00:00.10Z", false],
      [second + "Z", second + ".Z", false],
    ] as const)(
      "сопоставляет только канонические UTC-доли без округления %s и %s",
      (left, right, equal) => {
        const store = usePlatformStore();
        store.artifacts[original.ref] = { ...original, createdAt: left };
        const first = store.artifacts[original.ref];
        store.applyPlatformSnapshot("ARTIFACT", undefined, {
          catalog: { artifacts: [{ ...original, createdAt: right }] },
        });
        expect(store.artifacts[original.ref] === first).toBe(equal);
      },
    );

    it.each([
      { nextActions: [] },
      { version: 2 },
      { currentRevisionRef: "rev_other" },
      { digest: "other" },
      { scanState: "QUARANTINED" },
      { projectRef: "project_other" },
      { previewAvailable: false },
      { agentBindings: ["agt_other"] },
      { deletedAt: second + ".995940Z" },
    ])("не скрывает разницу в остальных полях %o", (change) => {
      const store = usePlatformStore();
      const previous =
        "deletedAt" in change
          ? { ...original, deletedAt: original.createdAt }
          : original;
      store.artifacts[original.ref] = previous;
      const first = store.artifacts[original.ref];
      const updated = { ...incoming, ...change };
      store.applyPlatformSnapshot("ARTIFACT", undefined, {
        catalog: { artifacts: [updated] },
      });
      expect(store.artifacts[original.ref]).not.toBe(first);
      expect(store.artifacts[original.ref]).toEqual(updated);
    });

    it("событие файла явно заменяет равный объект", () => {
      const store = usePlatformStore();
      const event = runEvent(2);
      store.graphs[event.runRef] = {
        runRef: event.runRef,
        sequence: 1,
        revision: 1,
        nodes: [],
        edges: [],
      };
      store.artifacts[original.ref] = original;
      const first = store.artifacts[original.ref];
      expect(
        store.applyRunEvent({
          ...event,
          type: "ARTIFACT_AVAILABLE",
          artifactRef: incoming.ref,
          artifact: incoming,
        }),
      ).toBe("applied");
      expect(store.artifacts[original.ref]).not.toBe(first);
      expect(store.artifacts[original.ref]?.createdAt).toBe(incoming.createdAt);
    });
  });
  it("не читает artifact без bootstrap и не кеширует чужой exact ref", async () => {
    const store = usePlatformStore();
    store.bootstrap = undefined;
    await expect(store.readArtifact("art_expected")).rejects.toThrow("anchor");
    expect(getArtifactMock).not.toHaveBeenCalled();
    store.bootstrap = { organizationRef: "org_synthetic" } as BootstrapState;
    getArtifactMock.mockResolvedValue({
      data: artifact("art_foreign", "project_synthetic"),
      error: undefined,
      response: new Response(null, { status: 200 }),
    });
    await expect(store.readArtifact("art_expected")).rejects.toThrow(
      "identity",
    );
    expect(store.artifacts).toEqual({});
  });
  it.each([403, 404])(
    "после отказа %i удаляет файл из каталога, обзора и поиска и отбрасывает запоздалый ответ",
    async (status) => {
      const store = usePlatformStore();
      const previous = artifact("art_private", "project_synthetic");
      const shared = artifact("art_shared", "project_synthetic");
      store.artifacts[previous.ref] = previous;
      store.artifacts[shared.ref] = shared;
      store.overview = {
        recentArtifacts: [previous, shared],
        projectCount: 1,
        agentCount: 0,
        activeRunCount: 0,
        pendingGateCount: 0,
        activeRuns: [],
        pendingGates: [],
      };
      store.searchResults = [
        { ...searchResult(previous.ref), kind: "ARTIFACT" },
      ];
      store.searchTotal = 1;
      const success = {
        data: previous,
        error: undefined,
        request: new Request("https://kodex.test/api/v1/artifacts/art_private"),
        response: new Response(null, { status: 200 }),
      };
      const pending = deferred<typeof success>();
      getArtifactMock
        .mockReturnValueOnce(pending.promise)
        .mockResolvedValueOnce({
          data: undefined,
          error: {
            type: "about:blank",
            title: "Unavailable",
            code: status === 404 ? "NOT_FOUND" : "FORBIDDEN",
            status,
            correlationId: "file-removed",
            retryable: false,
          },
          response: new Response(null, { status }),
        });
      const old = store.readArtifact(previous.ref);
      await expect(store.readArtifact(previous.ref)).rejects.toMatchObject({
        status,
      });
      pending.resolve(success);
      await expect(old).rejects.toMatchObject({ status: 404 });
      expect(store.artifacts).toEqual({ [shared.ref]: shared });
      expect(store.overview.recentArtifacts).toEqual([shared]);
      expect(store.searchResults).toEqual([]);
      expect(store.searchTotal).toBe(0);
      getArtifactMock.mockResolvedValueOnce(success);
      await expect(store.readArtifact(previous.ref)).resolves.toEqual(previous);
    },
  );

  it("не кеширует поздний artifact после смены owner lifetime", async () => {
    const store = usePlatformStore();
    store.bootstrap = { organizationRef: "org_synthetic" } as BootstrapState;
    const value = artifact("art_expected", "project_synthetic");
    let resolve!: (result: {
      data: Artifact;
      error: undefined;
      request: Request;
      response: Response;
    }) => void;
    getArtifactMock.mockReturnValue(
      new Promise<{
        data: Artifact;
        error: undefined;
        request: Request;
        response: Response;
      }>((ready) => {
        resolve = ready;
      }),
    );
    const reading = store.readArtifact(value.ref);
    resetOwnerRequests();
    resolve({
      data: value,
      error: undefined,
      request: new Request("https://kodex.test/api/v1/artifacts/art_expected"),
      response: new Response(null, { status: 200 }),
    });
    await expect(reading).rejects.toThrow("Owner context changed");
    expect(store.artifacts).toEqual({});
  });
  beforeEach(() => {
    setActivePinia(createPinia());
    usePlatformStore().bootstrap = {
      organizationRef: "org_synthetic",
    } as BootstrapState;
    listProjectsMock.mockReset();
    updateProjectMock.mockReset();
    updateOwnerInstructionsMock.mockReset();
    getOverviewMock.mockReset();
    getAdministrationMock.mockReset();
    listOwnerGatesMock.mockReset().mockResolvedValue({
      data: { items: [], total: 0 },
      response: new Response(null, { status: 200 }),
    });
    for (const mock of [
      searchPlatformMock,
      listAuditEventsMock,
      getRunGraphMock,
      listRunEventsMock,
      listRunsMock,
      commandRunMock,
      createRunMock,
      listAgentInstructionVersionsMock,
      downloadArtifactMock,
      changeArtifactBindingMock,
      listAgentsMock,
      getAgentMock,
      getArtifactMock,
      getArtifactImpactMock,
      deleteArtifactMock,
      createIntegrationConnectionMock,
      configureIntegrationConnectionCredentialMock,
      updateIntegrationConnectionMock,
      deleteIntegrationConnectionMock,
      listIntegrationDefinitionsMock,
      listIntegrationConnectionsMock,
      uploadArtifactMock,
      uploadOrganizationArtifactMock,
    ]) {
      mock.mockReset();
    }
    selectProjectRef(undefined);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  describe("открытый сотрудник за первой страницей каталога", () => {
    const projectRef = "project_one";
    const agent = (index: number, version = 1) =>
      ({ ref: `agent_${String(index)}`, projectRef, version }) as Agent;
    const target = agent(51);
    const agents = Array.from({ length: 50 }, (_, index) => agent(index + 1));
    const catalog = { agents, page: { nextPageToken: "page_two" } };
    const exact = (data: Agent) => ({ data, response: new Response() });
    function open() {
      selectProjectRef(projectRef);
      const store = usePlatformStore();
      store.agents[target.ref] = target;
      store.agents.agent_52 = agent(52);
      store.instructionVersions[target.ref] = [];
      const close = store.trackAgentDetail(projectRef, target.ref);
      return { store, close };
    }

    it("перечитывает только 51-го и сохраняет карточку до точного ответа", async () => {
      const { store } = open();
      const request = deferred<ReturnType<typeof exact>>();
      getAgentMock.mockReturnValueOnce(request.promise);
      store.applyPlatformSnapshot("INSTRUCTIONS", projectRef, { catalog });
      expect(store.agents[target.ref]).toEqual(target);
      expect(store.agents.agent_52).toBeUndefined();
      expect(getAgentMock).toHaveBeenCalledExactlyOnceWith({
        path: { agentRef: target.ref },
        signal: expect.any(AbortSignal) as AbortSignal,
      });
      request.resolve(exact(agent(51, 2)));
      await vi.waitFor(() =>
        expect(store.agents[target.ref]).toEqual(agent(51, 2)),
      );
      expect(
        store.realtimeSnapshot("INSTRUCTIONS", projectRef)?.nextPageToken,
      ).toBe("page_two");
    });

    it.each([403, 404, "wrong-project", "wrong-agent"] as const)(
      "закрывает карточку и очищает версии после ответа %s",
      async (outcome) => {
        const { store } = open();
        getAgentMock.mockResolvedValueOnce(
          typeof outcome === "number"
            ? {
                error: { code: "NOT_FOUND" },
                response: new Response(null, { status: outcome }),
              }
            : exact(
                outcome === "wrong-project"
                  ? { ...target, projectRef: "project_other" }
                  : agent(52),
              ),
        );
        store.applyPlatformSnapshot("AGENT", projectRef, { catalog });
        await vi.waitFor(() => expect(store.problems.agent).toBeDefined());
        expect(store.agents[target.ref]).toBeUndefined();
        expect(store.agents.agent_52).toBeUndefined();
        expect(store.instructionVersions[target.ref]).toBeUndefined();
        expect(getAgentMock).toHaveBeenCalledTimes(1);
      },
    );

    it("не перечитывает видимую запись и не восстанавливает отсутствующую в полном каталоге", () => {
      const { store } = open();
      store.applyPlatformSnapshot("AGENT", projectRef, {
        catalog: { ...catalog, agents: [agent(51, 2)] },
      });
      expect(store.agents[target.ref]).toEqual(agent(51, 2));
      store.applyPlatformSnapshot("AGENT", projectRef, { catalog: { agents } });
      expect(store.agents[target.ref]).toBeUndefined();
      expect(store.instructionVersions[target.ref]).toBeUndefined();
      expect(getAgentMock).not.toHaveBeenCalled();
    });

    it("не возвращает старые данные сотрудника через запоздалый каталог и историю", async () => {
      const { store } = open();
      const page = deferred<unknown>();
      const history = deferred<unknown>();
      listAgentsMock.mockReturnValueOnce(page.promise);
      listAgentInstructionVersionsMock.mockReturnValueOnce(history.promise);
      const oldPage = store.loadAgents(projectRef);
      const oldVersions = store.loadInstructionVersions(target.ref);
      getAgentMock.mockResolvedValueOnce({
        error: { code: "FORBIDDEN" },
        response: new Response(null, { status: 403 }),
      });
      store.applyPlatformSnapshot("AGENT", projectRef, { catalog });
      await vi.waitFor(() => expect(store.problems.agent?.status).toBe(403));
      page.resolve({ data: { items: [target] }, response: new Response() });
      history.resolve({
        data: { items: [{ ref: "version_old" }] },
        response: new Response(),
      });
      await Promise.all([oldPage, oldVersions]);
      expect(store.agents[target.ref]).toBeUndefined();
      expect(store.instructionVersions[target.ref]).toBeUndefined();
    });

    it.each(["отзыв", "выход", "маршрут", "новый снимок"])(
      "поздний успех не возвращает карточку после изменения контекста (%s)",
      async (reason) => {
        vi.useFakeTimers();
        const { store, close } = open();
        const request = deferred<ReturnType<typeof exact>>();
        getAgentMock.mockReturnValueOnce(request.promise);
        store.applyPlatformSnapshot("AGENT", projectRef, { catalog });
        expect(getAgentMock).toHaveBeenCalledOnce();
        if (reason === "отзыв") store.applyRealtimeAvailability([], projectRef);
        if (reason === "выход") store.clearOwnerState();
        if (reason === "маршрут") close();
        if (reason === "новый снимок")
          store.applyPlatformSnapshot("AGENT", projectRef, {
            catalog: { agents },
          });
        request.resolve(exact(agent(51, 2)));
        await vi.advanceTimersByTimeAsync(0);
        expect(store.agents[target.ref]).toBeUndefined();
      },
    );
  });

  it("новый scope запускает отдельный resync, не ожидая старую отменённую очередь", async () => {
    vi.useFakeTimers();
    const { resetOwnerRequests } = await import("@/shared/api/owner-lifetime");
    const old = deferred<{ data: RunPage; response: Response }>();
    const fresh = deferred<{ data: RunPage; response: Response }>();
    listRunsMock
      .mockReturnValueOnce(old.promise)
      .mockReturnValueOnce(fresh.promise);
    const store = usePlatformStore();
    const first = store.reloadPlatformState().catch(() => undefined);
    await vi.advanceTimersByTimeAsync(0);
    expect(listRunsMock).toHaveBeenCalledTimes(1);
    expect(listProjectsMock).not.toHaveBeenCalled();
    resetOwnerRequests();
    const second = store.reloadPlatformState().catch(() => undefined);
    await vi.advanceTimersByTimeAsync(0);
    expect(listRunsMock).toHaveBeenCalledTimes(2);
    fresh.resolve({
      data: { items: [{ ...run(2), ref: "run_fresh" }], total: 1 },
      response: new Response(null, { status: 200 }),
    });
    await vi.runAllTimersAsync();
    await second;
    expect(store.runs.run_fresh).toBeDefined();
    old.resolve({
      data: { items: [{ ...run(1), ref: "run_stale" }], total: 1 },
      response: new Response(null, { status: 200 }),
    });
    await vi.runAllTimersAsync();
    await first;
    expect(store.runs.run_fresh).toBeDefined();
    expect(store.runs.run_stale).toBeUndefined();
  });

  it("обновляет проектное событие без предзагрузки первой сотни проектов", async () => {
    getOverviewMock.mockResolvedValue({
      data: { activeRuns: [], pendingGates: [], recentArtifacts: [] },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    await store.reloadPlatformKind("PROJECT");

    expect(getOverviewMock).toHaveBeenCalledTimes(1);
    expect(listProjectsMock).not.toHaveBeenCalled();
    expect(listOwnerGatesMock).toHaveBeenCalledWith(
      expect.objectContaining({ query: { states: ["OPEN"], pageSize: 1 } }),
    );
  });

  it("возвращает только разрешённые ответы после свежей сверки, начатой после отзыва", async () => {
    const store = usePlatformStore();
    const gate: OwnerGate = {
      ...ownerGate(),
      allowedDecisions: ["CANCEL", "REJECT"],
      nextActions: ["RESOLVE_GATE"],
      reworkPlan: {
        schema: "kodex.workflow-upstream-rework-preview.v1",
        sourceStepKey: "review",
        sourceAttempt: 1,
        authors: [],
        rechecks: [],
        blockReason: "WORKFLOW_IRREVERSIBLE_EFFECT_REPAIR_REQUIRED",
      },
    };
    const reply = {
      data: { items: [gate], total: 1 },
      response: new Response(null, { status: 200 }),
    };
    const delayed = createDeferred<typeof reply>();
    store.gates[gate.ref] = gate;
    listOwnerGatesMock
      .mockReturnValueOnce(delayed.promise)
      .mockResolvedValueOnce({
        ...reply,
        data: { items: [{ ...gate, ref: "gate_other" }, gate], total: 2 },
      });
    const old = store.loadGates(gate.projectRef, gate.runRef);
    store.gates[gate.ref] = { ...gate, nextActions: [] };
    delayed.resolve(reply);
    await old;
    expect(store.gateRestrictions.restrict(gate).nextActions).toEqual([]);
    store.gates[gate.ref] = { ...gate, nextActions: [] };
    await store.loadGates(gate.projectRef, gate.runRef);
    expect(listOwnerGatesMock).toHaveBeenLastCalledWith(
      expect.objectContaining({ cache: "no-store" }),
    );
    expect(store.gateRestrictions.restrict(gate).allowedDecisions).toEqual([
      "CANCEL",
      "REJECT",
    ]);
    const stale: OwnerGate = {
      ...gate,
      allowedDecisions: ["APPROVE", "CANCEL"],
      reworkPlan: undefined,
    };
    if (!gate.reworkPlan) throw new Error("Missing synthetic rework plan");
    const oldPlan = { ...gate.reworkPlan, blockReason: undefined };
    const previous = { ...stale, reworkPlan: oldPlan };
    expect(store.gateRestrictions.restrict(previous).allowedDecisions).toEqual([
      "CANCEL",
    ]);
    store.clearOwnerState();
    expect(store.gateRestrictions.restrict(previous)).toBe(previous);
  });

  it("сохраняет ссылки на одинаковые данные realtime и применяет изменения прав при той же версии", () => {
    const store = usePlatformStore();
    const scope = selectedProjectRef();
    const snapshot = (
      nextActions: IntegrationConnection["nextActions"] = ["EDIT"],
    ) => ({
      definitions: {
        definitions: [integrationDefinition()],
        coreReady: true,
        nextActions: ["CREATE_CONNECTION"],
        page: {},
      },
      connections: {
        connections: [{ ...integrationConnection(1), nextActions }],
        page: {},
      },
    });
    store.applyPlatformSnapshot("INTEGRATION_CONNECTION", scope, snapshot());
    const connection = store.connections.connection_github;
    const definition = store.definitions.github;
    const catalog = store.realtimeSnapshot("INTEGRATION_CONNECTION", scope);
    const revision = store.integrationRealtimeRevision;
    store.applyPlatformSnapshot("INTEGRATION_CONNECTION", scope, snapshot());
    expect(store.connections.connection_github).toBe(connection);
    expect(store.definitions.github).toBe(definition);
    expect(store.realtimeSnapshot("INTEGRATION_CONNECTION", scope)).toBe(
      catalog,
    );
    expect(store.integrationRealtimeRevision).toBe(revision);
    store.applyPlatformSnapshot("INTEGRATION_CONNECTION", scope, snapshot([]));
    expect(store.connections.connection_github?.nextActions).toEqual([]);
    expect(store.definitions.github).toBe(definition);
    expect(store.integrationRealtimeRevision).toBe(revision + 1);
  });

  it("читает точный счётчик решений без материализации первой сотни", async () => {
    listOwnerGatesMock.mockResolvedValueOnce({
      data: { items: [ownerGate()], total: 17 },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    await store.loadPendingGateCount();

    expect(store.pendingGateCount).toBe(17);
    expect(store.gateList).toEqual([]);
    expect(store.gateCatalogRevision).toBe(1);
    expect(listOwnerGatesMock).toHaveBeenCalledWith(
      expect.objectContaining({ query: { states: ["OPEN"], pageSize: 1 } }),
    );
  });

  it("отвергает противоречивую страницу счётчика решений", async () => {
    listOwnerGatesMock
      .mockResolvedValueOnce({
        data: { items: [ownerGate()], total: 17 },
        response: new Response(null, { status: 200 }),
      })
      .mockResolvedValueOnce({
        data: { items: [], total: 17 },
        response: new Response(null, { status: 200 }),
      });
    const store = usePlatformStore();

    await store.loadPendingGateCount();
    expect(store.pendingGateCount).toBe(17);
    await store.loadPendingGateCount();

    expect(store.pendingGateCount).toBeUndefined();
    expect(store.gateCatalogRevision).toBe(1);
    expect(store.problems.gateCount).toBeDefined();
  });

  it("догружает решения запуска по курсору без неподдерживаемого runRef-фильтра", async () => {
    const other = { ...ownerGate(), ref: "gate_other", runRef: "run_other" };
    const target = ownerGate();
    listOwnerGatesMock
      .mockResolvedValueOnce({
        data: { items: [other], total: 2, nextPageToken: "gate-page-2" },
        response: new Response(null, { status: 200 }),
      })
      .mockResolvedValueOnce({
        data: { items: [target], total: 2, nextPageToken: "" },
        response: new Response(null, { status: 200 }),
      });
    const store = usePlatformStore();

    await store.loadGates("project_synthetic", "run_synthetic");

    expect(store.gates.gate_synthetic).toEqual(target);
    expect(store.problems.gates).toBeUndefined();
    expect(listOwnerGatesMock).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({
        query: { projectRef: "project_synthetic", pageSize: 100 },
      }),
    );
    expect(listOwnerGatesMock).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({
        query: {
          projectRef: "project_synthetic",
          pageSize: 100,
          pageToken: "gate-page-2",
        },
      }),
    );
  });

  it("не применяет неполный список при повторном курсоре решений", async () => {
    listOwnerGatesMock.mockResolvedValue({
      data: { items: [ownerGate()], total: 2, nextPageToken: "same-page" },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    await store.loadGates("project_synthetic", "run_synthetic");

    expect(listOwnerGatesMock).toHaveBeenCalledTimes(2);
    expect(store.gateList).toEqual([]);
    expect(store.problems.gates).toBeDefined();
  });

  it("не позволяет старому HTTP response перезаписать новый", async () => {
    const oldResponse = deferred<ReturnType<typeof response>>();
    const newResponse = deferred<ReturnType<typeof response>>();
    listProjectsMock
      .mockReturnValueOnce(oldResponse.promise)
      .mockReturnValueOnce(newResponse.promise);
    const store = usePlatformStore();

    const oldRequest = store.loadProjects();
    const newRequest = store.loadProjects();
    newResponse.resolve(response([project("project_new", 2)]));
    await newRequest;
    oldResponse.resolve(response([project("project_old")]));
    await oldRequest;

    expect(store.projectList.map((item) => item.ref)).toEqual(["project_new"]);
    expect(store.loading.projects).toBe(false);
  });

  it("не позволяет старому ответу поиска перезаписать новый", async () => {
    const oldResponse = deferred<ReturnType<typeof searchResponse>>();
    const newResponse = deferred<ReturnType<typeof searchResponse>>();
    searchPlatformMock
      .mockReturnValueOnce(oldResponse.promise)
      .mockReturnValueOnce(newResponse.promise);
    const store = usePlatformStore();

    const oldRequest = store.search("old result");
    const newRequest = store.search("new result");
    newResponse.resolve(searchResponse([searchResult("project_new")]));
    await newRequest;
    oldResponse.resolve(searchResponse([searchResult("project_old")]));
    await oldRequest;

    expect(store.searchResults.map((item) => item.ref)).toEqual([
      "project_new",
    ]);
    expect(store.loading.search).toBe(false);
  });

  it.each(["first", "more"])(
    "после отзыва файла отбрасывает поздний ответ %s и одним запросом перепроверяет весь поиск",
    async (page) => {
      vi.useFakeTimers();
      const store = usePlatformStore();
      const old = deferred<ReturnType<typeof searchResponse>>();
      const hidden = {
        ...searchResult("art_private"),
        kind: "ARTIFACT" as const,
      };
      const allowed = searchResult("project_allowed");
      if (page === "more") {
        searchPlatformMock.mockResolvedValueOnce(
          searchResponse([hidden], "next", 2),
        );
        await store.search("отчёт", 7);
      }
      searchPlatformMock
        .mockReturnValueOnce(old.promise)
        .mockResolvedValueOnce(searchResponse([allowed]));
      const request =
        page === "first" ? store.search("отчёт", 7) : store.loadMoreSearch(9);
      const before = searchPlatformMock.mock.calls.length;
      for (let i = 0; i < 4; i++)
        store.applyPlatformSnapshot("ARTIFACT", undefined, {
          catalog: { artifacts: [], total: 120 },
        });
      expect(store.searchResults).toEqual([]);
      expect(store.searchNextPageToken).toBeUndefined();
      expect(store.searchTotal).toBe(0);
      await vi.advanceTimersByTimeAsync(500);
      expect(searchPlatformMock).toHaveBeenCalledTimes(before + 1);
      expect(searchPlatformMock).toHaveBeenLastCalledWith(
        expect.objectContaining({ query: { query: "отчёт", limit: 7 } }),
      );
      old.resolve(
        searchResponse(
          [page === "first" ? hidden : searchResult("project_late")],
          undefined,
          2,
        ),
      );
      await request;
      expect(store.searchResults).toEqual([allowed]);
      expect(store.searchTotal).toBe(1);
      expect(store.problems.searchMore).toBeUndefined();
    },
  );

  it("не прерывает поиск по другим видам и очищает выдачу при утрате подписок", async () => {
    vi.useFakeTimers();
    const store = usePlatformStore();
    const agent = { ...searchResult("agent_allowed"), kind: "AGENT" as const };
    searchPlatformMock
      .mockResolvedValueOnce(searchResponse([agent]))
      .mockResolvedValueOnce(searchResponse([]));
    await store.search("сотрудник");
    store.applyPlatformSnapshot("ARTIFACT", undefined, {
      catalog: { artifacts: [] },
    });
    expect(store.searchResults).toEqual([agent]);
    store.applyRealtimeAvailability([], undefined);
    expect(store.searchResults).toEqual([]);
    await vi.advanceTimersByTimeAsync(500);
    expect(store.searchResults).toEqual([]);
    expect(searchPlatformMock).toHaveBeenCalledTimes(2);
  });

  it.each(["scope", "close", "owner"])(
    "не повторяет поиск после смены контекста %s",
    async (mode) => {
      vi.useFakeTimers();
      const store = usePlatformStore();
      searchPlatformMock.mockResolvedValueOnce(
        searchResponse([searchResult("project_private")]),
      );
      await store.search("материалы");
      store.applyPlatformSnapshot("PROJECT", undefined, {
        catalog: { projects: [] },
      });
      if (mode === "scope") selectProjectRef("project_new");
      if (mode === "close") store.cancelSearch();
      if (mode === "owner") resetOwnerRequests();
      await vi.advanceTimersByTimeAsync(500);
      expect(searchPlatformMock).toHaveBeenCalledOnce();
      expect(store.searchResults).toEqual([]);
    },
  );

  it.each([
    { kind: "AGENT", catalog: { agents: [] } },
    { kind: "WORKFLOW", catalog: { workflows: [] } },
    { kind: "RUN", catalog: { runs: [], gates: [], gatesPage: {} } },
  ] as const)(
    "перепроверяет выдачу $kind после обновления ресурса",
    async ({ kind, catalog }) => {
      vi.useFakeTimers();
      const store = usePlatformStore();
      searchPlatformMock
        .mockResolvedValueOnce(
          searchResponse([{ ...searchResult("private_resource"), kind }]),
        )
        .mockResolvedValueOnce(searchResponse([]));
      await store.search("объект");
      store.applyPlatformSnapshot(kind, undefined, { catalog });
      expect(store.searchResults).toEqual([]);
      await vi.advanceTimersByTimeAsync(500);
      expect(searchPlatformMock).toHaveBeenCalledTimes(2);
    },
  );

  it("при просмотре участника перепроверяет только незакрытый поиск текущего режима", async () => {
    vi.useFakeTimers();
    const store = usePlatformStore();
    if (!store.bootstrap) throw new Error("Missing session fixture");
    store.bootstrap.supportViewRef = "view_active";
    const run = { ...searchResult("run_private"), kind: "RUN" as const };
    searchPlatformMock
      .mockResolvedValueOnce(searchResponse([run]))
      .mockResolvedValueOnce(searchResponse([]));
    await store.search("проверка");
    store.refreshSupportData("view_previous");
    expect(store.supportVerification).toBe(0);
    expect(store.searchResults).toEqual([run]);
    store.refreshSupportData("view_active");
    expect(store.supportVerification).toBe(1);
    expect(store.searchResults).toEqual([]);
    await vi.advanceTimersByTimeAsync(500);
    store.cancelSearch();
    store.refreshSupportData("view_active");
    expect(store.supportVerification).toBe(2);
    await vi.advanceTimersByTimeAsync(500);
    expect(searchPlatformMock).toHaveBeenCalledTimes(2);
  });

  it("дозагружает глобальный поиск по cursor с новым измеренным размером", async () => {
    searchPlatformMock
      .mockResolvedValueOnce(
        searchResponse([searchResult("project_first")], "cursor_next", 3),
      )
      .mockResolvedValueOnce(
        searchResponse(
          [searchResult("project_second"), searchResult("project_third")],
          undefined,
          3,
        ),
      );
    const store = usePlatformStore();

    await store.search("marketplace", 7);
    expect(store.searchNextPageToken).toBe("cursor_next");
    expect(store.searchTotal).toBe(3);
    expect(searchPlatformMock).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({
        query: { query: "marketplace", limit: 7 },
      }),
    );

    await store.loadMoreSearch(13);
    expect(searchPlatformMock).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({
        query: {
          query: "marketplace",
          limit: 13,
          pageToken: "cursor_next",
        },
      }),
    );
    expect(store.searchResults.map((item) => item.ref)).toEqual([
      "project_first",
      "project_second",
      "project_third",
    ]);
    expect(store.searchNextPageToken).toBeUndefined();
  });

  it("заменяет authoritative collection и удаляет исчезнувший ресурс", async () => {
    listProjectsMock
      .mockResolvedValueOnce(
        response([project("project_first"), project("project_second")]),
      )
      .mockResolvedValueOnce(response([project("project_second", 2)]));
    const store = usePlatformStore();

    await store.loadProjects();
    await store.loadProjects();

    expect(Object.keys(store.projects)).toEqual(["project_second"]);
    expect(store.projects.project_second?.version).toBe(2);
  });

  it("обновляет список запусков по authoritative readback без замены существующего объекта", async () => {
    const first = run(1);
    const second = run(2);
    const runResponse = (
      items: Run[],
    ): { data: RunPage; response: Response } => ({
      data: { items, total: items.length },
      response: new Response(null, { status: 200 }),
    });
    listRunsMock
      .mockResolvedValueOnce(runResponse([first]))
      .mockResolvedValueOnce(runResponse([second]));
    const store = usePlatformStore();

    await store.loadRuns("project_owner");
    const original = store.runs.run_consistent01;
    await store.loadRuns("project_owner");

    expect(listRunsMock).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({
        query: { projectRef: "project_owner", pageSize: 6 },
      }),
    );
    expect(store.runs.run_consistent01).toBe(original);
    expect(store.runs.run_consistent01?.version).toBe(2);
    expect(store.runs.run_consistent01?.state).toBe("WAITING_HUMAN");
  });

  it("не удаляет подробно загруженный Run из-за короткой сводной страницы", async () => {
    const detail = run(3);
    const summary = { ...run(1), ref: "run_summary01" };
    listRunsMock.mockResolvedValue({
      data: { items: [summary], total: 8, nextPageToken: "next-page" },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();
    store.runs[detail.ref] = detail;

    await store.loadRuns("project_owner");

    expect(store.runs[detail.ref]).toEqual(detail);
    expect(store.runs[summary.ref]).toEqual(summary);
  });

  it("передаёт поиск аудита авторитетному owner API", async () => {
    listAuditEventsMock.mockResolvedValue({
      data: { items: [], nextPageToken: "" },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    await store.loadAudit("project_sales", "Квартальный отчёт", 20);

    expect(listAuditEventsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        query: {
          projectRef: "project_sales",
          query: "Квартальный отчёт",
          includeTechnical: true,
          pageSize: 20,
        },
      }),
    );
  });

  it("передаёт точную ссылку ресурса для аудита решения", async () => {
    listAuditEventsMock.mockResolvedValue({
      data: { items: [], nextPageToken: "" },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    await store.loadAudit("project_sales", "", 20, "gat_review01");

    expect(listAuditEventsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        query: {
          projectRef: "project_sales",
          resourceRef: "gat_review01",
          includeTechnical: true,
          pageSize: 20,
        },
      }),
    );
  });

  it("добавляет audit cursor-страницу без повторов и зацикливания", async () => {
    const first = auditEvent("aud_first_page", "2026-08-31T12:00:00Z");
    const second = auditEvent("aud_second_page", "2026-08-31T11:00:00Z");
    listAuditEventsMock
      .mockResolvedValueOnce({
        data: { items: [first], nextPageToken: "audit-page-2" },
        response: new Response(null, { status: 200 }),
      })
      .mockResolvedValueOnce({
        data: { items: [first, second], nextPageToken: "audit-page-2" },
        response: new Response(null, { status: 200 }),
      });
    const store = usePlatformStore();

    await store.loadAudit("project_sales", " Квартальный отчёт ", 10);
    await Promise.all([
      store.loadMoreAudit("project_sales", " Квартальный отчёт ", 10),
      store.loadMoreAudit("project_sales", " Квартальный отчёт ", 10),
    ]);

    expect(listAuditEventsMock).toHaveBeenCalledTimes(2);
    expect(listAuditEventsMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        query: {
          projectRef: "project_sales",
          query: "Квартальный отчёт",
          includeTechnical: true,
          pageSize: 10,
          pageToken: "audit-page-2",
        },
      }),
    );
    expect(store.auditEvents.map((event) => event.ref)).toEqual([
      first.ref,
      second.ref,
    ]);
    expect(store.auditNextPageToken).toBeUndefined();
  });

  it("продолжает audit cursor после изменения адаптивного размера страницы", async () => {
    const first = auditEvent("aud_before_resize", "2026-08-31T12:00:00Z");
    const second = auditEvent("aud_after_resize", "2026-08-31T11:00:00Z");
    listAuditEventsMock
      .mockResolvedValueOnce({
        data: { items: [first], nextPageToken: "audit-page-after-resize" },
        response: new Response(null, { status: 200 }),
      })
      .mockResolvedValueOnce({
        data: { items: [second], nextPageToken: "" },
        response: new Response(null, { status: 200 }),
      });
    const store = usePlatformStore();

    await store.loadAudit("project_sales", "отчёт", 10);
    await store.loadMoreAudit("project_sales", "отчёт", 23);

    expect(listAuditEventsMock).toHaveBeenCalledTimes(2);
    expect(listAuditEventsMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        query: {
          projectRef: "project_sales",
          query: "отчёт",
          includeTechnical: true,
          pageSize: 23,
          pageToken: "audit-page-after-resize",
        },
      }),
    );
    expect(store.auditEvents.map((event) => event.ref)).toEqual([
      first.ref,
      second.ref,
    ]);
    expect(store.auditNextPageToken).toBeUndefined();
  });

  it("передаёт owner API режим исключения технических событий", async () => {
    listAuditEventsMock.mockResolvedValue({
      data: { items: [], nextPageToken: "" },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    await store.loadAudit("project_sales", "", 20, "", false);

    expect(listAuditEventsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        query: {
          projectRef: "project_sales",
          includeTechnical: false,
          pageSize: 20,
        },
      }),
    );
  });

  it("собирает опубликованные revisions инструкций из bounded pages", async () => {
    listAgentInstructionVersionsMock
      .mockResolvedValueOnce({
        data: {
          items: [
            {
              ref: "ins_2",
              version: 2,
              revision: 2,
              state: "PUBLISHED",
              content: "Вторая",
              validationMessages: [],
              createdAt: "2026-08-27T00:00:00Z",
            },
          ],
          nextPageToken: "2",
        },
        response: new Response(null, { status: 200 }),
      })
      .mockResolvedValueOnce({
        data: {
          items: [
            {
              ref: "ins_1",
              version: 1,
              revision: 1,
              state: "PUBLISHED",
              content: "Первая",
              validationMessages: [],
              createdAt: "2026-08-26T00:00:00Z",
            },
          ],
        },
        response: new Response(null, { status: 200 }),
      });
    const store = usePlatformStore();

    await store.loadInstructionVersions("agt_owner");

    expect(
      store.instructionVersions.agt_owner?.map((item) => item.ref),
    ).toEqual(["ins_2", "ins_1"]);
    expect(listAgentInstructionVersionsMock).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({ query: { pageSize: 100, pageToken: "2" } }),
    );
  });

  it("загружает Run и граф из одного snapshot и не принимает более новые события", async () => {
    const workspace: RunWorkspace = {
      run: run(2),
      graph: {
        runRef: "run_consistent01",
        revision: 2,
        sequence: 2,
        nodes: [],
        edges: [],
      },
    };
    getRunGraphMock.mockResolvedValue({
      data: workspace,
      response: new Response(null, { status: 200 }),
    });
    listRunEventsMock.mockResolvedValue({
      data: {
        items: [runEvent(1), runEvent(2), runEvent(3)],
        currentSequence: 3,
        complete: true,
      },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    await store.loadRun("run_consistent01");

    expect(store.runs.run_consistent01).toEqual(workspace.run);
    expect(store.graphs.run_consistent01).toEqual(workspace.graph);
    expect(Object.keys(store.events.run_consistent01 ?? {})).toEqual([
      "1",
      "2",
    ]);
  });

  it("сохраняет обе истории при параллельных чтениях разных root run", async () => {
    const first = deferred<{ data: RunWorkspace; response: Response }>();
    const second = deferred<{ data: RunWorkspace; response: Response }>();
    getRunGraphMock
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);
    listRunEventsMock.mockImplementation(
      (options: { path: { runRef: string } }) => ({
        data: {
          items: [
            {
              ...runEvent(1),
              runRef: options.path.runRef,
              run: { ...runEvent(1).run, ref: options.path.runRef },
            },
          ],
          currentSequence: 1,
          complete: true,
        },
        response: new Response(null, { status: 200 }),
      }),
    );
    const store = usePlatformStore();
    const readingFirst = store.loadRun("run_firstroot01");
    const readingSecond = store.loadRun("run_secondroot1");
    expect(store.runLoading.run_firstroot01).toBe(true);
    expect(store.runLoading.run_secondroot1).toBe(true);
    second.resolve({
      data: {
        run: {
          ...run(1),
          ref: "run_secondroot1",
          rootRunRef: "run_secondroot1",
        },
        graph: {
          runRef: "run_secondroot1",
          revision: 1,
          sequence: 1,
          nodes: [],
          edges: [],
        },
      },
      response: new Response(null, { status: 200 }),
    });
    await readingSecond;
    expect(store.runLoading.run_firstroot01).toBe(true);
    expect(store.runLoading.run_secondroot1).toBe(false);
    first.resolve({
      data: {
        run: {
          ...run(1),
          ref: "run_firstroot01",
          rootRunRef: "run_firstroot01",
        },
        graph: {
          runRef: "run_firstroot01",
          revision: 1,
          sequence: 1,
          nodes: [],
          edges: [],
        },
      },
      response: new Response(null, { status: 200 }),
    });
    await readingFirst;
    expect(Object.keys(store.events)).toEqual(
      expect.arrayContaining(["run_firstroot01", "run_secondroot1"]),
    );
    expect(store.events.run_firstroot01?.[1]?.runRef).toBe("run_firstroot01");
    expect(store.runProblems).toEqual({});
  });

  it("сохраняет existing child read с историей canonical root", async () => {
    const value = transcriptWorkspace(2);
    value.run.ref = "run_child0001";
    getRunGraphMock.mockResolvedValue({
      data: value,
      response: new Response(null, { status: 200 }),
    });
    listRunEventsMock.mockResolvedValue({
      data: {
        items: [runEvent(1), runEvent(2)],
        currentSequence: 2,
        complete: true,
      },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();
    await store.loadRun(value.run.ref);
    expect(store.events.run_consistent01?.[2]?.runRef).toBe("run_consistent01");
    expect(store.runs.run_child0001?.rootRunRef).toBe("run_consistent01");
    expect(store.runProblems.run_child0001).toBeUndefined();
  });

  it("не теряет опубликованную историю, когда readiness snapshot приходит во время её чтения", async () => {
    const workspace: RunWorkspace = {
      run: run(2),
      graph: {
        runRef: "run_consistent01",
        revision: 2,
        sequence: 2,
        nodes: [],
        edges: [],
      },
    };
    getRunGraphMock.mockResolvedValue({
      data: workspace,
      response: new Response(null, { status: 200 }),
    });
    const history = deferred<{
      data: { items: RunEvent[]; currentSequence: number; complete: boolean };
      response: Response;
    }>();
    listRunEventsMock.mockReturnValueOnce(history.promise);
    const store = usePlatformStore();
    const reading = store.loadRun(workspace.run.ref);
    await vi.waitFor(() => expect(listRunEventsMock).toHaveBeenCalledTimes(1));
    const readyRun: Run = {
      ...workspace.run,
      sessionReadiness: {
        sessionRef: workspace.run.sessionRef,
        storageState: "LIVE",
        reason: "NO_SESSION_BLOCKER",
      },
    };
    store.applyRunReadinessSnapshot(workspace.graph, [readyRun]);
    history.resolve({
      data: {
        items: [
          {
            ...runEvent(1),
            type: "TURN_PROGRESS",
            message: {
              ref: "msg_commentary01",
              phase: "COMMENTARY",
              revision: 1,
              text: "Проверяю доступные файлы",
              source: { origin: "ORDINARY" },
            },
          },
          runEvent(2),
        ],
        currentSequence: 2,
        complete: true,
      },
      response: new Response(null, { status: 200 }),
    });
    await reading;
    expect(store.hasRunReadinessSnapshot(workspace.run.ref, 2)).toBe(true);
    expect(store.runProblems[workspace.run.ref]).toBeUndefined();
    expect(store.events[workspace.run.ref]).toBeUndefined();
    // Graph readiness не заменяет историю: открытый transcript догружает её отдельно.
    listRunEventsMock.mockReturnValueOnce(history.promise);
    await store.loadRunTranscript(workspace.run.ref);
    expect(store.events[workspace.run.ref]?.[1]?.message?.phase).toBe(
      "COMMENTARY",
    );
    expect(store.runs[workspace.run.ref]?.sessionReadiness).toEqual(
      readyRun.sessionReadiness,
    );
  });

  it("применяет только последнее чтение одного root и не завершает его loading старым ответом", async () => {
    const old = deferred<{ data: RunWorkspace; response: Response }>();
    const fresh = deferred<{ data: RunWorkspace; response: Response }>();
    getRunGraphMock
      .mockReturnValueOnce(old.promise)
      .mockReturnValueOnce(fresh.promise);
    listRunEventsMock.mockResolvedValue({
      data: {
        items: [runEvent(1), runEvent(2)],
        currentSequence: 2,
        complete: true,
      },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();
    const oldRead = store.loadRun("run_consistent01");
    const freshRead = store.loadRun("run_consistent01");
    old.resolve({
      data: {
        run: run(1),
        graph: {
          runRef: "run_consistent01",
          revision: 1,
          sequence: 1,
          nodes: [],
          edges: [],
        },
      },
      response: new Response(null, { status: 200 }),
    });
    await oldRead;
    expect(store.runLoading.run_consistent01).toBe(true);
    expect(store.runs.run_consistent01).toBeUndefined();
    expect(listRunEventsMock).not.toHaveBeenCalled();
    fresh.resolve({
      data: {
        run: run(2),
        graph: {
          runRef: "run_consistent01",
          revision: 2,
          sequence: 2,
          nodes: [],
          edges: [],
        },
      },
      response: new Response(null, { status: 200 }),
    });
    await freshRead;
    expect(store.runs.run_consistent01?.version).toBe(2);
    expect(store.runLoading.run_consistent01).toBe(false);
  });

  it("дозагрузка transcript переживает более новый readiness без отката run, graph и actions", async () => {
    const value = transcriptWorkspace(9),
      store = usePlatformStore();
    value.run.state = "SUCCEEDED";
    store.applyRunReadinessSnapshot(value.graph, [value.run]);
    const history = deferred<{
      data: { items: RunEvent[]; currentSequence: number; complete: boolean };
      response: Response;
    }>();
    listRunEventsMock.mockReturnValueOnce(history.promise);
    const reading = store.loadRunTranscript(value.run.ref);
    const newer = transcriptWorkspace(10);
    newer.run.state = "SUCCEEDED";
    newer.run.nextActions = ["CANCEL"];
    store.applyRunReadinessSnapshot(newer.graph, [newer.run]);
    const items = Array.from({ length: 9 }, (_, index) => runEvent(index + 1));
    items[4] = {
      ...runEvent(5),
      type: "TURN_PROGRESS",
      message: {
        ref: "msg_commentary01",
        phase: "COMMENTARY",
        revision: 1,
        text: "Ищу созданный файл",
        source: { origin: "ORDINARY" },
      },
    };
    for (const sequence of [6, 7])
      items[sequence - 1] = {
        ...runEvent(sequence),
        type: "TOOL_CALL_RECORDED",
        toolCall: {
          ref: "tool_search0001",
          tool: "find_platform_resources",
          safeParameters: {},
          state: sequence === 6 ? "RUNNING" : "SUCCEEDED",
          durationMs: 1,
          safeResult: "Ресурс найден",
          auditRef: "audit_search0001",
        },
      };
    items[7] = {
      ...runEvent(8),
      type: "TURN_PROGRESS",
      message: {
        ref: "msg_final0001",
        phase: "FINAL",
        revision: 1,
        text: "Файл найден",
        source: { origin: "ORDINARY" },
      },
    };
    history.resolve({
      data: { items, currentSequence: 10, complete: false },
      response: new Response(null, { status: 200 }),
    });
    await reading;
    expect(store.runTranscriptSequence(value.run.ref)).toBe(9);
    expect(store.events[value.run.ref]?.[5]?.message?.phase).toBe("COMMENTARY");
    expect(store.events[value.run.ref]?.[6]?.toolCall?.state).toBe("RUNNING");
    expect(store.events[value.run.ref]?.[7]?.toolCall?.state).toBe("SUCCEEDED");
    expect(store.events[value.run.ref]?.[8]?.message?.phase).toBe("FINAL");
    expect(store.runs[value.run.ref]).toEqual(newer.run);
    expect(store.graphs[value.run.ref]?.sequence).toBe(10);
    expect(store.runTranscriptProblems[value.run.ref]).toBeUndefined();
  });

  it("дозагружает только отсутствующий хвост после непрерывной истории, не metadata", async () => {
    const value = transcriptWorkspace(3),
      store = usePlatformStore();
    store.applyRunReadinessSnapshot(value.graph, [value.run]);
    store.events[value.run.ref] = { 1: runEvent(1), 3: runEvent(3) };
    listRunEventsMock.mockResolvedValue({
      data: {
        items: [runEvent(2), runEvent(3)],
        currentSequence: 3,
        complete: true,
      },
      response: new Response(null, { status: 200 }),
    });
    await store.loadRunTranscript(value.run.ref);
    expect(listRunEventsMock).toHaveBeenCalledWith(
      expect.objectContaining({ query: { afterSequence: 1, limit: 500 } }),
    );
    expect(store.runTranscriptSequence(value.run.ref)).toBe(3);
    await store.loadRunTranscript(value.run.ref);
    expect(listRunEventsMock).toHaveBeenCalledTimes(1);
    expect(getRunGraphMock).not.toHaveBeenCalled();
  });

  it("читает метаданные корневого узла на маршруте дочернего запуска", async () => {
    const store = usePlatformStore();
    const { run: root, graph } = transcriptWorkspace(3);
    const child = {
      ...root,
      ref: "run_child00001",
      rootRunRef: root.ref,
      parentRunRef: root.ref,
      sessionRef: "ses_child00001",
    };
    store.applyRunSnapshot(graph);
    store.runs[child.ref] = child;
    expect(store.runs[root.ref]).toBeUndefined();
    const response = new Response(null, { status: 200 });
    getRunMock.mockResolvedValueOnce({ data: root, response });
    const signal = new AbortController().signal;

    await store.loadGraphRunMetadata(root.ref, child.ref, signal);

    expect(store.runs[root.ref]).toEqual(root);
    expect(store.runs[child.ref]).toEqual(child);
    expect(getRunMock).toHaveBeenCalledWith(
      expect.objectContaining({ path: { runRef: root.ref } }),
    );
    expect(getRunGraphMock).not.toHaveBeenCalled();
    expect(listRunEventsMock).not.toHaveBeenCalled();
  });

  it("отклоняет запуск вне графа и метаданные другого проекта", async () => {
    const store = usePlatformStore();
    const { run: root, graph } = transcriptWorkspace(3);
    const child = {
      ...root,
      ref: "run_child00002",
      rootRunRef: root.ref,
      parentRunRef: root.ref,
      sessionRef: "ses_child00002",
    };
    store.applyRunSnapshot(graph);
    store.runs[child.ref] = child;
    const signal = new AbortController().signal;

    await expect(
      store.loadGraphRunMetadata("run_outside", child.ref, signal),
    ).rejects.toThrow("outside the current graph");
    expect(getRunMock).not.toHaveBeenCalled();
    getRunMock.mockResolvedValueOnce({
      data: { ...root, projectRef: "prj_elsewhere" },
      response: new Response(null, { status: 200 }),
    });
    await expect(
      store.loadGraphRunMetadata(root.ref, child.ref, signal),
    ).rejects.toThrow("identity mismatch");
    expect(store.runs[root.ref]).toBeUndefined();
  });

  it("не начинает history read без проверенного root snapshot", async () => {
    const store = usePlatformStore();
    await store.loadRunTranscript("run_unknown01");
    expect(listRunEventsMock).not.toHaveBeenCalled();
    expect(store.runTranscriptProblems.run_unknown01).toBeDefined();
    expect(store.events.run_unknown01).toBeUndefined();
  });

  it("отмена закрытого transcript не оставляет loading и не публикует поздний initial snapshot", async () => {
    const value = transcriptWorkspace(2),
      store = usePlatformStore();
    const pending = deferred<{ data: RunWorkspace; response: Response }>();
    getRunGraphMock.mockReturnValueOnce(pending.promise);
    const controller = new AbortController();
    const reading = store.loadRun(value.run.ref, controller.signal);
    controller.abort();
    pending.resolve({
      data: value,
      response: new Response(null, { status: 200 }),
    });
    await reading;
    expect(store.runLoading[value.run.ref]).toBe(false);
    expect(store.runs[value.run.ref]).toBeUndefined();
    expect(store.runProblems[value.run.ref]).toBeUndefined();
    expect(listRunEventsMock).not.toHaveBeenCalled();
  });

  it.each([403, 503])(
    "сохраняет ошибку transcript HTTP%s отдельно от успешной readiness",
    async (status) => {
      const value = transcriptWorkspace(2),
        store = usePlatformStore();
      store.applyRunReadinessSnapshot(value.graph, [value.run]);
      listRunEventsMock.mockResolvedValue({
        error: {
          status,
          code: "RUN_EVENTS_UNAVAILABLE",
          retryable: status === 503,
        },
        response: new Response(null, { status }),
      });
      await store.loadRunTranscript(value.run.ref);
      store.applyRunReadinessSnapshot(value.graph, [value.run]);
      expect(store.runTranscriptProblems[value.run.ref]?.status).toBe(status);
      expect(store.events[value.run.ref]).toBeUndefined();
      expect(store.hasRunReadinessSnapshot(value.run.ref, 2)).toBe(true);
    },
  );

  it("читает результат по свежему графу и всем страницам без изменения каталога и возврата кеша при отказе", async () => {
    const store = usePlatformStore(),
      workspace = transcriptWorkspace(2);
    store.events[workspace.run.ref] = { 3: runEvent(3) };
    getRunGraphMock
      .mockResolvedValueOnce({ data: workspace, response: new Response() })
      .mockRejectedValueOnce(new Error("Forbidden"));
    for (const sequence of [1, 2])
      listRunEventsMock.mockResolvedValueOnce({
        data: {
          items: [runEvent(sequence)],
          currentSequence: 2,
          complete: sequence === 2,
        },
        response: new Response(),
      });
    const signal = new AbortController().signal;
    const value = await store.readRunWorkspace(workspace.run.ref, signal);
    expect(value.history.map((event) => event.sequence)).toEqual([1, 2]);
    expect(Object.keys(store.events[workspace.run.ref] ?? {})).toEqual(["3"]);
    expect(store.graphs[workspace.run.ref]).toBeUndefined();
    await expect(
      store.readRunWorkspace(workspace.run.ref, signal),
    ).rejects.toThrow();
    expect(listRunEventsMock).toHaveBeenCalledTimes(2);
  });

  it.each(["gap", "foreign-event", "foreign-delta", "early-complete"])(
    "не публикует частичную/чужую историю: %s",
    async (mode) => {
      const value = transcriptWorkspace(2),
        store = usePlatformStore();
      store.applyRunReadinessSnapshot(value.graph, [value.run]);
      const first = runEvent(1);
      if (mode === "foreign-event") first.runRef = "run_foreign01";
      if (mode === "foreign-delta") first.run.ref = "run_foreign01";
      const items =
        mode === "gap"
          ? [runEvent(2)]
          : mode === "early-complete"
            ? [first]
            : [first, runEvent(2)];
      listRunEventsMock.mockResolvedValue({
        data: { items, currentSequence: 2, complete: true },
        response: new Response(null, { status: 200 }),
      });
      await store.loadRunTranscript(value.run.ref);
      expect(store.runTranscriptProblems[value.run.ref]).toBeDefined();
      expect(store.events[value.run.ref]).toBeUndefined();
    },
  );

  it.each([
    "owner-reset",
    "close",
    "revoke",
    "session-change",
    "organization-change",
    "attempt-change",
    "target-change",
  ])("не применяет запоздавшую history при %s", async (mode) => {
    const value = transcriptWorkspace(2),
      store = usePlatformStore(),
      controller = new AbortController();
    store.applyRunReadinessSnapshot(value.graph, [value.run]);
    const pending = deferred<{
      data: { items: RunEvent[]; currentSequence: number; complete: boolean };
      response: Response;
    }>();
    listRunEventsMock.mockReturnValueOnce(pending.promise);
    const reading = store.loadRunTranscript(value.run.ref, controller.signal);
    if (mode === "owner-reset") store.clearOwnerState();
    if (mode === "close") controller.abort();
    if (mode === "revoke") store.clearRunReadinessSnapshot(value.run.ref);
    if (mode === "session-change")
      store.runs[value.run.ref] = {
        ...value.run,
        sessionRef: "session_changed01",
      };
    if (mode === "organization-change")
      store.bootstrap = { organizationRef: "org_foreign01" } as BootstrapState;
    if (mode === "attempt-change")
      store.runs[value.run.ref] = { ...value.run, attempt: 2 };
    if (mode === "target-change") {
      const changed = structuredClone(value.run);
      changed.target.ref = "agent_changed01";
      store.runs[value.run.ref] = changed;
    }
    pending.resolve({
      data: {
        items: [runEvent(1), runEvent(2)],
        currentSequence: 2,
        complete: true,
      },
      response: new Response(null, { status: 200 }),
    });
    await reading;
    expect(store.events[value.run.ref]).toBeUndefined();
    if (["owner-reset", "close", "revoke"].includes(mode))
      expect(store.runTranscriptProblems[value.run.ref]).toBeUndefined();
    else expect(store.runTranscriptProblems[value.run.ref]).toBeDefined();
  });

  it("сброс owner очищает per-run индексы и запоздалая ошибка не загрязняет новый scope", async () => {
    const old = deferred<{
      error: { status: number; code: string };
      response: Response;
    }>();
    const fresh = deferred<{ data: RunWorkspace; response: Response }>();
    getRunGraphMock
      .mockReturnValueOnce(old.promise)
      .mockReturnValueOnce(fresh.promise);
    listRunEventsMock.mockResolvedValue({
      data: { items: [runEvent(1)], currentSequence: 1, complete: true },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();
    const oldRead = store.loadRun("run_consistent01");
    store.clearOwnerState();
    expect(store.runLoading).toEqual({});
    expect(store.runProblems).toEqual({});
    store.bootstrap = { organizationRef: "org_synthetic" } as BootstrapState;
    const freshRead = store.loadRun("run_consistent01");
    old.resolve({
      error: { status: 503, code: "STALE_RUN_ERROR" },
      response: new Response(null, { status: 503 }),
    });
    await oldRead;
    expect(store.runProblems.run_consistent01).toBeUndefined();
    expect(store.runLoading.run_consistent01).toBe(true);
    fresh.resolve({
      data: {
        run: run(1),
        graph: {
          runRef: "run_consistent01",
          revision: 1,
          sequence: 1,
          nodes: [],
          edges: [],
        },
      },
      response: new Response(null, { status: 200 }),
    });
    await freshRead;
    expect(store.runs.run_consistent01?.version).toBe(1);
    expect(store.runLoading.run_consistent01).toBe(false);
  });

  it("не продолжает пагинацию истории после смены owner во время catch-up", async () => {
    getRunGraphMock.mockResolvedValue({
      data: {
        run: run(2),
        graph: {
          runRef: "run_consistent01",
          revision: 2,
          sequence: 2,
          nodes: [],
          edges: [],
        },
      },
      response: new Response(null, { status: 200 }),
    });
    const oldHistory = deferred<{
      data: { items: RunEvent[]; currentSequence: number; complete: boolean };
      response: Response;
    }>();
    listRunEventsMock.mockReturnValueOnce(oldHistory.promise);
    const store = usePlatformStore();
    const oldRead = store.loadRun("run_consistent01");
    await vi.waitFor(() => expect(listRunEventsMock).toHaveBeenCalledTimes(1));
    store.clearOwnerState();
    oldHistory.resolve({
      data: { items: [runEvent(1)], currentSequence: 2, complete: false },
      response: new Response(null, { status: 200 }),
    });
    await oldRead;
    expect(listRunEventsMock).toHaveBeenCalledTimes(1);
    expect(store.events).toEqual({});
    expect(store.runLoading).toEqual({});
    expect(store.runProblems).toEqual({});
  });

  it("не публикует новый Run и граф при временной ошибке event catch-up", async () => {
    const workspace: RunWorkspace = {
      run: run(2),
      graph: {
        runRef: "run_consistent01",
        revision: 2,
        sequence: 2,
        nodes: [],
        edges: [],
      },
    };
    getRunGraphMock.mockResolvedValue({
      data: workspace,
      response: new Response(null, { status: 200 }),
    });
    listRunEventsMock.mockResolvedValue({
      error: {
        status: 503,
        code: "RUN_EVENTS_UNAVAILABLE",
        title: "История событий временно недоступна",
        retryable: true,
      },
      response: new Response(null, { status: 503 }),
    });
    const store = usePlatformStore();

    await store.loadRun("run_consistent01");

    expect(store.runs.run_consistent01).toBeUndefined();
    expect(store.graphs.run_consistent01).toBeUndefined();
    expect(store.runProblems.run_consistent01).toMatchObject({
      code: "RUN_EVENTS_UNAVAILABLE",
      kind: "unavailable",
    });
    expect(store.runLoading.run_consistent01).toBe(false);
  });

  it("пагинирует события до sequence авторитетного graph snapshot", async () => {
    const workspace: RunWorkspace = {
      run: run(3),
      graph: {
        runRef: "run_consistent01",
        revision: 3,
        sequence: 3,
        nodes: [],
        edges: [],
      },
    };
    getRunGraphMock.mockResolvedValue({
      data: workspace,
      response: new Response(null, { status: 200 }),
    });
    listRunEventsMock
      .mockResolvedValueOnce({
        data: {
          items: [runEvent(1), runEvent(2)],
          currentSequence: 3,
          complete: false,
        },
        response: new Response(null, { status: 200 }),
      })
      .mockResolvedValueOnce({
        data: {
          items: [runEvent(3)],
          currentSequence: 3,
          complete: true,
        },
        response: new Response(null, { status: 200 }),
      });
    const store = usePlatformStore();

    await store.loadRun("run_consistent01");

    expect(listRunEventsMock).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({ query: { afterSequence: 2, limit: 500 } }),
    );
    expect(Object.keys(store.events.run_consistent01 ?? {})).toEqual([
      "1",
      "2",
      "3",
    ]);
  });

  it("заменяет разрешённые действия коллекции только авторитетным ответом", async () => {
    listProjectsMock
      .mockResolvedValueOnce(
        response([project("project_owner")], ["CREATE_PROJECT"]),
      )
      .mockResolvedValueOnce(response([project("project_member")]));
    const store = usePlatformStore();

    await store.loadProjects();
    expect(store.projectCollectionActions).toEqual(["CREATE_PROJECT"]);

    await store.loadProjects();
    expect(store.projectCollectionActions).toEqual([]);
  });

  it("сохраняет forbidden как безопасное состояние запроса", async () => {
    listProjectsMock.mockResolvedValue({
      error: {
        status: 403,
        code: "PROJECT_ACCESS_DENIED",
        correlationId: "correlation_safe",
      },
      response: new Response(null, { status: 403 }),
    });
    const store = usePlatformStore();

    await store.loadProjects();

    expect(store.problems.projects?.kind).toBe("forbidden");
    expect(store.problems.projects?.code).toBe("PROJECT_ACCESS_DENIED");
    expect(store.loading.projects).toBe(false);
  });

  it("восстанавливает безопасную загрузку после временного сетевого сбоя", async () => {
    vi.useFakeTimers();
    listProjectsMock
      .mockResolvedValueOnce({
        error: { status: 0, code: "UNKNOWN", retryable: true },
      })
      .mockResolvedValueOnce({
        error: { status: 503, code: "UNAVAILABLE", retryable: true },
      })
      .mockResolvedValueOnce({
        error: { status: 503, code: "UNAVAILABLE", retryable: true },
      })
      .mockResolvedValueOnce({
        error: { status: 503, code: "UNAVAILABLE", retryable: true },
      })
      .mockResolvedValueOnce({
        error: { status: 503, code: "UNAVAILABLE", retryable: true },
      })
      .mockResolvedValueOnce(response([project("project_recovered")]));
    const store = usePlatformStore();

    const loading = store.loadProjects();
    await vi.runAllTimersAsync();
    await loading;

    expect(listProjectsMock).toHaveBeenCalledTimes(6);
    expect(store.projectList.map((item) => item.ref)).toEqual([
      "project_recovered",
    ]);
    expect(store.problems.projects).toBeUndefined();
    expect(store.loading.projects).toBe(false);
  });

  it("повторяет idempotent retry Run с одним mutation key", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const current = {
      ...run(2),
      state: "CANCELLED" as const,
      nextActions: ["RETRY" as const],
    };
    const retried = {
      ...run(3),
      ref: "run_retry000001",
      rootRunRef: "run_retry000001",
      sessionRef: "session_retry000001",
      state: "QUEUED" as const,
      attempt: 2,
      retryOfRunRef: current.ref,
      nextActions: ["CANCEL" as const],
    };
    const graph = {
      runRef: retried.ref,
      revision: retried.graphRevision,
      sequence: retried.lastEventSequence,
      nodes: [],
      edges: [],
    };
    commandRunMock
      .mockResolvedValueOnce({
        data: undefined,
        error: {
          type: "about:blank",
          title: "Run is temporarily unavailable",
          status: 503,
          code: "RUN_UNAVAILABLE",
          correlationId: "correlation_retry_run",
          retryable: true,
        },
        response: new Response(null, { status: 503 }),
      })
      .mockResolvedValueOnce({
        data: { run: retried, graph },
        error: undefined,
        response: new Response(null, { status: 200 }),
      });
    const store = usePlatformStore();

    const changing = store.changeRun(current, { action: "RETRY" });
    await vi.runAllTimersAsync();

    await expect(changing).resolves.toEqual(retried);
    expect(commandRunMock).toHaveBeenCalledTimes(2);
    const firstHeaders = commandRunMock.mock.calls[0]?.[0]?.headers;
    const secondHeaders = commandRunMock.mock.calls[1]?.[0]?.headers;
    expect(secondHeaders?.["Idempotency-Key"]).toBe(
      firstHeaders?.["Idempotency-Key"],
    );
    expect(store.runs[retried.ref]).toEqual(retried);
    expect(store.graphs[retried.ref]).toEqual(graph);
  });

  it("повторяет создание Run после обрыва ответа с тем же mutation key", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const created = { ...run(1), state: "QUEUED" as const };
    const graph = {
      runRef: created.ref,
      revision: created.graphRevision,
      sequence: created.lastEventSequence,
      nodes: [],
      edges: [],
    };
    createRunMock
      .mockRejectedValueOnce(new TypeError("Failed to fetch"))
      .mockResolvedValueOnce({
        data: { run: created, graph },
        error: undefined,
        response: new Response(null, { status: 201 }),
      });
    const input: RunInput = {
      projectRef: "project_sales",
      targetRef: created.target.ref,
      targetType: "AGENT",
      task: "Подготовь отчёт",
    };
    const store = usePlatformStore();

    const launching = store.launch(input);
    await vi.runAllTimersAsync();

    await expect(launching).resolves.toEqual(created);
    expect(createRunMock).toHaveBeenCalledTimes(2);
    expect(createRunMock.mock.calls[0]?.[0]?.body).toEqual(input);
    expect(createRunMock.mock.calls[1]?.[0]?.headers["Idempotency-Key"]).toBe(
      createRunMock.mock.calls[0]?.[0]?.headers["Idempotency-Key"],
    );
    expect(store.runs[created.ref]).toEqual(created);
    expect(store.graphs[created.ref]).toEqual(graph);
  });

  it("повторяет безопасное чтение artifact после временного сетевого сбоя", async () => {
    const expected = new Blob(["artifact"]);
    downloadArtifactMock
      .mockResolvedValueOnce({
        error: { status: 0, code: "UNKNOWN", retryable: true },
      })
      .mockResolvedValueOnce({
        data: expected,
        response: new Response(null, { status: 200 }),
      });
    const store = usePlatformStore();

    await expect(
      store.downloadArtifactContent("artifact_owner", "DOWNLOAD"),
    ).resolves.toBe(expected);
    expect(downloadArtifactMock).toHaveBeenCalledTimes(2);
  });

  it("выбирает область загрузки вложения по наличию Проекта", async () => {
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const organizationArtifact = artifact("artifact_organization");
    const projectArtifact = artifact("artifact_project", "project_owner");
    uploadOrganizationArtifactMock.mockResolvedValue({
      data: organizationArtifact,
      request: new Request("http://localhost/api/v1/artifacts"),
      response: new Response(null, { status: 201 }),
    });
    uploadArtifactMock.mockResolvedValue({
      data: projectArtifact,
      request: new Request(
        "http://localhost/api/v1/projects/project_owner/artifacts",
      ),
      response: new Response(null, { status: 201 }),
    });
    const store = usePlatformStore();

    const organizationFile = new File(["global"], "global.txt", {
      type: "text/plain",
    });
    const projectFile = new File(["project"], "project.txt", {
      type: "text/plain",
    });
    const organizationController = new AbortController();
    const projectController = new AbortController();
    await store.uploadAttachmentArtifact(
      undefined,
      organizationFile,
      organizationController.signal,
    );
    await store.uploadAttachmentArtifact(
      "project_owner",
      projectFile,
      projectController.signal,
    );

    const organizationCall = uploadOrganizationArtifactMock.mock.calls[0]?.[0];
    expect(organizationCall?.body).toBe(organizationFile);
    expect(organizationCall?.headers["X-File-Name"]).toBe("global.txt");
    expect(organizationCall?.signal).toBe(organizationController.signal);
    const projectCall = uploadArtifactMock.mock.calls[0]?.[0];
    expect(projectCall?.path).toEqual({ projectRef: "project_owner" });
    expect(projectCall?.body).toBe(projectFile);
    expect(projectCall?.headers["X-File-Name"]).toBe("project.txt");
    expect(projectCall?.signal).toBe(projectController.signal);
    expect(store.artifacts.artifact_organization).toEqual(organizationArtifact);
    expect(store.artifacts.artifact_project).toEqual(projectArtifact);
  });

  it("принимает tombstone unbind без eager GET архивного сотрудника", async () => {
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const original = {
      ...artifact("art_bound", "project_owner"),
      agentBindings: ["agent_archived"],
    };
    const result = {
      ...original,
      version: original.version + 1,
      agentBindings: [],
    };
    changeArtifactBindingMock.mockResolvedValue({
      data: result,
      error: undefined,
      response: new Response(null, { status: 200 }),
    });
    getAgentMock.mockRejectedValue(
      new Error("Archived agent GET must not run"),
    );
    const store = usePlatformStore();
    await expect(
      store.changeArtifactAgentBinding(original, "agent_archived", false),
    ).resolves.toEqual(result);
    expect(store.artifacts[original.ref]).toEqual(result);
    expect(getAgentMock).not.toHaveBeenCalled();
    const call = changeArtifactBindingMock.mock.calls[0]?.[0];
    expect(call?.path).toEqual({ artifactRef: original.ref });
    expect(call?.body).toEqual({ agentRef: "agent_archived", enabled: false });
    expect(call?.headers["If-Match"]).toBe(`"${String(original.version)}"`);
  });

  it("повторяет привязку файла после обрыва сети с тем же mutation key", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const original = artifact("art_retry_binding", "project_owner");
    const result = {
      ...original,
      version: original.version + 1,
      agentBindings: ["agent_ready"],
    };
    changeArtifactBindingMock
      .mockRejectedValueOnce(new TypeError("Failed to fetch"))
      .mockResolvedValueOnce({
        data: result,
        error: undefined,
        response: new Response(null, { status: 200 }),
      });
    const store = usePlatformStore();

    const changing = store.changeArtifactAgentBinding(
      original,
      "agent_ready",
      true,
    );
    await vi.runAllTimersAsync();

    await expect(changing).resolves.toEqual(result);
    expect(changeArtifactBindingMock).toHaveBeenCalledTimes(2);
    const firstCall = changeArtifactBindingMock.mock.calls[0]?.[0];
    const secondCall = changeArtifactBindingMock.mock.calls[1]?.[0];
    expect(firstCall?.path).toEqual({ artifactRef: original.ref });
    expect(secondCall?.body).toEqual({
      agentRef: "agent_ready",
      enabled: true,
    });
    expect(secondCall?.headers["Idempotency-Key"]).toBe(
      firstCall?.headers["Idempotency-Key"],
    );
    expect(secondCall?.headers["If-Match"]).toBe(
      firstCall?.headers["If-Match"],
    );
    expect(store.artifacts[original.ref]).toEqual(result);
  });

  it("читает avatar artifact и перемещает его в общую корзину с OCC", async () => {
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const active = {
      ...artifact("art_avatar01", "project_owner"),
      fileName: "agent-avatar.png",
      mediaType: "image/png",
      nextActions: ["DELETE" as never],
    };
    const deleted = {
      ...active,
      version: 2,
      lifecycleState: "DELETED" as const,
      nextActions: [],
    };
    getArtifactMock.mockResolvedValue({
      data: active,
      error: undefined,
      response: new Response(null, { status: 200 }),
    });
    getArtifactImpactMock.mockResolvedValue({
      data: {
        action: "DELETE",
        activeRuns: [],
        activeRunsTruncated: false,
        activeRuntimeCount: 0,
        artifactRef: active.ref,
        artifactVersion: active.version,
        attachmentCount: 0,
        bindingCount: 0,
        blockers: [],
        impactDigest: "d".repeat(64),
        permitted: true,
      },
      error: undefined,
      response: new Response(null, { status: 200 }),
    });
    deleteArtifactMock.mockResolvedValue({
      data: deleted,
      error: undefined,
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    store.bootstrap = { organizationRef: "org_synthetic" } as BootstrapState;
    await expect(store.readArtifact(active.ref)).resolves.toEqual(active);
    await expect(store.deleteProjectArtifact(active)).resolves.toEqual(deleted);

    expect(getArtifactMock).toHaveBeenCalledWith(
      expect.objectContaining({ path: { artifactRef: active.ref } }),
    );
    expect(getArtifactImpactMock).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { artifactRef: active.ref },
        query: { action: "DELETE" },
      }),
    );
    const deleteCall = deleteArtifactMock.mock.calls[0]?.[0];
    expect(deleteCall?.path).toEqual({ artifactRef: active.ref });
    expect(deleteCall?.headers["If-Match"]).toBe('"1"');
    expect(deleteCall?.headers["X-Impact-Digest"]).toBe("d".repeat(64));
    expect(store.artifacts[active.ref]?.lifecycleState).toBe("DELETED");
  });

  it("очищает owner state и project context при завершении сессии", async () => {
    listProjectsMock.mockResolvedValue(response([project("project_owner")]));
    const store = usePlatformStore();
    await store.loadProjects();
    selectProjectRef("project_owner");

    store.clearOwnerState();

    expect(store.projectList).toEqual([]);
    expect(store.projectCollectionActions).toEqual([]);
    expect(selectedProjectRef()).toBeUndefined();
  });

  it("не принимает старый owner ACK после сброса и нового запроса с тем же ключом", async () => {
    let resolveOld!: (value: ReturnType<typeof response>) => void;
    listProjectsMock.mockReturnValueOnce(
      new Promise<ReturnType<typeof response>>((resolve) => {
        resolveOld = resolve;
      }),
    );
    const store = usePlatformStore();
    const oldRequest = store.loadProjects();
    store.clearOwnerState();
    listProjectsMock.mockResolvedValueOnce(
      response([project("project_new_owner")]),
    );
    await store.loadProjects();
    resolveOld(response([project("project_old_owner")]));
    await oldRequest;
    expect(store.projectList.map((item) => item.ref)).toEqual([
      "project_new_owner",
    ]);
    expect(store.problems.projects).toBeUndefined();
    expect(listProjectsMock).toHaveBeenCalledTimes(2);
  });

  it("сохраняет авторитетную готовность core независимо от списка подключений", async () => {
    const definition = integrationDefinition();
    const connection = integrationConnection(3, true);
    listIntegrationDefinitionsMock.mockResolvedValue({
      data: {
        items: [definition],
        coreReady: true,
        nextActions: ["CREATE_CONNECTION"],
        nextPageToken: "",
      },
      response: new Response(null, { status: 200 }),
    });
    listIntegrationConnectionsMock.mockResolvedValue({
      data: { items: [connection], nextPageToken: "" },
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    await store.loadIntegrations();

    expect(store.integrationCoreReady).toBe(true);
    expect(store.definitions[definition.key]).toEqual(definition);
    expect(store.connections[connection.ref]).toEqual(connection);
    expect(store.integrationDefinitionActions).toEqual(["CREATE_CONNECTION"]);

    store.clearOwnerState();
    expect(store.integrationCoreReady).toBeUndefined();
  });

  it("настраивает credential отдельной versioned-командой и хранит только masked readback", async () => {
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const created = integrationConnection(4);
    const configured = integrationConnection(5, true);
    createIntegrationConnectionMock.mockResolvedValue({
      data: created,
      response: new Response(null, { status: 201 }),
    });
    configureIntegrationConnectionCredentialMock.mockResolvedValue({
      data: configured,
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();
    const rawCredential = "test-only-secret-value";

    const metadata = await store.connectIntegration({
      definitionKey: "github",
      name: "Основная организация",
      publicConfiguration: { organization: "codex-k8s" },
    });
    const result = await store.configureConnectionCredential(
      metadata,
      rawCredential,
      "credential-request-key",
    );

    expect(result).toEqual(configured);
    expect(configureIntegrationConnectionCredentialMock).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { connectionRef: created.ref },
        body: { value: rawCredential },
        headers: {
          "If-Match": '"4"',
          "Idempotency-Key": "credential-request-key",
          "X-CSRF-Token": "a".repeat(43),
        },
      }),
    );
    expect(store.connections[created.ref]).toEqual(configured);
    expect(JSON.stringify(store.connections)).not.toContain(rawCredential);
  });

  it("сохраняет созданное подключение при временной ошибке credential-шагa", async () => {
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const created = integrationConnection(4);
    createIntegrationConnectionMock.mockResolvedValue({
      data: created,
      response: new Response(null, { status: 201 }),
    });
    configureIntegrationConnectionCredentialMock.mockResolvedValue({
      error: {
        status: 503,
        code: "CREDENTIAL_STORE_UNAVAILABLE",
        retryable: true,
      },
      response: new Response(null, { status: 503 }),
    });
    const store = usePlatformStore();

    const metadata = await store.connectIntegration({
      definitionKey: "github",
      name: "Основная организация",
    });
    await expect(
      store.configureConnectionCredential(
        metadata,
        "test-only-secret-value",
        "credential-request-key",
      ),
    ).rejects.toMatchObject({
      code: "CREDENTIAL_STORE_UNAVAILABLE",
      retryable: true,
    });

    expect(store.connections[created.ref]).toEqual(created);
  });

  it("изменяет и удаляет подключение отдельными OCC-командами без credential value", async () => {
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
    const current = {
      ...integrationConnection(4, true),
      nextActions: ["UPDATE", "DELETE"] as IntegrationConnection["nextActions"],
    };
    const updated = {
      ...current,
      version: 5,
      name: "GitHub для тестов",
      publicConfiguration: { organization: "codex-k8s-fixtures" },
    };
    const deleted = {
      ...updated,
      version: 6,
      state: "DELETED" as const,
      nextActions: [],
    };
    updateIntegrationConnectionMock.mockResolvedValue({
      data: updated,
      error: undefined,
      response: new Response(null, { status: 200 }),
    });
    deleteIntegrationConnectionMock.mockResolvedValue({
      data: deleted,
      error: undefined,
      response: new Response(null, { status: 200 }),
    });
    const store = usePlatformStore();

    const updateResult = await store.updateConnection(current, {
      name: updated.name,
      publicConfiguration: updated.publicConfiguration,
    });
    const deleteResult = await store.deleteConnection(updateResult);
    const updateHeaders =
      updateIntegrationConnectionMock.mock.calls[0]?.[0].headers;
    const deleteHeaders =
      deleteIntegrationConnectionMock.mock.calls[0]?.[0].headers;

    expect(updateIntegrationConnectionMock).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { connectionRef: current.ref },
        body: {
          name: updated.name,
          publicConfiguration: updated.publicConfiguration,
        },
        headers: {
          "If-Match": '"4"',
          "Idempotency-Key": updateHeaders?.["Idempotency-Key"],
          "X-CSRF-Token": "a".repeat(43),
        },
      }),
    );
    expect(deleteIntegrationConnectionMock).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { connectionRef: current.ref },
        headers: {
          "If-Match": '"5"',
          "Idempotency-Key": deleteHeaders?.["Idempotency-Key"],
          "X-CSRF-Token": "a".repeat(43),
        },
      }),
    );
    expect(updateHeaders?.["Idempotency-Key"]).toHaveLength(36);
    expect(deleteHeaders?.["Idempotency-Key"]).toHaveLength(36);
    expect(deleteResult).toEqual(deleted);
    expect(store.connections[current.ref]).toEqual(deleted);
    expect(JSON.stringify(store.connections)).not.toContain(
      "test-only-secret-value",
    );
  });
});
