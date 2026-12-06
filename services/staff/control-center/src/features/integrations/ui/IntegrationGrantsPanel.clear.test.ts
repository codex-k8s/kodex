import {
  createRenderer,
  defineComponent,
  nextTick,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { beforeEach, expect, it, vi } from "vitest";
import { captureSetupState } from "@/test-utils/setup-harness";
import type {
  IntegrationConnection,
  IntegrationGrant,
  IntegrationGrantCapabilityCandidate,
  IntegrationGrantCandidateContext,
  IntegrationGrantCandidatePins,
  IntegrationGrantConnectionCandidate,
  IntegrationGrantProjectCandidate,
  IntegrationGrantRecipientCandidate,
  IntegrationCapability,
} from "@/shared/api/generated/openapi/types.gen";
import { AppProblem } from "@/shared/api/problem";

const loaders = vi.hoisted(() => ({
  connections: vi.fn(),
  projects: vi.fn(),
  recipients: vi.fn(),
  capabilities: vi.fn<
    (
      context: IntegrationGrantCandidateContext,
      pins: IntegrationGrantCandidatePins | undefined,
    ) => Promise<{
      items: IntegrationGrantCapabilityCandidate[];
      pins?: IntegrationGrantCandidatePins;
      total?: number;
    }>
  >(),
}));
vi.mock("@/features/integrations/grant-candidates", () => ({
  connectionCandidates: () => loaders.connections,
  projectCandidates: () => loaders.projects,
  recipientCandidates: () => loaders.recipients,
  capabilityCandidates:
    (
      context: IntegrationGrantCandidateContext,
      pins: IntegrationGrantCandidatePins | undefined,
    ) =>
    () =>
      loaders.capabilities(context, pins),
}));
vi.mock("@/shared/api/client", () => ({
  requestSignal: () => new AbortController().signal,
}));
import type { IntegrationGrantSelection } from "@/features/integrations/grant-candidates";
import IntegrationGrantsPanel from "./IntegrationGrantsPanel.vue";

const connection: IntegrationConnection = {
  ref: "connection",
  version: 3,
  definitionKey: "github",
  name: "GitHub",
  state: "CONNECTED",
  credentialPolicy: "PROJECT_SHARED",
  credentialsConfigured: true,
  credentialsHint: "",
  capabilities: [],
  grants: [],
  nextActions: ["MANAGE_GRANTS"],
  definitionVersion: "2.3",
  definitionDigest: "a".repeat(64),
  publicConfiguration: { owner: "team", repository: "repo" },
};
const pins = {
  connectionVersion: connection.version,
  definitionVersion: connection.definitionVersion,
  definitionDigest: connection.definitionDigest,
  contextDigest: "b".repeat(64),
};
const connectionCandidate: IntegrationGrantConnectionCandidate = {
  connectionRef: connection.ref,
  name: connection.name,
  definitionKey: connection.definitionKey,
  providerName: "GitHub",
  resourceScope: {},
  grantable: true,
  usable: false,
  reason: "READY",
  pins,
};
const project: IntegrationGrantProjectCandidate = {
  projectRef: "project",
  name: "Проект",
  grantable: true,
  reason: "READY",
  pins,
};
const recipient: IntegrationGrantRecipientCandidate = {
  recipientRef: "agent",
  recipientKind: "AGENT",
  projectRef: "project",
  name: "Агент",
  grantable: true,
  reason: "READY",
  pins,
};
const capability: IntegrationGrantCapabilityCandidate = {
  capability: {
    key: "read",
    name: "Чтение",
    description: "",
    risk: "READ",
    approvalRequired: false,
    operation: "READ",
    resourceKind: "GITHUB_REPOSITORY",
    inputFields: [],
    approvalPolicy: "NONE",
    allowedApprovalPolicies: ["NONE"],
  },
  grantable: true,
  reason: "READY",
  pins,
  resourceScope: { owner: "team", repository: "repo" },
};
interface State {
  clearProject(): void;
  clearRecipient(): void;
  clearCapability(): void;
  changeConnection(value: null): void;
  changeRecipients(refs: string[]): void;
  prepareReview(): Promise<void>;
  issueGrants(): Promise<void>;
  mayConfirm: Ref<boolean>;
  mayRetry: Ref<boolean>;
  canAdvanceFromConnection: Ref<boolean>;
  review: Ref<
    | {
        recipients: {
          candidate: IntegrationGrantRecipientCandidate;
          status: string;
        }[];
        scope: Record<string, string>;
      }
    | undefined
  >;
  selection: Ref<IntegrationGrantSelection | undefined>;
  loadConnections(
    query: string,
    cursor: undefined,
    signal: AbortSignal,
  ): Promise<unknown>;
  loadProjects(
    query: string,
    cursor: undefined,
    signal: AbortSignal,
  ): Promise<unknown>;
  chooseProject(option: { ref: string; title: string }): void;
  chooseRecipient(option: { ref: string; title: string }): void;
  loadRecipients(
    query: string,
    cursor: undefined,
    signal: AbortSignal,
  ): Promise<unknown>;
  loadCapabilities(
    query: string,
    cursor: undefined,
    signal: AbortSignal,
  ): Promise<unknown>;
  chooseCapability(option: { ref: string; title: string }): void;
  recipientContextKey: Ref<string>;
  capabilityContextKey: Ref<string>;
  approvalScopePaths: Ref<string[]>;
  kubernetesNamespace: Ref<string>;
  selectedApprovalPolicy: Ref<
    IntegrationCapability["approvalPolicy"] | undefined
  >;
  availableApprovalPolicies: Ref<
    readonly IntegrationCapability["approvalPolicy"][]
  >;
  changeApprovalPolicy(value: string): void;
  projectCandidate: Ref<IntegrationGrantProjectCandidate | undefined>;
  recipientCandidate: Ref<IntegrationGrantRecipientCandidate | undefined>;
  capabilityCandidate: Ref<IntegrationGrantCapabilityCandidate | undefined>;
}
async function panel(selectedConnection = connection) {
  const emit = vi.fn();
  const setup = (
    IntegrationGrantsPanel as unknown as {
      setup: (
        props: Record<string, unknown>,
        context: SetupContext,
      ) => Record<string, unknown>;
    }
  ).setup;
  const state = await captureSetupState(
    defineComponent({
      setup(_props, context) {
        return setup(
          {
            grants: [],
            selectedConnection,
            projectRef: "project",
            targetKind: "AGENT",
            targetRef: "agent",
            capabilityKey: "read",
            busy: false,
          },
          { ...context, emit },
        );
      },
    }),
    (app) =>
      app.use(
        createI18n({ legacy: false, locale: "ru", messages: { ru: {} } }),
      ),
  );
  const result = state as unknown as State;
  result.projectCandidate.value = project;
  result.recipientCandidate.value = recipient;
  result.capabilityCandidate.value = capability;
  result.selectedApprovalPolicy.value = capability.capability.approvalPolicy;
  return { state: result, emit };
}
beforeEach(() => {
  vi.resetAllMocks();
  loaders.connections.mockResolvedValue({ items: [] });
});

// Сохраняет живые watchers и имитирует controlled props настоящего родителя.
// SSR capture не выполняет этот цикл обновления после первоначального render.
async function controlledPanel() {
  const readConnection = vi.fn(() => Promise.resolve(connection));
  const writeGrant =
    vi.fn<
      (
        input: IntegrationGrantSelection,
        key: string,
      ) => Promise<IntegrationConnection>
    >();
  const props = reactive({
    grants: [],
    selectedConnection: { ...connection } as IntegrationConnection | undefined,
    projectRef: "",
    targetKind: "AGENT" as "AGENT" | "WORKFLOW",
    targetRef: "",
    capabilityKey: "",
    busy: false,
    wizardOpen: true,
    readConnection,
    writeGrant,
  });
  const emit = vi.fn((name: string, value: unknown) => {
    if (name === "update:projectRef") props.projectRef = String(value);
    if (name === "update:targetRef") props.targetRef = String(value);
    if (name === "update:targetKind")
      props.targetKind = value as "AGENT" | "WORKFLOW";
    if (name === "update:capabilityKey") props.capabilityKey = String(value);
  });
  type ControlledProps = typeof props;
  const setup = (
    IntegrationGrantsPanel as unknown as {
      setup: (props: ControlledProps, context: SetupContext) => unknown;
    }
  ).setup;
  let state!: State;
  const renderer = createRenderer<object, object>({
    patchProp() {},
    insert() {},
    remove() {},
    createElement: () => ({}),
    createText: () => ({}),
    createComment: () => ({}),
    setText() {},
    setElementText() {},
    parentNode: () => null,
    nextSibling: () => null,
  });
  const app = renderer.createApp(
    defineComponent({
      setup(_props, context) {
        state = setup(props, { ...context, emit }) as State;
        return () => null;
      },
    }),
  );
  app.use(createI18n({ legacy: false, locale: "ru", messages: { ru: {} } }));
  app.provide(ssrContextKey, {});
  loaders.connections.mockResolvedValue({ items: [connectionCandidate] });
  app.mount({});
  loaders.projects.mockResolvedValue({ items: [project], pins, total: 1 });
  loaders.recipients.mockResolvedValue({ items: [recipient], pins, total: 1 });
  loaders.capabilities.mockResolvedValue({
    items: [capability],
    pins,
    total: 1,
  });
  const signal = new AbortController().signal;
  await state.loadProjects("", undefined, signal);
  state.chooseProject({ ref: "project", title: "Проект" });
  await state.loadRecipients("", undefined, signal);
  state.chooseRecipient({ ref: "agent", title: "Агент" });
  await state.loadCapabilities("", undefined, signal);
  state.chooseCapability({ ref: "read", title: "Чтение" });
  await nextTick();
  emit.mockClear();
  return {
    props,
    state,
    emit,
    readConnection,
    writeGrant,
    unmount: () => app.unmount(),
  };
}

it("сохраняет весь выбор и pins при новом объекте той же версии подключения", async () => {
  const panel = await controlledPanel();
  try {
    panel.props.selectedConnection = { ...connection };
    await nextTick();
    expect(panel.props.projectRef).toBe("project");
    expect(panel.props.targetRef).toBe("agent");
    expect(panel.props.capabilityKey).toBe("read");
    expect(panel.state.projectCandidate.value).toEqual(project);
    expect(panel.state.recipientCandidate.value).toEqual(recipient);
    expect(panel.state.capabilityCandidate.value).toEqual(capability);
    expect(panel.emit).not.toHaveBeenCalled();
    expect(panel.state.selection.value).toMatchObject({
      capabilityKey: "read",
    });
  } finally {
    panel.unmount();
  }
});

it("разрешает переход для готового личного подключения с точными версией и правом", async () => {
  const { props, state, unmount } = await controlledPanel();
  try {
    const personal = {
      ...connection,
      state: "NOT_CONNECTED",
      credentialPolicy: "INITIATOR_REQUIRED",
    } satisfies IntegrationConnection;
    props.selectedConnection = personal;
    expect(state.canAdvanceFromConnection.value).toBe(true);

    props.selectedConnection = { ...personal, nextActions: [] };
    expect(state.canAdvanceFromConnection.value).toBe(false);

    props.selectedConnection = personal;
    loaders.connections.mockResolvedValueOnce({
      items: [
        {
          ...connectionCandidate,
          pins: { ...pins, definitionDigest: "c".repeat(64) },
        },
      ],
    });
    await state.loadConnections("", undefined, new AbortController().signal);
    expect(state.canAdvanceFromConnection.value).toBe(true);

    loaders.connections.mockResolvedValueOnce({
      items: [
        {
          ...connectionCandidate,
          pins: {
            ...pins,
            connectionVersion: 4,
            definitionDigest: "c".repeat(64),
          },
        },
      ],
    });
    props.selectedConnection = { ...personal, version: 4 };
    await vi.waitFor(() =>
      expect(loaders.connections).toHaveBeenLastCalledWith(
        personal.ref,
        undefined,
        expect.any(AbortSignal),
      ),
    );
    expect(state.canAdvanceFromConnection.value).toBe(false);
  } finally {
    unmount();
  }
});

it.each(["version", "ref", "removed"] as const)(
  "немедленно отзывает выбор и submit при изменении подключения: %s",
  async (change) => {
    const panel = await controlledPanel();
    try {
      panel.props.selectedConnection =
        change === "removed"
          ? undefined
          : {
              ...connection,
              ...(change === "version" ? { version: 4 } : { ref: "other" }),
            };
      expect(panel.props.projectRef).toBe("");
      expect(panel.props.targetRef).toBe("");
      expect(panel.props.capabilityKey).toBe("");
      expect(panel.state.projectCandidate.value).toBeUndefined();
      expect(panel.state.recipientCandidate.value).toBeUndefined();
      expect(panel.state.capabilityCandidate.value).toBeUndefined();
      panel.emit.mockClear();
      expect(panel.state.selection.value).toBeUndefined();
      expect(panel.emit).not.toHaveBeenCalled();
    } finally {
      panel.unmount();
    }
  },
);
it.each([
  "clearProject",
  "clearRecipient",
  "clearCapability",
  "changeConnection",
] as const)(
  "%s немедленно закрывает submit до обновления controlled props родителем",
  async (action) => {
    const { state, emit } = await panel();
    expect(state.selection.value).toMatchObject({ capabilityKey: "read" });
    emit.mockClear();
    state[action](null);
    expect(state.selection.value).toBeUndefined();
    expect(state.capabilityCandidate.value).toBeUndefined();
    expect(state.selectedApprovalPolicy.value).toBeUndefined();
    expect(emit).toHaveBeenCalledWith("update:capabilityKey", "");
    if (action !== "clearCapability") {
      expect(state.recipientCandidate.value).toBeUndefined();
      expect(emit).toHaveBeenCalledWith("update:targetRef", "");
    }
    if (action === "clearProject" || action === "changeConnection") {
      expect(state.projectCandidate.value).toBeUndefined();
      expect(emit).toHaveBeenCalledWith("update:projectRef", "");
    }
    if (action === "changeConnection")
      expect(emit).toHaveBeenCalledWith("selectConnection", "");
  },
);
it("поздняя страница после очистки не восстанавливает candidate pins", async () => {
  let complete!: (value: unknown) => void;
  loaders.projects.mockImplementation(
    () =>
      new Promise((resolve) => {
        complete = resolve;
      }),
  );
  const { state, emit } = await panel();
  const loading = state.loadProjects(
    "",
    undefined,
    new AbortController().signal,
  );
  state.clearProject();
  complete({ items: [project], pins, total: 1 });
  await expect(loading).resolves.toEqual({ items: [] });
  emit.mockClear();
  state.chooseProject({ ref: "project", title: "Проект" });
  expect(state.projectCandidate.value).toBeUndefined();
  expect(emit).not.toHaveBeenCalled();
});

it("повторный выбор проекта с новой ревизией синхронно отзывает зависимый выбор", async () => {
  const { state, emit } = await panel();
  const previousContext = state.recipientContextKey.value;
  const refreshed = { ...project, pins: { ...pins, projectVersion: 2 } };
  loaders.projects.mockResolvedValue({ items: [refreshed], pins, total: 1 });
  await state.loadProjects("", undefined, new AbortController().signal);
  emit.mockClear();
  state.chooseProject({ ref: project.projectRef, title: project.name });
  expect(state.projectCandidate.value).toEqual(refreshed);
  expect(state.recipientCandidate.value).toBeUndefined();
  expect(state.capabilityCandidate.value).toBeUndefined();
  expect(state.recipientContextKey.value).not.toBe(previousContext);
  expect(state.selection.value).toBeUndefined();
  expect(emit).toHaveBeenCalledWith("update:targetRef", "");
  expect(emit).toHaveBeenCalledWith("update:capabilityKey", "");
});

it("повторный выбор получателя сбрасывает capability и её загруженные страницы", async () => {
  const { state, emit } = await panel();
  const previousContext = state.capabilityContextKey.value;
  const refreshed = { ...recipient, pins: { ...pins, recipientVersion: 2 } };
  loaders.recipients.mockResolvedValue({ items: [refreshed], pins, total: 1 });
  await state.loadRecipients("", undefined, new AbortController().signal);
  emit.mockClear();
  state.chooseRecipient({ ref: recipient.recipientRef, title: recipient.name });
  expect(state.recipientCandidate.value).toEqual(refreshed);
  expect(state.capabilityCandidate.value).toBeUndefined();
  expect(state.capabilityContextKey.value).not.toBe(previousContext);
  expect(state.selection.value).toBeUndefined();
  expect(emit).toHaveBeenCalledWith("update:capabilityKey", "");
});

it("подставляет действующую область Human Gate при повторном выборе разрешения", async () => {
  const selectedConnection: IntegrationConnection = {
    ...connection,
    grants: [
      {
        ref: "existing-grant",
        version: 2,
        capabilityKey: "read",
        agentRef: "agent",
        targetName: "Агент",
        enabled: true,
        risk: "WRITE",
        approvalPolicy: "HUMAN_SCOPED",
        approvalScopePaths: ["/body/id"],
        resourceScope: {
          kind: "HTTPS_RESOURCE",
          values: { host: "example.test" },
          digest: "c".repeat(64),
        },
      },
    ],
  };
  const scopedCapability: IntegrationGrantCapabilityCandidate = {
    ...capability,
    capability: {
      ...capability.capability,
      approvalPolicy: "HUMAN_SCOPED",
      allowedApprovalPolicies: ["HUMAN_SCOPED"],
      risk: "WRITE",
      approvalRequired: true,
      inputSchema: JSON.stringify({
        type: "object",
        properties: {
          body: { type: "object", properties: { id: { type: "integer" } } },
        },
      }),
    },
    currentGrantRef: "existing-grant",
    currentGrantVersion: 2,
  };
  loaders.capabilities.mockResolvedValue({
    items: [scopedCapability],
    total: 1,
  });
  const { state } = await panel(selectedConnection);
  await state.loadCapabilities("", undefined, new AbortController().signal);
  state.chooseCapability({ ref: "read", title: "Чтение" });
  expect(state.approvalScopePaths.value).toEqual(["/body/id"]);
  expect(state.selectedApprovalPolicy.value).toBe("HUMAN_SCOPED");

  scopedCapability.capability.inputSchema = JSON.stringify({
    type: "object",
    properties: { another: { type: "string" } },
  });
  loaders.capabilities.mockResolvedValue({
    items: [scopedCapability],
    total: 1,
  });
  await state.loadCapabilities("", undefined, new AbortController().signal);
  state.chooseCapability({ ref: "read", title: "Чтение" });
  expect(state.approvalScopePaths.value).toEqual([]);
});

it("явно выбирает catalog default и отправляет выбранную allowed policy вместо implicit fallback", async () => {
  const candidate: IntegrationGrantCapabilityCandidate = {
    ...capability,
    capability: {
      ...capability.capability,
      risk: "WRITE",
      approvalRequired: true,
      approvalPolicy: "HUMAN_EACH_EFFECT",
      allowedApprovalPolicies: ["NONE", "HUMAN_EACH_EFFECT", "HUMAN_SCOPED"],
    },
  };
  const { state } = await panel();
  loaders.capabilities.mockResolvedValue({ items: [candidate], total: 1 });
  await state.loadCapabilities("", undefined, new AbortController().signal);
  state.chooseCapability({ ref: "read", title: "Действие" });
  expect(state.selectedApprovalPolicy.value).toBe("HUMAN_EACH_EFFECT");
  expect(state.selection.value).toMatchObject({
    approvalPolicy: "HUMAN_EACH_EFFECT",
  });
  state.changeApprovalPolicy("NONE");
  expect(state.selection.value).toMatchObject({ approvalPolicy: "NONE" });
  expect(state.availableApprovalPolicies.value).toEqual(
    candidate.capability.allowedApprovalPolicies,
  );
  state.changeApprovalPolicy("UNKNOWN");
  expect(state.selection.value).toBeUndefined();
});

it("не заменяет более недоступную current grant policy каталоговым default без выбора владельца", async () => {
  const selectedConnection: IntegrationConnection = {
    ...connection,
    grants: [
      {
        ref: "grant_previous",
        version: 1,
        capabilityKey: "read",
        agentRef: "agent",
        targetName: "Агент",
        enabled: true,
        risk: "READ",
        approvalPolicy: "NONE",
        resourceScope: {
          kind: "GITHUB_REPOSITORY",
          values: { repository: "example" },
          digest: "c".repeat(64),
        },
      },
    ],
  };
  const candidate: IntegrationGrantCapabilityCandidate = {
    ...capability,
    currentGrantRef: "grant_previous",
    currentGrantVersion: 1,
    capability: {
      ...capability.capability,
      risk: "WRITE",
      approvalRequired: true,
      approvalPolicy: "HUMAN_EACH_EFFECT",
      allowedApprovalPolicies: ["HUMAN_EACH_EFFECT"],
    },
  };
  const { state } = await panel(selectedConnection);
  loaders.capabilities.mockResolvedValue({ items: [candidate], total: 1 });
  await state.loadCapabilities("", undefined, new AbortController().signal);
  state.chooseCapability({ ref: "read", title: "Действие" });
  expect(state.selectedApprovalPolicy.value).toBeUndefined();
  expect(state.selection.value).toBeUndefined();
  state.changeApprovalPolicy("HUMAN_EACH_EFFECT");
  expect(state.selection.value).toMatchObject({
    approvalPolicy: "HUMAN_EACH_EFFECT",
  });
});

it("Human Scoped требует явную область и смена policy отзывает прежний выбор параметров", async () => {
  const { state } = await panel();
  state.capabilityCandidate.value = {
    ...capability,
    capability: {
      ...capability.capability,
      risk: "WRITE",
      approvalRequired: true,
      approvalPolicy: "HUMAN_EACH_EFFECT",
      allowedApprovalPolicies: ["HUMAN_EACH_EFFECT", "HUMAN_SCOPED"],
      inputSchema: JSON.stringify({
        type: "object",
        properties: { ref: { type: "string" } },
      }),
    },
  };
  state.changeApprovalPolicy("HUMAN_SCOPED");
  expect(state.selection.value).toBeUndefined();
  state.approvalScopePaths.value = ["/ref"];
  expect(state.selection.value).toMatchObject({
    approvalPolicy: "HUMAN_SCOPED",
    approvalScopePaths: ["/ref"],
  });
  state.changeApprovalPolicy("HUMAN_EACH_EFFECT");
  expect(state.approvalScopePaths.value).toEqual([]);
  expect(state.selection.value).not.toHaveProperty("approvalScopePaths");
});

it("Kubernetes требует явную namespace и очищает её при смене capability", async () => {
  const { state } = await panel({
    ...connection,
    definitionKey: "kubernetes-managed",
    publicConfiguration: { target_ref: "target_example" },
    credentialDelivery: {
      kind: "BROKER_IDENTITY",
      brokerPurpose: "KUBERNETES_TARGET",
    },
  });
  state.capabilityCandidate.value = {
    ...capability,
    capability: {
      ...capability.capability,
      operation: "kubernetes.get",
      resourceKind: "KUBERNETES_TARGET",
    },
  };
  expect(state.selection.value).toBeUndefined();
  state.kubernetesNamespace.value = "example";
  expect(state.selection.value).toMatchObject({
    kubernetesNamespace: "example",
  });
  state.clearCapability();
  expect(state.kubernetesNamespace.value).toBe("");
});

function activeGrant(recipientRef: string): IntegrationGrant {
  return {
    ref: `grant-${recipientRef}`,
    version: 1,
    capabilityKey: "read",
    agentRef: recipientRef,
    targetName: recipientRef,
    enabled: true,
    risk: "READ",
    approvalPolicy: "NONE",
    resourceScope: {
      kind: "GITHUB_REPOSITORY",
      values: { owner: "team", repository: "repo" },
      digest: "c".repeat(64),
    },
  };
}

it.each([false, true])(
  "выдаёт каждому получателю отдельно и восстанавливает частичный результат без дубликата, сервер успел записать=%s",
  async (committedBeforeTimeout) => {
    const panel = await controlledPanel();
    const { state, props, readConnection, writeGrant } = panel;
    try {
      const already = {
        ...recipient,
        recipientRef: "already",
        name: "Действующее",
      };
      const delayed = { ...recipient, recipientRef: "delayed", name: "Сбой" };
      const last = { ...recipient, recipientRef: "last", name: "Последний" };
      let current = {
        ...connection,
        grants: [activeGrant(already.recipientRef)],
      };
      readConnection.mockImplementation(() => {
        props.selectedConnection = current;
        return Promise.resolve(current);
      });
      loaders.recipients.mockResolvedValue({
        items: [delayed, last, already],
        pins,
        total: 3,
      });
      await state.loadRecipients(
        "more",
        undefined,
        new AbortController().signal,
      );
      state.changeRecipients([
        recipient.recipientRef,
        delayed.recipientRef,
        last.recipientRef,
        already.recipientRef,
      ]);
      loaders.capabilities.mockImplementation((context, expected) => {
        expect(expected?.connectionVersion).toBe(current.version);
        const existing = current.grants.find(
          (row) => row.agentRef === context.recipientRef,
        );
        return Promise.resolve({
          items: [
            {
              ...capability,
              ...(existing && {
                currentGrantRef: existing.ref,
                currentGrantVersion: existing.version,
              }),
            },
          ],
        });
      });
      let timedOut = false;
      writeGrant.mockImplementation((input) => {
        const timeout =
          input.recipientRef === delayed.recipientRef && !timedOut;
        if (timeout) timedOut = true;
        if (!timeout || committedBeforeTimeout) {
          const duplicate = current.grants.some(
            (row) => row.agentRef === input.recipientRef,
          );
          expect(duplicate).toBe(false);
          expect(input.connectionVersion).toBe(current.version);
          current = {
            ...current,
            version: current.version + 1,
            grants: [...current.grants, activeGrant(input.recipientRef)],
          };
          props.selectedConnection = current;
        }
        if (timeout)
          return Promise.reject(
            new AppProblem({
              status: 504,
              code: "UNAVAILABLE",
              retryable: true,
              kind: "unavailable",
            }),
          );
        return Promise.resolve(current);
      });
      await state.prepareReview();
      expect(state.review.value?.scope).toEqual({
        owner: "team",
        repository: "repo",
      });
      expect(state.review.value?.recipients.map((row) => row.status)).toEqual([
        "pending",
        "pending",
        "pending",
        "existing",
      ]);
      expect(state.mayConfirm.value).toBe(true);

      await state.issueGrants();
      expect(state.review.value?.recipients.map((row) => row.status)).toEqual([
        "issued",
        "unknown",
        "issued",
        "existing",
      ]);
      expect(state.mayRetry.value).toBe(true);
      const originalDelayedAttempt = writeGrant.mock.calls[1];
      expect(originalDelayedAttempt).toBeDefined();

      if (!committedBeforeTimeout) {
        // The last recipient moved connection OCC while the second outcome was unknown.
        // A replay of the exact old key must determine that write did not happen first.
        writeGrant.mockRejectedValueOnce(
          new AppProblem({
            status: 412,
            code: "VERSION_OR_STATE_CONFLICT",
            retryable: false,
            kind: "conflict",
          }),
        );
      }

      await state.issueGrants();
      if (!committedBeforeTimeout)
        expect(writeGrant.mock.calls.at(-2)).toEqual(originalDelayedAttempt);
      expect(state.review.value?.recipients.map((row) => row.status)).toEqual([
        "issued",
        "issued",
        "issued",
        "existing",
      ]);
      expect(state.mayRetry.value).toBe(false);
      expect(current.grants).toHaveLength(4);
      expect(new Set(current.grants.map((row) => row.agentRef)).size).toBe(4);
      const writes = writeGrant.mock.calls.map(([input]) => input.recipientRef);
      expect(writes).toEqual(
        committedBeforeTimeout
          ? [recipient.recipientRef, delayed.recipientRef, last.recipientRef]
          : [
              recipient.recipientRef,
              delayed.recipientRef,
              last.recipientRef,
              delayed.recipientRef,
              delayed.recipientRef,
            ],
      );
      if (!committedBeforeTimeout)
        expect(writeGrant.mock.calls.at(-1)?.[1]).not.toBe(
          originalDelayedAttempt?.[1],
        );
    } finally {
      panel.unmount();
    }
  },
);

it("показывает недопустимого получателя и не отправляет неподтверждённый пакет", async () => {
  const { state, writeGrant, unmount } = await controlledPanel();
  try {
    const unavailable = { ...recipient, recipientRef: "unavailable" };
    loaders.recipients.mockResolvedValue({
      items: [unavailable],
      pins,
      total: 1,
    });
    await state.loadRecipients(
      "unavailable",
      undefined,
      new AbortController().signal,
    );
    state.changeRecipients([recipient.recipientRef, unavailable.recipientRef]);
    loaders.capabilities.mockImplementation(({ recipientRef }) =>
      Promise.resolve({
        items: [
          recipientRef === unavailable.recipientRef
            ? {
                ...capability,
                grantable: false,
                reason: "RECIPIENT_UNAVAILABLE",
                resourceScope: undefined,
              }
            : capability,
        ],
      }),
    );
    await state.prepareReview();
    expect(state.review.value?.recipients.map((row) => row.status)).toEqual([
      "pending",
      "failed",
    ]);
    expect(state.mayConfirm.value).toBe(false);
    await state.issueGrants();
    expect(writeGrant).not.toHaveBeenCalled();
  } finally {
    unmount();
  }
});
