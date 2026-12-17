import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
  Agent,
  RoleImageBuild,
  RoleEnvironment,
  RoleImageRecipe,
  RoleImageRecipePage,
} from "@/shared/api/generated/openapi/types.gen";

const api = vi.hoisted(() => ({
  loadRoleImagePage: vi.fn(),
  loadRoleImageDetail: vi.fn(),
  loadRoleImageRevisionPage: vi.fn(),
  loadRoleImageDependencies: vi.fn(),
}));
vi.mock("./api", () => api);
import { useRoleImagesStore } from "./store";
import { usePlatformStore } from "@/features/platform/store";
import type { BootstrapState } from "@/shared/api/generated/openapi/types.gen";
import { imageAdmissionFailureFixture } from "@/test-utils/image-admission-failure-fixture";

const recipe = {
  scopeKind: "PROJECT",
  organizationRef: "org_synthetic",
  sourceAvailable: true,
  ref: "image_synthetic",
  projectRef: "project_synthetic",
  version: 3,
  roleDefinitionRef: "role_synthetic",
  name: "Среда аналитика",
  state: "ACTIVE",
  environment: { environmentKey: "standard", dockerfile: "FROM scratch" },
  generation: 3,
  promotedImageReady: false,
  nextActions: ["OPEN"],
  createdAt: "2026-09-05T00:00:00Z",
  updatedAt: "2026-09-05T00:00:00Z",
} satisfies RoleImageRecipe;
describe("role image catalog store", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
    usePlatformStore().bootstrap = {
      organizationRef: "org_synthetic",
    } as BootstrapState;
    vi.resetAllMocks();
  });
  it("обновляет и очищает failurecache при новой сборке/owner вместо вечного ожидания", async () => {
    const build: RoleImageBuild = {
      ref: "imgbld_current",
      version: 1,
      scopeKind: recipe.scopeKind,
      organizationRef: recipe.organizationRef,
      projectRef: recipe.projectRef,
      recipeRef: recipe.ref,
      recipeGeneration: recipe.generation,
      sourceAvailable: false,
      attempt: 1,
      stage: "COMPLETED",
      progressPercent: 100,
      createdAt: recipe.createdAt,
      updatedAt: recipe.updatedAt,
    };
    const failure = imageAdmissionFailureFixture(recipe, build);
    const store = useRoleImagesStore();
    api.loadRoleImageDetail.mockResolvedValueOnce({
      recipe,
      builds: [build],
      admissionFailure: failure,
    });
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    expect(store.admissionFailures[recipe.ref]).toEqual(failure);
    api.loadRoleImageDetail.mockResolvedValueOnce({
      recipe,
      builds: [{ ...build, ref: "imgbld_new", stage: "QUEUED" }],
    });
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    expect(store.admissionFailures[recipe.ref]).toBeUndefined();
    api.loadRoleImageDetail.mockResolvedValueOnce({
      recipe,
      builds: [build],
      admissionFailure: failure,
    });
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    usePlatformStore().bootstrap = {
      organizationRef: "org_new",
    } as BootstrapState;
    expect(store.admissionFailures[recipe.ref]).toBeUndefined();
  });
  it("отклоняет старый или чужой failure и очищает прежний detail", async () => {
    const build: RoleImageBuild = {
      ref: "imgbld_current",
      version: 1,
      scopeKind: recipe.scopeKind,
      organizationRef: recipe.organizationRef,
      projectRef: recipe.projectRef,
      recipeRef: recipe.ref,
      recipeGeneration: recipe.generation,
      sourceAvailable: false,
      attempt: 1,
      stage: "COMPLETED",
      progressPercent: 100,
      createdAt: recipe.createdAt,
      updatedAt: recipe.updatedAt,
    };
    const store = useRoleImagesStore();
    for (const changes of [
      { buildRef: "imgbld_old" },
      { organizationRef: "org_foreign" },
    ]) {
      api.loadRoleImageDetail.mockResolvedValueOnce({
        recipe,
        builds: [build],
        admissionFailure: imageAdmissionFailureFixture(recipe, build, changes),
      });
      await store.loadDetail(recipe.projectRef, recipe.ref, false);
      expect(store.problem).toBeDefined();
      expect(store.recipes[recipe.ref]).toBeUndefined();
      expect(store.admissionFailures[recipe.ref]).toBeUndefined();
    }
  });
  it("закрывает PROJECT snapshot без bootstrap org вместо доверия owner из DTO", () => {
    usePlatformStore().bootstrap = undefined;
    const store = useRoleImagesStore();
    expect(() =>
      store.applyCatalogSnapshot(recipe.projectRef, [recipe]),
    ).toThrow("anchor");
    expect(store.recipes[recipe.ref]).toBeUndefined();
    expect(store.catalog(recipe.projectRef)).toEqual([]);
  });
  it("сверяет PROJECT snapshot с bootstrap org и скрывает прежний owner cache", () => {
    const platform = usePlatformStore();
    platform.bootstrap = { organizationRef: "org_synthetic" } as BootstrapState;
    const store = useRoleImagesStore();
    store.applyCatalogSnapshot(recipe.projectRef, [recipe]);
    expect(() =>
      store.applyCatalogSnapshot(recipe.projectRef, [
        { ...recipe, organizationRef: "org_foreign" },
      ]),
    ).toThrow();
    expect(store.catalog(recipe.projectRef)).toHaveLength(1);
    platform.bootstrap = { organizationRef: "org_foreign" } as BootstrapState;
    expect(store.catalog(recipe.projectRef)).toEqual([]);
  });
  it("убирает ранее прочитанный исходник после отказа защищённого detail", async () => {
    api.loadRoleImageDetail.mockResolvedValueOnce({ recipe, builds: [] });
    const store = useRoleImagesStore();
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    expect(store.recipes[recipe.ref]?.environment.dockerfile).toBe(
      "FROM scratch",
    );
    api.loadRoleImageDetail.mockRejectedValueOnce(new Error("Access denied"));
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    expect(store.recipes[recipe.ref]).toBeUndefined();
    expect(store.builds[recipe.ref]).toBeUndefined();
    expect(store.problem).toBeDefined();
  });
  it("не принимает detail другого проекта после прежнего успешного чтения", async () => {
    api.loadRoleImageDetail
      .mockResolvedValueOnce({ recipe, builds: [] })
      .mockResolvedValueOnce({
        recipe: { ...recipe, projectRef: "other_project" },
        builds: [],
      });
    const store = useRoleImagesStore();
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    expect(store.recipes[recipe.ref]).toBeUndefined();
    expect(store.problem).toBeDefined();
  });
  it("не откатывает ревизию повтором объекта на следующей странице", async () => {
    api.loadRoleImagePage
      .mockResolvedValueOnce({
        items: [recipe],
        total: 43,
        nextPageToken: "next",
      })
      .mockResolvedValueOnce({
        items: [{ ...recipe, version: 2 }],
        total: 43,
        nextPageToken: "",
      });
    const store = useRoleImagesStore();
    await store.loadCatalog(recipe.projectRef);
    await store.loadCatalog(recipe.projectRef, false);
    expect(store.catalog(recipe.projectRef)).toEqual([recipe]);
  });
  it("отклоняет чужой project и повтор курсора до изменения каталога", async () => {
    api.loadRoleImagePage
      .mockResolvedValueOnce({
        items: [recipe],
        total: 43,
        nextPageToken: "next",
      })
      .mockResolvedValueOnce({
        items: [{ ...recipe, projectRef: "other" }],
        total: 43,
        nextPageToken: "",
      })
      .mockResolvedValueOnce({ items: [], total: 43, nextPageToken: "next" });
    const store = useRoleImagesStore();
    await store.loadCatalog(recipe.projectRef);
    await store.loadCatalog(recipe.projectRef, false);
    expect(store.problem).toBeDefined();
    await store.loadCatalog(recipe.projectRef, false);
    expect(store.problem).toBeDefined();
    expect(store.catalog(recipe.projectRef)).toEqual([recipe]);
  });
  it("отменяет запрос при dispose и игнорирует поздний ответ", async () => {
    let resolve!: (page: RoleImageRecipePage) => void;
    api.loadRoleImagePage.mockReturnValue(
      new Promise<RoleImageRecipePage>((ready) => {
        resolve = ready;
      }),
    );
    const store = useRoleImagesStore();
    const pending = store.loadCatalog(recipe.projectRef);
    const signal = api.loadRoleImagePage.mock.calls[0]?.[2] as AbortSignal;
    store.dispose();
    expect(signal.aborted).toBe(true);
    resolve({ items: [recipe], total: 1, nextPageToken: "" });
    await pending;
    expect(store.catalog(recipe.projectRef)).toEqual([]);
  });
  it("передаёт query/state на каждую страницу и сохраняет owner total", async () => {
    api.loadRoleImagePage
      .mockResolvedValueOnce({
        items: [recipe],
        total: 43,
        nextPageToken: "next",
      })
      .mockResolvedValueOnce({ items: [], total: 43 });
    const store = useRoleImagesStore();
    await store.loadCatalog(recipe.projectRef, true, {
      query: "Среда",
      state: "ACTIVE",
    });
    expect(store.projectTotal[recipe.projectRef]).toBe(43);
    await store.loadCatalog(recipe.projectRef, false);
    expect(api.loadRoleImagePage).toHaveBeenLastCalledWith(
      recipe.projectRef,
      "next",
      expect.any(AbortSignal),
      { query: "Среда", state: "ACTIVE" },
      20,
    );
    expect(store.projectTotal[recipe.projectRef]).toBe(43);
  });
  it.each(["поиска", "догрузки"] as const)(
    "после очистки фильтра поздний ответ %s не заменяет полный снимок",
    async (stage) => {
      const store = useRoleImagesStore();
      const scope = recipe.projectRef;
      const filter = { query: "Среда", state: "ACTIVE" } as const;
      if (stage === "догрузки") {
        api.loadRoleImagePage.mockResolvedValueOnce({
          items: [recipe],
          total: 3,
          nextPageToken: "filtered",
        });
        await store.loadCatalog(scope, true, filter);
      }
      let complete!: (page: RoleImageRecipePage) => void;
      api.loadRoleImagePage.mockReturnValueOnce(
        new Promise<RoleImageRecipePage>((resolve) => {
          complete = resolve;
        }),
      );
      const pending =
        stage === "поиска"
          ? store.loadCatalog(scope, true, filter)
          : store.loadCatalog(scope, false);
      const signal = api.loadRoleImagePage.mock.lastCall?.[2] as AbortSignal;
      expect(store.loadingMore).toBe(stage === "догрузки");
      expect(store.loadingCatalog).toBe(stage === "поиска");
      expect(() =>
        store.applyCatalogSnapshot(scope, [recipe, recipe]),
      ).toThrow();
      expect(signal.aborted).toBe(false);
      store.applyCatalogSnapshot(scope, [recipe], "full", 20);
      expect(signal.aborted).toBe(true);
      expect(store.loadingCatalog).toBe(false);
      expect(store.loadingMore).toBe(false);
      complete({
        items: [{ ...recipe, ref: "late_result" }],
        total: 3,
        nextPageToken: "late",
      });
      await pending;
      expect(store.catalog(scope)).toEqual([recipe]);
      expect(store.projectTotal[scope]).toBe(20);
      expect(store.projectNextPageToken[scope]).toBe("full");
      expect(store.problem).toBeUndefined();
    },
  );
  it("передаёт курсор полного снимка без прежних фильтров имени и статуса", async () => {
    const store = useRoleImagesStore();
    const scope = recipe.projectRef;
    const second = { ...recipe, ref: "second", state: "ARCHIVED" } as const;
    api.loadRoleImagePage
      .mockResolvedValueOnce({ items: [recipe], total: 1 })
      .mockResolvedValueOnce({ items: [second], total: 2 });
    await store.loadCatalog(scope, true, { query: "Среда", state: "ACTIVE" });
    store.applyCatalogSnapshot(scope, [recipe], "full", 2);
    await store.loadCatalog(scope, false, undefined, 12);
    expect(api.loadRoleImagePage).toHaveBeenLastCalledWith(
      scope,
      "full",
      expect.any(AbortSignal),
      {},
      12,
    );
    expect(store.catalog(scope)).toEqual([recipe, second]);
    expect(store.problem).toBeUndefined();
  });
  it("обновляет справочник ролей при позднем realtime-снимке агентов", () => {
    const store = useRoleImagesStore();
    const environment: RoleEnvironment = {
      key: "standard",
      nameMessageKey: "roleImages.environment.standard.name",
      descriptionMessageKey: "roleImages.environment.standard.description",
      softwareMessageKeys: [],
      platforms: [],
      recommended: true,
      available: true,
      customInstallationAllowed: false,
      dockerfileTemplate: "FROM scratch",
    };
    const agent: Agent = {
      ref: "agent_synthetic",
      version: 2,
      projectRef: recipe.projectRef,
      roleDefinitionRef: recipe.roleDefinitionRef,
      roleDefinitionName: "Аналитик",
      name: "Аналитик проекта",
      purpose: "Проверять сводки",
      roleDescription: "Аналитик",
      state: "READY",
      enabled: true,
      system: false,
      runtimeRef: "runtime_synthetic",
      runtimeName: "Базовая среда",
      runtimeReady: true,
      capabilities: [],
      integrations: [],
      knowledgeArtifactRefs: [],
      updatedAt: "2026-09-05T00:00:00Z",
      nextActions: [],
    };

    store.applySupportingCatalogSnapshot([], [environment]);
    expect(
      store.roleDefinitionByRef.get(recipe.roleDefinitionRef),
    ).toBeUndefined();
    store.applySupportingCatalogSnapshot([agent], [environment]);

    expect(store.roleDefinitionByRef.get(recipe.roleDefinitionRef)).toEqual({
      ref: recipe.roleDefinitionRef,
      label: "Аналитик",
      agentCount: 1,
    });
    expect(store.environmentByKey.get(environment.key)).toEqual(environment);
  });
  it("подгрузка следующей страницы сохраняет открытый редактор и не теряет статус сборки", async () => {
    const store = useRoleImagesStore();
    const first = { ref: "first", recipeRef: recipe.ref };
    const second = { ref: "second", recipeRef: recipe.ref };
    api.loadRoleImageDetail.mockResolvedValueOnce({ recipe, builds: [] });
    api.loadRoleImageRevisionPage.mockResolvedValueOnce({
      items: [first],
      nextPageToken: "older",
    });
    await store.loadDetail(recipe.projectRef, recipe.ref);
    let resolve!: (page: { items: unknown[] }) => void;
    api.loadRoleImageRevisionPage.mockReturnValueOnce(
      new Promise((done) => {
        resolve = done;
      }),
    );
    const pending = store.loadMoreRevisions(recipe.projectRef, recipe.ref);
    expect(store.loadingDetail).toBe(false);
    api.loadRoleImageDetail.mockResolvedValueOnce({
      recipe: { ...recipe, version: 4 },
      builds: [],
    });
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    resolve({ items: [second] });
    await pending;
    expect(store.recipes[recipe.ref]?.version).toBe(4);
    expect(store.revisions[recipe.ref]).toEqual([first, second]);
    expect(api.loadRoleImageRevisionPage).toHaveBeenCalledTimes(2);
  });
  it("смена опубликованного артефакта обновляет зависимости, статус версии и историю без потери старых страниц", async () => {
    const store = useRoleImagesStore();
    const item = (ref: string) => ({
      ref,
      recipeRef: recipe.ref,
      manifestDigest: ref,
    });
    const old = item("older");
    const previous = item("previous");
    const promoted = { ...previous, promotedReference: "image_published" };
    const newest = item("newest");
    const artifact = {
      scopeKind: recipe.scopeKind,
      projectRef: recipe.projectRef,
      organizationRef: recipe.organizationRef,
      recipeRef: recipe.ref,
      ref: "artifact",
    };
    api.loadRoleImageDetail
      .mockResolvedValueOnce({ recipe, builds: [] })
      .mockResolvedValue({ recipe, builds: [], activeArtifact: artifact });
    api.loadRoleImageDependencies.mockResolvedValue([{ ref: "runtime" }]);
    api.loadRoleImageRevisionPage
      .mockResolvedValueOnce({ items: [previous], nextPageToken: "more" })
      .mockResolvedValueOnce({ items: [old], nextPageToken: "tail" })
      .mockResolvedValueOnce({
        items: [newest, promoted],
        nextPageToken: "more",
      });
    await store.loadDetail(recipe.projectRef, recipe.ref);
    await store.loadMoreRevisions(recipe.projectRef, recipe.ref);
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    await store.loadDetail(recipe.projectRef, recipe.ref, false);
    expect(store.revisions[recipe.ref]).toEqual([newest, promoted, old]);
    expect(store.revisionNextPageToken[recipe.ref]).toBe("tail");
    expect(store.dependencies[recipe.ref]).toEqual([{ ref: "runtime" }]);
    expect(api.loadRoleImageDependencies).toHaveBeenCalledOnce();
    expect(api.loadRoleImageRevisionPage).toHaveBeenCalledTimes(3);
  });
  it.each(["foreign", "cursor", "duplicate"])(
    "закрывает историю при нарушении границ страницы (%s)",
    async (failure) => {
      const store = useRoleImagesStore();
      const first = { ref: "rev", recipeRef: recipe.ref };
      api.loadRoleImageDetail.mockResolvedValueOnce({ recipe, builds: [] });
      api.loadRoleImageRevisionPage
        .mockResolvedValueOnce({ items: [first], nextPageToken: "next" })
        .mockResolvedValueOnce({
          items: [
            {
              ref: failure === "duplicate" ? first.ref : "older",
              recipeRef: failure === "foreign" ? "another" : recipe.ref,
            },
          ],
          nextPageToken: failure === "cursor" ? "next" : "",
        });
      await store.loadDetail(recipe.projectRef, recipe.ref);
      await store.loadMoreRevisions(recipe.projectRef, recipe.ref);
      expect(store.problem).toBeDefined();
      expect(store.revisions[recipe.ref]).toBeUndefined();
      expect(store.recipes[recipe.ref]).toBeUndefined();
    },
  );
  it.each(["refresh", "denied"] as const)(
    "не теряет историю и не возвращает устаревшие ревизии при realtime во время загрузки (%s)",
    async (transition) => {
      const store = useRoleImagesStore();
      let resolveHistory!: (page: { items: { ref: string }[] }) => void;
      const history = new Promise((resolve) => {
        resolveHistory = resolve;
      });
      api.loadRoleImageDetail.mockResolvedValueOnce({ recipe, builds: [] });
      api.loadRoleImageRevisionPage.mockReturnValueOnce(history);
      const initial = store.loadDetail(recipe.projectRef, recipe.ref, true, 12);
      await vi.waitFor(() =>
        expect(api.loadRoleImageRevisionPage).toHaveBeenCalledOnce(),
      );
      if (transition === "denied") {
        api.loadRoleImageDetail.mockRejectedValueOnce(
          new Error("Access denied"),
        );
      } else {
        api.loadRoleImageDetail.mockResolvedValueOnce({
          recipe: { ...recipe, version: 4 },
          builds: [],
        });
        api.loadRoleImageRevisionPage.mockResolvedValueOnce({
          items: [{ ref: "new_revision", recipeRef: recipe.ref }],
          nextPageToken: "next",
        });
      }
      await store.loadDetail(recipe.projectRef, recipe.ref, false);
      resolveHistory({ items: [{ ref: "old_revision" }] });
      await initial;
      expect(store.loadingDetail).toBe(false);
      if (transition === "denied") {
        expect(store.recipes[recipe.ref]).toBeUndefined();
        expect(store.revisions[recipe.ref]).toBeUndefined();
        expect(store.problem).toBeDefined();
        return;
      }
      expect(store.recipes[recipe.ref]?.version).toBe(4);
      expect(store.revisions[recipe.ref]).toEqual([
        { ref: "new_revision", recipeRef: recipe.ref },
      ]);
      expect(store.revisionNextPageToken[recipe.ref]).toBe("next");
      expect(api.loadRoleImageRevisionPage).toHaveBeenLastCalledWith(
        recipe.projectRef,
        recipe.ref,
        undefined,
        12,
      );
    },
  );
  it.each(["dispose", "denied", "different-detail"] as const)(
    "не возвращает исходник из поздней history page после %s",
    async (transition) => {
      const store = useRoleImagesStore();
      store.revisionNextPageToken[recipe.ref] = "next";
      let resolve!: (page: { items: unknown[] }) => void;
      api.loadRoleImageRevisionPage.mockReturnValue(
        new Promise((ready) => {
          resolve = ready;
        }),
      );
      const pending = store.loadMoreRevisions(recipe.projectRef, recipe.ref);
      if (transition === "dispose") store.dispose();
      else {
        if (transition === "denied")
          api.loadRoleImageDetail.mockRejectedValueOnce(
            new Error("Access denied"),
          );
        else
          api.loadRoleImageDetail.mockResolvedValueOnce({
            recipe: { ...recipe, ref: "another_image" },
            builds: [],
          });
        await store.loadDetail(
          recipe.projectRef,
          transition === "denied" ? recipe.ref : "another_image",
          false,
        );
      }
      resolve({
        items: [
          {
            ref: "late_source",
            sourceAvailable: true,
            environment: recipe.environment,
          },
        ],
      });
      await pending;
      expect(store.revisions[recipe.ref]).toBeUndefined();
      expect(store.loadingDetail).toBe(false);
    },
  );
  it("ошибка history очищает уже прочитанный исходник", async () => {
    const store = useRoleImagesStore();
    store.recipes[recipe.ref] = recipe;
    store.revisionNextPageToken[recipe.ref] = "next";
    api.loadRoleImageRevisionPage.mockRejectedValueOnce(
      new Error("Access denied"),
    );
    await store.loadMoreRevisions(recipe.projectRef, recipe.ref);
    expect(store.recipes[recipe.ref]).toBeUndefined();
    expect(store.revisionNextPageToken[recipe.ref]).toBeUndefined();
    expect(store.problem).toBeDefined();
  });
});
