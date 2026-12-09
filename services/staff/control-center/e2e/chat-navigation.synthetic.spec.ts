import {
  expect,
  test,
  type BrowserContext,
  type WebSocketRoute,
} from "@playwright/test";
import type {
  Agent,
  AssistantConversation,
  AssistantPlan,
  BootstrapState,
  ChatPin,
  ChatPinIdentity,
  ChatPinPage,
  LogicalWork,
  Project,
  Run,
  RunEvent,
  RunGraph,
  RunInput,
  RunNode,
  SystemAssistant,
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
  nextActions: [],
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

const workflowRevisionRef = "wrev_synthetic_launch_3";
const coordinator: Agent = {
  ...systemAgent,
  ref: "agent_coordinator",
  projectRef: alpha.project.ref,
  name: "Координатор проверки",
  system: false,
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
    | "ASSISTANT"
    | "RECIPE" = "NAVIGATION",
) {
  const withWorkflow =
    scenario === "LAUNCH" || scenario === "ACTIVITY" || scenario === "RECIPE";
  const withActivity = scenario === "ACTIVITY";
  const withAssistant = scenario === "ASSISTANT" || scenario === "RECIPE";
  const projectAssistantAgent: Agent = {
    ...systemAgent,
    ref: `agent_${alpha.project.ref}`,
    projectRef: alpha.project.ref,
    name: `Помощник ${alpha.project.name}`,
    system: false,
    nextActions: ["LAUNCH"],
  };
  const assistantConversations: AssistantConversation[] = (
    ["PROJECT", "SYSTEM"] as const
  ).map((scope) => {
    const project = scope === "PROJECT" ? alpha.project : undefined;
    return {
      ref: `conversation_${scope.toLowerCase()}`,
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
  const recipeGraph: RunGraph = {
    runRef: recipeRunRef,
    revision: 1,
    sequence: 0,
    nodes: [recipeNode],
    edges: [],
  };
  const unexpected: string[] = [];
  const launches: RunInput[] = [];
  const sentMessages: WorkMessage[] = [];
  let participantPaused = false;
  let allFinished = false;
  let pins: ChatPinPage = { version: 1, items: [] };
  let pinWrites = 0;
  const projects = fixtures.map<Project>(({ project }) =>
    withWorkflow && project.ref === workflow.projectRef
      ? { ...project, nextActions: [...project.nextActions, "CREATE_RUN"] }
      : project,
  );
  const workRuns = () =>
    launches.length || withActivity
      ? [
          ...fixtures,
          {
            project: alpha.project,
            run: workflowRun,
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
      : fixtures;
  const workflowReads: Record<string, unknown> = withWorkflow
    ? {
        "/api/v1/agents": { items: [coordinator] },
        "/api/v1/organization/agents": { items: [coordinator], total: 1 },
        "/api/v1/workflows": { items: [workflow], total: 1 },
        "/api/v1/organization/workflows": { items: [workflow], total: 1 },
        [`/api/v1/agents/${coordinator.ref}`]: coordinator,
        [`/api/v1/workflows/${workflow.ref}`]: workflow,
        [`/api/v1/runs/${workflowRun.ref}`]: workflowRun,
        [`/api/v1/runs/${workflowRun.ref}/graph`]: {
          run: workflowRun,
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
            activityEvent(priorRun, priorNode, "Ранний ответ координатора"),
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
      withWorkflow &&
      request.method() === "POST" &&
      url.pathname ===
        `/api/v1/runs/${withActivity ? priorRun.ref : workflowRun.ref}/messages/attachment-preflight`
    ) {
      const { sessionRefs } = request.postDataJSON() as {
        sessionRefs: string[];
      };
      await route.fulfill({
        json: {
          recipients: sessionRefs.map((sessionRef) => ({
            sessionRef,
            title:
              sessionRef === participantRun.sessionRef
                ? participantNode.displayName
                : coordinator.name,
            state: "FAILED",
            reason: "AGENT_CAPABILITY_REQUIRED",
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
                : allFinished && sessionRef !== participantRun.sessionRef
                  ? "FAILED"
                  : "WAIT_TASK",
          ...(allFinished && sessionRef !== participantRun.sessionRef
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
        "/api/v1/bootstrap": bootstrap,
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
        "/api/v1/system-assistant": assistant,
        [`/api/v1/agents/${systemAgent.ref}`]: systemAgent,
        ...(withAssistant
          ? {
              [`/api/v1/agents/${projectAssistantAgent.ref}`]:
                projectAssistantAgent,
            }
          : {}),
        "/api/v1/assistant-conversations": {
          items: withAssistant
            ? assistantConversations.filter(
                (conversation) =>
                  conversation.projectRef === (projectRef ?? undefined) &&
                  conversation.assistantScope ===
                    url.searchParams.get("assistantScope"),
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
              [`/api/v1/runs/${recipeRunRef}/graph`]: {
                run: recipeRun,
                graph: recipeGraph,
              },
            }
          : {}),
        ...workflowReads,
        ...activityReads,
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
              gates: [],
              gatesPage: {},
            },
          },
        ],
        [
          "SYSTEM_ASSISTANT",
          {
            assistant: { assistant },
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
    launches,
    sentMessages,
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
      const event = {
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
          ...(state === "SUCCEEDED"
            ? { safeResult: "Поиск завершён", durationMs: 42 }
            : {}),
        },
      };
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
    publishRecipe: () => {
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
              assistant: { assistant },
              conversations: { conversations: [projectConversation], page: {} },
            },
          }),
        );
    },
    completeWork: () => {
      allFinished = true;
    },
  };
}

test("две вкладки сохраняют проекты и деревья независимо с общими закреплениями", async ({
  context,
  page: first,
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
  const firstChat = firstSidebar.getByRole("navigation", { name: "Чаты" });
  const secondChat = secondSidebar.getByRole("navigation", { name: "Чаты" });
  const firstWork = firstChat.getByRole("link", {
    name: /^Работа Альфа(?: Непрочитанное)?$/,
  });
  const secondWork = secondChat.getByRole("link", {
    name: /^Работа Бета(?: Непрочитанное)?$/,
  });

  await firstSidebar.getByRole("button", { name: "Чаты", exact: true }).click();
  await expect(firstWork).toBeVisible();
  await expect(firstWork.getByTitle("Непрочитанное")).toBeVisible();
  await firstChat
    .getByRole("button", { name: "Сотрудники", exact: true })
    .click();
  await expect(
    firstChat.getByRole("button", { name: "Сотрудники", exact: true }),
  ).toHaveAttribute("aria-expanded", "false");
  await firstChat
    .getByRole("button", { name: `Раскрыть: ${alpha.work.title}`, exact: true })
    .click();
  await expect(
    firstChat.getByRole("link", { name: /^Сессия Альфа(?: Непрочитанное)?$/ }),
  ).toBeVisible();
  await expect(
    secondSidebar.getByRole("button", { name: "Платформа", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(second).toHaveURL(
    new RegExp(`/projects/${beta.project.ref}/runs$`),
  );

  await secondSidebar
    .getByRole("button", { name: "Чаты", exact: true })
    .click();
  await expect(secondWork).toBeVisible();
  await expect(
    secondChat.getByRole("link", { name: /^Сессия Бета(?: Непрочитанное)?$/ }),
  ).toHaveCount(0);
  await expect(
    secondChat.getByRole("button", { name: "Сотрудники", exact: true }),
  ).toHaveAttribute("aria-expanded", "true");
  await secondChat
    .getByRole("button", { name: "Процессы", exact: true })
    .click();
  await firstChat
    .getByRole("button", {
      name: `Закрепить: ${alpha.work.title}`,
      exact: true,
    })
    .click();
  await expect(
    secondChat.getByRole("link", { name: /Работа Альфа.*Альфа/ }),
  ).toBeVisible();
  await expect(secondWork).toBeVisible();
  expect(pinWrites()).toBe(1);

  await secondSidebar
    .getByRole("button", { name: "Платформа", exact: true })
    .click();
  await expect(second).toHaveURL(
    new RegExp(`/projects/${beta.project.ref}/runs$`),
  );
  await Promise.all([first.reload(), second.reload()]);
  await expect(
    firstSidebar.getByRole("button", { name: "Чаты", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(
    firstChat.getByRole("link", { name: /^Сессия Альфа(?: Непрочитанное)?$/ }),
  ).toBeVisible();
  await expect(
    firstChat.getByRole("button", { name: "Сотрудники", exact: true }),
  ).toHaveAttribute("aria-expanded", "false");
  await expect(
    secondSidebar.getByRole("button", { name: "Платформа", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await secondSidebar
    .getByRole("button", { name: "Чаты", exact: true })
    .click();
  await expect(secondWork).toBeVisible();
  await expect(
    secondChat.getByRole("button", { name: "Процессы", exact: true }),
  ).toHaveAttribute("aria-expanded", "false");
  await expect(
    secondChat.getByRole("link", { name: /^Сессия Бета(?: Непрочитанное)?$/ }),
  ).toHaveCount(0);
  await expect(firstChat.locator(".chat-navigation__project-name")).toHaveText(
    alpha.project.name,
  );
  await expect(secondChat.locator(".chat-navigation__project-name")).toHaveText(
    beta.project.name,
  );
  await expect(
    secondChat.getByRole("link", { name: /Работа Альфа.*Альфа/ }),
  ).toBeVisible();
  expect(pinWrites()).toBe(1);
  expect(unexpected).toEqual([]);
  expect(exceptions).toEqual([]);
});

test("Ход работы собирает логическую историю и продолжает выбранную сессию", async ({
  context,
  page,
}) => {
  const { unexpected, sentMessages, completeWork } =
    await installChatNavigationFixture(context, "ACTIVITY");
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
  const sessions = activity.getByRole("combobox", { name: "Сессия" });
  await sessions.focus();
  await sessions.selectOption(participantRun.sessionRef);
  await expect(sessions).toBeFocused();
  await expect(
    activity.getByText("Ранний ответ координатора", { exact: true }),
  ).toHaveCount(0);
  const input = activity.getByRole("textbox", {
    name: "Дополнительное задание",
  });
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
  await expect(resume).toBeVisible();
  await resume.click();
  await expect(resume).toHaveCount(0);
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
  const allInput = page.getByRole("textbox", {
    name: "Дополнительное задание",
  });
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

test("чат запускает точную опубликованную редакцию процесса один раз", async ({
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
  const taskField = page.getByRole("textbox", { name: "Задание", exact: true });
  const brief = page.getByRole("textbox", { name: "Описание проверки" });
  const retries = page.getByRole("spinbutton", { name: "Число проверок" });
  const priority = page.getByRole("combobox", { name: "Важность" });
  const publish = page.getByRole("checkbox", { name: "Публиковать результат" });
  const deadline = page.getByLabel("Дата проверки");
  const ticket = page.getByRole("textbox", { name: "Задача проверки" });
  const launch = page.getByRole("button", { name: "Запустить", exact: true });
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
  const summary = page.getByRole("complementary", {
    name: "Что будет запущено",
  });
  await expect(summary).toContainText(coordinator.name);
  await expect(summary).toContainText(input.ticket);
  await expect(launch).toBeEnabled();

  const launchResponse = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/v1/runs" &&
      response.request().method() === "POST",
  );
  await launch.dblclick();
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

test("прямые чаты помощников восстанавливают область и черновик по истории браузера", async ({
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
  await page.addInitScript((projectRef) => {
    sessionStorage.setItem(
      `kodex.assistant.workspace.scope.${projectRef}`,
      "SYSTEM",
    );
  }, alpha.project.ref);
  const projectPath = `/projects/${alpha.project.ref}/chats/assistant`;
  const panel = page.locator(".assistant-drawer");
  const scope = panel.locator('select[name="assistant-scope"]');
  const composer = panel.locator('textarea[name="assistant-message"]');
  const projectDraft = "Уточнение к работе проекта";
  const systemDraft = "Вопрос общесистемному помощнику";

  await page.goto(projectPath);
  await expect(scope).toHaveValue("PROJECT");
  await expect(scope).toBeDisabled();
  await expect(panel).toHaveAttribute(
    "data-conversation-ref",
    "conversation_project",
  );
  await composer.fill(projectDraft);
  await page
    .locator("#primary-navigation")
    .getByRole("link", { name: "Кодекс", exact: true })
    .click();
  await expect(page).toHaveURL(/\/chats\/kodex$/u);
  await expect(panel).toHaveAttribute(
    "data-conversation-ref",
    "conversation_system",
  );
  await expect(composer).toHaveValue("");
  await composer.fill(systemDraft);

  await page.goBack();
  await expect(page).toHaveURL(projectPath);
  await expect(scope).toHaveValue("PROJECT");
  await expect(panel).toHaveAttribute(
    "data-conversation-ref",
    "conversation_project",
  );
  await expect(composer).toHaveValue(projectDraft);
  await page.goForward();
  await expect(page).toHaveURL(/\/chats\/kodex$/u);
  await expect(panel).toHaveAttribute(
    "data-conversation-ref",
    "conversation_system",
  );
  await expect(composer).toHaveValue(systemDraft);
  await page.reload();
  await expect(composer).toHaveValue(systemDraft);
  expect(
    await page.evaluate(
      (projectRef) =>
        sessionStorage.getItem(`kodex.assistant.workspace.scope.${projectRef}`),
      alpha.project.ref,
    ),
  ).toBe("SYSTEM");
  expect(unexpected).toEqual([]);
  expect(errors).toEqual([]);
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
  await page.goto(`/projects/${alpha.project.ref}/chats/assistant`);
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
  expect(launches).toEqual([]);
  expect(unexpected).toEqual([]);
  expect(errors).toEqual([]);
});
