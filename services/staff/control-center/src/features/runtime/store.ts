import { defineStore } from "pinia";
import { reactive } from "vue";

import { requestSignal } from "@/shared/api/client";
import {
  bindAgentRuntimeEnvironment,
  createConfigOverlayDraft,
  createRuntimeEnvironmentSet,
  deleteRuntimeEnvironment,
  getAgentRuntimeConfiguration,
  getRoleImageRecipe,
  getRuntimeEnvironmentReadiness,
  getRuntimeEnvironmentSet,
  listAgentRuntimeConfigurationVersions,
  listRuntimeEnvironmentAgents,
  listRuntimeEnvironmentSets,
  listRuntimeEnvironmentVersions,
  listRoleImageRecipes,
  publishAgentRuntimeConfiguration,
  publishConfigOverlayDraft,
  publishRuntimeEnvironmentVersion,
  rollbackConfigOverlay,
  rollbackRuntimeEnvironment,
  setRuntimeEnvironmentEnabled,
  validateConfigOverlayDraft,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  AgentRuntimeConfiguration,
  AgentRuntimeConfigurationInput,
  AgentRuntimeConfigurationView,
  Agent,
  AgentPage,
  RuntimeEnvironmentInput,
  RuntimeEnvironmentPage,
  RuntimeEnvironmentReadiness,
  RuntimeEnvironmentSet,
  RuntimeEnvironmentVersion,
  RoleImageArtifact,
  RoleImageRecipe,
} from "@/shared/api/generated/openapi/types.gen";
import { mutate, type MutationHeaders } from "@/shared/api/mutation";
import { AppProblem, asProblem, unwrap } from "@/shared/api/problem";
import { sameSnapshotValue } from "@/shared/lib/snapshot-equality";
import type {
  AsyncEntityOption,
  AsyncEntityOptionPage,
} from "@/shared/ui/async-entity-picker";

export interface PromotedRoleImageOption extends AsyncEntityOption {
  recipeRef: string;
  artifactRef: string;
  generation: number;
  promotedReference: string;
}

type RuntimeResource =
  | `agent:${string}`
  | `agent-versions:${string}`
  | `environment:${string}`
  | `environment-agents:${string}`
  | `environment-readiness:${string}`
  | `environment-versions:${string}`;

const runtimeConfigurationReadRetryDelaysMs = [
  0, 200, 600, 1_500, 3_000,
] as const;

async function readRuntimeConfigurationWithRetry<T>(
  request: () => Promise<T>,
): Promise<T> {
  let lastProblem = asProblem(new Error("Runtime read did not start"));
  for (const delayMs of runtimeConfigurationReadRetryDelaysMs) {
    if (delayMs > 0) {
      await new Promise<void>((resolve) =>
        globalThis.setTimeout(resolve, delayMs),
      );
    }
    try {
      return await request();
    } catch (error) {
      lastProblem = asProblem(error);
      if (
        !lastProblem.retryable ||
        delayMs === runtimeConfigurationReadRetryDelaysMs.at(-1)
      ) {
        throw lastProblem;
      }
    }
  }
  throw lastProblem;
}

function versionHeaders(headers: MutationHeaders): {
  "If-Match": string;
  "Idempotency-Key": string;
  "X-CSRF-Token": string;
} {
  const version = headers["If-Match"];
  if (!version) throw new Error("Runtime resource version is unavailable");
  return {
    "If-Match": version,
    "Idempotency-Key": headers["Idempotency-Key"],
    "X-CSRF-Token": headers["X-CSRF-Token"],
  };
}

export const useRuntimeStore = defineStore("runtime-configuration", () => {
  const agentViews = reactive<Record<string, AgentRuntimeConfigurationView>>(
    {},
  );
  const agentVersions = reactive<Record<string, AgentRuntimeConfiguration[]>>(
    {},
  );
  const environments = reactive<Record<string, RuntimeEnvironmentSet>>({});
  const environmentReadiness = reactive<
    Record<string, RuntimeEnvironmentReadiness | undefined>
  >({});
  const environmentAgents = reactive<Record<string, Agent[]>>({});
  const environmentAgentCursors = reactive<Record<string, string | undefined>>(
    {},
  );
  const environmentVersions = reactive<
    Record<string, RuntimeEnvironmentVersion[]>
  >({});
  const environmentVersionCursors = reactive<
    Record<string, string | undefined>
  >({});
  const loading = reactive<Record<string, boolean>>({});
  const problems = reactive<Record<string, AppProblem | undefined>>({});
  const generations = new Map<string, number>();

  async function query<T>(
    key: RuntimeResource,
    request: () => Promise<T>,
    apply: (value: T) => void,
    reject?: (problem: AppProblem) => void,
  ): Promise<void> {
    const generation = (generations.get(key) ?? 0) + 1;
    generations.set(key, generation);
    loading[key] = true;
    problems[key] = undefined;
    try {
      const value = await request();
      if (generations.get(key) === generation) apply(value);
    } catch (error) {
      if (generations.get(key) === generation) {
        const problem = asProblem(error);
        reject?.(problem);
        problems[key] = problem;
      }
    } finally {
      if (generations.get(key) === generation) loading[key] = false;
    }
  }

  function applyAgentView(
    agentRef: string,
    view: AgentRuntimeConfigurationView,
  ): AgentRuntimeConfigurationView {
    agentViews[agentRef] = view;
    environments[view.environment.ref] = view.environment;
    return view;
  }

  async function mutateAgentView(
    agentRef: string,
    agentVersion: number,
    request: (headers: MutationHeaders) => Promise<{
      data?: AgentRuntimeConfigurationView;
      error?: unknown;
      response?: Response;
    }>,
  ): Promise<AgentRuntimeConfigurationView> {
    const result = await mutate(request, agentVersion);
    return applyAgentView(agentRef, result.data);
  }

  function applyEnvironmentSnapshot(
    projectRef: string | undefined,
    values: RuntimeEnvironmentSet[],
  ): void {
    const incoming = new Set(values.map((value) => value.ref));
    for (const [ref, value] of Object.entries(environments)) {
      if (
        (!projectRef || value.projectRef === projectRef) &&
        !incoming.has(ref)
      )
        Reflect.deleteProperty(environments, ref);
    }
    for (const value of values) {
      if (projectRef && value.projectRef !== projectRef)
        throw new Error("Runtime environment snapshot scope changed");
      const current = environments[value.ref];
      if (
        (!current || current.version <= value.version) &&
        !sameSnapshotValue(current, value)
      )
        environments[value.ref] = value;
    }
  }

  async function loadAgentRuntime(agentRef: string): Promise<void> {
    await query(
      `agent:${agentRef}`,
      () =>
        readRuntimeConfigurationWithRetry(
          async () =>
            (
              await unwrap(
                getAgentRuntimeConfiguration({
                  path: { agentRef },
                  signal: requestSignal(),
                }),
              )
            ).data,
        ),
      (value) => applyAgentView(agentRef, value),
    );
  }

  async function loadAgentVersions(agentRef: string): Promise<void> {
    await query(
      `agent-versions:${agentRef}`,
      () =>
        readRuntimeConfigurationWithRetry(
          async () =>
            (
              await unwrap(
                listAgentRuntimeConfigurationVersions({
                  path: { agentRef },
                  query: { pageSize: 100 },
                  signal: requestSignal(),
                }),
              )
            ).data.items,
        ),
      (values) => {
        agentVersions[agentRef] = values;
      },
    );
  }

  async function saveAgentRuntime(
    agentRef: string,
    input: AgentRuntimeConfigurationInput,
    agentVersion: number,
  ): Promise<AgentRuntimeConfigurationView> {
    return mutateAgentView(agentRef, agentVersion, (headers) =>
      publishAgentRuntimeConfiguration({
        path: { agentRef },
        body: input,
        headers: versionHeaders(headers),
        signal: requestSignal(),
      }),
    );
  }

  async function saveOverlayDraft(
    agentRef: string,
    content: string,
    agentVersion: number,
  ): Promise<AgentRuntimeConfigurationView> {
    return mutateAgentView(agentRef, agentVersion, (headers) =>
      createConfigOverlayDraft({
        path: { agentRef },
        body: { content },
        headers: versionHeaders(headers),
        signal: requestSignal(),
      }),
    );
  }

  async function changeOverlay(
    agentRef: string,
    action: "VALIDATE" | "PUBLISH",
    agentVersion: number,
  ): Promise<AgentRuntimeConfigurationView> {
    const request =
      action === "VALIDATE"
        ? validateConfigOverlayDraft
        : publishConfigOverlayDraft;
    return mutateAgentView(agentRef, agentVersion, (headers) =>
      request({
        path: { agentRef },
        headers: versionHeaders(headers),
        signal: requestSignal(),
      }),
    );
  }

  async function restoreOverlay(
    agentRef: string,
    publishedOverlayRef: string,
    agentVersion: number,
  ): Promise<AgentRuntimeConfigurationView> {
    return mutateAgentView(agentRef, agentVersion, (headers) =>
      rollbackConfigOverlay({
        path: { agentRef },
        body: { publishedOverlayRef },
        headers: versionHeaders(headers),
        signal: requestSignal(),
      }),
    );
  }

  async function bindEnvironment(
    agentRef: string,
    environmentRef: string,
    agentVersion: number,
  ): Promise<AgentRuntimeConfigurationView> {
    return mutateAgentView(agentRef, agentVersion, (headers) =>
      bindAgentRuntimeEnvironment({
        path: { agentRef },
        body: { environmentRef },
        headers: versionHeaders(headers),
        signal: requestSignal(),
      }),
    );
  }

  async function searchEnvironmentPage(
    projectRef: string,
    search: string,
    pageToken?: string,
    signal?: AbortSignal,
    pageSize = 20,
  ): Promise<RuntimeEnvironmentPage> {
    return (
      await unwrap(
        listRuntimeEnvironmentSets({
          path: { projectRef },
          query: {
            ...(search.trim() ? { query: search.trim() } : {}),
            ...(pageToken ? { pageToken } : {}),
            pageSize,
          },
          signal: requestSignal(signal),
        }),
      )
    ).data;
  }

  async function searchPromotedRoleImagePage(
    projectRef: string,
    search: string,
    pageToken?: string,
    signal?: AbortSignal,
    pageSize = 30,
  ): Promise<AsyncEntityOptionPage> {
    const needle = search.trim().toLocaleLowerCase();
    const visitedTokens = new Set<string>();
    let cursor = pageToken;
    do {
      const page = (
        await unwrap(
          listRoleImageRecipes({
            path: { projectRef },
            query: {
              pageSize,
              ...(cursor ? { pageToken: cursor } : {}),
            },
            signal: signal ?? requestSignal(),
          }),
        )
      ).data;
      const options: PromotedRoleImageOption[] = page.items.flatMap(
        (recipe) => {
          const artifactRef = recipe.activeImageArtifactRef;
          if (
            recipe.state !== "ACTIVE" ||
            !recipe.promotedImageReady ||
            !artifactRef ||
            (needle &&
              !recipe.name.toLocaleLowerCase().includes(needle) &&
              !recipe.ref.toLocaleLowerCase().includes(needle) &&
              !recipe.promotedImageReference
                ?.toLocaleLowerCase()
                .includes(needle))
          )
            return [];
          return [
            {
              ref: artifactRef,
              title: recipe.name,
              description: recipe.promotedImageReference,
              meta: `generation ${String(recipe.generation)}`,
              recipeRef: recipe.ref,
              artifactRef,
              generation: recipe.generation,
              promotedReference: recipe.promotedImageReference ?? "",
            },
          ];
        },
      );
      if (options.length || !page.nextPageToken)
        return { items: options, nextPageToken: page.nextPageToken };
      cursor = page.nextPageToken;
      if (visitedTokens.has(cursor))
        throw new Error("Role image catalog returned a repeated page token");
      visitedTokens.add(cursor);
    } while (cursor);
    return { items: [] };
  }

  async function loadPromotedRoleImageArtifact(
    projectRef: string,
    recipeRef: string,
    expectedArtifactRef: string,
    signal?: AbortSignal,
    observeRecipe?: (recipe: RoleImageRecipe) => void,
  ): Promise<{ artifact: RoleImageArtifact; recipeName: string }> {
    const detail = (
      await unwrap(
        getRoleImageRecipe({
          path: { projectRef, recipeRef },
          signal: requestSignal(signal),
        }),
      )
    ).data;
    if (
      detail.recipe.scopeKind === "PROJECT" &&
      detail.recipe.projectRef === projectRef &&
      detail.recipe.ref === recipeRef
    )
      observeRecipe?.(detail.recipe);
    if (
      !detail.activeArtifact ||
      detail.activeArtifact.ref !== expectedArtifactRef ||
      detail.activeArtifact.admissionVerdict !== "ACCEPTED"
    )
      throw new AppProblem({
        status: 409,
        code: "IMAGE_ARTIFACT_NOT_CURRENT",
        retryable: false,
        kind: "conflict",
      });
    return { artifact: detail.activeArtifact, recipeName: detail.recipe.name };
  }

  async function loadEnvironment(environmentRef: string): Promise<void> {
    await query(
      `environment:${environmentRef}`,
      async () =>
        (
          await unwrap(
            getRuntimeEnvironmentSet({
              path: { environmentRef },
              signal: requestSignal(),
            }),
          )
        ).data,
      (value) => {
        environments[value.ref] = value;
      },
    );
  }

  async function loadEnvironmentReadiness(
    environmentRef: string,
    signal?: AbortSignal,
  ): Promise<void> {
    await query(
      `environment-readiness:${environmentRef}`,
      async () =>
        (
          await unwrap(
            getRuntimeEnvironmentReadiness({
              path: { environmentRef },
              signal: requestSignal(signal),
            }),
          )
        ).data,
      (value) => {
        if (signal?.aborted) return;
        environmentReadiness[environmentRef] = value;
      },
      (problem) => {
        if (signal?.aborted) return;
        Reflect.deleteProperty(environmentReadiness, environmentRef);
        if (problem.status === 404 && problem.code === "NOT_FOUND")
          clearEnvironmentOperationalState(environmentRef);
      },
    );
  }

  async function loadEnvironmentAgents(
    environmentRef: string,
    reset = true,
    signal?: AbortSignal,
    pageSize = 20,
  ): Promise<void> {
    const pageToken = reset
      ? undefined
      : environmentAgentCursors[environmentRef];
    if (!reset && !pageToken) return;
    await query(
      `environment-agents:${environmentRef}`,
      async (): Promise<AgentPage> =>
        (
          await unwrap(
            listRuntimeEnvironmentAgents({
              path: { environmentRef },
              query: {
                pageSize: Math.min(100, Math.max(1, Math.floor(pageSize))),
                ...(pageToken ? { pageToken } : {}),
              },
              signal: requestSignal(signal),
            }),
          )
        ).data,
      (page) => {
        if (signal?.aborted) return;
        if (reset) environmentAgents[environmentRef] = page.items;
        else {
          const merged = new Map(
            (environmentAgents[environmentRef] ?? []).map((item) => [
              item.ref,
              item,
            ]),
          );
          for (const item of page.items) merged.set(item.ref, item);
          environmentAgents[environmentRef] = [...merged.values()];
        }
        environmentAgentCursors[environmentRef] = page.nextPageToken;
      },
      (problem) => {
        if (signal?.aborted) return;
        Reflect.deleteProperty(environmentAgents, environmentRef);
        Reflect.deleteProperty(environmentAgentCursors, environmentRef);
        if (problem.status === 404 && problem.code === "NOT_FOUND")
          clearEnvironmentOperationalState(environmentRef);
      },
    );
  }

  function clearEnvironmentOperationalState(environmentRef: string): void {
    Reflect.deleteProperty(environmentReadiness, environmentRef);
    Reflect.deleteProperty(environmentAgents, environmentRef);
    Reflect.deleteProperty(environmentAgentCursors, environmentRef);
    for (const key of [
      `environment-readiness:${environmentRef}`,
      `environment-agents:${environmentRef}`,
    ] as const) {
      generations.set(key, (generations.get(key) ?? 0) + 1);
      loading[key] = false;
    }
  }

  async function loadEnvironmentVersions(
    environmentRef: string,
    reset = true,
    pageSize = 30,
  ): Promise<void> {
    const pageToken = reset
      ? undefined
      : environmentVersionCursors[environmentRef];
    if (!reset && !pageToken) return;
    await query(
      `environment-versions:${environmentRef}`,
      async () =>
        (
          await unwrap(
            listRuntimeEnvironmentVersions({
              path: { environmentRef },
              query: {
                pageSize: Math.min(100, Math.max(1, Math.floor(pageSize))),
                ...(pageToken ? { pageToken } : {}),
              },
              signal: requestSignal(),
            }),
          )
        ).data,
      (page) => {
        if (reset) environmentVersions[environmentRef] = page.items;
        else {
          const merged = new Map(
            (environmentVersions[environmentRef] ?? []).map((item) => [
              item.ref,
              item,
            ]),
          );
          for (const item of page.items) merged.set(item.ref, item);
          environmentVersions[environmentRef] = [...merged.values()];
        }
        environmentVersionCursors[environmentRef] = page.nextPageToken;
      },
    );
  }

  async function createEnvironment(
    projectRef: string,
    input: RuntimeEnvironmentInput,
  ): Promise<RuntimeEnvironmentSet> {
    const result = await mutate((headers) =>
      createRuntimeEnvironmentSet({
        path: { projectRef },
        body: input,
        headers: {
          "Idempotency-Key": headers["Idempotency-Key"],
          "X-CSRF-Token": headers["X-CSRF-Token"],
        },
        signal: requestSignal(),
      }),
    );
    environments[result.data.ref] = result.data;
    return result.data;
  }

  async function publishEnvironment(
    current: RuntimeEnvironmentSet,
    input: RuntimeEnvironmentInput,
  ): Promise<RuntimeEnvironmentSet> {
    const result = await mutate(
      (headers) =>
        publishRuntimeEnvironmentVersion({
          path: { environmentRef: current.ref },
          body: input,
          headers: versionHeaders(headers),
          signal: requestSignal(),
        }),
      current.version,
    );
    environments[result.data.ref] = result.data;
    return result.data;
  }

  async function restoreEnvironment(
    current: RuntimeEnvironmentSet,
    publishedVersionRef: string,
  ): Promise<RuntimeEnvironmentSet> {
    const result = await mutate(
      (headers) =>
        rollbackRuntimeEnvironment({
          path: { environmentRef: current.ref },
          body: { publishedVersionRef },
          headers: versionHeaders(headers),
          signal: requestSignal(),
        }),
      current.version,
    );
    environments[result.data.ref] = result.data;
    return result.data;
  }

  async function setEnvironmentEnabled(
    current: RuntimeEnvironmentSet,
    enabled: boolean,
  ): Promise<RuntimeEnvironmentSet> {
    const result = await mutate(
      (headers) =>
        setRuntimeEnvironmentEnabled({
          path: { environmentRef: current.ref },
          body: { enabled },
          headers: versionHeaders(headers),
          signal: requestSignal(),
        }),
      current.version,
    );
    environments[result.data.ref] = result.data;
    await loadEnvironmentReadiness(result.data.ref);
    return result.data;
  }

  async function removeEnvironment(
    current: RuntimeEnvironmentSet,
  ): Promise<RuntimeEnvironmentSet> {
    const result = await mutate(
      (headers) =>
        deleteRuntimeEnvironment({
          path: { environmentRef: current.ref },
          headers: versionHeaders(headers),
          signal: requestSignal(),
        }),
      current.version,
    );
    environments[result.data.ref] = result.data;
    return result.data;
  }

  function clear(): void {
    generations.clear();
    for (const target of [
      agentViews,
      agentVersions,
      environments,
      environmentReadiness,
      environmentAgents,
      environmentAgentCursors,
      environmentVersions,
      environmentVersionCursors,
      loading,
      problems,
    ]) {
      for (const key of Object.keys(target))
        Reflect.deleteProperty(target, key);
    }
  }

  return {
    agentViews,
    agentVersions,
    environments,
    environmentReadiness,
    environmentAgents,
    environmentAgentCursors,
    environmentVersions,
    environmentVersionCursors,
    loading,
    problems,
    loadAgentRuntime,
    applyEnvironmentSnapshot,
    loadAgentVersions,
    saveAgentRuntime,
    saveOverlayDraft,
    changeOverlay,
    restoreOverlay,
    bindEnvironment,
    searchEnvironmentPage,
    searchPromotedRoleImagePage,
    loadPromotedRoleImageArtifact,
    loadEnvironment,
    loadEnvironmentReadiness,
    loadEnvironmentAgents,
    loadEnvironmentVersions,
    createEnvironment,
    publishEnvironment,
    restoreEnvironment,
    setEnvironmentEnabled,
    removeEnvironment,
    clear,
  };
});
