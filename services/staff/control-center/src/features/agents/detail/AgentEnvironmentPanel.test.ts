import { createSSRApp, type Ref } from "vue";
import { renderToString } from "@vue/server-renderer";
import { i18n } from "@/app/i18n";
import RuntimeSchedulingSummary from "@/features/runtime/RuntimeSchedulingSummary.vue";
import PolicyFields from "@/features/runtime/RuntimeEnvironmentPolicyFields.vue";
import AgentEnvironmentSettings from "./AgentEnvironmentSettings.vue";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createI18n } from "vue-i18n";

import { defaultRuntimeEnvironmentPolicy } from "@/features/runtime/environment-form";
import type {
  RuntimeEnvironmentSet,
  RuntimeWebAccess,
} from "@/shared/api/generated/openapi/types.gen";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";
import { runtimePolicyFixture } from "@/test-utils/runtime-policy-fixture";
import { captureSetupState } from "@/test-utils/setup-harness";
import Panel from "./AgentEnvironmentPanel.vue";

const api = vi.hoisted(() => ({
  bindRuntimeEnvironment: vi.fn(),
  loadAgentRuntime: vi.fn(),
  loadRuntimeEnvironment: vi.fn(),
  searchRuntimeEnvironments: vi.fn(),
}));
vi.mock("./runtime-api", () => api);

function environment(
  ref: string,
  nextActions: RuntimeEnvironmentSet["nextActions"],
  revision = 2,
): RuntimeEnvironmentSet {
  const timestamp = "2026-10-03T00:00:00Z";
  return {
    scopeKind: "PROJECT",
    organizationRef: "org_sales",
    projectRef: "prj_sales",
    ref,
    version: revision,
    name: ref,
    description: "",
    state: "ACTIVE",
    ready: true,
    readinessBlockers: [],
    nextActions,
    updatedAt: timestamp,
    currentVersion: {
      ref: `${ref}_${String(revision)}`,
      version: revision,
      revision,
      image: {
        artifactRef: "artifact_sales",
        recipeRef: "recipe_sales",
        recipeGeneration: 1,
        reference: `example.invalid/worker:${String(revision)}`,
        digest: "a".repeat(64),
      },
      tools: [],
      values: [],
      secretDescriptors: [],
      policy: runtimePolicyFixture(
        defaultRuntimeEnvironmentPolicy().resources,
        {
          resourcesDigest: "c".repeat(64),
          volumesDigest: "d".repeat(64),
          networkDigest: "e".repeat(64),
          rbacDigest: "f".repeat(64),
        },
      ),
      digest: "b".repeat(64),
      createdAt: timestamp,
    },
  };
}

type Option = AsyncEntityOption & { environment: RuntimeEnvironmentSet };
interface Link {
  to: {
    name: string;
    params: { projectRef: string; environmentRef: string };
  };
  label: string;
}
interface State {
  view: Ref<{ environment: RuntimeEnvironmentSet }>;
  currentEnvironmentLink: Ref<Link | undefined>;
  timeoutEditor: Readonly<Ref<(Link["to"] & { hash: string }) | undefined>>;
  candidateEnvironmentLink: Readonly<Ref<Link | undefined>>;
  selectedOption: Readonly<Ref<Option | undefined>>;
  dirty: Readonly<Ref<boolean>>;
  versionChanged: Ref<boolean>;
  exactBinding: Readonly<Ref<boolean>>;
  expandedCommands(environment: RuntimeEnvironmentSet): boolean;
  webReadStatus: Readonly<Ref<{ badge: string; reason: string } | undefined>>;
  loadEnvironmentPage(search: string): Promise<{ items: Option[] }>;
  select(value: string): void;
  selectOption(value: Option): void;
  bind(): Promise<void>;
}

function link(environmentRef: string, label: string): Link {
  return {
    to: {
      name: "runtime-environment",
      params: { projectRef: "prj_sales", environmentRef },
    },
    label,
  };
}

async function panel(canEdit: boolean): Promise<State> {
  const state = (await captureSetupState(
    Panel,
    (app) =>
      app.use(createI18n({ legacy: false, locale: "ru", missingWarn: false })),
    { agentRef: "agt_sales", projectRef: "prj_sales", canEdit },
  )) as unknown as State;
  await vi.waitFor(() => expect(state.view.value).toBeDefined());
  return state;
}

beforeEach(() => {
  vi.resetAllMocks();
  api.loadAgentRuntime.mockResolvedValue(
    agentRuntime(environment("env_pinned", [], 1), 3),
  );
});

function agentRuntime(value: RuntimeEnvironmentSet, agentVersion: number) {
  return {
    environment: value,
    environmentBinding: {
      agentRef: "agt_sales",
      environmentRef: value.ref,
      versionRef: value.currentVersion.ref,
    },
    agentVersion,
  };
}

describe("Условия управляемого веб-чтения", () => {
  it.each([
    ["ALLOWLIST_READ_ONLY", ["GET", "HEAD"], true, true, "READY", "limits"],
    [
      "ALLOWLIST_READ_ONLY",
      ["HEAD"],
      true,
      true,
      "DISABLED",
      "getRuleRequired",
    ],
    ["ALLOWLIST_FULL", ["GET"], true, true, "READY", "limits"],
    ["FULL_PUBLIC", [], true, true, "READY", "limits"],
    ["PUBLIC_READ_ONLY", [], true, true, "READY", "limits"],
    ["NONE", [], true, true, "DISABLED", "getRuleRequired"],
    [
      "ALLOWLIST_READ_ONLY",
      ["GET"],
      false,
      true,
      "UNAVAILABLE",
      "environmentUnavailable",
    ],
    [
      "ALLOWLIST_READ_ONLY",
      ["GET"],
      true,
      false,
      "UNAVAILABLE",
      "bindingUnavailable",
    ],
  ] satisfies Array<
    [
      RuntimeWebAccess["mode"],
      RuntimeWebAccess["rules"][number]["httpMethods"],
      boolean,
      boolean,
      string,
      string,
    ]
  >)(
    "%s с методами %j, готовность %s и точной привязкой %s",
    async (mode, httpMethods, ready, exactBinding, badge, reason) => {
      const current = environment("env_pinned", [], 1);
      current.ready = ready;
      current.currentVersion.policy.network.webAccess = {
        mode,
        rules: httpMethods.length
          ? [
              {
                domainPattern: "docs.example",
                protocol: "HTTPS",
                port: 443,
                httpMethods,
              },
            ]
          : [],
      };
      const view = agentRuntime(current, 3);
      if (!exactBinding) view.environmentBinding.versionRef = "env_other_1";
      api.loadAgentRuntime.mockResolvedValue(view);
      api.loadRuntimeEnvironment.mockResolvedValue(
        environment("env_pinned", ["OPEN"], 2),
      );
      const state = await panel(false);

      expect(state.webReadStatus.value).toEqual({ badge, reason });
    },
  );
});

describe("Переход из окружения агента в редактор", () => {
  it("читает права закреплённого окружения отдельно от его ревизии", async () => {
    api.loadRuntimeEnvironment.mockResolvedValue(
      environment("env_pinned", ["OPEN", "UPDATE"]),
    );
    const state = await panel(false);

    await vi.waitFor(() =>
      expect(state.currentEnvironmentLink.value).toEqual(
        link("env_pinned", "runtime.editEnvironment"),
      ),
    );
    expect(state.timeoutEditor.value).toEqual({
      ...link("env_pinned", "runtime.editEnvironment").to,
      hash: "#timeouts",
    });
    expect(api.loadRuntimeEnvironment).toHaveBeenCalledWith(
      "env_pinned",
      expect.any(AbortSignal),
    );
    expect(state.view.value.environment.currentVersion.ref).toBe(
      "env_pinned_1",
    );
    expect(state.candidateEnvironmentLink.value).toBeUndefined();
    expect(state.dirty.value).toBe(false);
    expect(api.bindRuntimeEnvironment).not.toHaveBeenCalled();
  });

  it("предлагает готовую ревизию без повторного выбора и обновляет pin только по явной команде", async () => {
    const head = environment("env_pinned", ["OPEN"]);
    api.loadRuntimeEnvironment.mockResolvedValue(head);
    api.bindRuntimeEnvironment.mockResolvedValue(agentRuntime(head, 4));
    const state = await panel(true);

    expect(state.selectedOption.value?.environment.currentVersion.ref).toBe(
      "env_pinned_2",
    );
    expect(state.view.value.environment.currentVersion.ref).toBe(
      "env_pinned_1",
    );
    expect(state.dirty.value).toBe(true);
    expect(api.bindRuntimeEnvironment).not.toHaveBeenCalled();

    await state.bind();

    expect(api.bindRuntimeEnvironment).toHaveBeenCalledExactlyOnceWith(
      "agt_sales",
      "env_pinned",
      3,
    );
    expect(state.view.value.environment.currentVersion.ref).toBe(
      "env_pinned_2",
    );
    expect(state.dirty.value).toBe(false);
  });

  it("сохраняет выбор другого окружения, пока приходит ответ об актуальной ревизии", async () => {
    let receiveHead: (head: RuntimeEnvironmentSet) => void = () => undefined;
    api.loadRuntimeEnvironment.mockReturnValue(
      new Promise<RuntimeEnvironmentSet>((resolve) => {
        receiveHead = resolve;
      }),
    );
    api.searchRuntimeEnvironments.mockResolvedValue({
      items: [environment("env_candidate", ["OPEN"])],
    });
    const state = await panel(true);
    expect(state.dirty.value).toBe(false);
    const {
      items: [option],
    } = await state.loadEnvironmentPage("candidate");
    if (!option) throw new Error("Catalog fixture is missing");
    state.select(option.ref);
    state.selectOption(option);
    receiveHead(environment("env_pinned", ["OPEN"]));

    await vi.waitFor(() =>
      expect(state.currentEnvironmentLink.value).toBeDefined(),
    );
    expect(state.selectedOption.value?.ref).toBe("env_candidate");
    expect(state.dirty.value).toBe(true);
    expect(api.bindRuntimeEnvironment).not.toHaveBeenCalled();
  });

  it("показывает переход к выбранному окружению с его правами без перепривязки", async () => {
    api.loadRuntimeEnvironment.mockResolvedValue(
      environment("env_pinned", ["OPEN"]),
    );
    const candidate = environment("env_candidate", ["OPEN", "UPDATE"]);
    const hidden = environment("env_hidden", ["UPDATE"]);
    api.searchRuntimeEnvironments.mockResolvedValue({
      items: [candidate, hidden],
    });
    const state = await panel(false);
    const { items } = await state.loadEnvironmentPage("env");
    const [option, hiddenOption] = items;
    if (!option || !hiddenOption)
      throw new Error("Catalog fixtures are missing");

    expect(state.currentEnvironmentLink.value).toEqual(
      link("env_pinned", "runtime.viewEnvironment"),
    );
    expect(state.timeoutEditor.value).toBeUndefined();
    state.select(option.ref);
    state.selectOption(option);
    expect(state.candidateEnvironmentLink.value).toEqual(
      link("env_candidate", "runtime.editEnvironment"),
    );
    expect(state.dirty.value).toBe(false);
    await state.bind();
    state.select(hiddenOption.ref);
    state.selectOption(hiddenOption);
    expect(state.candidateEnvironmentLink.value).toBeUndefined();
    expect(api.bindRuntimeEnvironment).not.toHaveBeenCalled();
  });

  it("оставляет закреплённое окружение при отказе чтения и даёт открыть неготовый кандидат", async () => {
    api.loadRuntimeEnvironment.mockRejectedValue(new Error("Forbidden"));
    api.searchRuntimeEnvironments.mockResolvedValue({
      items: [{ ...environment("env_pending", ["OPEN"]), ready: false }],
    });
    const state = await panel(true);
    const { items } = await state.loadEnvironmentPage("pending");
    const [option] = items;
    if (!option) throw new Error("Catalog fixture is missing");

    expect(state.view.value.environment.ref).toBe("env_pinned");
    expect(state.currentEnvironmentLink.value).toBeUndefined();
    expect(state.timeoutEditor.value).toBeUndefined();
    expect(option.disabled).toBeFalsy();
    state.select(option.ref);
    state.selectOption(option);
    expect(state.candidateEnvironmentLink.value).toEqual(
      link("env_pending", "runtime.viewEnvironment"),
    );
    expect(state.dirty.value).toBe(false);
    await state.bind();
    expect(api.bindRuntimeEnvironment).not.toHaveBeenCalled();
  });
});

describe("Режим команд и сроки закреплённой и выбранной версий", () => {
  it("показывает требования версии и предупреждает, если запуск может занять весь ход", async () => {
    const resources = environment("env_1", ["OPEN"]).currentVersion.policy
      .resources;
    Object.assign(resources, {
      cpuRequestMilli: 125,
      cpuLimitMilli: 600,
      memoryRequestMib: 256,
      ephemeralStorageRequestMib: 512,
      podStartupSeconds: 90,
      turnSeconds: 60,
    });
    const render = async () => {
      const app = createSSRApp(RuntimeSchedulingSummary, { resources });
      app.use(i18n);
      return renderToString(app);
    };
    const html = await render();
    for (const text of [
      "Срок хода может истечь",
      "до 30 с после выдачи допуска",
      "Значение 90 с в окружении не продлевает допуск",
      "125 mCPU",
      "600 mCPU",
      "256 МиБ",
      "Временный диск",
      "512 МиБ",
      "на одном подходящем узле",
    ])
      expect(html).toContain(text);
    resources.turnSeconds = 120;
    resources.cpuRequestMilli = 35;
    const updated = await render();
    expect(updated).not.toContain("Срок хода может истечь");
    expect(updated).not.toContain("35 mCPU");
    resources.podStartupSeconds = 14;
    const reduced = await render();
    expect(reduced).toContain("до 14 с после выдачи допуска");
    expect(reduced).not.toContain("не продлевает допуск");
    resources.podStartupSeconds = 9;
    expect(await render()).not.toContain("с после выдачи допуска");
    delete resources.podStartupSeconds;
    expect(await render()).not.toContain("с после выдачи допуска");
    delete resources.turnSeconds;
    expect(await render()).not.toContain("Срок хода может истечь");
  });

  it("объясняет недоступность команд только при пустом списке в корпоративном режиме", async () => {
    const item = environment("env_pinned", [], 1);
    const { policy, tools } = item.currentVersion;
    const render = async () => {
      const app = createSSRApp(AgentEnvironmentSettings, { environment: item });
      app.use(i18n);
      return renderToString(app);
    };
    const disabled = "Запуск программ отключён";
    policy.managedWorkspace = false;
    expect(await render()).not.toContain(disabled);
    policy.managedWorkspace = true;
    delete policy.resources.workspaceCommands;
    const empty = await render();
    expect(empty).toContain(disabled);
    expect(empty).not.toContain("XLSX");
    expect(empty).toContain("Ресурсы и доступ");
    expect(empty).toContain("Добавьте разрешённые программы");
    expect(empty).toContain("Образ и инструменты");
    expect(empty).not.toContain("Пакеты Python и Node.js");
    policy.resources.workspaceCommands = { mode: "CORPORATE" };
    expect(await render()).toContain(disabled);
    tools.push({
      name: "Подсчёт",
      command: "wc",
      description: "",
      usageHint: "",
    });
    expect(await render()).not.toContain(disabled);
    tools.pop();
    for (const mode of ["YOLO", "DENYLIST"] as const) {
      policy.resources.workspaceCommands = { mode };
      expect(await render()).not.toContain(disabled);
    }
  });

  it("показывает блокировку YOLO и установщика при частичном доступе к файлам", async () => {
    const item = environment("env_pinned", [], 1);
    const policy = item.currentVersion.policy;
    policy.managedWorkspace = true;
    policy.resources.workspaceCommands = { mode: "YOLO" };
    policy.resources.workspacePermissions = {
      read: true,
      create: true,
      update: true,
      remove: false,
      publishFiles: true,
      publishFolders: false,
    };
    policy.resources.workspacePackages = { mode: "PUBLIC" };
    const app = createSSRApp(AgentEnvironmentSettings, { environment: item });
    app.use(i18n);
    const html = await renderToString(app);
    expect(html).toContain("Запуск команд отключён");
    expect(html).toContain("Публиковать папки");
    expect(html).not.toContain("Установка пакетов из публичных реестров");
  });
  it("различает сетевые правила и реестры закреплённой и предлагаемой версии до привязки", async () => {
    const pinned = environment("env_pinned", [], 1);
    const candidate = environment("env_pinned", ["OPEN"], 2);
    const render = async (item: RuntimeEnvironmentSet) => {
      const app = createSSRApp(AgentEnvironmentSettings, { environment: item });
      app.use(i18n);
      return renderToString(app);
    };
    pinned.currentVersion.policy.network.webAccess = {
      mode: "PUBLIC_READ_ONLY",
      rules: [],
      excludedDomains: ["private.example.org"],
    };
    const policy = candidate.currentVersion.policy;
    policy.managedWorkspace = true;
    policy.network.webAccess = {
      mode: "ALLOWLIST_FULL",
      rules: [
        {
          domainPattern: "mirror.example.org",
          protocol: "HTTPS",
          port: 443,
          httpMethods: ["GET", "POST"],
        },
      ],
    };
    policy.resources.workspaceCommands = { mode: "YOLO" };
    policy.resources.workspacePackages = {
      mode: "MIRRORS",
      pythonIndexUrl: "https://mirror.example.org/simple/",
      nodeRegistryUrl: "https://mirror.example.org/npm/",
    };
    const current = await render(pinned);
    const next = await render(candidate);
    expect(current).toContain("private.example.org");
    expect(current).not.toContain("mirror.example.org");
    expect(next).not.toContain("private.example.org");
    expect(next).toContain("mirror.example.org");
    expect(next).toContain("HTTPS 443");
    expect(next).toContain("GET, POST");
    expect(next).toContain("https://mirror.example.org/simple/");
    expect(next).toContain("https://mirror.example.org/npm/");
  });

  it("различает режимы, квоты и источники значений до привязки", async () => {
    const earlier = environment("env_pinned", [], 1);
    earlier.currentVersion.policy.managedWorkspace = true;
    const candidate = environment("env_pinned", ["OPEN"]);
    candidate.currentVersion.policy.managedWorkspace = true;
    Object.assign(candidate.currentVersion.policy.resources, {
      workspaceCommands: { mode: "DENYLIST", deniedCommands: ["curl", "wget"] },
      workspaceLimits: {
        maxFiles: 123,
        maxBytes: 4096,
        resultCount: 13,
        resultExtensions: "pdf,zip",
      },
      imagePreparationSeconds: 1000,
      turnSeconds: 480,
    });
    const render = async (item: RuntimeEnvironmentSet) => {
      const app = createSSRApp(AgentEnvironmentSettings, { environment: item });
      app.use(i18n);
      return renderToString(app);
    };
    const previous = await render(earlier);
    expect(previous).toContain("Корпоративный");
    expect(previous).toContain("Отдельные квоты не заданы");
    expect(previous).not.toContain("pdf,zip");
    const html = await render(candidate);
    for (const text of [
      "Все, кроме запрещённых",
      "curl, wget",
      "pdf,zip",
      "Количество файлов",
      "13",
      "480 с",
      "1000 с",
      "По настройке платформы",
      "Версия окружения",
    ])
      expect(html).toContain(text);
    candidate.currentVersion.policy.resources.workspaceCommands = {
      mode: "YOLO",
    };
    expect(await render(candidate)).toContain("Свободный (YOLO)");
    candidate.currentVersion.policy.managedWorkspace = false;
    expect(await render(candidate)).not.toContain("Свободный (YOLO)");
  });

  it("показывает ошибку рядом с неверным сроком и отдельно отмечает оставленное значение платформы", async () => {
    const policy = defaultRuntimeEnvironmentPolicy();
    policy.resources.turnSeconds = 59;
    const app = createSSRApp(PolicyFields, { policy, disabled: false });
    app.use(i18n);
    const html = await renderToString(app);
    expect(html).toContain("Введите целое число секунд в указанном диапазоне.");
    expect(html).toContain("По настройке платформы");
    expect(html).not.toContain("Срок хода может истечь");
    policy.resources.turnSeconds = 60;
    policy.resources.podStartupSeconds = 60;
    const updated = createSSRApp(PolicyFields, { policy, disabled: false });
    updated.use(i18n);
    const warning = await renderToString(updated);
    expect(warning).toContain("Срок хода может истечь");
    expect(warning).not.toContain("Какие ресурсы нужны для запуска");
  });

  it("при параллельной публикации показывает полученную привязку и предупреждает о другой версии", async () => {
    const candidate = environment("env_pinned", ["OPEN"], 2);
    candidate.currentVersion.policy.managedWorkspace = true;
    candidate.currentVersion.policy.resources.workspaceCommands = {
      mode: "YOLO",
    };
    const bound = environment("env_pinned", ["OPEN"], 3);
    api.loadRuntimeEnvironment
      .mockResolvedValueOnce(candidate)
      .mockResolvedValue(bound);
    api.bindRuntimeEnvironment.mockResolvedValue(agentRuntime(bound, 4));
    const state = await panel(true);
    expect(state.expandedCommands(candidate)).toBe(true);
    expect(state.versionChanged.value).toBe(false);
    await state.bind();
    expect(state.versionChanged.value).toBe(true);
    expect(state.view.value.environment.currentVersion.ref).toBe(
      "env_pinned_3",
    );
    expect(state.expandedCommands(state.view.value.environment)).toBe(false);
  });

  it("не выдаёт за текущую версию чужое окружение и исключает его из выбора", async () => {
    const foreign = {
      ...environment("env_other", ["OPEN"]),
      projectRef: "prj_other",
    };
    api.loadAgentRuntime.mockResolvedValueOnce(agentRuntime(foreign, 3));
    const wrong = await panel(true);
    expect(wrong.exactBinding.value).toBe(false);
    expect(wrong.dirty.value).toBe(false);
    const state = await panel(true);
    api.searchRuntimeEnvironments.mockResolvedValue({ items: [foreign] });
    await expect(state.loadEnvironmentPage("")).rejects.toThrow();
    expect(api.bindRuntimeEnvironment).not.toHaveBeenCalled();
  });
});
