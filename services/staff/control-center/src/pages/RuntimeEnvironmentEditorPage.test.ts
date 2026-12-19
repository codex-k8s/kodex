import { memoryStorage as browserStorage } from "@/test-utils/memory-storage";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { readFileSync } from "node:fs";
import type { AsyncEntityOptionPage } from "@/shared/ui/async-entity-picker";
import {
  defineComponent,
  h,
  reactive,
  nextTick,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { captureSetupState } from "@/test-utils/setup-harness";
import { verifiedImageTools } from "@/shared/lib/verified-image-tools";
import {
  defaultRuntimeEnvironmentPolicy,
  effectiveRuntimeResources,
  type EnvironmentFormProblem,
} from "@/features/runtime/environment-form";
import {
  verifiedInventoryFixture,
  unavailableInventoryFixture,
} from "@/test-utils/image-inventory-fixture";
import type {
  RoleImageArtifact,
  RuntimeEnvironmentInput,
  RuntimeEnvironmentDraft,
  RuntimeEnvironmentDraftSpecification,
  RuntimeEnvironmentSet,
  RevisionImpactPlan,
} from "@/shared/api/generated/openapi/types.gen";

const runtime = vi.hoisted(() => ({
  environments: {},
  environmentVersions: {},
  environmentVersionCursors: {},
  environmentReadiness: {},
  environmentAgents: {},
  environmentAgentCursors: {},
  loading: {},
  problems: {} as Record<string, AppProblem | undefined>,
  loadPromotedRoleImageArtifact: vi.fn(),
  loadEnvironment: vi.fn(),
  loadEnvironmentVersions: vi.fn(),
  loadEnvironmentReadiness: vi.fn(),
  loadEnvironmentAgents: vi.fn(),
  searchPromotedRoleImagePage: vi.fn(),
}));
const cleanup = vi.hoisted(() => [] as Array<() => void>);
const session = vi.hoisted(() => ({
  beginRuntimeEnvironmentPolicyReauth: vi.fn(),
}));
const platform = vi.hoisted(() => ({
  bootstrap: { organizationRef: "org_synthetic" } as
    | { organizationRef: string }
    | undefined,
}));
const getRevisionImpactPlan = vi.hoisted(() => vi.fn());
const draftApi = vi.hoisted(() => ({
  createEnvironmentDraft: vi.fn(),
  saveEnvironmentDraft: vi.fn(),
  publishEnvironmentDraft: vi.fn(),
  prepareEnvironmentPublication: vi.fn(),
  readEnvironmentDraft: vi.fn(),
  transitionEnvironmentDraft: vi.fn(),
}));
const router = vi.hoisted(() => ({ push: vi.fn(), replace: vi.fn() }));
vi.mock("vue", async (original) => ({
  ...(await original<typeof import("vue")>()),
  onMounted: vi.fn(),
  onBeforeUnmount: (callback: () => void) => cleanup.push(callback),
}));
const route = reactive({
  hash: "",
  params: { projectRef: "project_1", environmentRef: "environment_1" },
  query: {},
});
vi.mock("vue-router", () => ({
  useRoute: () => route,
  useRouter: () => router,
  onBeforeRouteLeave: vi.fn(),
  onBeforeRouteUpdate: vi.fn(),
}));
vi.mock("@/features/runtime/store", () => ({ useRuntimeStore: () => runtime }));
vi.mock("@/features/session/store", () => ({ useSessionStore: () => session }));
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => platform,
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", async (original) => ({
  ...(await original<
    typeof import("@/shared/api/generated/openapi/sdk.gen")
  >()),
  getRevisionImpactPlan,
}));
vi.mock("@/features/runtime/environment-drafts", async (original) => ({
  ...(await original<typeof import("@/features/runtime/environment-drafts")>()),
  ...draftApi,
}));
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
vi.mock("@/shared/config/runtime", () => ({
  runtimeConfig: () => ({ requestTimeoutMs: 1000 }),
}));
import RuntimeEnvironmentEditorPage from "./RuntimeEnvironmentEditorPage.vue";
import { i18n } from "@/app/i18n";
import { AppProblem } from "@/shared/api/problem";
import {
  environmentDraftReauthKey,
  rememberEnvironmentDraft,
} from "@/features/runtime/environment-draft-reauth";
import {
  createRuntimeEnvironmentPolicyIntent,
  recordRuntimeEnvironmentPolicyReauthCompletion,
} from "@/features/session/reauth";
import { rememberPublicationAttempt } from "@/features/runtime/publication-attempt";
import type { PublicationAttempt } from "@/features/runtime/publication-attempt";
const mountedEditors: Array<() => void> = [];
afterEach(() => {
  for (const dispose of mountedEditors.splice(0)) dispose();
  vi.unstubAllGlobals();
});

async function editor(localized = false) {
  return (await captureSetupState(RuntimeEnvironmentEditorPage, (app) =>
    app.use(localized ? i18n : createI18n({ legacy: false, locale: "ru" })),
  )) as unknown as {
    activeSection: Ref<string>;
    policySection: Ref<string>;
    compactSection: Ref<string>;
    input: RuntimeEnvironmentInput;
    nameFieldValue: Ref<string>;
    descriptionFieldValue: Ref<string>;
    serverDraft: Ref<RuntimeEnvironmentDraft | undefined>;
    draftSavedAtDisplay: Ref<string>;
    draftDirty: Ref<boolean>;
    preparationProblems: Ref<EnvironmentFormProblem[]>;
    validationErrors: Ref<EnvironmentFormProblem[]>;
    problem: Ref<AppProblem | undefined>;
    reauthRestored: Ref<boolean>;
    specification: Ref<RuntimeEnvironmentDraftSpecification>;
    imageArtifact: Ref<RoleImageArtifact | undefined>;
    imageInventoryReady: Ref<boolean>;
    imagePublicationReady: Ref<boolean>;
    imageLoading: Ref<boolean>;
    imageProblem: Ref<unknown>;
    imageBadgeLabel: Ref<string>;
    publicationPlan: Ref<RevisionImpactPlan | undefined>;
    publicationAttempt: Ref<PublicationAttempt | undefined>;
    publicationUnknown: Ref<boolean>;
    selectedImage: Ref<{ ref: string; title: string } | undefined>;
    applyRestoredInput(input: RuntimeEnvironmentInput): void;
    applyServerDraft(draft: RuntimeEnvironmentDraft): void;
    loadImageArtifact(recipe: string, artifact: string): Promise<void>;
    selectImage(option: typeof ownImageOption): Promise<void>;
    loadImagePage(query: string): Promise<AsyncEntityOptionPage>;
    load(): Promise<void>;
    initialize(): Promise<void>;
    save(): Promise<void>;
    validateDraft(): Promise<void>;
    publish(selected: string[]): Promise<void>;
    preparePublication(): Promise<void>;
    recoverPublication(): Promise<void>;
    retryPublication(): Promise<void>;
    restoreAfterFreshAuthentication(): Promise<void>;
  };
}

function mountedEditor(): Awaited<ReturnType<typeof editor>> {
  let state!: Awaited<ReturnType<typeof editor>>;
  const renderer = createNoopRenderer();
  const component = defineComponent({
    setup(props, context) {
      state = (
        RuntimeEnvironmentEditorPage as unknown as {
          setup(
            props: object,
            context: SetupContext,
          ): Awaited<ReturnType<typeof editor>>;
        }
      ).setup(props, context);
      return () => h("div");
    },
  });
  const app = renderer.createApp(component).use(i18n);
  app.provide(ssrContextKey, {});
  app.mount({});
  mountedEditors.push(() => app.unmount());
  return state;
}
function pending<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((accept, refuse) => {
    resolve = accept;
    reject = refuse;
  });
  return { promise, resolve, reject };
}
beforeEach(() => {
  vi.resetAllMocks();
  cleanup.length = 0;
  route.params.projectRef = "project_1";
  route.params.environmentRef = "environment_1";
  route.query = {};
  runtime.environments = {};
  platform.bootstrap = { organizationRef: "org_synthetic" };
});

function savedDraft(): RuntimeEnvironmentDraft {
  return {
    scopeKind: "PROJECT",
    organizationRef: "org_synthetic",
    projectRef: "project_1",
    environmentRef: "environment_1",
    ref: "draft_synthetic",
    version: 1,
    state: "DRAFT",
    expectedEnvironmentVersion: 1,
    validationDigest: "",
    diagnostics: [],
    specification: {
      name: "Окружение",
      description: "",
      imageArtifactRef: "",
      tools: [],
      values: [],
      secretBindings: [],
    },
  };
}

describe("сохранение ресурсов и доступа", () => {
  beforeEach(() => {
    runtime.environments = {
      environment_1: {
        ref: "environment_1",
        version: 1,
        nextActions: ["UPDATE"],
      },
    };
  });

  it("не помечает старый черновик изменённым и сохраняет правила при первой правке", async () => {
    const state = await editor();
    const draft = savedDraft();
    state.applyServerDraft(draft);
    expect(state.draftDirty.value).toBe(false);
    expect(state.specification.value.policy).toEqual({
      ...defaultRuntimeEnvironmentPolicy(),
      resources: {},
    });
    state.input.name = "Другое имя";
    expect(state.draftDirty.value).toBe(true);
    draftApi.saveEnvironmentDraft.mockResolvedValueOnce({
      ...draft,
      version: 2,
      specification: state.specification.value,
    });
    await state.save();
    expect(draftApi.saveEnvironmentDraft).toHaveBeenCalledExactlyOnceWith(
      draft,
      expect.objectContaining({ policy: state.input.policy }),
      expect.any(AbortSignal),
    );
    expect(state.draftDirty.value).toBe(false);
  });

  it("передаёт в черновик настройки всех панелей при сохранении из истории", async () => {
    const state = await editor();
    const draft = savedDraft();
    state.applyServerDraft(draft);
    state.input.policy.managedWorkspace = true;
    state.input.policy.resources = {
      workspaceCommands: { mode: "YOLO" },
      turnSeconds: 86400,
      cpuRequestMilli: 250,
    };
    state.input.policy.webAccess = { mode: "PUBLIC_READ_ONLY", rules: [] };
    state.compactSection.value = "HISTORY";
    draftApi.saveEnvironmentDraft.mockResolvedValueOnce({
      ...draft,
      version: 2,
      specification: state.specification.value,
    });
    await state.save();
    expect(draftApi.saveEnvironmentDraft).toHaveBeenCalledExactlyOnceWith(
      draft,
      expect.objectContaining({ policy: state.input.policy }),
      expect.any(AbortSignal),
    );
    expect(state.draftDirty.value).toBe(false);
  });
});

it("показывает незаполненные обязательные поля нового окружения как подготовку к публикации", async () => {
  route.params.environmentRef = "";
  const state = await editor();

  expect(state.preparationProblems.value.map(({ field }) => field)).toEqual([
    "name",
    "imageArtifactRef",
  ]);
  expect(state.validationErrors.value).toEqual([]);

  state.input.name = "Тестовое окружение";
  state.input.description = "x".repeat(1001);

  expect(state.preparationProblems.value.map(({ field }) => field)).toEqual([
    "imageArtifactRef",
  ]);
  expect(state.validationErrors.value.map(({ field }) => field)).toEqual([
    "description",
  ]);
});

it("переключает разделы и историю с узкого экрана без потери черновика", async () => {
  const state = await editor();
  state.input.name = "Новые настройки";
  state.compactSection.value = "packages";
  expect(state.activeSection.value).toBe("POLICY");
  expect(state.policySection.value).toBe("packages");
  state.compactSection.value = "HISTORY";
  expect(state.activeSection.value).toBe("HISTORY");
  state.activeSection.value = "POLICY";
  expect(state.compactSection.value).toBe("packages");
  expect(state.input.name).toBe("Новые настройки");
  expect(draftApi.createEnvironmentDraft).not.toHaveBeenCalled();
});

it("при создании окружения история недоступна", async () => {
  route.params.environmentRef = "";
  const state = await editor();
  state.compactSection.value = "HISTORY";
  expect(state.activeSection.value).toBe("GENERAL");
});

it.each([
  { turnSeconds: 8 * 86400 },
  { cpuRequestMilli: 2800, cpuLimitMilli: 2000 },
  { memoryRequestMib: 5000, memoryLimitMib: 4096 },
])(
  "при ошибке в ресурсах %j возвращает фокус к полю без записи черновика",
  async (changes) => {
    route.params.environmentRef = "";
    const state = await editor();
    const focus = vi.fn();
    const group = { open: false };
    vi.stubGlobal("document", {
      getElementById: () => ({
        querySelector: () => ({
          querySelector: () => ({
            focus,
            scrollIntoView: vi.fn(),
            closest: () => group,
          }),
        }),
      }),
    });
    Object.assign(state.input.policy.resources, changes);
    await state.save();
    expect(state.activeSection.value).toBe("POLICY");
    expect(state.policySection.value).toBe(
      "turnSeconds" in changes ? "timeouts" : "resources",
    );
    expect(group.open).toBe(true);
    expect(focus).toHaveBeenCalledOnce();
    expect(draftApi.createEnvironmentDraft).not.toHaveBeenCalled();
  },
);

describe("ошибка страницы после повторного чтения", () => {
  const oldProblem = () =>
    new AppProblem({
      status: 0,
      code: "UNKNOWN",
      retryable: true,
      kind: "unavailable",
    });
  const apiProblem = () =>
    new AppProblem({
      status: 503,
      code: "SERVICE_UNAVAILABLE",
      retryable: true,
      kind: "unavailable",
    });
  beforeEach(() => {
    route.params = { projectRef: "project_1", environmentRef: "environment_1" };
    route.query = {};
    vi.stubGlobal("window", {
      sessionStorage: browserStorage(),
      removeEventListener: vi.fn(),
    });
    runtime.problems = {};
    const policy = defaultRuntimeEnvironmentPolicy();
    runtime.environments = {
      environment_1: {
        ref: "environment_1",
        projectRef: "project_1",
        version: 1,
        name: "Окружение",
        description: "",
        currentVersion: {
          image: {
            artifactRef: "image_own",
            recipeRef: "recipe_own",
            recipeGeneration: 3,
            reference: "Образ",
          },
          tools: [],
          values: [],
          secretDescriptors: [],
          policy: {
            resources: policy.resources,
            volumes: [],
            network: { webAccess: policy.webAccess },
          },
        },
      },
    };
    runtime.loadEnvironment.mockResolvedValue(undefined);
    runtime.loadEnvironmentVersions.mockResolvedValue(undefined);
    runtime.loadEnvironmentReadiness.mockResolvedValue(undefined);
    runtime.loadEnvironmentAgents.mockResolvedValue(undefined);
    runtime.loadPromotedRoleImageArtifact.mockResolvedValue({
      artifact: promotedArtifact("image_own"),
      recipeName: "Образ",
    });
  });
  it("открывает сроки по ссылке в том же окружении и сохраняет незаписанные поля", async () => {
    const focus = vi.fn();
    const scrollIntoView = vi.fn();
    const revealTab = vi.fn();
    vi.stubGlobal("document", {
      getElementById: () => ({
        scrollIntoView: revealTab,
        querySelector: () => ({ focus, scrollIntoView }),
      }),
    });
    const state = mountedEditor();
    await state.initialize();
    runtime.loadEnvironment.mockClear();
    state.input.name = "Несохранённое имя";
    try {
      route.hash = "#timeouts";
      await nextTick();
      await nextTick();
      expect(state.activeSection.value).toBe("POLICY");
      expect(state.compactSection.value).toBe("timeouts");
      expect(focus).toHaveBeenCalledTimes(1);
      expect(revealTab).toHaveBeenCalledWith({
        block: "nearest",
        inline: "nearest",
      });
      expect(scrollIntoView).toHaveBeenCalledTimes(1);
      expect(runtime.loadEnvironment).not.toHaveBeenCalled();
      expect(state.input.name).toBe("Несохранённое имя");
    } finally {
      route.hash = "";
    }
  });

  it.each(["load", "initialize"] as const)(
    "успешный текущий %s очищает прежний UNKNOWN",
    async (action) => {
      const state = await editor(true);
      state.problem.value = oldProblem();
      await state[action]();
      expect(state.problem.value).toBeUndefined();
    },
  );
  it("текущая API ошибка не очищается после отказа чтения", async () => {
    const state = await editor(true);
    const failure = apiProblem();
    state.problem.value = failure;
    runtime.loadEnvironment.mockImplementationOnce(() => {
      runtime.problems["environment:environment_1"] = failure;
      return Promise.resolve();
    });
    await state.load();
    expect(state.problem.value).toBe(failure);
    expect(runtime.problems["environment:environment_1"]).toBe(failure);
  });
  it("поздний load старого поколения не очищает новую ошибку", async () => {
    const state = await editor(true);
    const failure = apiProblem();
    state.problem.value = failure;
    const request = pending<undefined>();
    runtime.loadEnvironmentAgents.mockReturnValueOnce(request.promise);
    const loading = state.load();
    await Promise.resolve();
    await Promise.resolve();
    await state.initialize();
    state.problem.value = failure;
    request.resolve(undefined);
    await loading;
    expect(state.problem.value).toBe(failure);
  });
  it("закрытый редактор не очищает ошибку после позднего readback", async () => {
    const state = await editor(true);
    const failure = apiProblem();
    state.problem.value = failure;
    const request = pending<undefined>();
    runtime.loadEnvironmentAgents.mockReturnValueOnce(request.promise);
    const loading = state.load();
    await Promise.resolve();
    await Promise.resolve();
    for (const callback of cleanup) callback();
    request.resolve(undefined);
    await loading;
    expect(state.problem.value).toBe(failure);
  });
  it("новая ошибка во время текущего чтения не подменяется успехом", async () => {
    const state = await editor(true);
    state.problem.value = oldProblem();
    const request = pending<undefined>();
    runtime.loadEnvironmentAgents.mockReturnValueOnce(request.promise);
    const loading = state.load();
    await Promise.resolve();
    await Promise.resolve();
    const failure = apiProblem();
    state.problem.value = failure;
    request.resolve(undefined);
    await loading;
    expect(state.problem.value).toBe(failure);
  });
});
const freshAuthenticationProblem = new AppProblem({
  status: 403,
  code: "FRESH_AUTHENTICATION_REQUIRED",
  retryable: false,
  kind: "forbidden",
});

describe("проверка черновика после свежего SSO", () => {
  it("PROJECT список использует такую же компактную подпись без нового чтения", async () => {
    const image = {
      ref: "artifact_fixture",
      title: "Базовый системный образ",
      recipeRef: "imgrecipe_exact",
      generation: 3,
      description: "example.invalid/image@sha256:" + "a".repeat(64),
    };
    runtime.searchPromotedRoleImagePage.mockResolvedValue({ items: [image] });
    const state = await editor(true);
    const page = await state.loadImagePage(image.recipeRef);
    expect(page.items[0]).toMatchObject({
      ref: image.ref,
      title: image.title,
      description: "Поколение 3 · …pe_exact",
    });
    expect(page.items[0]?.tooltip).toContain(image.description);
    expect(runtime.searchPromotedRoleImagePage).toHaveBeenCalledTimes(1);
    expect(runtime.loadPromotedRoleImageArtifact).not.toHaveBeenCalled();
  });
  beforeEach(() => {
    runtime.environments = {
      environment_1: { ref: "environment_1", version: 1 },
    };
  });
  it("на fresh 403 сохраняет только точный draft ref/version и начинает SSO без повторной mutation", async () => {
    const storage = browserStorage();
    vi.stubGlobal("window", { sessionStorage: storage });
    route.query = { assistantForm: "1" };
    const state = await editor(true);
    const draft = savedDraft();
    state.applyServerDraft(draft);
    expect(state.draftDirty.value).toBe(false);
    draftApi.transitionEnvironmentDraft.mockRejectedValueOnce(
      freshAuthenticationProblem,
    );
    await state.validateDraft();
    expect(
      session.beginRuntimeEnvironmentPolicyReauth,
    ).toHaveBeenCalledExactlyOnceWith({
      environmentRef: "environment_1",
      operation: "PUBLISH",
      projectRef: "project_1",
      surface: "assistant",
    });
    expect(
      JSON.parse(storage.getItem(environmentDraftReauthKey) ?? "{}") as unknown,
    ).toMatchObject({ ref: draft.ref, version: draft.version });
    expect(storage.getItem(environmentDraftReauthKey)).not.toContain(
      "specification",
    );
    expect(draftApi.transitionEnvironmentDraft).toHaveBeenCalledTimes(1);
    expect(state.serverDraft.value).toEqual(draft);
  });
  it("после возврата читает точный server draft, а Validate запускает только следующий явный клик", async () => {
    const storage = browserStorage();
    vi.stubGlobal("window", { sessionStorage: storage });
    const draft = savedDraft();
    rememberEnvironmentDraft(draft, storage);
    recordRuntimeEnvironmentPolicyReauthCompletion(
      createRuntimeEnvironmentPolicyIntent(
        "project_1",
        "PUBLISH",
        "environment_1",
      ),
      storage,
    );
    draftApi.readEnvironmentDraft.mockResolvedValueOnce(draft);
    const state = await editor(true);
    await state.restoreAfterFreshAuthentication();
    expect(draftApi.readEnvironmentDraft.mock.calls[0]?.slice(0, 2)).toEqual([
      "project_1",
      draft.ref,
    ]);
    expect(state.serverDraft.value).toEqual(draft);
    expect(state.reauthRestored.value).toBe(true);
    expect(router.replace).toHaveBeenCalledExactlyOnceWith({
      query: { draftRef: draft.ref },
    });
    expect(storage.getItem(environmentDraftReauthKey)).toBeNull();
    expect(draftApi.transitionEnvironmentDraft).not.toHaveBeenCalled();
    expect(draftApi.createEnvironmentDraft).not.toHaveBeenCalled();
    expect(draftApi.saveEnvironmentDraft).not.toHaveBeenCalled();
    expect(draftApi.publishEnvironmentDraft).not.toHaveBeenCalled();
    draftApi.transitionEnvironmentDraft.mockResolvedValueOnce({
      ...draft,
      state: "VALID",
      version: 2,
    });
    await state.validateDraft();
    expect(state.reauthRestored.value).toBe(false);
    expect(draftApi.transitionEnvironmentDraft).toHaveBeenCalledTimes(1);
    expect(state.serverDraft.value?.state).toBe("VALID");
  });
  it("при изменившейся версии после SSO не принимает новую ревизию и не выполняет mutation", async () => {
    const storage = browserStorage();
    vi.stubGlobal("window", { sessionStorage: storage });
    const draft = savedDraft();
    rememberEnvironmentDraft(draft, storage);
    recordRuntimeEnvironmentPolicyReauthCompletion(
      createRuntimeEnvironmentPolicyIntent(
        "project_1",
        "PUBLISH",
        "environment_1",
      ),
      storage,
    );
    draftApi.readEnvironmentDraft.mockResolvedValueOnce({
      ...draft,
      version: 2,
    });
    const state = await editor(true);
    await expect(state.restoreAfterFreshAuthentication()).rejects.toThrow(
      "version",
    );
    expect(state.serverDraft.value).toBeUndefined();
    expect(state.reauthRestored.value).toBe(false);
    expect(draftApi.transitionEnvironmentDraft).not.toHaveBeenCalled();
    expect(router.replace).not.toHaveBeenCalled();
  });
  it("несохранённый или изменённый локально draft не запускает проверку/SSO", async () => {
    const state = await editor(true);
    await state.validateDraft();
    state.applyServerDraft(savedDraft());
    state.input.description = "Несохранённое изменение";
    await state.validateDraft();
    expect(draftApi.transitionEnvironmentDraft).not.toHaveBeenCalled();
    expect(session.beginRuntimeEnvironmentPolicyReauth).not.toHaveBeenCalled();
    expect(draftApi.createEnvironmentDraft).not.toHaveBeenCalled();
    expect(draftApi.saveEnvironmentDraft).not.toHaveBeenCalled();
    expect(draftApi.publishEnvironmentDraft).not.toHaveBeenCalled();
  });
  it("сохранённый draft нового окружения возвращается по CREATE без повторного создания", async () => {
    const storage = browserStorage();
    vi.stubGlobal("window", { sessionStorage: storage });
    Reflect.deleteProperty(route.params, "environmentRef");
    const draft = {
      ...savedDraft(),
      environmentRef: undefined,
      expectedEnvironmentVersion: 0,
    };
    const state = await editor(true);
    state.applyServerDraft(draft);
    draftApi.transitionEnvironmentDraft.mockRejectedValueOnce(
      freshAuthenticationProblem,
    );
    await state.validateDraft();
    expect(
      session.beginRuntimeEnvironmentPolicyReauth,
    ).toHaveBeenCalledExactlyOnceWith({
      operation: "CREATE",
      projectRef: "project_1",
    });
    recordRuntimeEnvironmentPolicyReauthCompletion(
      createRuntimeEnvironmentPolicyIntent("project_1", "CREATE"),
      storage,
    );
    draftApi.readEnvironmentDraft.mockResolvedValueOnce(draft);
    await state.restoreAfterFreshAuthentication();
    expect(state.serverDraft.value).toEqual(draft);
    expect(draftApi.transitionEnvironmentDraft).toHaveBeenCalledTimes(1);
  });
  it("поздний fresh 403 и readback не переходят в другой project scope", async () => {
    const storage = browserStorage();
    vi.stubGlobal("window", { sessionStorage: storage });
    const draft = savedDraft();
    const state = await editor(true);
    state.applyServerDraft(draft);
    const validation = pending<RuntimeEnvironmentDraft>();
    draftApi.transitionEnvironmentDraft.mockReturnValueOnce(validation.promise);
    const checking = state.validateDraft();
    route.params.projectRef = "project_other";
    validation.reject(freshAuthenticationProblem);
    await checking;
    expect(session.beginRuntimeEnvironmentPolicyReauth).not.toHaveBeenCalled();
    expect(storage.getItem(environmentDraftReauthKey)).toBeNull();
    route.params.projectRef = "project_1";
    rememberEnvironmentDraft(draft, storage);
    recordRuntimeEnvironmentPolicyReauthCompletion(
      createRuntimeEnvironmentPolicyIntent(
        "project_1",
        "PUBLISH",
        "environment_1",
      ),
      storage,
    );
    const readback = pending<RuntimeEnvironmentDraft>();
    draftApi.readEnvironmentDraft.mockReturnValueOnce(readback.promise);
    const restoring = state.restoreAfterFreshAuthentication();
    route.params.projectRef = "project_other";
    readback.resolve(draft);
    await restoring;
    expect(state.reauthRestored.value).toBe(false);
    expect(router.replace).not.toHaveBeenCalled();
    expect(draftApi.transitionEnvironmentDraft).toHaveBeenCalledTimes(1);
  });
  it("обычный 403 не переходит в SSO, а ошибка redirect очищает metadata и остаётся видимой", async () => {
    const storage = browserStorage();
    vi.stubGlobal("window", { sessionStorage: storage });
    const state = await editor(true);
    state.applyServerDraft(savedDraft());
    const forbidden = new AppProblem({
      status: 403,
      code: "ACCESS_DENIED",
      retryable: false,
      kind: "forbidden",
    });
    draftApi.transitionEnvironmentDraft.mockRejectedValueOnce(forbidden);
    await state.validateDraft();
    expect(state.problem.value).toBe(forbidden);
    expect(session.beginRuntimeEnvironmentPolicyReauth).not.toHaveBeenCalled();
    session.beginRuntimeEnvironmentPolicyReauth.mockRejectedValueOnce(
      forbidden,
    );
    draftApi.transitionEnvironmentDraft.mockRejectedValueOnce(
      freshAuthenticationProblem,
    );
    await state.validateDraft();
    expect(state.problem.value).toBe(forbidden);
    expect(storage.getItem(environmentDraftReauthKey)).toBeNull();
    expect(draftApi.transitionEnvironmentDraft).toHaveBeenCalledTimes(2);
  });
});

describe("компактная шапка редактора окружения", () => {
  it.each(["ru", "en"] as const)(
    "дата сохранения учитывает locale=%s без изменения server metadata",
    async (locale) => {
      i18n.global.locale.value = locale;
      const state = await editor(true);
      const savedAt = "2026-10-06T11:17:00Z";
      const draft = {
        savedAt,
        version: 3,
        validationDigest: "a".repeat(64),
      } as RuntimeEnvironmentDraft;
      state.serverDraft.value = draft;
      expect(state.draftSavedAtDisplay.value).toBe(
        new Intl.DateTimeFormat(locale, {
          dateStyle: "short",
          timeStyle: "short",
        }).format(new Date(savedAt)),
      );
      expect(state.draftSavedAtDisplay.value).not.toBe(savedAt);
      expect(state.serverDraft.value).toEqual(draft);
      expect(runtime.loadEnvironment).not.toHaveBeenCalled();
      i18n.global.locale.value = "ru";
    },
  );
  it("отсутствующая/некорректная дата не становится сырой строкой", async () => {
    const state = await editor(true);
    for (const savedAt of [undefined, "invalid-date"]) {
      state.serverDraft.value = { savedAt } as RuntimeEnvironmentDraft;
      expect(state.draftSavedAtDisplay.value).toBe(
        i18n.global.t("runtimeOverlay.environmentSavedUnknown"),
      );
    }
  });
  it("оставляет три primary controls, убирает второстепенные и полный digest под native details", () => {
    const source = readFileSync(
      new URL("./RuntimeEnvironmentEditorPage.vue", import.meta.url),
      "utf8",
    );
    const actions = source.slice(
      source.indexOf("<template #actions>"),
      source.indexOf("</template>", source.indexOf("<template #actions>")),
    );
    const primary = actions.slice(
      0,
      actions.indexOf('<details class="environment-secondary-actions">'),
    );
    expect(
      primary.match(/@click="(?:save|validateDraft|preparePublication)"/g),
    ).toHaveLength(3);
    expect(primary).not.toContain('@click="setEnabled');
    expect(actions).toContain('@click="discardDraftOpen = true"');
    expect(actions).toContain(
      "v-if=\"current && hasEnvironmentAction(current, 'DELETE')\"",
    );
    expect(actions).toContain(':disabled="busy || localChanges"');
    const details = source.slice(
      source.indexOf('<details v-if="serverDraft"'),
      source.indexOf(
        "</details>",
        source.indexOf('<details v-if="serverDraft"'),
      ),
    );
    expect(details).not.toMatch(/\sopen(?:[\s=>])/);
    expect(details).toContain(
      "compactIdentifier(serverDraft.validationDigest)",
    );
    expect(details).toContain("{{ serverDraft.validationDigest }}");
    expect(source).toContain(
      "grid-template-columns: repeat(2, minmax(0, 1fr))",
    );
    expect(source).toContain("min-height: var(--control-height, 32px)");
  });
  it("история не сжимает дату кнопкой восстановления и сохраняет gates/дозагрузку", () => {
    const source = readFileSync(
      new URL("./RuntimeEnvironmentEditorPage.vue", import.meta.url),
      "utf8",
    );
    const history = source.slice(
      source.indexOf('<aside class="panel revision-panel">'),
      source.indexOf(
        "</aside>",
        source.indexOf('<aside class="panel revision-panel">'),
      ),
    );
    expect(history.includes('class="revision-meta"')).toBe(true);
    expect(history.includes('class="revision-actions"')).toBe(true);
    expect(history.includes('class="icon-button"')).toBe(true);
    expect(history.includes(":title=\"$t('runtime.rollback')\"")).toBe(true);
    expect(history.includes(":aria-label=\"$t('runtime.rollback')\"")).toBe(
      true,
    );
    expect(
      history.includes("version.ref !== current?.currentVersion.ref"),
    ).toBe(true);
    expect(history.includes("hasEnvironmentAction(current, 'ROLLBACK')")).toBe(
      true,
    );
    expect(history.includes(':disabled="busy || localChanges"')).toBe(true);
    expect(history.includes('@click="rollback(version.ref)"')).toBe(true);
    expect(history.includes('ref="versionSentinel"')).toBe(true);
    expect(
      history.includes("runtime.environmentVersionCursors[environmentRef]"),
    ).toBe(true);
    expect(
      /\.revision-scroll > article\s*{[^}]*grid-template-columns: minmax\(0, 1fr\);/.test(
        source,
      ),
    ).toBe(true);
    expect(/\.revision-summary\s*{[^}]*flex-wrap: wrap;/.test(source)).toBe(
      true,
    );
    expect(
      source.includes("max-height: max(220px, calc(100dvh - 350px))"),
    ).toBe(true);
  });
});

function promotedArtifact(ref: string): RoleImageArtifact {
  return {
    scopeKind: "PROJECT",
    organizationRef: "org_synthetic",
    projectRef: "project_1",
    ref,
    version: 1,
    recipeRef: "recipe_own",
    recipeGeneration: 3,
    buildRef: "build_own",
    manifestDigest: `sha256:${"a".repeat(64)}`,
    provenanceSha256: "b".repeat(64),
    promotedReference: `registry.example.test/own@sha256:${"a".repeat(64)}`,
    admissionVerdict: "ACCEPTED",
    promotionState: "PROMOTED",
    promotionRequested: true,
    declaredTools: [],
    verifiedToolInventory: verifiedInventoryFixture(),
  };
}

describe("восстановление публикации привязано к текущей организации", () => {
  function plan(): RevisionImpactPlan {
    return {
      ref: "plan_synthetic",
      version: 1,
      kind: "RUNTIME_ENVIRONMENT",
      sourceRef: "environment_1",
      sourceVersion: 1,
      draftRef: "draft_synthetic",
      draftVersion: 1,
      targetDigest: "d".repeat(64),
      digest: "e".repeat(64),
      total: 1,
      state: "PREPARED",
      createdAt: "2026-09-06T00:00:00Z",
      expiresAt: "2099-09-06T00:00:00Z",
    };
  }
  function page(applied: boolean, organizationRef = "org_synthetic") {
    return {
      plan: {
        ...plan(),
        ...(applied
          ? {
              version: 2,
              state: "APPLIED" as const,
              publishedRevisionRef: "published_revision",
            }
          : {}),
      },
      total: 1,
      items: [
        {
          ref: "item_synthetic",
          scopeKind: "PROJECT" as const,
          organizationRef,
          projectRef: "project_1",
          consumerKind: "AGENT" as const,
          consumerRef: "agent_synthetic",
          consumerVersion: 2,
          bindingRef: "binding_synthetic",
          bindingVersion: 3,
          outcome: applied ? ("APPLIED" as const) : ("PENDING" as const),
          ...(applied
            ? {
                resultRevisionRef: "published_revision",
                resultBindingRef: "binding_synthetic",
                resultBindingVersion: 4,
                resultConsumerVersion: 3,
              }
            : {}),
        },
      ],
    };
  }
  const attempt = (): PublicationAttempt => ({
    kind: "RUNTIME_ENVIRONMENT",
    ownerRef: "draft_synthetic",
    planRef: "plan_synthetic",
    version: 1,
    selectedItemRefs: ["item_synthetic"],
    key: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
  });
  async function publicationEditor() {
    vi.stubGlobal("window", {
      sessionStorage: browserStorage(),
      removeEventListener: vi.fn(),
    });
    runtime.environments = {
      environment_1: {
        ref: "environment_1",
        version: 1,
        nextActions: ["UPDATE"],
      },
    };
    const state = await editor(true);
    const draft = {
      ...savedDraft(),
      state: "VALID" as const,
      validationDigest: "c".repeat(64),
      specification: { ...state.specification.value },
    };
    state.applyServerDraft(draft);
    state.publicationPlan.value = plan();
    state.publicationAttempt.value = attempt();
    state.publicationUnknown.value = true;
    return { state, draft };
  }
  it("APPLIED recovery после GET200 принимает exact owner impact без повторной mutation", async () => {
    const { state, draft } = await publicationEditor();
    const published = {
      ...draft,
      state: "PUBLISHED" as const,
      publishedEnvironmentRef: "environment_1",
    };
    draftApi.readEnvironmentDraft.mockResolvedValueOnce(published);
    getRevisionImpactPlan.mockResolvedValueOnce({
      data: page(true),
      response: new Response(null, { status: 200 }),
    });
    await state.recoverPublication();
    expect(state.problem.value).toBeUndefined();
    expect(state.serverDraft.value).toEqual(published);
    expect(state.publicationUnknown.value).toBe(false);
    expect(state.publicationAttempt.value).toBeUndefined();
    expect(runtime.loadEnvironment).toHaveBeenCalledExactlyOnceWith(
      "environment_1",
    );
    expect(draftApi.publishEnvironmentDraft).not.toHaveBeenCalled();
  });
  it("PREPARED retry читает owner impact и сохраняет exact исходные intent/OCC/key", async () => {
    const { state, draft } = await publicationEditor();
    draftApi.readEnvironmentDraft.mockResolvedValueOnce(draft);
    getRevisionImpactPlan.mockResolvedValueOnce({
      data: page(false),
      response: new Response(null, { status: 200 }),
    });
    draftApi.publishEnvironmentDraft.mockRejectedValueOnce(
      new AppProblem({
        status: 503,
        code: "SERVICE_UNAVAILABLE",
        retryable: true,
        kind: "unavailable",
      }),
    );
    await state.retryPublication();
    expect(draftApi.publishEnvironmentDraft).toHaveBeenCalledOnce();
    expect(draftApi.publishEnvironmentDraft.mock.calls[0]?.slice(0, 3)).toEqual(
      [draft, plan(), attempt().selectedItemRefs],
    );
    expect(draftApi.publishEnvironmentDraft.mock.calls[0]?.[4]).toBe(
      attempt().key,
    );
  });
  it("stored recovery передаёт owner anchor и не публикует повторно", async () => {
    const { state, draft } = await publicationEditor();
    rememberPublicationAttempt(attempt(), window.sessionStorage);
    getRevisionImpactPlan.mockResolvedValueOnce({
      data: page(true),
      response: new Response(null, { status: 200 }),
    });
    await state.preparePublication();
    expect(state.problem.value).toBeUndefined();
    expect(state.publicationPlan.value?.state).toBe("APPLIED");
    expect(state.serverDraft.value).toEqual(draft);
    expect(draftApi.prepareEnvironmentPublication).not.toHaveBeenCalled();
    expect(draftApi.publishEnvironmentDraft).not.toHaveBeenCalled();
  });
  it.each(["foreign", "missing"] as const)(
    "%s organization не принимается из response/draft",
    async (kind) => {
      const { state, draft } = await publicationEditor();
      if (kind === "missing") platform.bootstrap = undefined;
      draftApi.readEnvironmentDraft.mockResolvedValueOnce({
        ...draft,
        state: "PUBLISHED",
        publishedEnvironmentRef: "environment_1",
      });
      getRevisionImpactPlan.mockResolvedValueOnce({
        data: page(true, kind === "foreign" ? "org_foreign" : "org_synthetic"),
        response: new Response(null, { status: 200 }),
      });
      await state.recoverPublication();
      expect(state.problem.value).toBeDefined();
      expect(state.serverDraft.value).toEqual(draft);
      expect(state.publicationUnknown.value).toBe(true);
      expect(runtime.loadEnvironment).not.toHaveBeenCalled();
      expect(draftApi.publishEnvironmentDraft).not.toHaveBeenCalled();
    },
  );
  it("unmount отменяет impact read и не принимает поздний APPLIED", async () => {
    const { state, draft } = await publicationEditor();
    draftApi.readEnvironmentDraft.mockResolvedValueOnce({
      ...draft,
      state: "PUBLISHED",
      publishedEnvironmentRef: "environment_1",
    });
    const request = pending<{
      data: ReturnType<typeof page>;
      response: Response;
    }>();
    getRevisionImpactPlan.mockReturnValueOnce(request.promise);
    const reading = state.recoverPublication();
    await vi.waitFor(() =>
      expect(getRevisionImpactPlan).toHaveBeenCalledOnce(),
    );
    const options = getRevisionImpactPlan.mock.calls[0]?.[0] as {
      signal: AbortSignal;
    };
    const signal = options.signal;
    for (const close of cleanup) close();
    expect(signal.aborted).toBe(true);
    request.resolve({
      data: page(true),
      response: new Response(null, { status: 200 }),
    });
    await reading;
    expect(state.serverDraft.value).toEqual(draft);
    expect(runtime.loadEnvironment).not.toHaveBeenCalled();
  });
});
const ownImageOption = {
  ref: "image_own",
  recipeRef: "recipe_own",
  artifactRef: "image_own",
  generation: 3,
  title: "Свой образ",
};

describe("смена образа сохраняет выбранные инструменты", () => {
  function selectedTools() {
    return verifiedImageTools(promotedArtifact("image_own"))
      .slice(0, 38)
      .map((tool) => ({
        name: `Мой ${tool.name}`,
        command: tool.name,
        description: `Описание ${tool.name}`,
        usageHint: `Подсказка ${tool.name}`,
      }));
  }

  it("не стирает 38 metadata без OLD inventory и пересекает только после exact verified NEW read", async () => {
    const state = mountedEditor();
    const tools = selectedTools();
    state.input.imageArtifactRef = "image_old";
    state.input.tools = tools;
    const request = pending<{
      artifact: RoleImageArtifact;
      recipeName: string;
    }>();
    runtime.loadPromotedRoleImageArtifact.mockReturnValueOnce(request.promise);
    const selecting = state.selectImage(ownImageOption);
    expect(state.input.tools).toEqual(tools);
    expect(state.imageInventoryReady.value).toBe(false);
    request.resolve({
      artifact: promotedArtifact("image_own"),
      recipeName: "Новый",
    });
    await selecting;
    expect(state.input.tools).toEqual(tools);
    expect(state.input.tools).toHaveLength(38);
    expect(state.imageInventoryReady.value).toBe(true);
  });

  it("не выбирает дополнительные команды и удаляет только отсутствующую verified command", async () => {
    const state = mountedEditor();
    const tools = selectedTools();
    state.input.tools = [
      ...tools,
      {
        name: "Недоступный",
        command: "not-verified",
        description: "Своё",
        usageHint: "Не терять",
      },
    ];
    runtime.loadPromotedRoleImageArtifact.mockResolvedValueOnce({
      artifact: promotedArtifact("image_own"),
      recipeName: "Новый",
    });
    await state.selectImage(ownImageOption);
    expect(state.input.tools).toEqual(tools);
  });

  it.each(["failure", "unavailable", "scope", "generation"] as const)(
    "не стирает selection при %s нового inventory",
    async (caseName) => {
      const state = mountedEditor();
      const tools = selectedTools();
      state.input.tools = tools;
      const request = pending<{
        artifact: RoleImageArtifact;
        recipeName: string;
      }>();
      runtime.loadPromotedRoleImageArtifact.mockReturnValueOnce(
        request.promise,
      );
      const selecting = state.selectImage(ownImageOption);
      if (caseName === "scope") route.params.projectRef = "project_other";
      if (caseName === "failure")
        request.reject(new Error("Synthetic image failure"));
      else {
        const artifact = promotedArtifact("image_own");
        if (caseName === "unavailable")
          artifact.verifiedToolInventory = unavailableInventoryFixture();
        if (caseName === "generation") artifact.recipeGeneration += 1;
        request.resolve({ artifact, recipeName: "Новый" });
      }
      await selecting;
      expect(state.input.tools).toEqual(tools);
      expect(state.imageInventoryReady.value).toBe(false);
      if (caseName === "unavailable") {
        expect(state.imageArtifact.value?.ref).toBe("image_own");
        expect(state.imageProblem.value).toBeUndefined();
        expect(state.imageBadgeLabel.value).toBe(
          i18n.global.t("runtime.imageInventoryStatusShort"),
        );
      }
    },
  );
});

describe("восстановление точного образа серверного draft", () => {
  it("после публикации читает точный образ даже без повторной инициализации маршрута", async () => {
    vi.stubGlobal("window", { sessionStorage: browserStorage() });
    Reflect.deleteProperty(route.params, "environmentRef");
    const state = await editor(true);
    state.input.imageArtifactRef = "image_own";
    state.imageArtifact.value = promotedArtifact("image_own");
    state.selectedImage.value = { ref: "image_own", title: "Свой образ" };
    const tools = [
      { name: "Git", command: "git", description: "", usageHint: "" },
    ];
    state.input.tools = tools;
    const draft = {
      ...savedDraft(),
      environmentRef: undefined,
      state: "VALID" as const,
      validationDigest: "c".repeat(64),
      specification: { ...state.specification.value },
    } as RuntimeEnvironmentDraft;
    state.applyServerDraft(draft);
    expect(state.imageInventoryReady.value).toBe(true);
    expect(state.draftDirty.value).toBe(false);
    draftApi.prepareEnvironmentPublication.mockResolvedValueOnce({
      ref: "plan_synthetic",
      version: 1,
      kind: "RUNTIME_ENVIRONMENT",
      sourceVersion: 0,
      draftRef: draft.ref,
      draftVersion: draft.version,
      targetDigest: "d".repeat(64),
      digest: "e".repeat(64),
      total: 0,
      state: "PREPARED",
      createdAt: new Date().toISOString(),
      expiresAt: new Date(Date.now() + 60_000).toISOString(),
    });
    await state.preparePublication();
    expect(state.problem.value).toBeUndefined();
    expect(state.publicationPlan.value).toBeDefined();
    const saved: RuntimeEnvironmentSet = {
      scopeKind: "PROJECT",
      organizationRef: "org_synthetic",
      ref: "environment_published",
      version: 1,
      projectRef: "project_1",
      name: state.input.name,
      description: state.input.description,
      state: "ACTIVE",
      updatedAt: new Date().toISOString(),
      ready: true,
      readinessBlockers: [],
      nextActions: ["UPDATE"],
      currentVersion: {
        ref: "environment_version_published",
        version: 1,
        revision: 1,
        digest: "f".repeat(64),
        createdAt: new Date().toISOString(),
        image: {
          artifactRef: "image_own",
          recipeRef: "recipe_own",
          recipeGeneration: 3,
          reference: `registry.example.test/own@sha256:${"a".repeat(64)}`,
          digest: "a".repeat(64),
        },
        tools,
        values: [],
        secretDescriptors: [],
        policy: {
          resources: effectiveRuntimeResources(state.input.policy.resources),
          volumes: [],
          network: {
            denyByDefault: true,
            egress: [
              { destination: "DNS", protocol: "TCP", port: 53 },
              { destination: "DNS", protocol: "UDP", port: 53 },
              { destination: "PROVIDER_PROXY", protocol: "TCP", port: 8084 },
              { destination: "RUNTIME_CALLBACK", protocol: "TCP", port: 8444 },
            ],
            webAccess: state.input.policy.webAccess,
          },
          kubernetesAccess: { kind: "NONE", namespace: "kodex-runtime" },
          resourcesDigest: "1".repeat(64),
          volumesDigest: "2".repeat(64),
          networkDigest: "3".repeat(64),
          rbacDigest: "4".repeat(64),
        },
      },
    };
    Object.assign(runtime.environments, { environment_published: saved });
    draftApi.publishEnvironmentDraft.mockResolvedValueOnce({
      draft: {
        ...draft,
        state: "PUBLISHED",
        publishedEnvironmentRef: saved.ref,
      },
    });
    router.replace.mockImplementationOnce(() => {
      route.params.environmentRef = saved.ref;
      return Promise.resolve();
    });
    runtime.loadPromotedRoleImageArtifact.mockResolvedValueOnce({
      artifact: promotedArtifact("image_own"),
      recipeName: "Свой образ",
    });
    await state.publish([]);
    expect(draftApi.publishEnvironmentDraft).toHaveBeenCalledOnce();
    expect(state.problem.value).toBeUndefined();
    expect(runtime.loadPromotedRoleImageArtifact).toHaveBeenCalledOnce();
    expect(
      runtime.loadPromotedRoleImageArtifact.mock.calls[0]?.slice(0, 3),
    ).toEqual(["project_1", "recipe_own", "image_own"]);
    expect(state.imageInventoryReady.value).toBe(true);
    expect(state.selectedImage.value.title).toBe("Свой образ");
    expect(state.input.tools).toEqual(tools);
  });
  it.each([
    ["unavailable", "runtime.imageInventoryStatusShort"],
    ["invalid", "runtime.imageInventoryInvalidShort"],
  ] as const)(
    "после загрузки черновика показывает состояние состава %s",
    async (inventory, label) => {
      const state = await editor(true);
      state.input.imageArtifactRef = "image_baseline";
      runtime.searchPromotedRoleImagePage.mockResolvedValueOnce({
        items: [ownImageOption],
      });
      const artifact = promotedArtifact("image_own");
      artifact.verifiedToolInventory =
        inventory === "unavailable"
          ? unavailableInventoryFixture()
          : { ...artifact.verifiedToolInventory, sha256: "" };
      runtime.loadPromotedRoleImageArtifact.mockResolvedValueOnce({
        artifact,
        recipeName: "Свой образ",
      });
      state.applyServerDraft({
        environmentRef: "environment_1",
        specification: { ...state.input, imageArtifactRef: "image_own" },
      } as RuntimeEnvironmentDraft);
      await vi.waitFor(() =>
        expect(state.imageArtifact.value).toEqual(artifact),
      );
      expect(state.imageInventoryReady.value).toBe(false);
      expect(state.imageProblem.value).toBeUndefined();
      expect(state.imageBadgeLabel.value).toBe(i18n.global.t(label));
    },
  );
  it("пустое состояние образа не объявляет загрузкой", async () => {
    const state = await editor(true);
    state.input.imageArtifactRef = "image_own";
    expect(state.imageLoading.value).toBe(false);
    expect(state.imageBadgeLabel.value).toBe(
      i18n.global.t("runtime.imageInventoryStatusShort"),
    );
  });
  it("после замены baseline читает exact promoted artifact и сохраняет tools", async () => {
    const state = await editor(true);
    state.input.imageArtifactRef = "image_baseline";
    state.imageArtifact.value = promotedArtifact("image_baseline");
    const selectedTools = [
      { name: "Git", command: "git", description: "", usageHint: "" },
    ];
    runtime.searchPromotedRoleImagePage.mockResolvedValueOnce({
      items: [ownImageOption],
    });
    runtime.loadPromotedRoleImageArtifact.mockResolvedValueOnce({
      artifact: promotedArtifact("image_own"),
      recipeName: "Свой образ",
    });
    state.applyServerDraft({
      environmentRef: "environment_1",
      specification: {
        ...state.input,
        imageArtifactRef: "image_own",
        tools: selectedTools,
      },
    } as RuntimeEnvironmentDraft);
    expect(state.imageLoading.value).toBe(true);
    expect(state.imageArtifact.value).toBeUndefined();
    await vi.waitFor(() => expect(state.imageInventoryReady.value).toBe(true));
    expect(runtime.searchPromotedRoleImagePage.mock.calls[0]?.[0]).toBe(
      "project_1",
    );
    expect(
      runtime.loadPromotedRoleImageArtifact.mock.calls[0]?.slice(0, 3),
    ).toEqual(["project_1", "recipe_own", "image_own"]);
    expect(state.input.tools).toEqual(selectedTools);
    expect(state.selectedImage.value?.title).toBe("Свой образ");
  });
  it("смена проекта во время exact locator lookup отменяет read и не загружает чужой recipe", async () => {
    const state = mountedEditor();
    const page = pending<{ items: (typeof ownImageOption)[] }>();
    runtime.searchPromotedRoleImagePage.mockReturnValueOnce(page.promise);
    state.applyRestoredInput({ ...state.input, imageArtifactRef: "image_own" });
    const signal = runtime.searchPromotedRoleImagePage.mock
      .calls[0]?.[3] as AbortSignal;
    route.params.projectRef = "project_2";
    expect(signal.aborted).toBe(true);
    page.resolve({ items: [ownImageOption] });
    await vi.waitFor(() => expect(state.imageLoading.value).toBe(false));
    expect(runtime.loadPromotedRoleImageArtifact).not.toHaveBeenCalled();
    expect(state.imageArtifact.value).toBeUndefined();
    expect(state.imageProblem.value).toBeUndefined();
  });
  it("новое чтение отклоняет несовпадающую generation и не ослабляет verified gate", async () => {
    const state = await editor();
    runtime.searchPromotedRoleImagePage.mockResolvedValueOnce({
      items: [ownImageOption],
    });
    runtime.loadPromotedRoleImageArtifact.mockResolvedValueOnce({
      artifact: { ...promotedArtifact("image_own"), recipeGeneration: 2 },
      recipeName: "Старое поколение",
    });
    state.applyRestoredInput({ ...state.input, imageArtifactRef: "image_own" });
    await vi.waitFor(() =>
      expect(state.imageProblem.value).toMatchObject({
        code: "IMAGE_ARTIFACT_NOT_CURRENT",
      }),
    );
    expect(state.imageArtifact.value).toBeUndefined();
    expect(state.imageInventoryReady.value).toBe(false);
  });
});

describe("i18n-поля окружения не изменяют серверную спецификацию", () => {
  it.each(["ru", "en"] as const)(
    "отображает локализованные поля, locale=%s",
    async (locale) => {
      i18n.global.locale.value = locale;
      const state = await editor(true);
      state.input.name = "i18n:DEFAULT_RUNTIME_ENVIRONMENT";
      state.input.description = "i18n:DEFAULT_RUNTIME_ENVIRONMENT_DESCRIPTION";
      expect(state.nameFieldValue.value).toBe(
        i18n.global.t("serverMessages.DEFAULT_RUNTIME_ENVIRONMENT"),
      );
      expect(state.descriptionFieldValue.value).toBe(
        i18n.global.t("serverMessages.DEFAULT_RUNTIME_ENVIRONMENT_DESCRIPTION"),
      );
      const displayedName = state.nameFieldValue.value;
      const displayedDescription = state.descriptionFieldValue.value;
      state.nameFieldValue.value = displayedName;
      state.descriptionFieldValue.value = displayedDescription;
      expect(state.specification.value).toMatchObject({
        name: "i18n:DEFAULT_RUNTIME_ENVIRONMENT",
        description: "i18n:DEFAULT_RUNTIME_ENVIRONMENT_DESCRIPTION",
      });
      state.descriptionFieldValue.value = "Моё описание";
      expect(state.specification.value).toMatchObject({
        name: "i18n:DEFAULT_RUNTIME_ENVIRONMENT",
        description: "Моё описание",
      });
      i18n.global.locale.value = "ru";
    },
  );
});

describe("ответы образа принадлежат текущему окружению", () => {
  it("разрешает публикацию без команд только для точного допущенного образа с каноническим UNAVAILABLE", async () => {
    const state = await editor();
    const artifact = {
      ...promotedArtifact("image_1"),
      declaredTools: [{ name: "git", version: "2.53" }],
      verifiedToolInventory: unavailableInventoryFixture(),
    };
    state.input.imageArtifactRef = "image_1";
    expect(state.imagePublicationReady.value).toBe(false);
    state.imageArtifact.value = artifact;
    expect(state.imageInventoryReady.value).toBe(false);
    expect(state.imagePublicationReady.value).toBe(true);

    state.input.tools = [
      { name: "Git", command: "git", description: "Git", usageHint: "" },
    ];
    expect(state.imagePublicationReady.value).toBe(false);
    state.imageArtifact.value = {
      ...artifact,
      verifiedToolInventory: verifiedInventoryFixture(),
    };
    expect(state.imageInventoryReady.value).toBe(true);
    expect(state.imagePublicationReady.value).toBe(true);

    state.input.tools = [];
    for (const invalidArtifact of [
      { ...artifact, promotionState: "PENDING" as const },
      { ...artifact, admissionVerdict: "REJECTED" as const },
      { ...artifact, projectRef: "project_other" },
      { ...artifact, organizationRef: "org_other" },
      { ...artifact, promotedReference: undefined },
      {
        ...artifact,
        verifiedToolInventory: {
          ...artifact.verifiedToolInventory,
          sha256: "b".repeat(64),
        },
      },
    ]) {
      state.imageArtifact.value = invalidArtifact;
      expect(state.imagePublicationReady.value).toBe(false);
    }
    state.imageArtifact.value = artifact;
    state.imageLoading.value = true;
    expect(state.imagePublicationReady.value).toBe(false);
    state.imageLoading.value = false;
    expect(state.imagePublicationReady.value).toBe(true);
    state.input.imageArtifactRef = "image_2";
    expect(state.imageInventoryReady.value).toBe(false);
    expect(state.imagePublicationReady.value).toBe(false);
  });
  it("обращается к серверной подготовке и публикации VALID черновика без команд при UNAVAILABLE", async () => {
    vi.stubGlobal("window", { sessionStorage: browserStorage() });
    Reflect.deleteProperty(route.params, "environmentRef");
    const state = await editor(true);
    const artifact = {
      ...promotedArtifact("image_own"),
      verifiedToolInventory: unavailableInventoryFixture(),
    };
    runtime.loadPromotedRoleImageArtifact.mockResolvedValueOnce({
      artifact,
      recipeName: "Штатный образ",
    });
    state.input.imageArtifactRef = artifact.ref;
    await state.loadImageArtifact(artifact.recipeRef, artifact.ref);
    const draft: RuntimeEnvironmentDraft = {
      ...savedDraft(),
      environmentRef: undefined,
      state: "VALID",
      validationDigest: "c".repeat(64),
      specification: {
        ...savedDraft().specification,
        imageArtifactRef: artifact.ref,
        policy: {
          ...defaultRuntimeEnvironmentPolicy(),
          managedWorkspace: true,
        },
      },
    };
    state.applyServerDraft(draft);
    expect(state.imageInventoryReady.value).toBe(false);
    expect(state.imagePublicationReady.value).toBe(true);
    expect(state.draftDirty.value).toBe(false);
    const plan: RevisionImpactPlan = {
      kind: "RUNTIME_ENVIRONMENT",
      ref: "plan_synthetic",
      version: 1,
      sourceVersion: 0,
      draftRef: draft.ref,
      draftVersion: draft.version,
      targetDigest: "d".repeat(64),
      digest: "e".repeat(64),
      total: 0,
      state: "PREPARED",
      createdAt: new Date().toISOString(),
      expiresAt: new Date(Date.now() + 60_000).toISOString(),
    };
    draftApi.prepareEnvironmentPublication.mockResolvedValueOnce(plan);
    await state.preparePublication();
    expect(draftApi.prepareEnvironmentPublication).toHaveBeenCalledOnce();
    expect(state.publicationPlan.value).toEqual(plan);

    const refusal = new AppProblem({
      status: 409,
      code: "IMAGE_ARTIFACT_NOT_CURRENT",
      kind: "conflict",
      retryable: false,
    });
    draftApi.publishEnvironmentDraft.mockRejectedValueOnce(refusal);
    await state.publish([]);
    expect(draftApi.publishEnvironmentDraft).toHaveBeenCalledOnce();
    expect(state.problem.value).toBe(refusal);
  });
  it("пустой черновик не показывает ложную загрузку восстановленного образа", async () => {
    const state = await editor();
    state.selectedImage.value = { ref: "old_image", title: "Старый образ" };
    state.applyRestoredInput({
      ...state.input,
      imageArtifactRef: "",
    } as RuntimeEnvironmentInput);
    expect(state.selectedImage.value).toBeUndefined();
    expect(state.imageArtifact.value).toBeUndefined();
  });
  it.each(["success", "failure"])(
    "старый %s не заменяет новый образ",
    async (outcome) => {
      const state = await editor();
      const first = pending<{
        artifact: RoleImageArtifact;
        recipeName: string;
      }>();
      const second = pending<{
        artifact: RoleImageArtifact;
        recipeName: string;
      }>();
      runtime.loadPromotedRoleImageArtifact
        .mockReturnValueOnce(first.promise)
        .mockReturnValueOnce(second.promise);
      state.input.imageArtifactRef = "image_1";
      const firstRead = state.loadImageArtifact("recipe_1", "image_1");
      const firstSignal = runtime.loadPromotedRoleImageArtifact.mock
        .calls[0]?.[3] as AbortSignal;
      state.input.imageArtifactRef = "image_2";
      const secondRead = state.loadImageArtifact("recipe_2", "image_2");
      expect(firstSignal.aborted).toBe(true);
      if (outcome === "success")
        first.resolve({
          artifact: { ref: "image_1" } as RoleImageArtifact,
          recipeName: "Старый образ",
        });
      else first.reject(new Error("stale image failure"));
      await firstRead;
      expect(state.imageLoading.value).toBe(true);
      expect(state.imageArtifact.value).toBeUndefined();
      expect(state.imageProblem.value).toBeUndefined();
      second.resolve({
        artifact: { ref: "image_2" } as RoleImageArtifact,
        recipeName: "Новый образ",
      });
      await secondRead;
      expect(state.imageArtifact.value?.ref).toBe("image_2");
      expect(state.imageLoading.value).toBe(false);
    },
  );

  it("не принимает image readback другого проекта", async () => {
    const state = await editor();
    const request = pending<{
      artifact: RoleImageArtifact;
      recipeName: string;
    }>();
    runtime.loadPromotedRoleImageArtifact.mockReturnValueOnce(request.promise);
    state.input.imageArtifactRef = "image_1";
    const loading = state.loadImageArtifact("recipe_1", "image_1");
    route.params.projectRef = "project_2";
    request.resolve({
      artifact: { ref: "image_1" } as RoleImageArtifact,
      recipeName: "Другой проект",
    });
    await loading;
    expect(state.imageArtifact.value).toBeUndefined();
  });

  it("показывает ошибку актуальности образа после завершения чтения", async () => {
    const state = await editor();
    runtime.loadPromotedRoleImageArtifact.mockRejectedValueOnce({
      code: "IMAGE_ARTIFACT_NOT_CURRENT",
      status: 409,
      retryable: false,
    });
    state.input.imageArtifactRef = "image_old";
    await state.loadImageArtifact("recipe_1", "image_old");
    expect(state.imageLoading.value).toBe(false);
    expect(state.imageProblem.value).toMatchObject({
      code: "IMAGE_ARTIFACT_NOT_CURRENT",
    });
  });

  it("закрытие редактора отменяет запрос и отбрасывает позднюю ошибку", async () => {
    vi.stubGlobal("window", { removeEventListener: vi.fn() });
    try {
      const state = await editor();
      const request = pending<RoleImageArtifact>();
      runtime.loadPromotedRoleImageArtifact.mockReturnValueOnce(
        request.promise,
      );
      state.input.imageArtifactRef = "image_1";
      const loading = state.loadImageArtifact("recipe_1", "image_1");
      const signal = runtime.loadPromotedRoleImageArtifact.mock
        .calls[0]?.[3] as AbortSignal;
      for (const callback of cleanup) callback();
      expect(signal.aborted).toBe(true);
      request.reject(new Error("closed image failure"));
      await loading;
      expect(state.imageProblem.value).toBeUndefined();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("старый route load не синхронизирует форму нового окружения", async () => {
    const state = await editor();
    const request = pending<undefined>();
    runtime.loadEnvironment.mockReturnValueOnce(request.promise);
    runtime.loadEnvironmentVersions.mockResolvedValueOnce(undefined);
    const loading = state.load();
    Object.assign(runtime.environments, {
      environment_2: { name: "Сохранённое имя другого окружения" },
    });
    route.params.environmentRef = "environment_2";
    state.input.name = "Новый ввод";
    request.resolve(undefined);
    await loading;
    expect(state.input.name).toBe("Новый ввод");
    expect(runtime.loadPromotedRoleImageArtifact).not.toHaveBeenCalled();
  });
});
