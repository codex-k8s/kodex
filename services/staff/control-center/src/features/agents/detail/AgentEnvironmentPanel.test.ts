import type { Ref } from "vue";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createI18n } from "vue-i18n";

import { defaultRuntimeEnvironmentPolicy } from "@/features/runtime/environment-form";
import type { RuntimeEnvironmentSet } from "@/shared/api/generated/openapi/types.gen";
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
  candidateEnvironmentLink: Readonly<Ref<Link | undefined>>;
  dirty: Readonly<Ref<boolean>>;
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
    (app) => app.use(createI18n({ legacy: false, locale: "ru" })),
    { agentRef: "agt_sales", projectRef: "prj_sales", canEdit },
  )) as unknown as State;
  await vi.waitFor(() => expect(state.view.value).toBeDefined());
  return state;
}

beforeEach(() => {
  vi.resetAllMocks();
  const pinned = environment("env_pinned", [], 1);
  api.loadAgentRuntime.mockResolvedValue({
    environment: pinned,
    environmentBinding: {
      environmentRef: pinned.ref,
      versionRef: pinned.currentVersion.ref,
    },
    agentVersion: 3,
  });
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
    expect(api.loadRuntimeEnvironment).toHaveBeenCalledWith(
      "env_pinned",
      expect.any(AbortSignal),
    );
    expect(state.view.value.environment.currentVersion.ref).toBe(
      "env_pinned_1",
    );
    expect(state.candidateEnvironmentLink.value).toBeUndefined();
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
