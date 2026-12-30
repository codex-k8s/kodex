import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { unzipSync } from "fflate";
import { approveTestDeliveries } from "./fixtures/mattermost-approval";
import { grantOperations } from "./fixtures/grant-wizard";
import { chatRoomScenario, chatRoomSendDenial } from "./chat-room-scenarios";
import {
  expect,
  test,
  type BrowserContext,
  type Page,
  type WebSocketRoute,
} from "@playwright/test";
import type {
  Agent,
  Artifact,
  AgentEffectiveCapabilityPage,
  AssistantConversation,
  AssistantPlan,
  BootstrapState,
  ChatPin,
  ChatPinIdentity,
  ChatPinPage,
  LogicalWork,
  OwnerGate,
  Project,
  Run,
  RunEvent,
  RunGraph,
  RunInput,
  RunNode,
  SystemAssistant,
  TurnInput,
  Workflow,
  WorkMessage,
} from "../src/shared/api/generated/openapi/types.gen";
import type { PlatformSnapshotEnvelope } from "../src/shared/api/generated/asyncapi/PlatformSnapshotEnvelope";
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
  syntheticRuntimeConfig,
} from "./synthetic-runtime-route";

const assistant: SystemAssistant = {
  ref: "assistant_fixture",
  version: 1,
  name: "Kodex",
  system: true,
  removable: false,
  corePromptRevision: "1",
  ownerInstructions: "",
  runtimeState: "READY",
  readinessSummary: "",
  nextActions: ["CREATE_CONVERSATION", "ADD_TURN", "EDIT"],
};
const systemAgent: Agent = {
  ref: assistant.ref,
  projectRef: "prj_fixture_system",
  version: 1,
  name: assistant.name,
  purpose: "",
  roleDescription: "",
  state: "READY",
  enabled: true,
  system: true,
  runtimeRef: "runtime_fixture",
  runtimeName: "Runtime fixture",
  runtimeReady: true,
  capabilities: [],
  integrations: [],
  knowledgeArtifactRefs: [],
  updatedAt: "2026-12-01T10:00:00Z",
  nextActions: [],
};
const bootstrap: BootstrapState = {
  organizationRef: "org_chat_fixture",
  initialized: true,
  onboardingComplete: true,
  webOnlyReady: true,
  assistant,
  currentUser: { ref: "user_chat_fixture", displayName: "Владелец fixture" },
  platformRole: "OWNER",
  nextActions: [],
  speechTranscription: { available: false, reason: "STT_NOT_CONFIGURED" },
};

function projectFixture(ref: string, name: string, index: number) {
  const project: Project = {
    ref,
    version: 1,
    name,
    purpose: "",
    language: "ru",
    lifecycle: "ACTIVE",
    integrationState: "NONE",
    agentCount: 0,
    workflowCount: 0,
    pendingGateCount: 0,
    activeRunCount: 1,
    updatedAt: "2026-12-01T10:00:00Z",
    nextActions: ["OPEN"],
  };
  const run = syntheticCatalogRun(index, ref);
  const base = syntheticLogicalWork(run);
  const work: LogicalWork = {
    ...base,
    title: `Работа ${name}`,
    sessions: base.sessions.map((session) => ({
      ...session,
      title: `Сессия ${name}`,
      lastMessageAt: "2026-12-01T10:01:00Z",
    })),
  };
  return { project, run, work };
}

const alpha = projectFixture("prj_chat_alpha", "Альфа", 0);
const beta = projectFixture("prj_chat_beta", "Бета", 1);
const fixtures = [alpha, beta];
const mattermostProjectChannel = "mnt_chat_project";
const mattermostPersonalChannel = "mnt_chat_personal";

const workflowRevisionRef = "wrev_synthetic_launch_3";
const coordinator: Agent = {
  ...systemAgent,
  ref: "agent_coordinator",
  projectRef: alpha.project.ref,
  name: "Координатор проверки",
  system: false,
  nextActions: ["LAUNCH"],
};
const workflow: Workflow = {
  ref: "workflow_launch_fixture",
  projectRef: alpha.project.ref,
  version: 3,
  revision: 3,
  revisionRef: workflowRevisionRef,
  publishedRevisionRef: workflowRevisionRef,
  name: "Проверка процесса",
  purpose: "Синтетическая проверка формы запуска",
  state: "PUBLISHED",
  coordinatorAgentRef: coordinator.ref,
  inputFields: (
    [
      ["brief", "Описание проверки", "LONG_TEXT", true, []],
      ["retries", "Число проверок", "NUMBER", true, []],
      ["priority", "Важность", "SELECT", true, ["норма", "высокая"]],
      ["publish", "Публиковать результат", "BOOLEAN", false, []],
      ["deadline", "Дата проверки", "DATE", true, []],
      ["ticket", "Задача проверки", "TEXT", true, []],
    ] as const
  ).map(([key, label, valueType, required, options]) => ({
    key,
    label,
    valueType,
    required,
    options: [...options],
    description: "",
  })),
  validationMessages: [],
  steps: [],
  nextActions: ["OPEN", "LAUNCH"],
  updatedAt: alpha.project.updatedAt,
  launchReadiness: {
    reason: "READY",
    operationalState: "READY",
    allowedToSubmit: true,
    workflowVersion: 3,
    contextDigest: "0".repeat(64),
    revisionRef: workflowRevisionRef,
  },
  cardSummary: {
    stageCount: 1,
    uniqueAgentCount: 1,
    parallelGroupCount: 0,
    hasHumanGate: false,
    activeRunCount: 0,
    pendingGateCount: 0,
  },
};
const workflowRun: Run = {
  ...syntheticCatalogRun(2, alpha.project.ref),
  title: "Синтетический запуск процесса",
  target: {
    type: "WORKFLOW",
    ref: workflow.ref,
    displayName: workflow.name,
    version: workflow.version,
  },
  lastEventSequence: 0,
};
const workflowGraph: RunGraph = {
  runRef: workflowRun.ref,
  revision: 1,
  sequence: 0,
  nodes: [],
  edges: [],
};

const priorRun: Run = {
  ...syntheticCatalogRun(3, alpha.project.ref),
  sessionRef: workflowRun.sessionRef,
  state: "SUCCEEDED",
};
const participantRun: Run = {
  ...syntheticCatalogRun(4, alpha.project.ref),
  rootRunRef: workflowRun.ref,
  parentRunRef: workflowRun.ref,
  state: "RUNNING",
};
function activityNode(run: Run, name: string): RunNode {
  return {
    ref: `node_${run.ref}`,
    runRef: run.ref,
    type: "AGENT_EXECUTION",
    displayName: name,
    state: run.state === "SUCCEEDED" ? "SUCCEEDED" : "RUNNING",
    turnRef: `turn_${run.ref}`,
    attempt: 1,
    artifactRefs: [],
    childRunRefs: [],
    createdAt: run.createdAt,
    startedAt: run.createdAt,
    nextActions: [],
  };
}
const priorNode = activityNode(priorRun, "Координатор");
const participantNode = activityNode(participantRun, "Участник проверки");
const coordinatorNode = activityNode(workflowRun, "Координатор");
function activityEvent(run: Run, node: RunNode, summary: string): RunEvent {
  return {
    ref: `event_${node.ref}`,
    runRef: run.ref,
    sequence: 1,
    type: "TURN_PROGRESS",
    graphRevision: 1,
    occurredAt: run.createdAt,
    summary,
    nodeRef: node.ref,
    actor: { kind: "AGENT", ref: node.ref, name: node.displayName },
    messageKind: "FINAL_MESSAGE",
    message: {
      ref: `message_${node.ref}`,
      revision: 1,
      phase: "FINAL",
      text: summary,
      source: { origin: "ORDINARY" },
    },
    execution: {
      runRef: node.runRef,
      nodeRef: node.ref,
      sessionRef:
        node.runRef === participantRun.ref
          ? participantRun.sessionRef
          : run.sessionRef,
      turnRef: node.turnRef ?? "",
      turnNumber: 1,
      attempt: 1,
    },
    run: {
      ref: run.ref,
      version: 1,
      state: run.state,
      graphRevision: 1,
      lastEventSequence: 1,
      usage: run.usage,
      artifactRefs: [],
      gateRefs: [],
      nextActions: [],
    },
  };
}
const workFixture: LogicalWork = {
  ...syntheticLogicalWork(workflowRun),
  rootRunRef: priorRun.ref,
  executionRootRefs: [priorRun.ref, workflowRun.ref],
  sessions: [
    {
      sessionRef: workflowRun.sessionRef,
      runRef: workflowRun.ref,
      agentRef: coordinator.ref,
      title: coordinatorNode.displayName,
      state: workflowRun.state,
      lastUsedAt: workflowRun.createdAt,
    },
    {
      sessionRef: participantRun.sessionRef,
      runRef: participantRun.ref,
      title: participantNode.displayName,
      state: participantRun.state,
      lastUsedAt: participantRun.createdAt,
    },
  ],
};

function pinReadback(identity: ChatPinIdentity): ChatPin {
  const selected = fixtures.find(
    ({ project }) => project.ref === identity.projectRef,
  );
  if (
    identity.kind !== "WORK" ||
    !selected ||
    identity.ref !== selected.work.rootRunRef
  )
    throw new Error("Unexpected synthetic pin identity");
  return {
    ...identity,
    title: selected.work.title,
    projectName: selected.project.name,
  };
}

async function installChatNavigationFixture(
  context: BrowserContext,
  scenario:
    | "NAVIGATION"
    | "LAUNCH"
    | "ACTIVITY"
    | "ATTACHMENT_PREPARING"
    | "CONTINUATION"
    | "ASSISTANT"
    | "ASSISTANT_STALE"
    | "ASSISTANT_RECOVERING"
    | "RECIPE" = "NAVIGATION",
  finishedCoordinator = false,
) {
  const currentAssistant: SystemAssistant =
    scenario === "ASSISTANT_RECOVERING"
      ? {
          ...assistant,
          warmSessionRef: "session_warm_test",
          readinessSummary: "Помощник восстанавливается",
          nextActions: ["OPEN", "EDIT", "RECOVER"],
        }
      : assistant;
  const withActivity =
    scenario === "ACTIVITY" || scenario === "ATTACHMENT_PREPARING";
  const withWorkflow =
    scenario === "LAUNCH" || withActivity || scenario === "RECIPE";
  const withContinuation = scenario === "CONTINUATION";
  const withAssistant =
    scenario === "ASSISTANT" ||
    scenario === "ASSISTANT_STALE" ||
    scenario === "RECIPE";
  let projectEnvironmentReady = scenario !== "ASSISTANT_STALE";
  const projectAssistantAgent: Agent = {
    ...systemAgent,
    ref: `agent_${alpha.project.ref}`,
    projectRef: alpha.project.ref,
    name: `Помощник ${alpha.project.name}`,
    system: false,
    nextActions: ["EDIT", "LAUNCH"],
  };
  const assistantConversations: AssistantConversation[] = (
    ["PROJECT", "SYSTEM"] as const
  ).map((scope) => {
    const project = scope === "PROJECT" ? alpha.project : undefined;
    return {
      ref: `cnv_${scope.toLowerCase()}`,
      version: 1,
      title: scope === "PROJECT" ? "Проектный диалог" : "Системный диалог",
      state: "ACTIVE",
      assistantScope: scope,
      assistantRef: project ? projectAssistantAgent.ref : assistant.ref,
      ...(project
        ? {
            projectRef: project.ref,
            assistantProfileRef: `profile_${project.ref}`,
          }
        : {}),
      titleSource: "SERVER_DEFAULT",
      titleRevision: 1,
      context: {
        route: project
          ? `/projects/${project.ref}/chats/assistant`
          : "/chats/kodex",
        entityKind: project ? "PROJECT" : "",
        entityRef: project?.ref ?? "",
        entityName: project?.name ?? "",
        allowedOperations: [],
      },
      turns: [],
      updatedAt: "2026-12-01T10:00:00Z",
    };
  });
  const projectConversation = assistantConversations.find(
    (conversation) => conversation.assistantScope === "PROJECT",
  );
  if (!projectConversation)
    throw new Error("Synthetic project assistant conversation is missing");
  const assistantStreams = new Map<
    WebSocketRoute,
    { requestRef: string; cursor: number; runSubscription?: string }
  >();
  const recipeRunRef = "run_project_recipe";
  const recipeSessionRef = "session_project_recipe";
  const recipeRun: Run = {
    ...syntheticCatalogRun(90, alpha.project.ref),
    ref: recipeRunRef,
    rootRunRef: recipeRunRef,
    sessionRef: recipeSessionRef,
    source: "SYSTEM_ASSISTANT",
    state: "RUNNING",
    title: "Подготовка рецепта",
    target: {
      type: "SYSTEM_ASSISTANT",
      ref: projectAssistantAgent.ref,
      displayName: projectAssistantAgent.name,
      version: 1,
    },
    assistantPin: {
      scope: "PROJECT",
      organizationRef: bootstrap.organizationRef,
      assistantRef: projectAssistantAgent.ref,
      projectRef: alpha.project.ref,
      profileRef: projectConversation.assistantProfileRef,
      conversationRef: projectConversation.ref,
    },
    sessionReadiness: {
      sessionRef: recipeSessionRef,
      storageState: "LIVE",
      reason: "NO_SESSION_BLOCKER",
    },
    lastEventSequence: 0,
  };
  const userTurn = {
    ref: "turn_prompt_project_recipe",
    content: "Подготовь запуск процесса",
    sequence: 1,
    role: "USER",
    source: { origin: "ORDINARY" },
    state: "RUNNING",
    runRef: recipeRunRef,
    runVersion: recipeRun.version,
    createdAt: alpha.project.updatedAt,
  } as const;
  if (scenario === "RECIPE") projectConversation.turns = [userTurn];
  const recipeNode: RunNode = {
    ...activityNode(recipeRun, projectAssistantAgent.name),
    agentRef: projectAssistantAgent.ref,
    turnRef: userTurn.ref,
  };
  const recipeEvents: RunEvent[] = [];
  const recipeGraph: RunGraph = {
    runRef: recipeRunRef,
    revision: 1,
    sequence: 0,
    nodes: [recipeNode],
    edges: [],
  };
  const unexpected: string[] = [];
  const launches: RunInput[] = [];
  const continuedTurns: TurnInput[] = [];
  const sentMessages: WorkMessage[] = [];
  let exactAttachmentChecks = 0;
  let participantPaused = false;
  let allFinished = finishedCoordinator;
  const activityRoot = finishedCoordinator
    ? ({
        ...workflowRun,
        state: "SUCCEEDED",
        nextActions: ["OPEN", "ADD_TURN"],
        sessionReadiness: {
          sessionRef: workflowRun.sessionRef,
          storageState: "LIVE",
          reason: "NO_SESSION_BLOCKER",
        },
      } satisfies Run)
    : workflowRun;
  const continuationRun: Run = {
    ...alpha.run,
    state: "SUCCEEDED",
    nextActions: ["OPEN", "ADD_TURN"],
  };
  const deliveryGates: OwnerGate[] = [];
  const continuationGraph: RunGraph = {
    runRef: continuationRun.ref,
    revision: 1,
    sequence: 0,
    nodes: [],
    edges: [],
  };
  let pins: ChatPinPage = { version: 1, items: [] };
  let pinWrites = 0;
  const projects = fixtures.map<Project>(({ project }) =>
    (withWorkflow || withContinuation) && project.ref === workflow.projectRef
      ? { ...project, nextActions: [...project.nextActions, "CREATE_RUN"] }
      : project,
  );
  // Координатор также имеет прямой чат. В нём не должно быть истории процесса.
  const direct: Run = {
    ...alpha.run,
    source: "CONTROL_CENTER",
    target: {
      type: "AGENT",
      version: coordinator.version,
      ref: coordinator.ref,
      displayName: coordinator.name,
    },
  };
  // Отдельно проверяем историю целей, для которых каталог больше не разрешает запуск.
  const archived = fixtures.map(({ project, run, work }) => ({
    project,
    run,
    work: {
      ...work,
      target: { ...work.target, displayName: "Архив " + project.name },
      sessions: [
        ...work.sessions,
        {
          ...work.sessions[0],
          sessionRef: "second_" + run.sessionRef,
          title: "Второй участник",
        },
      ],
    },
  }));
  const ordinaryWorkRuns = withContinuation
    ? [
        {
          ...alpha,
          run: continuationRun,
          work: syntheticLogicalWork(continuationRun),
        },
        beta,
      ]
    : withActivity
      ? [
          {
            ...alpha,
            run: direct,
            work: { ...syntheticLogicalWork(direct), title: alpha.work.title },
          },
          beta,
        ]
      : scenario === "NAVIGATION"
        ? archived
        : fixtures;
  let recipeApplied = false;
  const workRuns = () =>
    launches.length || recipeApplied || withActivity
      ? [
          ...ordinaryWorkRuns,
          {
            project: alpha.project,
            run: activityRoot,
            work: withActivity
              ? {
                  ...workFixture,
                  sessions: workFixture.sessions.map((session) => ({
                    ...session,
                    ...(allFinished ? { state: "SUCCEEDED" as const } : {}),
                    paused:
                      session.sessionRef === participantRun.sessionRef &&
                      participantPaused,
                  })),
                }
              : syntheticLogicalWork(workflowRun),
          },
        ]
      : ordinaryWorkRuns;
  const continuationAgent = { ...coordinator, ref: continuationRun.target.ref };
  const continuationReads: Record<string, unknown> = withContinuation
    ? {
        "/api/v1/owner-gates": { items: [] },
        "/api/v1/agents": { items: [continuationAgent] },
        "/api/v1/organization/agents": { items: [continuationAgent], total: 1 },
        [`/api/v1/agents/${continuationAgent.ref}`]: continuationAgent,
        [`/api/v1/runs/${continuationRun.ref}`]: continuationRun,
        [`/api/v1/runs/${continuationRun.ref}/runtime-revision-diff`]: {
          current: {
            ref: "revision_user_choice",
            runRef: continuationRun.ref,
            sessionRef: continuationRun.sessionRef,
            version: 1,
            attempt: 1,
            revisionDigest: "2".repeat(64),
            createdAt: "2026-12-30T06:35:12Z",
            selection: {
              accountRef: "pacc_primary",
              providerDefinitionKey: "first",
              model: "primary",
              reason: "USER_CHOICE",
            },
          },
          changes: [],
        },
        [`/api/v1/runs/${continuationRun.ref}/graph`]: {
          run: continuationRun,
          graph: continuationGraph,
        },
        [`/api/v1/runs/${continuationRun.ref}/events`]: {
          complete: true,
          items: [],
        },
        [`/api/v1/runs/${continuationRun.ref}/messages`]: { items: [] },
        [`/api/v1/projects/${alpha.project.ref}/telegram-subscription`]: {
          audience: "PROJECT",
          canManage: false,
          launchChannels: [],
          personalLaunchSelectionSupported: true,
        },
        [`/api/v1/projects/${alpha.project.ref}/run-attachment-eligibility`]: {
          projectRef: alpha.project.ref,
          runRef: continuationRun.ref,
          runVersion: continuationRun.version,
          targetType: continuationRun.target.type,
          targetRef: continuationRun.target.ref,
          modelChoices: [
            {
              ref: "choice_" + "1".repeat(64),
              model: "primary",
              provider: "first",
              current: true,
            },
            {
              ref: "choice_" + "2".repeat(64),
              model: "alternative",
              provider: "second",
              current: false,
            },
          ],
          eligible: false,
          reason: "AGENT_CAPABILITY_REQUIRED",
          digest: "0".repeat(64),
        },
      }
    : {};
  const workflowReads: Record<string, unknown> = withWorkflow
    ? {
        "/api/v1/agents": { items: [coordinator] },
        "/api/v1/organization/agents": { items: [coordinator], total: 1 },
        "/api/v1/workflows": { items: [workflow], total: 1 },
        "/api/v1/organization/workflows": { items: [workflow], total: 1 },
        [`/api/v1/agents/${coordinator.ref}`]: coordinator,
        [`/api/v1/workflows/${workflow.ref}`]: workflow,
        [`/api/v1/runs/${workflowRun.ref}`]: activityRoot,
        [`/api/v1/runs/${workflowRun.ref}/graph`]: {
          run: activityRoot,
          graph: withActivity
            ? {
                ...workflowGraph,
                nodes: [coordinatorNode, participantNode],
                sequence: 1,
              }
            : workflowGraph,
        },
        [`/api/v1/runs/${workflowRun.ref}/messages`]: { items: [] },
        [`/api/v1/projects/${workflow.projectRef}/telegram-subscription`]: {
          canManage: false,
        },
        [`/api/v1/projects/${workflow.projectRef}/run-attachment-eligibility`]:
          {
            projectRef: workflow.projectRef,
            targetType: "WORKFLOW",
            targetRef: workflow.ref,
            eligible: false,
            reason: "AGENT_CAPABILITY_REQUIRED",
            digest: "0".repeat(64),
            runVersion: 0,
          },
        "/api/v1/owner-gates": { items: [] },
      }
    : {};
  const activityReads: Record<string, unknown> = withActivity
    ? {
        [`/api/v1/runs/${priorRun.ref}/graph`]: {
          run: priorRun,
          graph: {
            ...workflowGraph,
            runRef: priorRun.ref,
            nodes: [priorNode],
            sequence: 1,
          },
        },
        [`/api/v1/runs/${workflowRun.ref}/events`]: {
          complete: true,
          items: [
            activityEvent(workflowRun, participantNode, "Ответ участника"),
          ],
        },
        [`/api/v1/runs/${priorRun.ref}/events`]: {
          complete: true,
          items: [
            activityEvent(priorRun, priorNode, "**Ранний ответ координатора**"),
          ],
        },
        [`/api/v1/runs/${participantRun.ref}`]: participantRun,
        [`/api/v1/runs/${priorRun.ref}/messages`]: { items: sentMessages },
      }
    : {};
  await installSyntheticCsrf(context, "s");
  await context.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (await handleSyntheticRuntimeRequest(route, url, unexpected)) return;
    if (
      (withWorkflow || withContinuation) &&
      request.method() === "GET" &&
      url.pathname ===
        `/api/v1/projects/${workflow.projectRef}/mattermost-subscription`
    ) {
      const audience = url.searchParams.get("audience");
      expect(["PROJECT", "PERSONAL"]).toContain(audience);
      if (withContinuation) {
        const personal = audience === "PERSONAL";
        const ref = personal
          ? mattermostPersonalChannel
          : mattermostProjectChannel;
        return route.fulfill({
          json: {
            audience,
            canManage: false,
            subscription: {
              ref,
              projectRef: alpha.project.ref,
              connectionRef: "conn_mattermost_fixture",
              version: 1,
              state: "ACTIVE",
              eventTypes: ["FINISHED"],
              personal,
              enabled: true,
              updatedAt: alpha.project.updatedAt,
            },
            launchChannels: [{ ref, kind: "MATTERMOST" }],
          },
        });
      }
      return route.fulfill({ json: { audience, canManage: false } });
    }
    if (
      withContinuation &&
      request.method() === "POST" &&
      url.pathname === `/api/v1/sessions/${continuationRun.sessionRef}/turns`
    ) {
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      continuedTurns.push(request.postDataJSON() as TurnInput);
      return route.fulfill({
        status: 201,
        json: { run: continuationRun, graph: continuationGraph },
      });
    }
    if (
      withWorkflow &&
      request.method() === "POST" &&
      url.pathname ===
        `/api/v1/runs/${withActivity ? priorRun.ref : workflowRun.ref}/messages/attachment-preflight`
    ) {
      const { sessionRefs } = request.postDataJSON() as {
        sessionRefs: string[];
      };
      const preparing = scenario === "ATTACHMENT_PREPARING";
      if (preparing && sessionRefs.length) exactAttachmentChecks++;
      const allowed = preparing && exactAttachmentChecks > 1;
      await route.fulfill({
        json: {
          recipients: sessionRefs.map((sessionRef) => ({
            sessionRef,
            title:
              sessionRef === participantRun.sessionRef
                ? participantNode.displayName
                : coordinator.name,
            state: allowed ? "ACCEPTED" : "FAILED",
            ...(allowed
              ? {}
              : {
                  reason: preparing
                    ? "ATTACHMENT_SESSION_UNAVAILABLE"
                    : "AGENT_CAPABILITY_REQUIRED",
                }),
          })),
        },
      });
      return;
    }
    if (
      withActivity &&
      request.method() === "POST" &&
      url.pathname === `/api/v1/runs/${priorRun.ref}/messages`
    ) {
      const body = request.postDataJSON() as {
        mode: WorkMessage["mode"];
        text: string;
        sessionRefs: string[];
      };
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      if (body.mode === "STOP") participantPaused = true;
      if (body.mode === "RESUME") participantPaused = false;
      const sequence = sentMessages.length + 1;
      const coordinatorUnavailable = allFinished && !finishedCoordinator;
      const message: WorkMessage = {
        ref: `msg_logical_fixture_${String(sequence)}`,
        rootRunRef: priorRun.ref,
        sequence,
        version: 1,
        mode: body.mode,
        text: body.text,
        mine: true,
        authorName: bootstrap.currentUser.displayName,
        createdAt: workflowRun.createdAt,
        recipients: body.sessionRefs.map((sessionRef) => ({
          sessionRef,
          title:
            sessionRef === participantRun.sessionRef
              ? participantNode.displayName
              : coordinatorNode.displayName,
          state:
            body.mode === "STOP"
              ? "STOPPED"
              : body.mode === "RESUME"
                ? "RESUMED"
                : coordinatorUnavailable &&
                    sessionRef !== participantRun.sessionRef
                  ? "FAILED"
                  : "WAIT_TASK",
          ...(coordinatorUnavailable && sessionRef !== participantRun.sessionRef
            ? { reason: "SESSION_REQUIRES_CONTINUATION" }
            : {}),
        })),
      };
      sentMessages.push(message);
      await route.fulfill({ status: 202, json: message });
      return;
    }
    if (
      withWorkflow &&
      request.method() === "POST" &&
      url.pathname === "/api/v1/runs"
    ) {
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      expect(request.headers()["x-csrf-token"]).toBeTruthy();
      launches.push(request.postDataJSON() as RunInput);
      await route.fulfill({
        status: 201,
        json: { run: workflowRun, graph: workflowGraph },
      });
      return;
    }
    if (url.pathname === "/api/v1/chat/pins" && request.method() === "PUT") {
      expect(request.headers()["if-match"]).toBe(`"${String(pins.version)}"`);
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      expect(request.headers()["x-csrf-token"]).toBeTruthy();
      const body = request.postDataJSON() as { items: ChatPinIdentity[] };
      pins = { version: pins.version + 1, items: body.items.map(pinReadback) };
      pinWrites++;
      await route.fulfill({ json: pins });
      return;
    }
    if (
      url.pathname === "/api/v1/session/ticket" &&
      request.method() === "POST"
    ) {
      await route.fulfill({
        json: {
          ticket: "t".repeat(43),
          expiresAt: new Date(Date.now() + 30_000).toISOString(),
        },
      });
      return;
    }
    if (request.method() === "GET") {
      const projectRef = url.searchParams.get("projectRef");
      const workRef = url.searchParams.get("workRef");
      const runs = workRuns().filter(
        ({ project, work }) =>
          (!projectRef || project.ref === projectRef) &&
          (!workRef || work.executionRootRefs.includes(workRef)),
      );
      const named: Record<string, unknown> = {
        "/api/v1/bootstrap": { ...bootstrap, assistant: currentAssistant },
        "/api/v1/session": syntheticBrowserSession(),
        "/api/v1/branding": { version: 1 },
        "/api/v1/chat/pins": pins,
        "/api/v1/projects": {
          items: projects,
          nextActions: [],
        },
        "/api/v1/runs":
          url.searchParams.get("logicalWorksOnly") === "true"
            ? {
                items: [],
                works: runs.map(({ work }) => work),
                total: runs.length,
              }
            : { items: runs.map(({ run }) => run), total: runs.length },
        "/api/v1/agents": { items: [] },
        "/api/v1/workflows": { items: [] },
        "/api/v1/system-assistant": currentAssistant,
        [`/api/v1/agents/${systemAgent.ref}`]: systemAgent,
        ...(withAssistant
          ? {
              [`/api/v1/agents/${projectAssistantAgent.ref}`]:
                projectAssistantAgent,
              [`/api/v1/agents/${projectAssistantAgent.ref}/runtime-configuration`]:
                {
                  environmentBinding: { agentRef: projectAssistantAgent.ref },
                  environment: {
                    ready: projectEnvironmentReady,
                    readinessBlockers: projectEnvironmentReady
                      ? []
                      : ["DEFAULT_ROLE_IMAGE_STALE"],
                  },
                },
            }
          : {}),
        "/api/v1/assistant-conversations": {
          items: withAssistant
            ? assistantConversations.filter(
                (conversation) =>
                  conversation.projectRef === (projectRef ?? undefined) &&
                  conversation.assistantScope ===
                    url.searchParams.get("assistantScope") &&
                  conversation.state ===
                    (url.searchParams.get("state") ?? "ACTIVE") &&
                  (!url.searchParams.get("assistantRef") ||
                    conversation.assistantRef ===
                      url.searchParams.get("assistantRef")) &&
                  (!url.searchParams.get("query") ||
                    conversation.ref === url.searchParams.get("query")),
              )
            : [],
        },
        ...Object.fromEntries(
          projects.flatMap<[string, unknown]>((project) => [
            [`/api/v1/projects/${project.ref}`, project],
            [
              `/api/v1/projects/${project.ref}/assistant`,
              {
                ref: `profile_${project.ref}`,
                projectRef: project.ref,
                agentRef: `agent_${project.ref}`,
                name: `Помощник ${project.name}`,
                state: "ACTIVE",
                version: 1,
                createdAt: project.updatedAt,
                updatedAt: project.updatedAt,
              },
            ],
          ]),
        ),
        ...(scenario === "RECIPE"
          ? {
              [`/api/v1/runs/${recipeRunRef}/events`]: {
                complete: true,
                items: recipeEvents.filter(
                  (event) =>
                    event.sequence >
                    Number(url.searchParams.get("afterSequence") ?? 0),
                ),
              },
              [`/api/v1/runs/${recipeRunRef}/graph`]: {
                run: recipeRun,
                graph: recipeGraph,
              },
            }
          : {}),
        ...workflowReads,
        ...activityReads,
        ...continuationReads,
      };
      if (Object.hasOwn(named, url.pathname)) {
        await route.fulfill({
          json: named[url.pathname],
          headers: { ETag: '"1"' },
        });
        return;
      }
    }
    if (url.pathname.startsWith("/api/")) {
      unexpected.push(`${request.method()} ${url.pathname}`);
      await route.fulfill({
        status: 501,
        json: { code: "UNHANDLED_SYNTHETIC_API" },
      });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });
  await context.routeWebSocket("**/*", (socket) => {
    socket.onMessage((data) => {
      const input = JSON.parse(String(data)) as {
        type: string;
        requestRef: string;
        projectRef?: string;
        runRef?: string;
      };
      if (
        scenario === "RECIPE" &&
        input.type === "SUBSCRIBE_RUN" &&
        input.runRef === recipeRunRef
      ) {
        const stream = assistantStreams.get(socket);
        if (!stream)
          throw new Error("Synthetic project stream is not connected");
        stream.runSubscription = input.requestRef;
        const runStream = {
          requestRef: input.requestRef,
          streamKind: "RUN",
          streamRef: recipeRunRef,
          cursor: recipeGraph.sequence,
        };
        socket.send(
          JSON.stringify({
            ...runStream,
            type: "RUN_GRAPH_SNAPSHOT",
            snapshot: recipeGraph,
            runs: [recipeRun],
          }),
        );
        socket.send(JSON.stringify({ ...runStream, type: "RUN_READY" }));
        return;
      }
      if (input.type !== "SESSION_RESUME") return;
      if (scenario === "RECIPE" && input.projectRef === alpha.project.ref) {
        assistantStreams.set(socket, {
          requestRef: input.requestRef,
          cursor: 0,
        });
        socket.onClose(() => {
          assistantStreams.delete(socket);
        });
      }
      const runs = workRuns().filter(
        ({ project }) => !input.projectRef || project.ref === input.projectRef,
      );
      const snapshots: Array<
        [PlatformSnapshotEnvelope["kind"], PlatformSnapshotEnvelope["snapshot"]]
      > = [
        [
          "PROJECT",
          {
            catalog: {
              projects,
              nextActions: [],
              page: {},
            },
          },
        ],
        [
          "RUN",
          {
            catalog: {
              runs: runs.map(({ run }) => run),
              gates: deliveryGates.filter(
                (g) => !input.projectRef || g.projectRef === input.projectRef,
              ),
              gatesPage: {},
            },
          },
        ],
        [
          "SYSTEM_ASSISTANT",
          {
            assistant: { assistant: currentAssistant },
            conversations: {
              conversations: withAssistant
                ? assistantConversations.filter(
                    (conversation) =>
                      conversation.projectRef === input.projectRef,
                  )
                : [],
              page: {},
            },
          },
        ],
      ];
      // Доступ координатора и снимок realtime совпадают с ответом API.
      if (scenario === "LAUNCH" && input.projectRef === alpha.project.ref)
        snapshots.push([
          "AGENT",
          { catalog: { agents: [coordinator], page: {} } },
        ]);
      const platform = {
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 0,
      };
      for (const [kind, snapshot] of snapshots)
        socket.send(
          JSON.stringify({
            ...platform,
            type: "PLATFORM_SNAPSHOT",
            requestRef: input.requestRef,
            mode: "BOOTSTRAP",
            kind,
            projectRef: input.projectRef,
            snapshot,
          }),
        );
      socket.send(
        JSON.stringify({
          ...platform,
          type: "PLATFORM_READY",
          requestRef: input.requestRef,
          availableKinds: snapshots.map(([kind]) => kind),
        }),
      );
      socket.send(
        JSON.stringify({
          type: "SESSION_READY",
          requestRef: input.requestRef,
          streams: [platform],
        }),
      );
    });
  });
  return {
    unexpected,
    deliveryGates,
    continuationRun,
    continuationGraph,
    launches,
    sentMessages,
    continuedTurns,
    applyRecipe: () => {
      recipeApplied = true;
    },
    pinWrites: () => pinWrites,
    recipeStreams: () =>
      [...assistantStreams.values()].filter((stream) => stream.runSubscription)
        .length,
    publishRecipeTool: (state: "RUNNING" | "SUCCEEDED") => {
      const current = activityEvent(
        recipeRun,
        recipeNode,
        "Подготовка рецепта",
      );
      const sequence = state === "RUNNING" ? 1 : 2;
      const revision = sequence + 1;
      const event: RunEvent = {
        ...current,
        ref: `event_recipe_tool_${String(sequence)}`,
        sequence,
        graphRevision: revision,
        type: "TOOL_CALL_RECORDED",
        messageKind: "TOOL_CALL",
        message: undefined,
        nodeRef: undefined,
        run: {
          ...current.run,
          graphRevision: revision,
          lastEventSequence: sequence,
          version: revision,
        },
        toolCall: {
          ref: "tool_call_project_recipe",
          tool: "find_platform_resources",
          state,
          revision: sequence,
          safeParameters: {},
          safeResult: state === "SUCCEEDED" ? "Поиск завершён" : "",
          durationMs: state === "SUCCEEDED" ? 42 : 0,
        },
      };
      recipeEvents.push(event);
      recipeGraph.sequence = sequence;
      recipeGraph.revision = revision;
      recipeRun.lastEventSequence = sequence;
      recipeRun.version = revision;
      for (const [socket, stream] of assistantStreams)
        if (stream.runSubscription)
          socket.send(
            JSON.stringify({
              type: "RUN_EVENT",
              requestRef: stream.runSubscription,
              streamKind: "RUN",
              streamRef: recipeRunRef,
              cursor: sequence,
              event,
            }),
          );
    },
    publishRecipe: (update: Partial<AssistantPlan> = {}) => {
      const parameters = {
        projectRef: alpha.project.ref,
        targetType: "WORKFLOW",
        targetRef: workflow.ref,
        expectedWorkflowRevisionRef: workflowRevisionRef,
        coordinatorAgentRef: coordinator.ref,
        title: "Рецепт запуска",
        task: userTurn.content,
        input: {
          brief: "Цель",
          publish: false,
          retries: 2,
          priority: "норма",
          deadline: "2026-12-11",
          ticket: "Тест",
        },
      };
      const plan: AssistantPlan = {
        ref: "plan_project_recipe",
        conversationRef: projectConversation.ref,
        projectRef: alpha.project.ref,
        state: "DRAFT",
        version: 1,
        revision: 1,
        applied: false,
        operations: [
          {
            ref: "operation_project_recipe",
            type: "LAUNCH_RUN",
            action: "EXECUTE",
            title: parameters.title,
            summary: "",
            selected: true,
            permitted: true,
            validationProblems: [],
            target: {
              kind: "WORKFLOW",
              ref: workflow.ref,
              name: workflow.name,
            },
            parameters,
            before: {},
            after: parameters,
          },
        ],
        auditSummary: parameters.title,
        validationProblems: [],
        contentDigest: "a".repeat(64),
        nextActions: ["EDIT", "VALIDATE"],
        ...update,
      };
      projectConversation.version++;
      projectConversation.turns = [
        { ...userTurn, state: "COMPLETED" },
        {
          ref: "turn_plan_project_recipe",
          content: "Рецепт подготовлен",
          sequence: 2,
          role: "ASSISTANT",
          source: { origin: "ORDINARY" },
          state: "COMPLETED",
          createdAt: alpha.project.updatedAt,
          plan,
        },
      ];
      for (const [socket, stream] of assistantStreams)
        socket.send(
          JSON.stringify({
            type: "PLATFORM_SNAPSHOT",
            requestRef: stream.requestRef,
            streamKind: "PLATFORM",
            streamRef: "PLATFORM",
            cursor: ++stream.cursor,
            mode: "DELTA",
            kind: "SYSTEM_ASSISTANT",
            eventName: "ASSISTANT_CONVERSATION_CHANGED",
            projectRef: alpha.project.ref,
            snapshot: {
              assistant: { assistant: currentAssistant },
              conversations: { conversations: [projectConversation], page: {} },
            },
          }),
        );
      return plan;
    },
    completeWork: () => {
      allFinished = true;
    },
    exactAttachmentChecks: () => exactAttachmentChecks,
    publishProjectEnvironment: () => {
      projectEnvironmentReady = true;
    },
  };
}

// Вкладки могут догружать ресурсы даже после перехода к созданному запуску.
// Сначала останавливаем их запросы, затем дожидаемся обработчиков до закрытия контекста.
test.afterEach(async ({ context }) => {
  await Promise.all(context.pages().map((page) => page.close()));
  await context.unrouteAll({ behavior: "wait" });
});

test("две вкладки сохраняют проекты и деревья независимо с общими закреплениями", async ({
  context,
  page: first,
  browserName,
}) => {
  const { unexpected, pinWrites } = await installChatNavigationFixture(context);
  const exceptions: string[] = [];
  const second = await context.newPage();
  for (const tab of [first, second]) {
    await tab.setViewportSize({ width: 1440, height: 900 });
    tab.on("pageerror", (error) => exceptions.push(error.message));
    tab.on("console", (message) => {
      if (message.type() === "error") exceptions.push(message.text());
    });
  }
  await Promise.all([
    first.goto(`/projects/${alpha.project.ref}/runs`),
    second.goto(`/projects/${beta.project.ref}/runs`),
  ]);
  const firstSidebar = first.locator("#primary-navigation");
  const secondSidebar = second.locator("#primary-navigation");
  const firstResize = first.getByRole("separator", {
    name: "Ширина левой панели",
  });
  const secondResize = second.getByRole("separator", {
    name: "Ширина левой панели",
  });
  await expect(firstResize).toHaveAttribute("aria-valuenow", "348");
  // В Firefox без окна полосы прокрутки могут быть скрыты даже при
  // явно заданном thin. Сравниваем с таким же стилем у контрольного элемента
  // и отдельно проверяем применимое правило боковой панели.
  const scrollbar =
    browserName === "firefox"
      ? await firstSidebar.evaluate((sidebar) => {
          const declared = Array.from(document.styleSheets).some((sheet) =>
            Array.from(sheet.cssRules).some(
              (rule) =>
                rule instanceof CSSStyleRule &&
                rule.selectorText.includes(".sidebar") &&
                sidebar.matches(rule.selectorText) &&
                rule.style.getPropertyValue("scrollbar-width") === "thin",
            ),
          );
          if (!declared) throw new Error("Missing thin sidebar scrollbar rule");
          const probe = document.createElement("aside");
          probe.style.setProperty("scrollbar-width", "thin", "important");
          document.body.append(probe);
          const width =
            getComputedStyle(probe).getPropertyValue("scrollbar-width");
          probe.remove();
          return width;
        })
      : "thin";
  expect(["thin", "none"]).toContain(scrollbar);
  await expect(firstSidebar).toHaveCSS("scrollbar-width", scrollbar);
  await first.bringToFront();
  await firstResize.press("ArrowRight");
  await expect(firstResize).toHaveAttribute("aria-valuenow", "360");
  const grip = await firstResize.boundingBox();
  if (!grip) throw new Error("Sidebar resize handle is unavailable");
  await first.mouse.move(grip.x + grip.width / 2, grip.y + grip.height / 2);
  await first.mouse.down();
  await first.mouse.move(
    grip.x + grip.width / 2 + 40,
    grip.y + grip.height / 2,
    { steps: 4 },
  );
  await first.mouse.up();
  await expect(firstSidebar).toHaveCSS("width", "400px");
  await expect(secondResize).toHaveAttribute("aria-valuenow", "348");
  const firstChat = firstSidebar.getByRole("navigation", { name: "Чаты" });
  const secondChat = secondSidebar.getByRole("navigation", { name: "Чаты" });
  const firstWork = firstChat.getByRole("link", {
    name: /^Работа Альфа(?: В очереди)?(?: Непрочитанное)?$/,
  });
  const secondWork = secondChat.getByRole("link", {
    name: /^Работа Бета(?: В очереди)?(?: Непрочитанное)?$/,
  });

  await firstSidebar.getByRole("button", { name: "Чаты", exact: true }).click();
  await expect(firstChat.locator('[data-section="runs"]')).toHaveCount(0);
  await expect(
    firstChat.getByRole("link", { name: "Архив Альфа" }),
  ).toHaveCount(0);
  await firstChat
    .getByRole("button", { name: "Архив Альфа", exact: true })
    .click();
  await expect(firstWork).toBeVisible();
  await expect(firstWork).toHaveCSS("min-height", "44px");
  await expect(firstWork.locator(".chat-avatar")).toBeVisible();
  await expect(firstWork.getByTitle("Непрочитанное")).toBeVisible();
  await firstChat
    .getByRole("button", { name: "Процессы", exact: true })
    .click();
  await expect(
    firstChat.getByRole("button", { name: "Процессы", exact: true }),
  ).toHaveAttribute("aria-expanded", "false");
  await firstChat
    .getByRole("button", { name: `Раскрыть: ${alpha.work.title}`, exact: true })
    .click();
  const firstSession = firstChat.getByRole("link", {
    name: /^Сессия Альфа(?: В очереди)?(?: Непрочитанное)?$/,
  });
  await expect(firstSession).toBeVisible();
  await expect(firstSession.locator(".chat-avatar")).toBeVisible();
  await expect(
    firstSession
      .locator("..")
      .getByRole("button", { name: /^(Раскрыть|Свернуть):/ }),
  ).toHaveCount(0);
  await expect(
    secondSidebar.getByRole("button", { name: "Платформа", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(second).toHaveURL(
    new RegExp(`/projects/${beta.project.ref}/runs$`),
  );

  await second.bringToFront();
  await secondSidebar
    .getByRole("button", { name: "Чаты", exact: true })
    .click();
  await secondChat
    .getByRole("button", { name: "Архив Бета", exact: true })
    .click();
  await expect(secondWork).toBeVisible();
  await expect(
    secondChat.getByRole("link", {
      name: /^Сессия Бета(?: В очереди)?(?: Непрочитанное)?$/,
    }),
  ).toHaveCount(0);
  await expect(
    secondChat.getByRole("button", { name: "Сотрудники", exact: true }),
  ).toHaveAttribute("aria-expanded", "true");
  const pinAlpha = firstChat.getByRole("button", {
    name: `Закрепить: ${alpha.work.title}`,
    exact: true,
  });
  await first.bringToFront();
  await firstChat
    .getByRole("button", { name: `Свернуть: ${alpha.work.title}`, exact: true })
    .blur();
  await first.mouse.move(900, 600);
  for (const title of ["Сотрудники", alpha.work.title, "Сессия Альфа"]) {
    await expect(
      firstChat.getByRole("button", {
        name: `Закрепить: ${title}`,
        exact: true,
      }),
    ).toHaveCSS("opacity", "0");
  }
  await pinAlpha.focus();
  await expect(pinAlpha).toHaveCSS("opacity", "1");
  await pinAlpha.blur();
  await firstWork.hover();
  await expect(pinAlpha).toHaveCSS("opacity", "1");
  await pinAlpha.click();
  await expect(
    secondChat.getByRole("link", { name: /Работа Альфа.*Альфа/ }),
  ).toBeVisible();
  await expect(secondWork).toBeVisible();
  expect(pinWrites()).toBe(1);

  await second.bringToFront();
  await secondSidebar
    .getByRole("button", { name: "Платформа", exact: true })
    .click();
  await expect(second).toHaveURL(
    new RegExp(`/projects/${beta.project.ref}/runs$`),
  );
  await first.reload();
  await second.reload();
  await expect(firstResize).toHaveAttribute("aria-valuenow", "400");
  await expect(secondResize).toHaveAttribute("aria-valuenow", "348");
  await expect(
    firstSidebar.getByRole("button", { name: "Чаты", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(
    firstChat.getByRole("link", {
      name: /^Сессия Альфа(?: В очереди)?(?: Непрочитанное)?$/,
    }),
  ).toBeVisible();
  await expect(
    firstChat.getByRole("button", { name: "Процессы", exact: true }),
  ).toHaveAttribute("aria-expanded", "false");
  await expect(
    secondSidebar.getByRole("button", { name: "Платформа", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await second.bringToFront();
  await secondSidebar
    .getByRole("button", { name: "Чаты", exact: true })
    .click();
  await expect(secondWork).toBeVisible();
  await expect(
    secondChat.getByRole("button", { name: "Процессы", exact: true }),
  ).toHaveAttribute("aria-expanded", "true");
  await expect(
    secondChat.getByRole("link", {
      name: /^Сессия Бета(?: В очереди)?(?: Непрочитанное)?$/,
    }),
  ).toHaveCount(0);
  for (const [tab, project] of [
    [first, alpha.project],
    [second, beta.project],
  ] as const) {
    await expect(
      tab.locator("#chat-project-pin").getByRole("button", {
        name: `Закрепить: ${project.name}`,
        exact: true,
      }),
    ).toHaveCSS("opacity", "0");
    await expect(tab.locator(".topbar-project-picker")).toContainText(
      project.name,
    );
  }
  await expect(
    secondChat.getByRole("link", { name: /Работа Альфа.*Альфа/ }),
  ).toBeVisible();
  expect(pinWrites()).toBe(1);
  await secondWork.hover();
  await secondChat
    .getByRole("button", { name: `Закрепить: ${beta.work.title}`, exact: true })
    .click();
  const firstPins = firstChat.locator(".chat-navigation__pin-item");
  const secondPins = secondChat.locator(".chat-navigation__pin-item");
  await expect(firstPins.nth(1)).toContainText(beta.work.title);
  const alphaGrip = firstChat.getByRole("button", {
    name: `Переместить: ${alpha.work.title}`,
    exact: true,
  });
  const betaGrip = firstChat.getByRole("button", {
    name: `Переместить: ${beta.work.title}`,
    exact: true,
  });
  await first.bringToFront();
  await betaGrip.press("ArrowUp");
  await expect(firstPins.first()).toContainText(beta.work.title);
  await expect(betaGrip).toBeFocused();
  await expect(secondPins.first()).toContainText(beta.work.title);
  // Движение через границу строк должно вызвать dragover до отпускания мыши.
  await expect(alphaGrip).toHaveAttribute("draggable", "true");
  await alphaGrip.dragTo(firstPins.first(), {
    steps: 12,
    targetPosition: { x: 30, y: 6 },
  });
  await expect(firstPins.first()).toContainText(alpha.work.title);
  await expect(secondPins.first()).toContainText(alpha.work.title);
  expect(pinWrites()).toBe(4);
  await first.mouse.move(900, 600);
  await expect(
    firstPins.first().getByRole("button", {
      name: `Открепить: ${alpha.work.title}`,
      exact: true,
    }),
  ).toHaveCSS("opacity", "1");
  await second.bringToFront();
  await second.evaluate(() => sessionStorage.clear());
  await second.goto(`/projects/${beta.project.ref}/runs`);
  await expect(secondResize).toHaveAttribute("aria-valuenow", "400");
  await expect(
    second.getByRole("heading", { name: "Запуски", exact: true, level: 1 }),
  ).toBeVisible();
  // После заголовка ещё загружаются работы и аватары. Оставляем перехват
  // запросов до закрытия вкладок, чтобы браузер не обращался к тестовому домену.
  await expect(
    second.locator(".runs-board").getByRole("link", {
      name: beta.work.title,
      exact: true,
    }),
  ).toBeVisible();
  expect(unexpected).toEqual([]);
  expect(exceptions).toEqual([]);
});

for (const state of ["ACTIVE", "DISABLED", "EXPANDED"] as const) {
  test(`поздний ответ помощника не сдвигает нажатую ссылку сотрудника, ${state}`, async ({
    context,
    page,
  }) => {
    const { unexpected, launches } = await installChatNavigationFixture(
      context,
      "ACTIVITY",
    );
    const projectPath = `/projects/${alpha.project.ref}`;
    let delayProfile = state !== "EXPANDED";
    let release!: () => void;
    const response = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route(`**/api/v1${projectPath}/assistant`, async (route) => {
      if (!delayProfile) return route.fallback();
      await response;
      if (state !== "DISABLED") return route.fallback();
      await route.fulfill({
        json: {
          ref: `profile_${alpha.project.ref}`,
          projectRef: alpha.project.ref,
          agentRef: `agent_${alpha.project.ref}`,
          name: `Помощник ${alpha.project.name}`,
          state,
          version: 1,
          createdAt: alpha.project.updatedAt,
          updatedAt: alpha.project.updatedAt,
        },
      });
    });
    try {
      await page.goto(`${projectPath}/runs`);
      const sidebar = page.locator("#primary-navigation");
      await sidebar.getByRole("button", { name: "Чаты", exact: true }).click();
      const chat = sidebar.getByRole("navigation", { name: "Чаты" });
      const dialogFilter = chat.getByRole("combobox", {
        name: "Состояние диалогов",
        exact: true,
      });
      if (state === "EXPANDED") {
        await chat
          .getByRole("button", { name: "Раскрыть: Помощник Альфа" })
          .click();
        await expect(dialogFilter).toBeVisible();
        delayProfile = true;
        await page.reload();
      }
      const target = chat.getByRole("link", {
        name: coordinator.name,
        exact: true,
      });
      const assistant = chat.getByRole("link", {
        name: `Помощник ${alpha.project.name}`,
        exact: true,
      });
      await expect(
        chat.getByRole("button", {
          name: `Раскрыть: ${coordinator.name}`,
          exact: true,
        }),
      ).toBeVisible();
      const pending = chat.locator(
        ".chat-project-section .chat-nav-row[role=status]",
      );
      await expect(pending).toBeVisible();
      await expect(assistant).toHaveCount(0);
      await target.hover();
      const before = await target.boundingBox();
      // Профиль приходит между нажатием и отпусканием в тех же координатах.
      await page.mouse.down();
      release();
      await expect(pending).toBeHidden();
      const after = await target.boundingBox();
      await page.mouse.up();
      expect(after?.y).toBe(before?.y);
      await expect(page).toHaveURL(
        `${projectPath}/runs/new?chat=1&targetType=AGENT&targetRef=${coordinator.ref}`,
      );
      await expect(pending).toHaveCount(0);
      if (state !== "DISABLED") await expect(assistant).toBeVisible();
      if (state === "EXPANDED") await expect(dialogFilter).toBeVisible();
      expect(launches).toHaveLength(0);
      expect(unexpected).toEqual([]);
    } finally {
      release();
    }
  });
}

test("выбор сотрудника и процесса разделяет личные чаты и сессии процесса и открывает черновик", async ({
  context,
  page,
}) => {
  const { unexpected, launches } = await installChatNavigationFixture(
    context,
    "ACTIVITY",
  );
  const projectPath = `/projects/${alpha.project.ref}`;
  await page.goto(`${projectPath}/runs`);
  const sidebar = page.locator("#primary-navigation");
  const chat = sidebar.getByRole("navigation", { name: "Чаты" });
  await sidebar.getByRole("button", { name: "Чаты", exact: true }).click();

  for (const [kind, target] of [
    ["AGENT", coordinator],
    ["WORKFLOW", workflow],
  ] as const) {
    const link = chat.getByRole("link", { name: target.name, exact: true });
    const targetBranch = link.locator("../..");
    const disclose = targetBranch.getByRole("button", {
      name: `Раскрыть: ${target.name}`,
      exact: true,
    });
    const historical = targetBranch.getByRole("link", {
      name: new RegExp(
        kind === "WORKFLOW" ? workFixture.title : alpha.work.title,
      ),
    });
    await expect(disclose).toHaveAttribute("aria-expanded", "false");
    await expect(historical).toHaveCount(0);
    await link.click();
    await expect(page).toHaveURL(
      `${projectPath}/runs/new?chat=1&targetType=${kind}&targetRef=${target.ref}`,
    );
    await expect(
      targetBranch.getByRole("button", {
        name: `Свернуть: ${target.name}`,
        exact: true,
      }),
    ).toHaveAttribute("aria-expanded", "true");
    const base = `${projectPath}/runs/${priorRun.ref}?chat=1`;
    const directSession = base + `&sessionRef=${workflowRun.sessionRef}`;
    await expect(historical).toHaveAttribute(
      "href",
      kind === "WORKFLOW"
        ? base
        : `${projectPath}/runs/${alpha.run.ref}?chat=1&sessionRef=${alpha.run.sessionRef}`,
    );
    await expect(
      targetBranch.getByRole("link", {
        name: new RegExp(
          kind === "AGENT" ? workFixture.title : alpha.work.title,
        ),
      }),
    ).toHaveCount(0);
    if (kind === "WORKFLOW") {
      await expect(
        targetBranch.getByRole("link", { name: new RegExp(workFixture.title) }),
      ).toHaveCount(1);
      await targetBranch
        .getByRole("button", {
          name: `Раскрыть: ${workFixture.title}`,
          exact: true,
        })
        .click();
      await expect(
        targetBranch.getByRole("link", { name: /^Координатор / }),
      ).toHaveAttribute("href", directSession);
      await expect(
        targetBranch.getByRole("link", { name: /^Участник проверки/ }),
      ).toHaveAttribute(
        "href",
        base + `&sessionRef=${participantRun.sessionRef}`,
      );
    }
  }
  await expect(chat.locator("[data-section]")).toHaveCount(2);
  await expect(chat.locator('[data-section="runs"]')).toHaveCount(0);
  await chat.getByRole("button", { name: "Процессы", exact: true }).click();
  const path = `${projectPath}/runs/${priorRun.ref}?chat=1&sessionRef=${participantRun.sessionRef}`;
  await page.goto(path);
  await expect(chat.locator('[aria-current="page"]')).toHaveAttribute(
    "href",
    path,
  );
  await expect(
    chat.locator('[data-section="workflows"] button[aria-expanded]').first(),
  ).toHaveAttribute("aria-expanded", "true");
  await expect(
    chat.getByRole("link", { name: new RegExp(workFixture.title) }),
  ).toHaveCount(1);
  expect(launches).toEqual([]);
  expect(unexpected).toEqual([]);
});

test("Ход работы собирает логическую историю и продолжает выбранную сессию", async ({
  context,
  page,
}) => {
  const copied: string[] = [];
  await page.exposeFunction("copyFixture", (text: string) => copied.push(text));
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", {
      value: {
        writeText: (
          window as unknown as { copyFixture: (text: string) => Promise<void> }
        ).copyFixture,
      },
      configurable: true,
    });
  });
  const { unexpected, sentMessages, completeWork } =
    await installChatNavigationFixture(context, "ACTIVITY");
  // Остановку разрешаем только для выбранного участника. У координатора
  // и остальных запусков остаются исходные действия без CANCEL.
  await page.route(`**/api/v1/runs/${participantRun.ref}`, (route) =>
    route.request().method() === "GET"
      ? route.fulfill({
          json: { ...participantRun, nextActions: ["CANCEL"] } satisfies Run,
        })
      : route.fallback(),
  );
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") errors.push(message.text());
  });
  await page.setViewportSize({ width: 1440, height: 900 });
  const path = `/projects/${alpha.project.ref}/runs/${workflowRun.ref}`;
  await page.goto(path);
  await page.getByRole("button", { name: "Ход работы", exact: true }).click();
  const activity = page.getByRole("dialog", {
    name: "Ход работы",
    exact: true,
  });
  await expect(
    activity.getByText("Ранний ответ координатора", { exact: true }),
  ).toBeVisible();
  await expect(
    activity.getByText("Ответ участника", { exact: true }),
  ).toBeVisible();
  const input = activity.getByRole("textbox", {
    name: "Дополнительное задание",
  });
  const microphone = activity.getByRole("button", {
    name: "Голосовой ввод",
    exact: true,
  });
  const send = activity.getByRole("button", { name: "Отправить", exact: true });
  await expect(microphone).toBeDisabled();
  await microphone.focus();
  await expect(activity.getByRole("tooltip")).toContainText(
    "Настройте распознавание речи в администрировании.",
  );
  const fieldBounds = await input.boundingBox();
  const micBounds = await microphone.boundingBox();
  const sendBounds = await send.boundingBox();
  if (!fieldBounds || !micBounds || !sendBounds)
    throw new Error("Chat composer controls are not rendered");
  expect(micBounds.x).toBeGreaterThan(fieldBounds.x + fieldBounds.width / 2);
  expect(sendBounds.x).toBeGreaterThan(micBounds.x);
  for (const control of [micBounds, sendBounds]) {
    expect(control.y).toBeGreaterThan(fieldBounds.y);
    expect(control.y + control.height).toBeLessThan(
      fieldBounds.y + fieldBounds.height,
    );
    expect(control.x + control.width).toBeLessThan(
      fieldBounds.x + fieldBounds.width,
    );
  }
  const debug = activity.getByRole("button", { name: "Режим отладки" });
  await expect(debug).toBeVisible();
  expect((await debug.boundingBox())?.y ?? 0).toBeGreaterThan(
    sendBounds.y + sendBounds.height,
  );
  await input.fill("@");
  const suggestion = activity
    .getByRole("list", { name: "Выберите получателя" })
    .getByRole("button")
    .first();
  await expect(suggestion).toBeVisible();
  await expect(suggestion.locator(".chat-avatar")).toBeVisible();
  const suggestionBounds = await suggestion.boundingBox();
  const inputWithSuggestions = await input.boundingBox();
  if (!suggestionBounds || !inputWithSuggestions)
    throw new Error("Missing recipient suggestion or input");
  expect(suggestionBounds.y + suggestionBounds.height).toBeLessThan(
    inputWithSuggestions.y,
  );
  const answerAvatar = activity
    .locator(".run-activity-item")
    .filter({
      hasText: "Ранний ответ координатора",
    })
    .locator(".chat-avatar img");
  await expect(answerAvatar).toBeVisible();
  const replyCopy = activity
    .locator(".run-activity-item")
    .filter({ hasText: "Ранний ответ координатора" })
    .getByRole("button", { name: "Скопировать ответ в Markdown" });
  await answerAvatar.hover();
  await expect(replyCopy).toHaveCSS("opacity", "1");
  await page.mouse.move(1, 1);
  await replyCopy.focus();
  await expect(replyCopy).toHaveCSS("opacity", "1");
  await replyCopy.press("Enter");
  await expect.poll(() => copied).toEqual(["**Ранний ответ координатора**"]);
  await page.evaluate(() =>
    Object.defineProperty(navigator, "clipboard", { value: undefined }),
  );
  await replyCopy.click();
  await expect(
    activity.getByText("Не удалось скопировать ответ"),
  ).toBeVisible();
  expect(
    await suggestion.locator(".chat-avatar img").getAttribute("src"),
  ).toEqual(await answerAvatar.getAttribute("src"));
  await input.press("Escape");
  await expect(suggestion).toHaveCount(0);
  await expect(activity).toBeVisible();
  await input.fill("");
  await input.fill("@");
  await input.press("ArrowDown");
  await expect(suggestion).toBeFocused();
  let resolveAccess!: () => void;
  let checking = false;
  const access = new Promise<void>((resolve) => {
    resolveAccess = resolve;
  });
  await page.route(
    "**/messages/attachment-preflight",
    async (route) => {
      checking = true;
      await access;
      await route.fallback();
    },
    { times: 1 },
  );
  try {
    await suggestion.press("Enter");
    await expect.poll(() => checking).toBe(true);
    await expect(input).toHaveValue("");
    await expect(input).toBeFocused();
    await input.fill("Проверка черновика");
    await expect(send).toBeDisabled();
    await input.evaluate((field) => field.closest("form")?.requestSubmit());
    await expect(input).toHaveValue("Проверка черновика");
    expect(sentMessages).toEqual([]);
  } finally {
    resolveAccess();
  }
  await expect(send).toBeEnabled();
  await expect(input).toBeFocused();
  await expect(
    activity.getByRole("button", { name: "Остановить", exact: true }),
  ).toHaveCount(0);
  await input.fill("");
  const picker = activity.locator(".chat-choice__trigger").first();
  await expect(picker).toContainText("Координатор");
  await picker.click();
  const recipients = activity.getByRole("dialog", {
    name: "Выберите получателя",
  });
  const search = recipients.getByRole("searchbox");
  await expect(search).toBeFocused();
  await expect(
    recipients.getByRole("checkbox", { name: /Координатор/ }),
  ).toBeChecked();
  await search.fill("участ");
  await expect(recipients.getByRole("checkbox")).toHaveCount(1);
  await search.press("ArrowDown");
  await expect(recipients.getByRole("checkbox")).toBeFocused();
  await recipients.getByRole("checkbox").press("Space");
  await expect(recipients.getByRole("checkbox")).toBeChecked();
  await recipients.getByRole("checkbox").press("Escape");
  await expect(picker).toBeFocused();
  await expect(picker).toContainText("Участник проверки");
  await picker.click();
  await recipients
    .getByRole("button", { name: "Все сессии", exact: true })
    .click();
  await page.keyboard.press("Escape");
  const sessions = activity.getByRole("combobox", { name: "Сессия" });
  await sessions.focus();
  await sessions.selectOption(participantRun.sessionRef);
  await expect(sessions).toBeFocused();
  await expect(picker).toHaveCount(0);
  await expect(
    activity.getByText("Ранний ответ координатора", { exact: true }),
  ).toHaveCount(0);
  await input.fill("Отправить только этому участнику");
  await activity
    .getByRole("button", { name: "После текущего задания" })
    .click();
  await expect(
    activity.getByText("Отправить только этому участнику", { exact: true }),
  ).toBeVisible();
  expect(sentMessages).toHaveLength(1);
  expect(sentMessages[0]).toMatchObject({
    rootRunRef: priorRun.ref,
    mode: "QUEUE",
    recipients: [{ sessionRef: participantRun.sessionRef }],
  });
  await input.fill("Черновик выбранной сессии");
  await activity
    .getByRole("button", { name: "Остановить", exact: true })
    .click();
  const resume = activity.getByRole("button", {
    name: "Возобновить",
    exact: true,
  });
  const pausedNotice = activity.getByText(
    "Сообщения для сессий на паузе будут доставлены после возобновления.",
    { exact: true },
  );
  await expect(resume).toBeVisible();
  await expect(pausedNotice).toBeVisible();
  await resume.click();
  await expect(resume).toHaveCount(0);
  await expect(pausedNotice).toHaveCount(0);
  await expect(input).toHaveValue("Черновик выбранной сессии");
  expect(sentMessages.slice(1)).toMatchObject([
    {
      mode: "STOP",
      text: "",
      recipients: [{ sessionRef: participantRun.sessionRef, state: "STOPPED" }],
    },
    {
      mode: "RESUME",
      text: "",
      recipients: [{ sessionRef: participantRun.sessionRef, state: "RESUMED" }],
    },
  ]);
  await activity
    .getByRole("button", { name: "Открыть чат", exact: true })
    .click();
  await expect(page).toHaveURL(
    `${path}?chat=1&sessionRef=${participantRun.sessionRef}`,
  );
  await expect(
    page.getByRole("textbox", { name: "Дополнительное задание" }),
  ).toHaveValue("Черновик выбранной сессии");
  await expect(
    page.locator('.chat-navigation [aria-current="page"]'),
  ).toHaveAttribute(
    "href",
    `/projects/${alpha.project.ref}/runs/${priorRun.ref}?chat=1&sessionRef=${participantRun.sessionRef}`,
  );
  await expect(page.locator(".page-header .status-badge")).toHaveText(
    "Выполняется",
  );
  await expect(
    page.getByRole("link", { name: "Граф запуска", exact: true }),
  ).toHaveAttribute("href", path);

  await page.goto(`${path}?nodeRef=${participantNode.ref}`);
  const nodeActivity = page.getByRole("dialog", {
    name: "Ход работы · Участник проверки",
  });
  await expect(
    nodeActivity.getByText("Ответ участника", { exact: true }),
  ).toBeVisible();
  await expect(
    nodeActivity.getByText("Ранний ответ координатора", { exact: true }),
  ).toHaveCount(0);
  await expect(
    nodeActivity.getByRole("textbox", { name: "Дополнительное задание" }),
  ).toHaveValue("Черновик выбранной сессии");

  await page.goto(`${path}?chat=1&nodeRef=nod_missing_fixture`);
  await expect(
    page.getByRole("textbox", { name: "Дополнительное задание" }),
  ).toBeDisabled();
  await expect(
    page.getByRole("button", { name: "Отправить", exact: true }),
  ).toBeDisabled();
  expect(sentMessages).toHaveLength(3);

  completeWork();
  await page.goto(`${path}?chat=1`);
  const graphLink = page.getByRole("link", {
    name: "Граф запуска",
    exact: true,
  });
  await expect(graphLink).toHaveAttribute("title", "Граф запуска");
  const allInput = page.getByRole("textbox", {
    name: "Дополнительное задание",
  });
  await expect(allInput).toBeVisible();
  await expect(page.locator(".page-header .chat-avatar")).toBeVisible();
  const chatSend = page.getByRole("button", { name: "Отправить", exact: true });
  for (const width of [1920, 1440, 1280, 1120, 768, 390]) {
    await page.setViewportSize({ width, height: 700 });
    await expect(allInput).toBeInViewport({ ratio: 1 });
    await expect(chatSend).toBeInViewport({ ratio: 1 });
    await expect(page.locator(".run-activity-item").last()).toBeInViewport();
    // Статус и граф не занимают отдельные строки при длинном названии.
    const header = page.locator(".page-header");
    await expect(graphLink).toBeInViewport({ ratio: 1 });
    const layout = await header.evaluate((element) => {
      const style = getComputedStyle(element);
      const centers = Array.from(
        element.querySelectorAll(".status-badge,select,a.icon-button"),
      ).map((item) => {
        const rect = item.getBoundingClientRect();
        return rect.y + rect.height / 2;
      });
      return {
        centers,
        paddingTop: parseFloat(style.paddingTop),
        paddingBottom: parseFloat(style.paddingBottom),
        overflow: element.scrollWidth - element.clientWidth,
        height: element.getBoundingClientRect().height,
      };
    });
    expect(layout.paddingTop).toBeGreaterThan(0);
    expect(layout.paddingTop).toBe(layout.paddingBottom);
    expect(layout.centers).toHaveLength(3);
    expect(
      Math.max(...layout.centers) - Math.min(...layout.centers),
    ).toBeLessThan(2);
    expect(layout.overflow).toBeLessThanOrEqual(1);
    if (width >= 1280) expect(layout.height).toBeLessThan(76);
  }
  await expect(page.locator(".page-header .status-badge")).toHaveCount(1);
  await expect(page.getByRole("combobox", { name: "Сессия" })).toHaveValue("");
  await expect(page.locator(".run-activity-drawer__body")).toBeVisible();
  await allInput.fill("Уточнение всем завершённым участникам");
  await page.getByRole("button", { name: "Отправить", exact: true }).click();
  await expect(
    page.getByText("Уточнение всем завершённым участникам", { exact: true }),
  ).toBeVisible();
  expect(sentMessages).toHaveLength(4);
  expect(sentMessages[3]?.recipients).toMatchObject([
    {
      sessionRef: workflowRun.sessionRef,
      state: "FAILED",
      reason: "SESSION_REQUIRES_CONTINUATION",
    },
    { sessionRef: participantRun.sessionRef, state: "WAIT_TASK" },
  ]);
  expect(unexpected).toEqual([]);
  expect(errors).toEqual([]);
});

test("продолжение из чата отправляет только выбранные уведомления Mattermost из своей вкладки", async ({
  context,
  page,
}) => {
  const { unexpected, continuedTurns } = await installChatNavigationFixture(
    context,
    "CONTINUATION",
  );
  await page.setViewportSize({ width: 1040, height: 900 });
  const path = `/projects/${alpha.project.ref}/runs/${alpha.run.ref}?chat=1`;
  await page.goto(path);
  await page.getByRole("button", { name: /^Уведомления/ }).click();
  const projectChannel = page.getByRole("checkbox", {
    name: "Mattermost · канал проекта",
  });
  const personalChannel = page.getByRole("checkbox", {
    name: "Mattermost · личные сообщения",
  });
  const search = page
    .getByRole("dialog", { name: "Уведомления" })
    .getByRole("searchbox");
  await expect(search).toBeFocused();
  await search.fill("ЛИЧНЫЕ");
  await expect(projectChannel).toHaveCount(0);
  await expect(personalChannel).toBeChecked();
  await search.clear();
  await expect(projectChannel).toBeChecked();
  await expect(personalChannel).toBeChecked();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth > innerWidth,
    ),
  ).toBe(false);
  await projectChannel.uncheck();

  const other = await context.newPage();
  await other.goto(path);
  await other.getByRole("button", { name: /^Уведомления/ }).click();
  await expect(
    other.getByRole("checkbox", { name: "Mattermost · канал проекта" }),
  ).toBeChecked();
  await other.close();

  await page.reload();
  await page.getByRole("button", { name: /^Уведомления/ }).click();
  await expect(projectChannel).not.toBeChecked();
  await expect(personalChannel).toBeChecked();
  const task = page.getByRole("textbox", { name: "Дополнительное задание" });
  const send = page.getByRole("button", { name: "Отправить", exact: true });
  await task.fill("Первая");
  await task.press("End");
  await task.press("Enter");
  await task.press("Shift+Enter");
  await task.pressSequentially("Вторая");
  await expect(task).toHaveValue("Первая\n\nВторая");
  await task.fill("Продолжить с личным уведомлением");
  await task.dispatchEvent("keydown", {
    key: "Enter",
    ctrlKey: true,
    repeat: true,
  });
  await task.dispatchEvent("keydown", {
    key: "Enter",
    ctrlKey: true,
    isComposing: true,
  });
  expect(continuedTurns).toHaveLength(0);
  await task.press("Control+Enter");
  await expect
    .poll(() => continuedTurns)
    .toEqual([
      {
        runRef: alpha.run.ref,
        task: "Продолжить с личным уведомлением",
        notificationSelection: {
          channelRefs: [mattermostPersonalChannel],
          explicitPersonal: true,
        },
      },
    ]);
  await expect(task).toHaveValue("");
  await page.getByRole("button", { name: /^Уведомления/ }).click();
  await personalChannel.uncheck();
  await task.fill("Продолжить без внешних уведомлений");
  await send.click();
  await expect
    .poll(() => continuedTurns[1])
    .toEqual({
      runRef: alpha.run.ref,
      task: "Продолжить без внешних уведомлений",
      notificationSelection: { channelRefs: [], explicitPersonal: true },
    });
  expect(unexpected).toEqual([]);
});

async function installResultFile(page: Page, folderPath?: string) {
  const artifact: Artifact = {
    ref: "art_fixture_123456",
    currentRevisionRef: "rev_fixture_123456",
    folderPath,
    fileName: "Отчёт.txt",
    mediaType: "text/plain",
    source: "AGENT_RESULT",
    scanState: "CLEAN",
    sizeBytes: 4,
    previewAvailable: true,
    agentBindings: [],
    projectRef: alpha.project.ref,
    runRef: priorRun.ref,
    sessionRef: priorRun.sessionRef,
    version: 1,
    revision: 1,
    lifecycleState: "ACTIVE",
    digest: "sha256:" + createHash("sha256").update("Text").digest("hex"),
    createdAt: priorRun.createdAt,
    nextActions: ["DOWNLOAD"],
  };
  const errorMessages: string[] = [];
  page.on("pageerror", (error) => errorMessages.push(error.message));
  await page.route(`**/runs/${priorRun.ref}/events?*`, async (route) =>
    route.fulfill({
      json: {
        complete: true,
        items: [
          {
            ...activityEvent(
              priorRun,
              priorNode,
              "i18n:RESULT_ARTIFACT_AVAILABLE",
            ),
            message: undefined,
            messageKind: "ARTIFACT",
            type: "ARTIFACT_AVAILABLE",
            artifact,
            artifactRef: artifact.ref,
          },
        ],
      },
    }),
  );
  await page.route(`**/artifacts/${artifact.ref}`, async (route) =>
    route.fulfill({ json: artifact }),
  );
  return { artifact, errorMessages };
}

test("ZIP из чата повторно проверяет права на файлы перед сохранением", async ({
  context,
  page,
}) => {
  const { unexpected } = await installChatNavigationFixture(
    context,
    "ACTIVITY",
  );
  const { artifact, errorMessages } = await installResultFile(page, "Смета");
  // В WebKit активация живёт чуть дольше обычного таймаута стенда (10 с).
  // Отделяем проверку истечения жеста от отказа по таймауту запроса.
  await page.route("**/config/runtime-config.json", (route) =>
    route.fulfill({
      json: { ...syntheticRuntimeConfig(), requestTimeoutMs: 25000 },
    }),
  );
  const folder = `/projects/${alpha.project.ref}/runs/${priorRun.ref}/workspace/results/dir:Смета`;
  let allowed = true;
  let checks = 0;
  let reads = 0;
  const saved: string[] = [];
  page.on("download", (item) => saved.push(item.suggestedFilename()));
  await page.route(
    `**/artifacts/${artifact.ref}/revisions/*/content?*`,
    async (route) => {
      reads++;
      await route.fulfill({ body: "Text", contentType: "text/plain" });
    },
  );
  await page.route("**/vfs/nodes?*", async (route) => {
    expect(new URL(route.request().url()).searchParams.get("path")).toBe(
      folder,
    );
    checks++;
    if (!allowed)
      return route.fulfill({
        status: 403,
        json: { code: "FORBIDDEN", status: 403 },
      });
    if (checks === 4) {
      // Целенаправленно отвечаем уже после окончания активации от нажатия кнопки.
      await page.evaluate(
        () =>
          new Promise<void>((resolve, reject) => {
            // Каждый новый вызов evaluate сам может активировать вкладку.
            const end = performance.now() + 15000;
            const timer = window.setInterval(() => {
              if (!navigator.userActivation.isActive) {
                clearInterval(timer);
                resolve();
              } else if (performance.now() > end) {
                clearInterval(timer);
                reject(new Error("Transient activation did not expire"));
              }
            }, 100);
          }),
      );
    }
    return route.fulfill({
      json: {
        total: 1,
        nextPageToken: "",
        items: [
          {
            ...artifact,
            entityRef: artifact.ref,
            name: artifact.fileName,
            parentPath: folder,
            path: folder + "/" + artifact.ref,
            directory: false,
            selectable: true,
            selectionReason: "AVAILABLE",
            kind: "RESULT",
            resourceKind: "ARTIFACT",
            revisionRef: artifact.currentRevisionRef,
          },
        ],
      },
    });
  });
  await page.goto(`/projects/${alpha.project.ref}/runs/${priorRun.ref}?chat=1`);
  const prepare = page.getByRole("button", {
    name: "Скачать папку «Смета» в ZIP",
  });
  const modal = page.getByRole("dialog", { name: "Файл готов к скачиванию" });
  const confirm = modal.getByRole("button", { name: "Скачать", exact: true });
  await prepare.click();
  await expect(confirm).toBeVisible();
  allowed = false;
  await confirm.click();
  await expect.poll(() => checks).toBe(2);
  await expect(prepare).toBeVisible();
  expect(saved).toEqual([]);
  allowed = true;
  await prepare.click();
  await expect(confirm).toBeVisible();
  // Опрос локатора во время запроса сам продлевает активацию в Chromium.
  const verified = page.waitForResponse("**/vfs/nodes?*");
  await confirm.click();
  await (await verified).finished();
  const save = modal.getByRole("button", { name: "Сохранить сейчас" });
  await expect(save).toBeVisible({ timeout: 20000 });
  expect(saved).toEqual([]);
  const next = page.waitForEvent("download");
  await save.click();
  const result = await next;
  expect(saved).toEqual(["Смета.zip"]);
  expect(checks).toBe(4);
  expect(reads).toBe(2);
  const bytes = await readFile(await result.path());
  expect(new TextDecoder().decode(unzipSync(bytes)["Смета/Отчёт.txt"])).toBe(
    "Text",
  );
  expect(errorMessages).toEqual([]);
  expect(unexpected).toEqual([]);
});

test("файл и папка открываются в чате без потери черновика и маршрута", async ({
  context,
  page,
}) => {
  const { unexpected } = await installChatNavigationFixture(
    context,
    "ACTIVITY",
  );
  const { artifact, errorMessages } = await installResultFile(page);
  await page.route(
    `**/artifacts/${artifact.ref}/revisions/*/content?*`,
    async (route) => route.fulfill({ body: "Text", contentType: "text/plain" }),
  );
  await page.route(`**/artifacts/${artifact.ref}/revisions?*`, async (route) =>
    route.fulfill({ json: { items: [], total: 0 } }),
  );
  await page.route(
    `**/artifacts/${artifact.ref}/binding-targets?*`,
    async (route) =>
      route.fulfill({
        json: {
          items: [],
          total: 0,
          artifactRef: artifact.ref,
          artifactVersion: 1,
          projectRef: artifact.projectRef,
          digest: artifact.digest,
          evaluatedAt: artifact.createdAt,
        },
      }),
  );
  await page.route(
    `**/projects/${alpha.project.ref}/artifacts?*`,
    async (route) => route.fulfill({ json: { items: [artifact], total: 1 } }),
  );
  const paths: string[] = [];
  await page.route("**/vfs/nodes?*", async (route) => {
    paths.push(new URL(route.request().url()).searchParams.get("path") ?? "");
    await route.fulfill({ json: { items: [], total: 0, nextPageToken: "" } });
  });
  const path = `/projects/${alpha.project.ref}/runs/${priorRun.ref}?chat=1`;
  await page.goto(path);
  const draft = page.getByRole("textbox", { name: "Дополнительное задание" });
  await draft.fill("Проверить файлы");
  await page.locator(".result-file__open").click();
  const location = page.locator(".result-file__location");
  await expect(location).not.toContainText("/projects/");
  await expect(location).toHaveCSS("margin-left", "0px");
  await location.getByRole("button", { name: "Файлы проекта" }).click();
  const manager = page.locator(".chat-file-manager");
  await expect(manager.locator(".file-details")).toContainText(
    artifact.fileName,
  );
  await expect(page).toHaveURL(path);
  await page.goBack();
  await expect(manager).toHaveCount(0);
  await expect(page).toHaveURL(path);
  await location.getByRole("button", { name: "Структура проекта" }).click();
  await expect(manager.locator(".vfs-browser")).toBeVisible();
  await expect
    .poll(() => paths)
    .toEqual([
      `/projects/${alpha.project.ref}/runs/${priorRun.ref}/workspace/results`,
    ]);
  await page.keyboard.press("Escape");
  await expect(manager).toHaveCount(0);
  await expect(location).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(location).toHaveCount(0);
  await expect(page).toHaveURL(path);
  await expect(draft).toHaveValue("Проверить файлы");
  expect(errorMessages).toEqual([]);
  expect(unexpected).toEqual([]);
});

test("выбор модели следующего хода доступен без права на вложения и передаётся один раз", async ({
  context,
  page,
}) => {
  const { unexpected, continuedTurns } = await installChatNavigationFixture(
    context,
    "CONTINUATION",
  );
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(
    `/projects/${alpha.project.ref}/runs/${alpha.run.ref}?chat=1`,
  );
  const model = page.getByRole("combobox", { name: "Модель следующего хода" });
  await expect(model).toHaveValue("");
  await expect(model.locator("option:checked")).toContainText(
    "primary · first",
  );
  await page.getByRole("button", { name: "Маршрут модели" }).click();
  const history = page.getByRole("dialog", { name: "Маршрут модели" });
  await expect(history).toContainText("Модель выбрал пользователь.");
  await expect(history).toContainText("first · primary");
  await page.keyboard.press("Escape");
  await expect(history).toHaveCount(0);
  await model.selectOption({ label: "alternative · second" });
  await page
    .getByRole("textbox", { name: "Дополнительное задание" })
    .fill("Продолжи с тем же файлом");
  await page.reload();
  await expect(model).toHaveValue("choice_" + "2".repeat(64));
  await expect(
    page.getByRole("textbox", { name: "Дополнительное задание" }),
  ).toHaveValue("Продолжи с тем же файлом");
  expect(continuedTurns).toHaveLength(0);
  await page.getByRole("button", { name: "Отправить", exact: true }).click();
  await expect
    .poll(() => continuedTurns.map((turn) => turn.modelChoiceRef))
    .toEqual(["choice_" + "2".repeat(64)]);
  expect(unexpected).toEqual([]);
});

test("участник выбирает модель без доступа к истории служебных ревизий", async ({
  context,
  page,
}) => {
  const { unexpected } = await installChatNavigationFixture(
    context,
    "CONTINUATION",
  );
  await page.route("**/api/v1/bootstrap", (route) =>
    route.fulfill({
      json: { ...bootstrap, platformRole: "MEMBER" },
      headers: { ETag: '"1"' },
    }),
  );
  await page.goto(
    `/projects/${alpha.project.ref}/runs/${alpha.run.ref}?chat=1`,
  );
  const model = page.getByRole("combobox", { name: "Модель следующего хода" });
  await expect(model).toBeEnabled();
  await model.selectOption({ label: "alternative · second" });
  await expect(
    page.getByRole("button", { name: "Маршрут модели" }),
  ).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Режим отладки" })).toHaveCount(
    0,
  );
  expect(unexpected).toEqual([]);
});

test("после отзыва каналов чат скрывает список и не отправляет сохранённые ссылки", async ({
  context,
  page,
}) => {
  const { unexpected, continuedTurns } = await installChatNavigationFixture(
    context,
    "CONTINUATION",
  );
  await page.goto(
    `/projects/${alpha.project.ref}/runs/${alpha.run.ref}?chat=1`,
  );
  const picker = page.getByRole("button", { name: /^Уведомления/ });
  await picker.click();
  await page
    .getByRole("checkbox", { name: "Mattermost · канал проекта" })
    .uncheck();
  await page.keyboard.press("Escape");
  await expect(picker).toBeFocused();
  await page.route("**/mattermost-subscription?*", async (route) => {
    await route.fulfill({
      json: {
        audience: new URL(route.request().url()).searchParams.get("audience"),
        canManage: false,
      },
    });
  });
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(picker).toHaveCount(0);
  await page
    .getByRole("textbox", { name: "Дополнительное задание" })
    .fill("Без внешних каналов");
  await page.getByRole("button", { name: "Отправить", exact: true }).click();
  await expect
    .poll(() => continuedTurns[0]?.notificationSelection)
    .toEqual({ channelRefs: [], explicitPersonal: true });
  expect(continuedTurns[0]).not.toHaveProperty("modelChoiceRef");
  expect(unexpected).toEqual([]);
});

test("уточнение завершённому координатору остаётся сообщением в чате работы", async ({
  context,
  page,
}) => {
  const { unexpected, sentMessages } = await installChatNavigationFixture(
    context,
    "ACTIVITY",
    true,
  );
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  const path = `/projects/${alpha.project.ref}/runs/${workflowRun.ref}`;
  await page.goto(path);
  await page.getByRole("button", { name: "Ход работы", exact: true }).click();
  const activity = page.getByRole("dialog", {
    name: "Ход работы",
    exact: true,
  });
  await activity
    .getByRole("combobox", { name: "Сессия" })
    .selectOption(workflowRun.sessionRef);
  await expect(
    activity.getByText("Ранний ответ координатора", { exact: true }),
  ).toBeVisible();
  await expect(
    activity.getByText("Прикрепление файлов недоступно выбранным участникам."),
  ).toBeVisible();
  const input = activity.getByRole("textbox", {
    name: "Дополнительное задание",
  });
  const text = "Уточнение только координатору завершённой работы";
  await input.fill(text);
  await activity
    .getByRole("button", { name: "Отправить", exact: true })
    .click();

  await expect(activity.getByText(text, { exact: true })).toBeVisible();
  await expect(
    activity.getByText("Ранний ответ координатора", { exact: true }),
  ).toBeVisible();
  await expect(input).toHaveValue("");
  await expect(page).toHaveURL(path);
  expect(sentMessages).toHaveLength(1);
  expect(sentMessages[0]).toMatchObject({
    mode: "STEER",
    rootRunRef: priorRun.ref,
    text,
    recipients: [{ sessionRef: workflowRun.sessionRef, state: "WAIT_TASK" }],
  });
  expect(unexpected).toEqual([]);
  expect(errors).toEqual([]);
});

test("недоступная цель чата объясняет отказ и восстанавливает черновик после проверки", async ({
  context,
  page,
}) => {
  const { unexpected, launches } = await installChatNavigationFixture(
    context,
    "LAUNCH",
  );
  const newRunRoute = `/projects/${alpha.project.ref}/runs/new`;
  const targetRoute = `${newRunRoute}?chat=1&targetType=AGENT&targetRef=${coordinator.ref}`;
  let accessible = true;
  await context.route(`**/api/v1/agents/${coordinator.ref}`, (route) =>
    accessible
      ? route.fallback()
      : route.fulfill({
          status: 404,
          json: { status: 404, code: "NOT_FOUND", title: "Not found" },
        }),
  );
  await page.goto(targetRoute);
  const chat = page.getByRole("main");
  const input = chat.getByRole("textbox", { name: "Задание" });
  await input.fill("Черновик для выбранного сотрудника");
  accessible = false;
  await page.reload();
  await expect(
    chat.getByRole("heading", { name: "Цель чата недоступна" }),
  ).toBeVisible();
  await expect(
    chat.getByText(
      "Выбранный сотрудник или процесс удалён или недоступен вам.",
    ),
  ).toBeVisible();
  await expect(input).toHaveCount(0);
  await expect(
    chat.getByRole("button", { name: "Отправить", exact: true }),
  ).toHaveCount(0);
  await expect(
    chat.getByRole("link", { name: "Выберите доступную цель" }),
  ).toHaveAttribute("href", newRunRoute);
  accessible = true;
  await chat.getByRole("button", { name: "Обновить", exact: true }).click();
  await expect(input).toHaveValue("Черновик для выбранного сотрудника");
  expect(launches).toHaveLength(0);
  expect(unexpected).toEqual([]);
});

test("чат повторно проверяет вложения после подготовки выбранной сессии", async ({
  context,
  page,
}) => {
  const { exactAttachmentChecks, unexpected, sentMessages } =
    await installChatNavigationFixture(context, "ATTACHMENT_PREPARING");
  await page.goto(
    `/projects/${alpha.project.ref}/runs/${workflowRun.ref}?chat=1&sessionRef=${participantRun.sessionRef}`,
  );
  const chat = page.getByRole("region", { name: "Ход работы" });
  const file = chat.locator('input[type="file"]');
  const message = chat.getByRole("textbox", { name: "Дополнительное задание" });
  await expect(
    chat.getByText("Пока сессия готовится, вложения недоступны."),
  ).toBeVisible();
  await expect(file).toBeDisabled();
  await message.fill("Черновик во время подготовки");
  await expect(file).toBeEnabled();
  await expect(message).toHaveValue("Черновик во время подготовки");
  expect(exactAttachmentChecks()).toBe(2);
  expect(sentMessages).toEqual([]);
  expect(unexpected).toEqual([]);
});

for (const trigger of ["двойной щелчок", "Ctrl+Enter"]) {
  test(`чат запускает точную опубликованную редакцию процесса один раз (${trigger})`, async ({
    context,
    page,
  }) => {
    const { unexpected, launches } = await installChatNavigationFixture(
      context,
      "LAUNCH",
    );
    const exceptions: string[] = [];
    page.on("pageerror", (error) => exceptions.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") exceptions.push(message.text());
    });
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`/projects/${alpha.project.ref}/runs`);
    const sidebar = page.locator("#primary-navigation");
    await sidebar.getByRole("button", { name: "Чаты", exact: true }).click();
    await expect(
      sidebar.getByRole("button", { name: `Раскрыть: ${coordinator.name}` }),
    ).toHaveCount(0);
    await sidebar
      .getByRole("navigation", { name: "Чаты" })
      .getByRole("link", { name: coordinator.name, exact: true })
      .click();
    const draft = page.getByRole("main");
    await expect
      .poll(async () =>
        page
          .locator(".app-content")
          .evaluate(
            (node) =>
              parseFloat(getComputedStyle(node).paddingTop) -
              (document.querySelector(".topbar")?.getBoundingClientRect()
                .height ?? 0),
          ),
      )
      .toBe(0);
    await expect(
      draft.getByRole("heading", { name: coordinator.name }),
    ).toBeVisible();
    await expect(draft.locator(".chat-avatar img")).toBeVisible();
    await expect(draft.getByRole("textbox", { name: "Задание" })).toBeVisible();
    await expect(
      draft.getByRole("button", { name: /^Уведомления/ }),
    ).toHaveCount(0);
    await expect(draft.getByText("Что запустить", { exact: true })).toHaveCount(
      0,
    );
    await expect(
      draft.getByText("Название запуска", { exact: true }),
    ).toHaveCount(0);
    expect(launches).toHaveLength(0);
    await sidebar
      .getByRole("navigation", { name: "Чаты" })
      .getByRole("link", { name: workflow.name, exact: true })
      .click();
    await expect(page).toHaveURL(
      (url) =>
        url.pathname === `/projects/${alpha.project.ref}/runs/new` &&
        url.searchParams.get("chat") === "1" &&
        url.searchParams.get("targetType") === "WORKFLOW" &&
        url.searchParams.get("targetRef") === workflow.ref,
    );
    await expect(
      page.getByRole("heading", { name: workflow.name, exact: true }),
    ).toBeVisible();
    expect(launches).toHaveLength(0);

    const task = "Провести проверку";
    const input = {
      brief: "Строка 1\nСтрока 2",
      retries: 4,
      priority: "высокая",
      publish: true,
      deadline: "2026-12-10",
      ticket: "Тестовая задача",
    };
    const taskField = page.getByRole("textbox", {
      name: "Задание",
      exact: true,
    });
    const brief = page.getByRole("textbox", { name: "Описание проверки" });
    const retries = page.getByRole("spinbutton", { name: "Число проверок" });
    const priority = page.getByRole("combobox", { name: "Важность" });
    const publish = page.getByRole("checkbox", {
      name: "Публиковать результат",
    });
    const deadline = page.getByLabel("Дата проверки");
    const ticket = page.getByRole("textbox", { name: "Задача проверки" });
    const launch = page.getByRole("button", { name: "Отправить", exact: true });
    await taskField.fill(task);
    await expect(launch).toBeDisabled();
    await brief.fill(input.brief);
    await retries.fill(String(input.retries));
    await priority.selectOption(input.priority);
    await publish.check();
    await deadline.fill(input.deadline);
    await ticket.fill(input.ticket);

    await page.reload();
    await expect(taskField).toHaveValue(task);
    await expect(brief).toHaveValue(input.brief);
    await expect(retries).toHaveValue(String(input.retries));
    await expect(priority).toHaveValue(input.priority);
    await expect(publish).toBeChecked();
    await expect(deadline).toHaveValue(input.deadline);
    await expect(ticket).toHaveValue(input.ticket);
    const summary = page.locator(".new-run-chat details.launch-summary");
    await expect(summary.locator("dl")).toBeVisible();
    await expect(
      page.locator(".new-run-chat__composer .chat-choice__trigger"),
    ).toHaveCount(0);
    await page.setViewportSize({ width: 390, height: 700 });
    await expect
      .poll(async () =>
        page
          .locator(".app-content")
          .evaluate(
            (node) =>
              parseFloat(getComputedStyle(node).paddingTop) -
              (document.querySelector(".topbar")?.getBoundingClientRect()
                .height ?? 0),
          ),
      )
      .toBe(0);
    await expect(launch).toBeInViewport({ ratio: 1 });
    await expect(taskField).toBeInViewport({ ratio: 1 });
    await page.setViewportSize({ width: 1440, height: 900 });
    await expect(summary).toContainText(coordinator.name);
    await expect(summary).toContainText(input.ticket);
    await expect(launch).toBeEnabled();

    const launchResponse = page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === "/api/v1/runs" &&
        response.request().method() === "POST",
    );
    if (trigger === "Ctrl+Enter") await taskField.press("Control+Enter");
    else await launch.dblclick();
    expect((await launchResponse).status()).toBe(201);
    await expect(page).toHaveURL(
      `/projects/${alpha.project.ref}/runs/${workflowRun.ref}?chat=1`,
      { timeout: 15_000 },
    );
    await expect(
      page.getByRole("heading", { name: workflowRun.title, exact: true }),
    ).toBeVisible();
    await page.reload();
    await expect(
      page.getByRole("heading", { name: workflowRun.title, exact: true }),
    ).toBeVisible();
    expect(launches).toHaveLength(1);
    expect(launches[0]).toMatchObject({
      projectRef: alpha.project.ref,
      targetType: "WORKFLOW",
      targetRef: workflow.ref,
      expectedWorkflowRevisionRef: workflowRevisionRef,
      task,
      input,
    });
    expect(unexpected).toEqual([]);
    expect(exceptions).toEqual([]);
  });
}
test("помощник с утраченным подтверждением готовности объясняет недоступность отправки", async ({
  context,
  page,
}) => {
  const { unexpected, launches } = await installChatNavigationFixture(
    context,
    "ASSISTANT_RECOVERING",
  );
  await page.setViewportSize({ width: 390, height: 700 });
  await page.goto("/chats/kodex");
  const panel = page.locator(".assistant-drawer");
  await expect(
    panel.getByRole("heading", {
      name: "Отправка временно недоступна",
    }),
  ).toBeVisible();
  await expect(
    panel.getByRole("button", {
      name: "Проверить настройки модели",
    }),
  ).toBeEnabled();
  await panel.locator('textarea[name="assistant-message"]').fill("Черновик");
  await expect(
    panel.getByRole("button", {
      name: "Отправить помощнику",
    }),
  ).toBeDisabled();
  expect(launches).toEqual([]);
  expect(unexpected).toEqual([]);
});

test("черновики помощников и открытые слева диалоги восстанавливаются по истории браузера", async ({
  context,
  page,
}) => {
  const { unexpected } = await installChatNavigationFixture(
    context,
    "ASSISTANT",
  );
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") errors.push(message.text());
  });
  const projectPath = `/projects/${alpha.project.ref}/chats/assistant`;
  const panel = page.locator(".assistant-drawer");
  const sidebar = page.locator("#primary-navigation");
  const composer = panel.locator('textarea[name="assistant-message"]');
  const projectDraft = "Уточнение к работе проекта";
  const systemDraft = "Вопрос общесистемному помощнику";

  await page.goto(projectPath);
  await expect(
    panel.getByText("Помощник Альфа", { exact: true }),
  ).toBeVisible();
  await expect(panel.locator('select[name="assistant-scope"]')).toHaveCount(0);
  await expect(panel.locator(".assistant-conversation-sidebar")).toHaveCount(0);
  await expect(
    page.getByRole("navigation", { name: "Навигационная цепочка" }),
  ).toHaveCount(0);
  await expect(panel).not.toHaveAttribute("data-conversation-ref", /./);
  await expect(composer).toHaveValue("");
  await composer.fill(projectDraft);

  const projectDialog = sidebar.getByRole("link", {
    name: "Проектный диалог",
    exact: true,
  });
  await expect(projectDialog).toHaveCount(0);
  // Прямая ссылка раскрывает раздел и проект. Список диалогов открывается отдельно.
  await expect(
    sidebar.getByRole("button", { name: "Альфа", exact: true }).first(),
  ).toHaveAttribute("aria-expanded", "true");
  await expect(sidebar.locator('[aria-current="page"]')).toHaveCount(1);
  await sidebar
    .getByRole("button", { name: "Раскрыть: Помощник Альфа" })
    .click();
  await projectDialog.click();
  await expect(page).toHaveURL(`${projectPath}?conversationRef=cnv_project`);
  await expect(panel).toHaveAttribute("data-conversation-ref", "cnv_project");
  await expect(composer).toHaveValue("");
  await page.goBack();
  await expect(page).toHaveURL(projectPath);
  await expect(composer).toHaveValue(projectDraft);
  await page.goForward();
  await expect(panel).toHaveAttribute("data-conversation-ref", "cnv_project");

  await sidebar.getByRole("link", { name: "Кодекс", exact: true }).click();
  await expect(page).toHaveURL(/\/chats\/kodex$/u);
  await expect(panel).not.toHaveAttribute("data-conversation-ref", /./);
  await expect(composer).toHaveValue("");
  await composer.fill(systemDraft);
  await expect(
    sidebar.getByRole("button", { name: "Свернуть: Кодекс" }),
  ).toHaveAttribute("aria-expanded", "true");
  await sidebar
    .getByRole("link", { name: "Системный диалог", exact: true })
    .click();
  await expect(page).toHaveURL(/\/chats\/kodex\?conversationRef=cnv_system$/u);
  await expect(panel).toHaveAttribute("data-conversation-ref", "cnv_system");
  await page.reload();
  await expect(panel).toHaveAttribute("data-conversation-ref", "cnv_system");

  await panel
    .getByRole("button", { name: "Новый диалог", exact: true })
    .click();
  await expect(page).toHaveURL(/\/chats\/kodex$/u);
  await expect(panel).not.toHaveAttribute("data-conversation-ref", /./);
  await expect(composer).toHaveValue(systemDraft);
  expect(unexpected).toEqual([]);
  expect(errors).toEqual([]);
});

test("чат объясняет устаревшее окружение и сохраняет черновик до обновления", async ({
  context,
  page,
}) => {
  const { unexpected, publishProjectEnvironment } =
    await installChatNavigationFixture(context, "ASSISTANT_STALE");
  const projectPath = `/projects/${alpha.project.ref}/chats/assistant`;
  const panel = page.locator(".assistant-drawer");
  const draft = panel.locator('textarea[name="assistant-message"]');
  const send = panel.getByRole("button", { name: "Отправить помощнику" });

  await page.goto(projectPath);
  await expect(
    panel.getByText(/закреплённый базовый образ платформы устарел/i),
  ).toBeVisible();
  await expect(
    panel.getByRole("button", { name: "Настроить помощника" }),
  ).toBeVisible();
  await draft.fill("Черновик до обновления среды");
  await expect(send).toBeDisabled();
  await draft.press("Control+Enter");
  expect(unexpected).toEqual([]);

  publishProjectEnvironment();
  await page.reload();
  await expect(
    panel.getByText("Помощник Проекта готов к работе"),
  ).toBeVisible();
  await expect(draft).toHaveValue("Черновик до обновления среды");
  await expect(send).toBeEnabled();
  expect(unexpected).toEqual([]);
});

test("фактические возможности обоих помощников читаются в точной области", async ({
  context,
  page,
}) => {
  await installChatNavigationFixture(context, "ASSISTANT");
  const projectAgentRef = `agent_${alpha.project.ref}`;
  const requested: string[] = [];
  await context.route("**/api/v1/agents/*/effective-capabilities*", (route) => {
    const ref = new URL(route.request().url()).pathname.split("/")[4];
    if (ref !== assistant.ref && ref !== projectAgentRef) {
      return route.fulfill({ status: 404 });
    }
    const project = ref === projectAgentRef;
    requested.push(ref);
    const data: AgentEffectiveCapabilityPage = {
      agentRef: ref,
      agentVersion: 9,
      ...(project ? { projectRef: alpha.project.ref } : {}),
      runtimeConfigurationRef: "rtcfg_capabilities_fixture",
      runtimeConfigurationVersion: 3,
      environmentVersionRef: "envver_capabilities_fixture",
      digest: "a".repeat(64),
      evaluatedAt: "2026-12-01T10:00:00Z",
      runtimeReady: true,
      total: 1,
      items: [
        {
          key: "platform.artifact.manage",
          name: project ? "Файлы проекта" : "Файлы организации",
          description: "Доступ к файловым операциям",
          source: "PLATFORM",
          reason: project ? "AVAILABLE" : "ACTOR_PERMISSION_REQUIRED",
          requested: true,
          required: false,
          effective: project,
          grantable: project,
        },
      ],
    };
    return route.fulfill({ json: data });
  });

  await page.goto(`/projects/${alpha.project.ref}/chats/assistant`);
  const settings = page.getByRole("dialog", { name: "Настройки Kodex" });
  async function showCapabilities() {
    await page
      .getByRole("button", { name: "Настройки Kodex", exact: true })
      .click();
    await settings
      .getByRole("button", { name: "Фактические возможности" })
      .click();
    await expect(settings.getByRole("checkbox")).toHaveCount(0);
  }
  await showCapabilities();
  await expect(settings.getByText("Файлы проекта")).toBeVisible();
  await expect(
    settings.getByText("Доступно сейчас", { exact: true }),
  ).toBeVisible();
  await settings.getByRole("button", { name: "Закрыть", exact: true }).click();

  await page.getByRole("link", { name: "Кодекс", exact: true }).click();
  await expect(page).toHaveURL(/\/chats\/kodex$/u);
  await showCapabilities();
  await expect(settings.getByText("Файлы организации")).toBeVisible();
  await expect(settings.getByText("Файлы проекта")).toHaveCount(0);
  await expect(
    settings.getByText("У вас нет полномочий на это действие."),
  ).toBeVisible();
  expect(requested).toEqual([projectAgentRef, assistant.ref]);
});

test("рецепт проектного помощника открывается после живого обновления", async ({
  context,
  page,
}) => {
  const {
    publishRecipe,
    publishRecipeTool,
    recipeStreams,
    launches,
    unexpected,
  } = await installChatNavigationFixture(context, "RECIPE");
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") errors.push(message.text());
  });
  await page.goto(
    `/projects/${alpha.project.ref}/chats/assistant?conversationRef=cnv_project`,
  );
  const workspace = page.locator("#assistant-workspace");
  await expect(workspace.getByText("Подготовь запуск процесса")).toBeVisible();
  await expect(page.getByRole("status", { name: "Подключено" })).toBeVisible();
  await expect.poll(recipeStreams).toBeGreaterThan(0);
  publishRecipeTool("RUNNING");
  const visibleTool = workspace.locator('[data-message-kind="TOOL_CALL"]');
  await expect(visibleTool)
    .toBeVisible()
    .finally(() => expect(errors).toEqual([]));
  publishRecipeTool("SUCCEEDED");
  await expect(visibleTool.locator('[data-state="SUCCEEDED"]')).toBeVisible();
  publishRecipe();
  const recipe = workspace.locator(".assistant-inline-recipe");
  await expect(
    recipe.getByRole("heading", { name: "Что будет запущено" }),
  ).toBeVisible();
  const edit = recipe.getByRole("spinbutton", { name: "Число проверок" });
  await expect(edit).toHaveValue("2");
  await edit.fill("5");
  await expect(recipe.locator("dd").filter({ hasText: /^5$/ })).toBeVisible();
  await expect(
    recipe.getByRole("button", { name: "Сохранить изменения" }),
  ).toBeEnabled();
  await expect(
    recipe.getByRole("button", { name: "Подтвердить запуск" }),
  ).toHaveCount(0);
  await recipe.getByRole("button", { name: "Сбросить правки" }).click();
  await expect(edit).toHaveValue("2");
  await recipe.getByRole("button", { name: "Нет, подправь…" }).click();
  await recipe
    .getByRole("textbox", { name: "Что изменить" })
    .fill("Добавить проверку");
  await expect(
    recipe.getByRole("button", { name: "Подготовить сообщение" }),
  ).toBeEnabled();
  await recipe.getByRole("button", { name: "Отмена" }).click();
  const review = workspace.getByRole("button", {
    name: "Просмотреть и изменить",
    exact: true,
  });
  await expect(review).toBeVisible();
  await review.click();
  const dialog = page.getByRole("dialog", {
    name: "План изменений",
    exact: true,
  });
  await expect(
    dialog.getByRole("heading", { name: "Что будет запущено" }),
  ).toBeVisible();
  await expect(
    dialog.getByText(coordinator.name, { exact: true }),
  ).toBeVisible();
  const back = dialog.getByRole("button", { name: "Вернуться к диалогу" });
  await back.click();
  await expect(dialog).toHaveCount(0);
  await expect(review).toBeFocused();
  await review.click();
  await expect(back).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(back).not.toBeFocused();
  await expect(dialog.locator(":focus")).toHaveCount(1);
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(review).toBeFocused();
  await context.route(
    "**/assistant-plans/plan_project_recipe/rejection",
    async (route) => {
      const request = route.request();
      expect(request.headers()["if-match"]).toBe('"1"');
      expect(request.postDataJSON()).toEqual({ revision: 1 });
      await route.fulfill({
        json: {
          plan: {
            ref: "plan_project_recipe",
            version: 2,
            revision: 1,
            state: "REJECTED",
          },
          receipt: {
            planRef: "plan_project_recipe",
            planRevision: 1,
            outcome: "REJECTED",
            operationReceipts: [],
            createdResourceRefs: [],
          },
        },
      });
    },
  );
  const composer = workspace.locator('textarea[name="assistant-message"]');
  await composer.fill("Учесть ограничения");
  await recipe.getByRole("button", { name: "Нет, подправь…" }).click();
  await recipe.getByRole("button", { name: "Подготовить сообщение" }).click();
  await expect(composer).toHaveValue(/Добавить проверку\nУчесть ограничения$/u);
  await expect(composer).toBeFocused();
  await expect(recipe).toHaveCount(0);
  expect(launches).toEqual([]);
  expect(unexpected).toEqual([]);
  expect(errors).toEqual([]);
});

test("помощник проверяет исправленную редакцию рецепта и запускает её один раз", async ({
  context,
  page,
}) => {
  const { publishRecipe, recipeStreams, launches, unexpected, applyRecipe } =
    await installChatNavigationFixture(context, "RECIPE");
  await page.setViewportSize({ width: 390, height: 700 });
  await page.goto(
    `/projects/${alpha.project.ref}/chats/assistant?conversationRef=cnv_project`,
  );
  await expect.poll(recipeStreams).toBeGreaterThan(0);
  const original = publishRecipe({
    state: "VALID",
    revision: 2,
    validatedRevision: 1,
    nextActions: ["EDIT", "APPLY_PLAN"],
  });
  const recipe = page.locator(".assistant-inline-recipe");
  const confirm = recipe.getByRole("button", { name: "Подтвердить запуск" });
  const edit = recipe.getByRole("spinbutton", { name: "Число проверок" });
  await expect(edit).toHaveValue("2");
  await expect(confirm).toHaveCount(0);
  await expect(
    page.locator("#assistant-workspace .chat-composer__send"),
  ).toBeInViewport({ ratio: 1 });
  await expect
    .poll(() =>
      recipe.evaluate((element) => element.scrollWidth - element.clientWidth),
    )
    .toBeLessThanOrEqual(1);
  const commands: string[] = [];
  let plan: AssistantPlan = original;
  await context.route(
    "**/assistant-plans/plan_project_recipe/*",
    async (route) => {
      const request = route.request();
      const command = new URL(request.url()).pathname.split("/").at(-1) ?? "";
      commands.push(command);
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      expect(request.headers()["if-match"]).toBe(`"${String(plan.version)}"`);
      if (command === "draft") {
        const updated = request.postDataJSON() as Pick<
          AssistantPlan,
          "operations"
        >;
        expect(updated.operations).toMatchObject([
          {
            parameters: {
              expectedWorkflowRevisionRef: workflowRevisionRef,
              coordinatorAgentRef: coordinator.ref,
              input: { retries: 5 },
            },
          },
        ]);
        plan = {
          ...plan,
          state: "DRAFT",
          version: 2,
          revision: 3,
          nextActions: ["EDIT", "VALIDATE"],
          operations: plan.operations.map((item, index) => ({
            ...item,
            ...updated.operations[index],
          })),
        };
        return route.fulfill({ json: plan });
      }
      expect(request.postDataJSON()).toEqual({ revision: 3 });
      if (command === "validation") {
        plan = {
          ...plan,
          state: "VALID",
          version: 3,
          validatedRevision: 3,
          nextActions: ["EDIT", "APPLY_PLAN"],
        };
        return route.fulfill({ json: plan });
      }
      expect(command).toBe("application");
      applyRecipe();
      return route.fulfill({
        json: {
          conversation: { ref: plan.conversationRef },
          plan: {
            ...plan,
            state: "APPLIED",
            version: 4,
            applied: true,
            nextActions: [],
          },
          createdResourceRefs: [workflowRun.ref],
          receipt: {
            ref: "receipt_fixture",
            planRef: plan.ref,
            planRevision: 3,
            outcome: "APPLIED",
            conflicts: [],
            operationReceipts: [
              {
                operationRef: plan.operations[0]?.ref,
                resourceRef: workflowRun.ref,
                outcome: "APPLIED",
                auditRef: "audit_fixture",
              },
            ],
            auditRefs: ["audit_fixture"],
            createdResourceRefs: [workflowRun.ref],
            createdAt: alpha.project.updatedAt,
          },
        },
      });
    },
  );
  await edit.fill("5");
  await recipe.getByRole("button", { name: "Сохранить изменения" }).click();
  await expect(recipe.getByText("Редакция 3")).toBeVisible();
  await expect(confirm).toHaveCount(0);
  await recipe.getByRole("button", { name: "Проверить параметры" }).click();
  await expect(confirm).toBeEnabled();
  await confirm.dblclick();
  await expect(page).toHaveURL(
    `/projects/${alpha.project.ref}/runs/${workflowRun.ref}?chat=1`,
  );
  await expect(
    page.getByRole("heading", { name: workflowRun.title, exact: true }),
  ).toBeVisible();
  expect(commands).toEqual(["draft", "validation", "application"]);
  expect(launches).toEqual([]);
  expect(unexpected).toEqual([]);
});

test("хранение сессии проверяет права и закрывает прошлый снимок при отказе", async ({
  context,
  page,
}) => {
  await page.clock.install();
  await installChatNavigationFixture(context, "CONTINUATION");
  await page.setViewportSize({ width: 390, height: 844 });
  const run = alpha.run;
  await page.goto(`/projects/${alpha.project.ref}/runs/${run.ref}?chat=1`);
  const debug = page.getByRole("button", { name: "Режим отладки" });
  await expect(debug).toBeVisible();
  const summary = page.getByText("Хранение сессии", { exact: true });
  await expect(summary).toHaveCount(0);
  await debug.click();
  await expect(summary).toBeVisible();
  let requests = 0;
  let outcome: "success" | "mismatch" | "denied" = "success";
  await page.route(`**/api/v1/runs/${run.ref}`, (route) => {
    requests++;
    expect(route.request().method()).toBe("GET");
    if (outcome === "denied")
      return route.fulfill({ status: 403, body: "Forbidden" });
    return route.fulfill({
      json: {
        ...run,
        sessionReadiness: {
          sessionRef:
            outcome === "mismatch" ? "session_other_work" : run.sessionRef,
          storageState: "ERROR",
          reason: "STORAGE_NOT_LIVE",
          latestArchiveTask: {
            ref: "task_archive_view",
            kind: "RESTORE",
            state: "DEAD_LETTER",
            attempt: 5,
            maximumAttempts: 5,
            safeErrorCode: "SESSION_ARCHIVE_PVC_REPLACED",
          },
        },
      },
    });
  });
  await summary.focus();
  await page.keyboard.press("Enter");
  const details = page.locator("details.session-storage");
  await expect(details).toContainText("Том сессии заменён");
  await expect(details).toContainText("Попыток использовано 5 из 5");
  await expect(details).not.toContainText("SESSION_ARCHIVE");
  expect(
    await details.evaluate((el) => el.scrollWidth - el.clientWidth),
  ).toBeLessThanOrEqual(1);
  outcome = "mismatch";
  await page.clock.fastForward(11000);
  await expect(details).toContainText("Состояние сессии не подтверждено");
  await expect(details).not.toContainText("task_archive_view");
  outcome = "success";
  const refresh = details.getByRole("button", { name: "Обновить" });
  await refresh.click();
  await expect(details).toContainText("task_archive_view");
  outcome = "denied";
  await refresh.click();
  await expect(details).toContainText("Состояние сессии не подтверждено");
  await expect(details).not.toContainText("task_archive_view");
  await summary.click();
  const stopped = requests;
  await page.clock.fastForward(12000);
  expect(requests).toBe(stopped);
  await page.unrouteAll({ behavior: "wait" });
});

test("после потери подтверждения записи черновик переходит только по явной команде", async ({
  context,
  page,
}) => {
  const { continuedTurns, sentMessages, launches } =
    await installChatNavigationFixture(context, "CONTINUATION");
  const run = {
    ...alpha.run,
    state: "SUCCEEDED",
    nextActions: ["OPEN"],
    sessionReadiness: {
      sessionRef: alpha.run.sessionRef,
      storageState: "LIVE",
      reason: "WORKSPACE_WRITER_UNCONFIRMED",
    },
  };
  await page.route(`**/api/v1/runs/${run.ref}`, (route) =>
    route.fulfill({ json: run }),
  );
  await page.route(`**/api/v1/runs/${run.ref}/graph`, (route) =>
    route.fulfill({
      json: {
        run,
        graph: {
          runRef: run.ref,
          revision: 1,
          sequence: 0,
          nodes: [],
          edges: [],
        },
      },
    }),
  );
  const path = `/projects/${alpha.project.ref}/runs/${run.ref}?chat=1`;
  await page.goto(path);
  const input = page.getByRole("textbox", { name: "Дополнительное задание" });
  const text = "Сравни остатки с заявкой";
  await input.fill(text);
  await input.press("Control+Enter");
  await expect(page.getByText(/Черновик не отправлен/)).toBeVisible();
  const open = page.getByRole("button", {
    name: "Новый чат с этим сотрудником",
  });
  await expect(open).toBeVisible();
  await open.click();
  const dialog = page.getByRole("dialog", {
    name: "Новый чат с этим сотрудником",
  });
  await dialog.getByRole("button", { name: /Отмен/ }).click();
  await expect(input).toHaveValue(text);
  await open.click();
  await dialog
    .getByRole("button", { name: "Перенести текст черновика" })
    .click();
  await expect(page).toHaveURL(/runs\/new\?/);
  await expect(page.locator("textarea:visible").first()).toHaveValue(text);
  expect(page.url()).not.toContain(encodeURIComponent(text));
  await page.goBack();
  await expect(input).toHaveValue(text);
  expect([...continuedTurns, ...sentMessages, ...launches]).toEqual([]);
});

for (const status of [403, 404] as const) {
  test(`Общая беседа после отказа отправки ${String(status)} сохраняет черновик до проверки доступа`, async ({
    context,
    page,
  }) => {
    const { unexpected } = await installChatNavigationFixture(context);
    await chatRoomSendDenial(
      page,
      status,
      coordinator,
      bootstrap.currentUser.ref,
    );
    expect(unexpected).toEqual([]);
  });
}

for (const width of [1440, 390, 320]) {
  test(`Общая беседа при ширине ${String(width)} проверяет галерею, адресатов, повтор и отзыв`, async ({
    context,
    page,
  }) => {
    const { unexpected } = await installChatNavigationFixture(context);
    let memberBootstrap = false;
    if (width === 1440) {
      // После смены роли права на проект сохранились. Повторный вход загружает
      // полномочия участника до создания комнаты из общего списка чатов.
      await page.goto("/");
      await expect(page.locator("#primary-navigation")).toBeVisible();
      await page.route("**/api/v1/bootstrap", (route) => {
        memberBootstrap = true;
        return route.fulfill({
          json: { ...bootstrap, platformRole: "MEMBER" },
          headers: { ETag: '"1"' },
        });
      });
    }
    await chatRoomScenario(page, width, coordinator, bootstrap.currentUser.ref);
    if (width === 1440) expect(memberBootstrap).toBe(true);
    expect(unexpected).toEqual([]);
  });
}

test("решения о доставке подтверждаются раздельно, повторное открытие показывает только действующий сбой", async ({
  page,
  context,
}) => {
  const {
    unexpected,
    deliveryGates: gates,
    continuationRun: run,
    continuationGraph: graph,
  } = await installChatNavigationFixture(context, "CONTINUATION");
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") errors.push(message.text());
  });
  const deliveries = [
    ["Основное подключение", grantOperations["mattermost.notifications"]],
    ["Основное подключение", grantOperations["mattermost.result_mirror"]],
    ["Проверка отказа", grantOperations["mattermost.notifications"]],
  ] as const;
  const channel = "shipment";
  run.title = "Заказ 347. Подготовь отчёт.";
  gates.push(
    ...deliveries.map<OwnerGate>(([name, capability], index) => ({
      ref: `gate_mm_${String(index)}`,
      scopeKind: "PROJECT",
      organizationRef: bootstrap.organizationRef,
      projectRef: alpha.project.ref,
      runRef: run.ref,
      nodeRef: `node_mm_${String(index)}`,
      version: 1,
      title: "i18n:INTERACTION_DELIVERY_GATE_TITLE",
      contextSummary: [
        name,
        channel,
        capability,
        run.title,
        "Расчёт готов",
      ].join("\n"),
      consequencesSummary: "i18n:INTERACTION_DELIVERY_GATE_PROMPT",
      requestedBy: bootstrap.currentUser,
      allowedDecisions: ["APPROVE", "REJECT", "CANCEL"],
      state: "OPEN",
      openedAt: run.createdAt,
      decisionConsequences: [],
      nextActions: ["RESOLVE_GATE"],
    })),
  );
  const writes: string[] = [];
  await page.route("**/api/v1/owner-gates**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path === "/api/v1/owner-gates" && request.method() === "GET") {
      const query = new URL(request.url()).searchParams;
      const open = query.has("states")
        ? gates.filter((g) => g.state === "OPEN")
        : gates;
      return route.fulfill({
        json: {
          items: open.slice(0, Number(query.get("pageSize") ?? 100)),
          total: open.length,
        },
      });
    }
    const gate = gates.find(
      (g) => path === `/api/v1/owner-gates/${g.ref}/resolution`,
    );
    if (!gate) return route.fallback();
    expect(request.method()).toBe("POST");
    expect(request.headers()["if-match"]).toBe('"1"');
    expect(request.postDataJSON()).toMatchObject({ decision: "APPROVE" });
    expect(gate.state).toBe("OPEN");
    writes.push(gate.ref);
    gate.state = "APPROVED";
    gate.version++;
    gate.nextActions = [];
    gate.decision = "APPROVE";
    await route.fulfill({ json: { gate, run, graph } });
  });
  const path = `/projects/${alpha.project.ref}/runs/${run.ref}`;
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(path);
  await expect(page.locator(".run-workspace-toolbar")).toBeVisible();
  await expect(
    approveTestDeliveries(
      page,
      alpha.project.ref,
      run.ref,
      run.title,
      "another-channel",
      deliveries,
    ),
  ).rejects.toThrow("Unexpected delivery approval scope");
  expect(writes).toEqual([]);
  await approveTestDeliveries(
    page,
    alpha.project.ref,
    run.ref,
    run.title,
    channel,
    deliveries,
  );
  expect(writes).toEqual(gates.map((g) => g.ref));
  const failure = {
    ref: "idl_delivery",
    runRef: run.ref,
    category: "OPTIONAL_INTERACTION_DELIVERY",
    state: "OPEN",
    severity: "ERROR",
    coreAffected: false,
    createdAt: run.createdAt,
    safeSummary: "i18n:INTERACTION_DELIVERY_OUTCOME_UNKNOWN",
    safeNextStep: "i18n:INTERACTION_DELIVERY_RECONCILIATION_REQUIRED",
  } as const;
  run.incidents = [failure];
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 840 });
    await page.goto(width === 390 ? path + "?chat=1" : path);
    const notice = page.locator(".delivery-notices");
    await expect(notice).toBeVisible();
    await expect(notice).toContainText("Исход доставки неизвестен");
    await expect(notice).toContainText("Требуется сверить исход доставки");
    await expect(notice).toContainText("Запуск завершён успешно.");
    expect(
      await notice.evaluate(
        (el) =>
          el.scrollWidth <= el.clientWidth &&
          el.getBoundingClientRect().right <= window.innerWidth,
      ),
    ).toBe(true);
  }
  run.incidents = [{ ...failure, state: "RESOLVED" }];
  await page.reload();
  await expect(page.locator(".run-page-body")).toBeVisible();
  await expect(page.locator(".delivery-notices")).toHaveCount(0);
  expect(writes).toHaveLength(3);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

for (const { status, code, reason, error } of [
  {
    status: 403,
    code: "FORBIDDEN",
    reason: "доступ к проекту закрыт",
    error: "У вас нет полномочий для этого действия.",
  },
  {
    status: 404,
    code: "NOT_FOUND",
    reason: "запуск удалён",
    error: "Объект не найден или больше недоступен.",
  },
]) {
  test(`Переход из ответа по ссылке после изменения доступа — ${reason}`, async ({
    page,
    context,
  }) => {
    const { unexpected, launches, continuedTurns, sentMessages } =
      await installChatNavigationFixture(context, "CONTINUATION");
    const source = { ...alpha.run, state: "SUCCEEDED" } satisfies Run;
    const target = {
      ...beta.run,
      state: "SUCCEEDED",
      title: beta.run.title.trim(),
    } satisfies Run;
    const targetPath = `/projects/${beta.project.ref}/runs/${target.ref}?chat=1`;
    const address = "https://kodex.test" + targetPath;
    const label =
      status === 403 ? "Открыть исходный запуск" : "Исходный расчёт";
    const original = "Согласовано девяносто семь палет";
    const message =
      status === 403 ? `Расчёт: ${address}.` : `[Исходный расчёт](${address}).`;
    // Строка каталога приходит и после отзыва, но не подтверждает доступ к запуску.
    let denied = false;
    let release!: () => void;
    const response = new Promise<void>((resolve) => {
      release = resolve;
    });
    let checked = false;
    for (const [run, text] of [
      [source, message],
      [target, original],
    ] as const) {
      const node = activityNode(run, "Аналитик");
      const graph: RunGraph = {
        runRef: run.ref,
        revision: 1,
        sequence: 1,
        nodes: [node],
        edges: [],
      };
      const root = `/api/v1/runs/${run.ref}`;
      const reads = new Map<string, unknown>([
        [root, run],
        [root + "/graph", { run, graph }],
        [
          root + "/events",
          { complete: true, items: [activityEvent(run, node, text)] },
        ],
        [root + "/messages", { items: [] }],
      ]);
      await page.route(
        (url) => reads.has(url.pathname),
        async (route) => {
          if (route.request().method() !== "GET") return route.fallback();
          const key = new URL(route.request().url()).pathname;
          if (denied && run === target) {
            if (key === root + "/graph") {
              checked = true;
              await response;
            }
            return route.fulfill({
              status,
              json: { code, status, retryable: false },
            });
          }
          return route.fulfill({ json: reads.get(key) });
        },
      );
    }
    await page.goto(`/projects/${alpha.project.ref}/runs/${source.ref}?chat=1`);
    const link = page.getByRole("link", { name: label, exact: true });
    await expect(link).toHaveAttribute("href", targetPath);
    await link.press("Enter");
    await expect(page).toHaveURL(targetPath);
    expect(unexpected).toEqual([]);
    await expect(page.getByText(original, { exact: true })).toBeVisible();
    await page.goBack();
    await expect(link).toBeVisible();
    denied = true;
    const files = page.getByRole("button", { name: "Файлы чата" });
    const main = page.getByRole("main");
    try {
      await link.press("Enter");
      await expect(page).toHaveURL(targetPath);
      await expect.poll(() => checked).toBe(true);
      await expect(main).toBeVisible();
      await expect(main).not.toContainText(target.title);
      await expect(files).toHaveCount(0);
    } finally {
      release();
    }
    await expect(
      page.getByRole("alert").filter({ hasText: error }),
    ).toBeVisible();
    await expect(main).not.toContainText(original);
    await expect(
      page
        .getByRole("navigation", { name: "Чаты" })
        .getByRole("link", { name: /Работа Бета/ }),
    ).toHaveCount(0);
    await expect(main).not.toContainText(target.title);
    await expect(files).toHaveCount(0);
    expect([
      ...unexpected,
      ...launches,
      ...continuedTurns,
      ...sentMessages,
    ]).toEqual([]);
  });
}

for (const width of [1440, 390]) {
  test(`повтор координатора после сверки последствий в выбранной сессии ${String(width)}px`, async ({
    context,
    page,
  }) => {
    const { unexpected, launches, sentMessages } =
      await installChatNavigationFixture(context, "ACTIVITY", true);
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") errors.push(message.text());
    });
    const root: Run = {
      ...workflowRun,
      state: "FAILED",
      safeErrorCode: "PROVIDER_UNAVAILABLE",
      version: 5,
      lastEventSequence: 1,
      nextActions: ["RETRY"],
      sessionReadiness: {
        sessionRef: workflowRun.sessionRef,
        storageState: "LIVE",
        reason: "NO_SESSION_BLOCKER",
      },
    };
    const previous: RunNode = {
      ...coordinatorNode,
      agentRef: coordinator.ref,
      state: "SUCCEEDED",
    };
    const failed: RunNode = {
      ...previous,
      ref: "nod_failed_turn",
      turnRef: "trn_failed_turn",
      parentNodeRef: previous.ref,
      attempt: 2,
      state: "FAILED",
      safeErrorCode: "PROVIDER_UNAVAILABLE",
    };
    const graph: RunGraph = {
      ...workflowGraph,
      sequence: 1,
      nodes: [previous, { ...participantNode, state: "SUCCEEDED" }, failed],
      edges: [
        {
          ref: "edg_approved",
          type: "CONTINUES",
          label: "",
          sourceNodeRef: previous.ref,
          targetNodeRef: failed.ref,
          runRef: root.ref,
        },
      ],
    };
    let submitted = 0;
    const base = `**/api/v1/runs/${root.ref}`;
    await page.route(base, (route) => route.fulfill({ json: root }));
    await page.route(`${base}/graph*`, (route) =>
      route.fulfill({ json: { run: root, graph } }),
    );
    await page.route(`${base}/nodes/${failed.ref}/retry`, async (route) => {
      const request = route.request();
      if (request.method() === "GET") {
        await route.fulfill({
          json: {
            runRef: root.ref,
            nodeRef: failed.ref,
            nodeVersion: 7,
            failurePhase: "UNKNOWN",
            effectState: "UNKNOWN",
            retryDisposition: "REVIEW_REQUIRED",
            allowed: submitted === 0,
          },
        });
        return;
      }
      expect(request.method()).toBe("POST");
      expect(request.headers()["if-match"]).toBe('"7"');
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      expect(request.headers()["x-csrf-token"]).toBe("s".repeat(43));
      expect(request.postDataJSON()).toEqual({ effectsReviewed: true });
      submitted++;
      const fresh: RunNode = {
        ...previous,
        ref: "nod_fresh_turn",
        turnRef: "trn_fresh_turn",
        parentNodeRef: failed.ref,
        attempt: 3,
        state: "QUEUED",
      };
      graph.edges.push({
        ref: "edg_retry_01",
        runRef: root.ref,
        sourceNodeRef: failed.ref,
        targetNodeRef: fresh.ref,
        type: "RETRY_OF",
        label: "",
      });
      graph.nodes.push(fresh);
      graph.revision = root.graphRevision = 2;
      root.version++;
      root.state = "RUNNING";
      root.nextActions = ["CANCEL"];
      delete root.safeErrorCode;
      await route.fulfill({ json: { run: root, graph } });
    });
    await page.setViewportSize({ width, height: 960 });
    const path = `/projects/${alpha.project.ref}/runs/${workflowRun.ref}`;
    await page.goto(path);
    await page.getByRole("button", { name: "Ход работы", exact: true }).click();
    const activity = page.getByRole("dialog", {
      name: "Ход работы",
      exact: true,
    });
    await activity
      .getByRole("combobox", { name: "Сессия" })
      .selectOption(workflowRun.sessionRef);
    const repeat = activity.getByRole("button", {
      name: "Повторить ход координатора",
      exact: true,
    });
    await expect(
      activity.getByText(/Сотрудник мог выполнить часть действий до сбоя/),
    ).toBeVisible();
    await expect(repeat).toBeDisabled();
    await activity
      .getByRole("checkbox", {
        name: "Я сверил прошлые действия и подтверждаю повтор",
      })
      .check();
    await expect(repeat).toBeEnabled();
    expect(submitted).toBe(0);
    await repeat.click();
    await expect.poll(() => submitted).toBe(1);
    await expect(page.locator('[data-edge-type="RETRY_OF"]')).toHaveCount(1);
    await expect(
      page.getByRole("button", { name: "Повторить ход координатора" }),
    ).toHaveCount(0);
    await expect(page).toHaveURL(path);
    expect(launches).toEqual([]);
    expect(sentMessages).toEqual([]);
    expect(errors).toEqual([]);
    expect(unexpected).toEqual([]);
  });
}
