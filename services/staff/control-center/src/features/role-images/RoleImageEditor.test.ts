import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { renderToString } from "@vue/server-renderer";
import {
  createSSRApp,
  defineComponent,
  h,
  nextTick,
  reactive,
  ssrContextKey,
  type SetupContext,
} from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type {
  RoleImageArtifact,
  RoleImageAdmissionFailure,
  RoleImageBuild,
  RoleImageRecipe,
  RoleImagePromotionReceipt,
} from "@/shared/api/generated/openapi/types.gen";
import {
  unavailableInventoryFixture,
  verifiedInventoryFixture,
} from "@/test-utils/image-inventory-fixture";
import { imageAdmissionFailureFixture } from "@/test-utils/image-admission-failure-fixture";
import {
  currentRoleImageAdmissionFailure,
  assertRoleImageAdmissionFailure,
} from "./admission-failure";

const state = vi.hoisted(() => ({
  store: {} as Record<string, unknown>,
  routeHash: "",
}));
vi.mock("./store", () => ({ useRoleImagesStore: () => state.store }));
vi.mock("./RoleImageVulnerabilityReportWorkspace.vue", () => ({
  default: defineComponent({
    render: () => h("section", { "data-report-boundary": true }),
  }),
}));
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => ({
    bootstrap: { organizationRef: "org_synthetic" },
    agents: {},
    roleEnvironments: {},
    roleImageRealtimeRevision: 0,
  }),
}));
vi.mock("vue-router", () => ({
  useRoute: () => ({ query: {}, hash: state.routeHash }),
  useRouter: () => ({ push: vi.fn() }),
}));
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
import RoleImageEditor from "./RoleImageEditor.vue";
import { currentRoleImageAdmissionRejected } from "./admission-rejection";
import { i18n } from "@/app/i18n";
import {
  confirmationState,
  resolveConfirmation,
} from "@/shared/ui/confirmation";

let recipe: RoleImageRecipe;
let build: RoleImageBuild;
function artifact(
  overrides: Partial<RoleImageArtifact> = {},
): RoleImageArtifact {
  return {
    scopeKind: recipe.scopeKind,
    organizationRef: recipe.organizationRef,
    projectRef: recipe.projectRef,
    ref: "artifact_synthetic",
    version: 1,
    recipeRef: recipe.ref,
    recipeGeneration: recipe.generation,
    buildRef: build.ref,
    manifestDigest: "a".repeat(64),
    provenanceSha256: "b".repeat(64),
    admissionVerdict: "ACCEPTED",
    promotionState: "PENDING",
    promotionRequested: false,
    declaredTools: [],
    verifiedToolInventory: unavailableInventoryFixture(),
    ...overrides,
  };
}
async function summary(
  value?: RoleImageArtifact,
  full = false,
  failure?: RoleImageAdmissionFailure,
  history?: RoleImageBuild[],
  supporting = false,
  programs?: RoleImageRecipe["declaredTools"],
): Promise<string> {
  const roles = supporting
    ? [
        {
          ref: recipe.roleDefinitionRef,
          label: "Помощник Kodex | Dev",
          agentCount: 1,
        },
      ]
    : [];
  const environments = supporting
    ? [
        {
          key: recipe.environment.environmentKey,
          nameMessageKey: "role-environments.standard.name",
          available: true,
          recommended: true,
        },
      ]
    : [];
  state.store = {
    recipes: { [recipe.ref]: recipe },
    builds: { [recipe.ref]: history ?? [build] },
    artifacts: { [recipe.ref]: value },
    admissionFailures: { [recipe.ref]: failure },
    promotionReceipts: {},
    revisions: {},
    revisionNextPageToken: {},
    dependencies: {},
    createAllowed: {},
    environments,
    environmentByKey: new Map(environments.map((item) => [item.key, item])),
    roleDefinitions: roles,
    roleDefinitionByRef: new Map(roles.map((item) => [item.ref, item])),
    loadingDetail: false,
    mutating: false,
  };
  const props =
    recipe.scopeKind === "ORGANIZATION"
      ? {
          organizationScope: {
            kind: "ORGANIZATION" as const,
            organizationRef: recipe.organizationRef,
          },
        }
      : { projectRef: recipe.projectRef };
  const editor =
    supporting || programs
      ? {
          ...RoleImageEditor,
          setup(props: object, context: SetupContext) {
            const result = (
              RoleImageEditor as unknown as {
                setup: (
                  props: object,
                  context: SetupContext,
                ) => {
                  roleDefinitionRef: { value: string };
                  environmentKey: { value: string };
                  programSelection: {
                    value?: {
                      generation: number;
                      tools: RoleImageRecipe["declaredTools"];
                    };
                  };
                };
              }
            ).setup(props, context);
            // SSR не вызывает onMounted: задаём те же значения, что syncRecipe.
            result.roleDefinitionRef.value = recipe.roleDefinitionRef ?? "";
            result.environmentKey.value = recipe.environment.environmentKey;
            if (programs)
              result.programSelection.value = {
                generation: recipe.generation,
                tools: programs,
              };
            return result;
          },
        }
      : RoleImageEditor;
  const app = createSSRApp({
    render: () =>
      h(editor as unknown as typeof RoleImageEditor, {
        ...props,
        recipeRef: recipe.ref,
      }),
  }).use(i18n);
  app.component(
    "RouterLink",
    defineComponent({
      setup:
        (_props, { slots }) =>
        () =>
          h("a", slots.default?.()),
    }),
  );
  const html = await renderToString(app);
  if (full) return html;
  const start = html.indexOf('class="panel image-summary"');
  return html.slice(start, html.indexOf("</section>", start));
}
beforeEach(() => {
  i18n.global.locale.value = "ru";
  state.routeHash = "";
  recipe = {
    scopeKind: "ORGANIZATION",
    organizationRef: "org_synthetic",
    ref: "image_synthetic",
    version: 1,
    projectRef: "",
    roleDefinitionRef: "role_synthetic",
    name: "kodex-selfdev",
    state: "ACTIVE",
    environment: { environmentKey: "standard" },
    sourceAvailable: false,
    generation: 1,
    promotedImageReady: false,
    nextActions: ["OPEN"],
    createdAt: "2026-10-04T00:00:00Z",
    updatedAt: "2026-10-04T00:00:00Z",
  };
  build = {
    scopeKind: "ORGANIZATION",
    organizationRef: recipe.organizationRef,
    projectRef: "",
    ref: "build_synthetic",
    version: 1,
    recipeRef: recipe.ref,
    recipeGeneration: 1,
    sourceAvailable: false,
    attempt: 1,
    stage: "COMPLETED",
    progressPercent: 100,
    createdAt: recipe.createdAt,
    updatedAt: recipe.updatedAt,
  };
});

const disposers: Array<() => void> = [];

describe("источник сборки и программы ревизии", () => {
  it("отображает наблюдения платформы и скрывает их при смене образа", async () => {
    const inventory = verifiedInventoryFixture();
    const [platformInfo] = inventory.platforms;
    if (!platformInfo) throw new Error("Missing inventory platform");
    const input = process.env.KODEX_TEST_INVENTORY_PAIR;
    if (input)
      platformInfo.tools = JSON.parse(input) as typeof platformInfo.tools;
    const image = artifact({ verifiedToolInventory: inventory });
    const html = await summary(image, true);
    const platform = html
      .split("<details")
      .map((part) => part.split("</details>")[0] ?? "")
      .find((part) => part.includes(platformInfo.platformDigest));
    if (!platform) throw new Error("Missing inventory details");
    expect(platform).toContain(platformInfo.manifestSha256);
    const observations = Array.from(
      platform.matchAll(/<li\b[^>]*>(.*?)<\/li>/gsu),
      ([, row = ""]) => {
        const [name, sha256 = ""] = Array.from(
          row.matchAll(/<code\b[^>]*>([^<]+)<\/code>/gu),
          ([, value]) => value,
        );
        const status = row.includes(
          i18n.global.t("roleImages.inventoryProbeMissing"),
        )
          ? "MISSING"
          : row.includes(i18n.global.t("roleImages.inventoryProbeFailed"))
            ? "PROBE_FAILED"
            : "VERIFIED";
        const tool = platformInfo.tools.find((item) => item.name === name);
        if (!tool) throw new Error("Unexpected inventory tool");
        if (status === "VERIFIED")
          expect(row).toContain(`${tool.version} · ${tool.path}`);
        return [name, status, sha256];
      },
    );
    expect(observations).toEqual(
      platformInfo.tools.map(({ name, status, sha256 }) => [
        name,
        status,
        sha256,
      ]),
    );
    const changed = await summary(
      { ...image, manifestDigest: "1".repeat(64) },
      true,
    );
    expect(changed).not.toContain(platformInfo.platformDigest);
    expect(changed).toContain(i18n.global.t("roleImages.inventoryUnavailable"));
    if (input) console.info("INVENTORY_PAIR " + JSON.stringify(observations));
  });

  it("подписывает исходный и сгенерированный Dockerfile отдельно", async () => {
    const history = [
      {
        ...build,
        sourceAvailable: true,
        dockerfile: "FROM scratch\n# source\n",
        generatedDockerfile: "FROM scratch AS trusted-runtime\n",
      },
    ];
    const html = await summary(artifact(), true, undefined, history);
    expect(html).toContain(i18n.global.t("roleImages.sourceTitle"));
    expect(html).toContain(
      i18n.global.t("roleImages.generatedBuildDockerfile"),
    );
  });

  it.each([0, 1, 128])("показывает %i заявленных программ", async (count) => {
    const tools = Array.from({ length: count }, (_, index) => ({
      name: `tool-${String(index + 1)}`,
      version: `1.0.${String(index + 1)}`,
    }));
    const html = await summary(
      artifact(),
      true,
      undefined,
      undefined,
      false,
      tools,
    );
    expect(html).toContain('role="dialog"');
    if (count === 0) {
      expect(html).toContain(i18n.global.t("roleImages.noDeclaredTools"));
      return;
    }
    expect(html).toContain(i18n.global.t("roleImages.programVersion"));
    expect(html).toContain(`tool-${String(count)}`);
    expect(html.match(/<td[^>]*><code/g)).toHaveLength(count);
  });
});

describe("редактор исходника перед раскрываемым отчётом", () => {
  it.each(["ORGANIZATION", "PROJECT"] as const)(
    "сохраняет текущий report boundary, но не вытесняет source form (%s)",
    async (scopeKind) => {
      recipe.scopeKind = scopeKind;
      recipe.projectRef = scopeKind === "PROJECT" ? "project_synthetic" : "";
      build.scopeKind = scopeKind;
      build.projectRef = recipe.projectRef;
      const html = await summary(artifact(), true);
      const report = html.match(/<details[^>]*id="vulnerability-report"[^>]*>/);
      expect(report).not.toBeNull();
      expect(report?.[0]).not.toMatch(/\sopen(?:[\s=>])/);
      expect(html.indexOf('class="save-boundary"')).toBeGreaterThan(0);
      expect(html.indexOf('class="save-boundary"')).toBeLessThan(
        html.indexOf('id="vulnerability-report"'),
      );
      expect(html.indexOf('id="vulnerability-report"')).toBeLessThan(
        html.indexOf('class="build-history"'),
      );
      expect(html.slice(html.indexOf('id="vulnerability-report"'))).toMatch(
        new RegExp(
          `<summary[^>]*>${i18n.global.t("imageVulnerabilities.title")}</summary>`,
        ),
      );
      expect(html).toContain("data-report-boundary");
    },
  );
  it("раскрывает отчёт по штатной ссылке, не скрывая failure notice", async () => {
    state.routeHash = "#vulnerability-report";
    const html = await summary(artifact(), true);
    expect(html).toMatch(
      /<details[^>]*id="vulnerability-report"[^>]*\sopen(?:[\s=>])/,
    );
    const failed = await summary(
      artifact(),
      true,
      imageAdmissionFailureFixture(recipe, build),
    );
    expect(failed).toContain('class="admission-failure"');
    expect(failed).not.toContain('id="vulnerability-report"');
    expect(failed).not.toContain("data-report-boundary");
  });
});

describe("названия выбранных роли и окружения без метаданных", () => {
  it.each(["ru", "en"] as const)(
    "показывает имя закреплённой роли без счётчика и запрещает её замену (%s)",
    async (locale) => {
      i18n.global.locale.value = locale;
      recipe.scopeKind = "PROJECT";
      recipe.projectRef = "project_synthetic";
      const html = await summary(undefined, true, undefined, undefined, true);
      const titles = [
        ...html.matchAll(
          /class="select-title-only__title"[^>]*>([^<]*)<\/span>/g,
        ),
      ].map((match) => match[1]);
      expect(titles).toEqual([
        i18n.global.t("role-environments.standard.name"),
      ]);
      expect(html).toContain("Помощник Kodex | Dev");
      expect(html).not.toContain(
        i18n.global.t("roleImages.agentsCount", { count: 1 }),
      );
      expect(html).toContain(i18n.global.t("roleImages.recommended"));
      expect(html).toMatch(
        /<button[^>]*class="async-picker__trigger"[^>]*disabled/,
      );
      expect(html).toContain(`value="${recipe.environment.environmentKey}"`);
    },
  );
});
afterEach(() => {
  resolveConfirmation(false);
  for (const dispose of disposers.splice(0)) dispose();
});

async function mountBuildCommands(candidate?: RoleImageArtifact) {
  await summary();
  const store = reactive({
    ...state.store,
    recipes: { [recipe.ref]: recipe },
    builds: { [recipe.ref]: [build] as RoleImageBuild[] },
    artifacts: { [recipe.ref]: candidate },
    promotionReceipts: {} as Record<string, RoleImagePromotionReceipt>,
    mutating: false,
    promote: vi.fn().mockResolvedValue(undefined),
    command: vi.fn().mockResolvedValue({ reused: false, recipe }),
    loadSupportingCatalogs: vi.fn().mockResolvedValue(undefined),
    loadDetail: vi.fn().mockResolvedValue(undefined),
    dispose: vi.fn(),
  });
  state.store = store;
  const props = reactive({
    organizationScope: {
      kind: "ORGANIZATION",
      organizationRef: recipe.organizationRef,
    },
    recipeRef: recipe.ref,
  });
  let setup!: {
    requestBuild: () => Promise<void>;
    reusedVersion: { value?: number };
    promote: () => Promise<void>;
  };
  const renderer = createNoopRenderer();
  const app = renderer
    .createApp(
      defineComponent({
        setup(_, context) {
          setup = (
            RoleImageEditor as unknown as {
              setup: (props: object, context: SetupContext) => typeof setup;
            }
          ).setup(props, context);
          return () => null;
        },
      }),
    )
    .use(i18n);
  app.provide(ssrContextKey, {});
  app.mount({});
  disposers.push(() => app.unmount());
  await nextTick();
  return { store, props, setup };
}

describe("подтверждение публикации образа", () => {
  beforeEach(() => {
    recipe.nextActions = ["OPEN", "PROMOTE"];
    recipe.generation = build.recipeGeneration = 7;
    build.attempt = 3;
  });

  it.each(["ru", "en"] as const)(
    "отделяет действие от этапа публикации (%s)",
    async (locale) => {
      i18n.global.locale.value = locale;
      const html = await summary(artifact(), true);
      expect(html).toContain(
        locale === "ru" ? "Опубликовать образ" : "Promote image",
      );
      const lifecycle = html.slice(
        html.indexOf('class="image-lifecycle"'),
        html.indexOf('class="editor-layout"'),
      );
      expect(lifecycle).toContain(i18n.global.t("states.APPROVED"));
      expect(lifecycle).toContain(
        i18n.global.t("roleImages.awaitingPromotion"),
      );
      expect(lifecycle).not.toContain(i18n.global.t("states.PENDING"));
    },
  );

  it("отмена, повторный клик и повтор во время отправки безопасны", async () => {
    const candidate = artifact();
    const { setup, store } = await mountBuildCommands(candidate);
    const cancelled = setup.promote();
    expect(confirmationState.open).toBe(true);
    expect(confirmationState.confirmLabel).toBe("Опубликовать образ");
    expect(confirmationState.message).toContain(recipe.name);
    expect(confirmationState.message).toContain("Поколение 7 · Попытка 3");
    expect(confirmationState.message).toContain(build.ref);
    await setup.promote();
    resolveConfirmation(false);
    await cancelled;
    expect(store.promote).not.toHaveBeenCalled();
    let finish!: () => void;
    store.promote.mockImplementationOnce(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    );
    const confirmed = setup.promote();
    expect(store.promote).not.toHaveBeenCalled();
    resolveConfirmation(true);
    await nextTick();
    await setup.promote();
    expect(confirmationState.open).toBe(false);
    finish();
    await confirmed;
    expect(store.promote).toHaveBeenCalledExactlyOnceWith(
      propsScope(),
      recipe,
      candidate,
    );
  });

  it.each([
    "recipe",
    "generation",
    "build",
    "attempt",
    "artifact",
    "provenance",
    "admission",
    "requested",
    "permission",
    "scope",
  ] as const)(
    "не отправляет команду при изменении %s в открытом диалоге",
    async (change) => {
      const { setup, store, props } = await mountBuildCommands(artifact());
      const pending = setup.promote();
      expect(confirmationState.open).toBe(true);
      const current = store.recipes[recipe.ref];
      const activeBuild = store.builds[recipe.ref]?.[0];
      const candidate = store.artifacts[recipe.ref];
      if (!current || !activeBuild || !candidate)
        throw new Error("Missing promotion fixture");
      if (change === "recipe") current.version++;
      if (change === "generation") current.generation++;
      if (change === "build") activeBuild.version++;
      if (change === "attempt") activeBuild.attempt++;
      if (change === "artifact") candidate.ref = "artifact_replaced";
      if (change === "provenance") candidate.provenanceSha256 = "e".repeat(64);
      if (change === "admission") candidate.admissionVerdict = "REJECTED";
      if (change === "requested") candidate.promotionRequested = true;
      if (change === "permission") current.nextActions = ["OPEN"];
      if (change === "scope")
        props.organizationScope.organizationRef = "org_foreign";
      resolveConfirmation(true);
      await pending;
      expect(store.promote).not.toHaveBeenCalled();
    },
  );

  it("учитывает только квитанцию той же сборки и не повторяет команду", async () => {
    const candidate = artifact();
    const { setup, store } = await mountBuildCommands(candidate);
    const receipt: RoleImagePromotionReceipt = {
      ref: "receipt_synthetic",
      recipeRef: recipe.ref,
      imageArtifactRef: "previous",
      provenanceSha256: candidate.provenanceSha256,
      manifestDigest: candidate.manifestDigest,
      receiptSha256: "c".repeat(64),
      state: "QUEUED",
      createdAt: build.createdAt,
    };
    store.promotionReceipts[recipe.ref] = receipt;
    const pending = setup.promote();
    expect(confirmationState.open).toBe(true);
    store.promotionReceipts[recipe.ref] = {
      ...receipt,
      imageArtifactRef: candidate.ref,
    };
    resolveConfirmation(true);
    await pending;
    await setup.promote();
    expect(confirmationState.open).toBe(false);
    expect(store.promote).not.toHaveBeenCalled();
  });

  it.each([
    ["PENDING", "QUEUED"],
    ["CLAIMED", "PROMOTING"],
    ["AUTHORIZED", "PROMOTING"],
  ] as const)(
    "показывает %s после перезагрузки без локальной квитанции",
    async (promotionState, state) => {
      const html = await summary(
        artifact({ promotionRequested: true, promotionState }),
        true,
      );
      expect(html).toContain(i18n.global.t("states." + state));
      expect(html).not.toContain("Опубликовать образ");
      expect(html).not.toContain("Ожидает проверки");
    },
  );

  it("прошлая публикация не замещает статус новой сборки", async () => {
    recipe.promotedImageReady = true;
    recipe.activeImageArtifactRef = "previous";
    expect(await summary(artifact())).toContain("Ожидает публикации");
    const html = await summary(artifact({ buildRef: "old_build" }), true);
    expect(html).not.toContain("Опубликовать образ");
    expect(html).not.toContain('data-state="PROMOTED"');
  });
});

describe("явная пересборка образа", () => {
  it.each(["QUEUED", "SOLVING", "PROVENANCE", "FAILED", "EXPIRED"] as const)(
    "блокирует повторный запрос при активной попытке %s",
    async (stage) => {
      recipe.nextActions = ["REQUEST_BUILD"];
      build.stage = stage;
      const html = await summary();
      expect(html).toMatch(
        /<button[^>]*button--primary[^>]*disabled[^>]*>[\s\S]*?Пересобрать[\s\S]*?<\/button>/,
      );
    },
  );
  it.each(["ru", "en"] as const)(
    "после завершения называет действие пересборкой (%s)",
    async (locale) => {
      i18n.global.locale.value = locale;
      recipe.nextActions = ["REQUEST_BUILD"];
      const html = await summary();
      expect(html).toContain(i18n.global.t("roleImages.rebuild"));
      expect(html).toContain(i18n.global.t("roleImages.rebuildHint"));
      expect(html).not.toMatch(/<button[^>]*button--primary[^>]*disabled/);
    },
  );
  it("без прежней попытки предлагает первую сборку", async () => {
    recipe.nextActions = ["REQUEST_BUILD"];
    const html = await summary(undefined, false, undefined, []);
    expect(html).toContain(i18n.global.t("roleImages.requestBuild"));
    expect(html).not.toContain(i18n.global.t("roleImages.rebuild"));
  });
  it("пересборка сразу отправляет одну команду без подтверждения", async () => {
    recipe.nextActions = ["REQUEST_BUILD"];
    const { store, setup } = await mountBuildCommands();
    const pending = setup.requestBuild();
    expect(confirmationState.open).toBe(false);
    expect(store.command).toHaveBeenCalledExactlyOnceWith(
      propsScope(),
      recipe,
      "REQUEST_BUILD",
    );
    await pending;
    expect(setup.reusedVersion.value).toBeUndefined();
    expect(store.promote).not.toHaveBeenCalled();
  });
  it("показывает повторное использование только для подтверждённой версии", async () => {
    recipe.nextActions = ["REQUEST_BUILD"];
    const { store, setup, props } = await mountBuildCommands();
    store.command.mockResolvedValueOnce({ reused: true, recipe });
    await setup.requestBuild();
    expect(setup.reusedVersion.value).toBe(recipe.version);
    props.recipeRef = "other_recipe";
    expect(setup.reusedVersion.value).toBeUndefined();
  });
  it("первая сборка не требует подтверждения", async () => {
    recipe.nextActions = ["REQUEST_BUILD"];
    const { store, setup } = await mountBuildCommands();
    store.builds[recipe.ref] = [];
    await setup.requestBuild();
    expect(confirmationState.open).toBe(false);
    expect(store.command).toHaveBeenCalledTimes(1);
  });
  it.each(["scope", "active", "permission", "mutating"] as const)(
    "блокирует пересборку при изменении состояния до нажатия кнопки (%s)",
    async (change) => {
      recipe.nextActions = ["REQUEST_BUILD"];
      const { store, props, setup } = await mountBuildCommands();
      if (change === "scope")
        props.organizationScope.organizationRef = "org_foreign";
      if (change === "active")
        store.builds[recipe.ref] = [{ ...build, stage: "SOLVING" }];
      if (change === "permission")
        store.recipes[recipe.ref] = { ...recipe, nextActions: [] };
      if (change === "mutating") store.mutating = true;
      await setup.requestBuild();
      expect(confirmationState.open).toBe(false);
      expect(store.command).not.toHaveBeenCalled();
    },
  );
});

function propsScope() {
  return { kind: "ORGANIZATION", organizationRef: recipe.organizationRef };
}

describe("компактная история сборок", () => {
  it("сохраняет все двенадцать попыток, отказ и действие диагностики в scroll region", async () => {
    recipe.generation = 4;
    const history = Array.from({ length: 12 }, (_, index) => ({
      ...build,
      ref: `build_history_${String(index)}`,
      recipeGeneration: Math.floor(index / 3) + 1,
      attempt: (index % 3) + 1,
      stage: index === 11 ? ("FAILED" as const) : ("COMPLETED" as const),
      diagnosticSummary: index === 11 ? "Не удалось собрать образ" : undefined,
    }));
    const html = await summary(undefined, true, undefined, history);
    expect(html.match(/class="build-row"/g)).toHaveLength(12);
    expect(html).toContain('role="region"');
    expect(html).toContain('aria-label="История сборок" tabindex="0"');
    expect(html).toContain("Не удалось собрать образ");
    expect(html).toContain(i18n.global.t("states.FAILED"));
    expect(html).toContain('class="button build-debug-action"');
  });
});

describe("понятный закрытый REJECTED допуск, отдельно от technical FAILED", () => {
  it.each(["ru", "en"] as const)(
    "human notice и следующий шаг, locale=%s",
    async (locale) => {
      i18n.global.locale.value = locale;
      const value = artifact({
        admissionVerdict: "REJECTED",
        sbomSha256: "d".repeat(64),
        vulnerabilityEvidenceSha256: "c".repeat(64),
      });
      const html = await summary(value, true);
      expect(html).toContain('class="admission-rejection"');
      expect(html).toContain(
        i18n.global.t("roleImages.admissionRejectedTitle"),
      );
      expect(html).toContain(i18n.global.t("roleImages.admissionRejectedHelp"));
      const notice = html.slice(
        html.indexOf('class="admission-rejection"'),
        html.indexOf("</section>", html.indexOf('class="admission-rejection"')),
      );
      expect(notice).not.toContain("CVE-");
      expect(notice).not.toContain("925");
      expect(notice).not.toContain(value.vulnerabilityEvidenceSha256);
      expect(html).not.toContain('class="admission-failure"');
      const sidebar = html.slice(
        html.indexOf('class="panel facts-panel"'),
        html.indexOf('class="panel artifact-card"'),
      );
      expect(sidebar).toContain(
        i18n.global.t("roleImages.promotionBlockedByAdmission"),
      );
      expect(sidebar).not.toContain(i18n.global.t("roleImages.notPromoted"));
    },
  );
  it.each(["ru", "en"] as const)(
    "без полного scanner evidence показывает нейтральный закрытый допуск, locale=%s",
    async (locale) => {
      i18n.global.locale.value = locale;
      for (const evidence of [
        {},
        { sbomSha256: "d".repeat(64) },
        { vulnerabilityEvidenceSha256: "c".repeat(64) },
        {
          sbomSha256: "d".repeat(64),
          vulnerabilityEvidenceSha256: "",
        },
        {
          sbomSha256: "d".repeat(64),
          vulnerabilityEvidenceSha256: "not-a-digest",
        },
      ]) {
        const value = artifact({ admissionVerdict: "REJECTED", ...evidence });
        const html = await summary(value, true);
        expect(html).toContain('class="admission-closed" role="alert"');
        expect(html).toContain(
          i18n.global.t("roleImages.admissionClosedTitle"),
        );
        expect(html).toContain(i18n.global.t("roleImages.admissionClosedHelp"));
        expect(html).not.toContain('class="admission-rejection"');
        expect(html).not.toContain(
          i18n.global.t("roleImages.admissionRejectedHelp"),
        );
        expect(html).toContain("data-report-boundary");
        expect(html).not.toContain("POLICY_CHANGED");
      }
    },
  );
  it("технический отказ сохраняет приоритет над закрытым допуском", async () => {
    const value = artifact({ admissionVerdict: "REJECTED" });
    const html = await summary(
      value,
      true,
      imageAdmissionFailureFixture(recipe, build),
    );
    expect(html).toContain('class="admission-failure"');
    expect(html).not.toContain('class="admission-closed"');
    expect(html).not.toContain('class="admission-rejection"');
  });
  it("не объявляет vulnerability для accepted artifact с отказом публикации", async () => {
    const value = artifact({
      admissionVerdict: "ACCEPTED",
      promotionState: "REJECTED",
    });
    expect(currentRoleImageAdmissionRejected(recipe, build, value)).toBe(false);
    expect(await summary(value, true)).not.toContain(
      'class="admission-rejection"',
    );
  });
  it.each([
    { buildRef: "imgbld_old" },
    { recipeRef: "imgrec_foreign" },
    { recipeGeneration: 0 },
    { organizationRef: "org_foreign" },
    { projectRef: "prj_foreign" },
    { scopeKind: "PROJECT" as const },
    { version: 0 },
  ])(
    "старое/чужое свидетельство не становится current rejection %j",
    async (change) => {
      const value = artifact({ admissionVerdict: "REJECTED", ...change });
      expect(currentRoleImageAdmissionRejected(recipe, build, value)).toBe(
        false,
      );
      expect(await summary(value, true)).not.toContain(
        'class="admission-rejection"',
      );
      expect(await summary(value, true)).not.toContain(
        'class="admission-closed"',
      );
    },
  );
});
describe("публичное состояние образа помощника", () => {
  it.each([
    "ADMISSION_WORKER_FAILED",
    "ADMISSION_LEASE_EXPIRED",
    "ADMISSION_EVIDENCE_ENTRY_EXCEEDS_BOUND",
    "ADMISSION_EVIDENCE_EXCEEDS_BOUND",
  ] as const)(
    "показывает авторитетный технический отказ %s отдельно от verdict",
    async (errorCode) => {
      for (const scopeKind of ["ORGANIZATION", "PROJECT"] as const) {
        recipe.scopeKind = scopeKind;
        recipe.projectRef = scopeKind === "PROJECT" ? "project_synthetic" : "";
        build.scopeKind = scopeKind;
        build.projectRef = recipe.projectRef;
        for (const locale of ["ru", "en"] as const) {
          i18n.global.locale.value = locale;
          const failure = imageAdmissionFailureFixture(recipe, build, {
            errorCode,
          });
          const html = await summary(undefined, true, failure);
          const start = html.indexOf('class="admission-failure"');
          expect(start).toBeGreaterThan(0);
          const notice = html.slice(start, html.indexOf("</section>", start));
          expect(notice).toContain('role="alert"');
          expect(notice).toContain(
            locale === "ru"
              ? "Проверка допуска завершилась с ошибкой"
              : "Image admission check failed",
          );
          expect(notice.slice(0, notice.indexOf("<details"))).not.toContain(
            errorCode,
          );
          expect(notice).toMatch(new RegExp(`<code[^>]*>${errorCode}</code>`));
          expect(notice).not.toMatch(/<details[^>]*\sopen(?:[\s=>])/);
          expect(html).not.toContain('data-state="REJECTED"');
          const lifecycle = html.slice(
            html.indexOf('class="image-lifecycle"'),
            html.indexOf('class="editor-layout"'),
          );
          expect(lifecycle).toContain(
            locale === "ru" ? "Сборка завершена" : "Build completed",
          );
          expect(lifecycle).toContain('data-state="FAILED"');
          expect(lifecycle).not.toContain(
            locale === "ru" ? "Ожидает проверки" : "Pending review",
          );
        }
      }
    },
  );
  it("не переносит старый отказ на новый build, attempt, generation или owner", async () => {
    const exact = imageAdmissionFailureFixture(recipe, build);
    expect(currentRoleImageAdmissionFailure(recipe, build, exact)).toBe(exact);
    for (const change of [
      { imageArtifactRef: "" },
      { version: 0 },
      { version: 1.5 },
      { recipeRef: "imgrec_foreign" },
      { recipeGeneration: 0 },
      { buildRef: "imgbld_old" },
      { buildAttempt: 0 },
      { organizationRef: "org_foreign" },
      { projectRef: "project_foreign" },
      { scopeKind: "PROJECT" },
      { state: "REJECTED" },
      { errorCode: "UNKNOWN_PRIVATE_CODE" },
    ]) {
      const foreign = { ...exact, ...change } as RoleImageAdmissionFailure;
      expect(
        currentRoleImageAdmissionFailure(recipe, build, foreign),
      ).toBeUndefined();
      expect(() =>
        assertRoleImageAdmissionFailure({
          recipe,
          builds: [build],
          admissionFailure: foreign,
        }),
      ).toThrow("failure identity");
      expect(await summary(undefined, true, foreign)).not.toContain(
        'class="admission-failure"',
      );
    }
    expect(
      currentRoleImageAdmissionFailure(
        recipe,
        { ...build, stage: "QUEUED" },
        exact,
      ),
    ).toBeUndefined();
    expect(
      currentRoleImageAdmissionFailure(
        { ...recipe, generation: 2 },
        build,
        exact,
      ),
    ).toBeUndefined();
    expect(() =>
      assertRoleImageAdmissionFailure({
        recipe,
        builds: [build],
        admissionFailure: exact,
        promotionCandidate: artifact(),
      }),
    ).toThrow();
  });
  it("старый опубликованный artifact не скрывает отказ новой сборки", async () => {
    recipe.promotedImageReady = true;
    const html = await summary(
      artifact({ buildRef: "imgbld_previous", recipeGeneration: 0 }),
      true,
      imageAdmissionFailureFixture(recipe, build),
    );
    expect(html).toContain('class="admission-failure"');
    const header = html.slice(
      html.indexOf('class="panel image-summary"'),
      html.indexOf("</section>"),
    );
    expect(header).toContain('data-state="FAILED"');
    expect(header).not.toContain('data-state="PROMOTED"');
  });
  it("называет ORGANIZATION образ помощником без name heuristic", async () => {
    recipe.name = "Среда аналитика";
    expect(await summary()).toContain("Образ помощника");
  });
  it("не угадывает PROJECT assistant по имени или managed lineage", async () => {
    recipe.scopeKind = "PROJECT";
    recipe.projectRef = "project_synthetic";
    recipe.managedLineage = {
      origin: "MANAGED",
      managedBy: "UI",
      sourceRef: "assistant",
      sourceRevision: "",
    };
    expect(await summary()).toContain("Образ ИИ-сотрудника");
  });
  it("COMPLETED без owner admission не обещает готовый образ", async () => {
    const html = await summary();
    expect(html).toContain("Ожидает допуска");
    expect(html).not.toContain("Готово");
    expect(html).not.toContain('data-state="PROMOTED"');
  });
  it("сохраняет completed build и 100% отдельно от допуска", async () => {
    const html = await summary(undefined, true);
    const lifecycle = html.slice(
      html.indexOf('class="image-lifecycle"'),
      html.indexOf('class="editor-layout"'),
    );
    expect(lifecycle).toContain("Сборка завершена");
    expect(lifecycle).toContain("100% ·");
    expect(lifecycle).not.toContain(">Готово<");
    expect(lifecycle.match(/Сборка завершена/g)).toHaveLength(1);
    expect(lifecycle.match(/Ожидает проверки/g)).toHaveLength(2);
  });
  it("допущенный но неопубликованный образ ожидает публикации", async () => {
    const html = await summary(artifact());
    expect(html).toContain("Ожидает публикации");
    expect(html).not.toContain("Готово");
  });
  it("отклонённый owner admission явно показывает отказ", async () => {
    const html = await summary(artifact({ admissionVerdict: "REJECTED" }));
    expect(html).toContain("Допуск отклонён");
    expect(html).toContain('data-state="REJECTED"');
  });
  it.each([
    { admissionVerdict: "REJECTED", promotionState: "PENDING" },
    { admissionVerdict: "ACCEPTED", promotionState: "REJECTED" },
    { admissionVerdict: "REJECTED", promotionState: "REJECTED" },
  ] as const)(
    "публикация текущего отклонённого образа явно заблокирована %o",
    async (state) => {
      for (const locale of ["ru", "en"] as const) {
        i18n.global.locale.value = locale;
        const html = await summary(artifact(state), true);
        const lifecycle = html.slice(
          html.indexOf('class="image-lifecycle"'),
          html.indexOf('class="editor-layout"'),
        );
        const promotion = lifecycle.slice(lifecycle.lastIndexOf("<article"));
        expect(promotion).toContain(
          locale === "ru"
            ? "Заблокирована допуском"
            : "Blocked by image admission",
        );
        expect(promotion).toContain('data-state="REJECTED"');
        expect(promotion).not.toContain(
          locale === "ru" ? "Ожидает проверки" : "Pending review",
        );
      }
    },
  );
  it("не переносит отказ предыдущего artifact/generation на текущую публикацию", async () => {
    for (const stale of [
      { buildRef: "build_previous" },
      { recipeGeneration: 0 },
    ]) {
      const html = await summary(
        artifact({
          ...stale,
          admissionVerdict: "REJECTED",
          promotionState: "REJECTED",
        }),
        true,
      );
      const lifecycle = html.slice(
        html.indexOf('class="image-lifecycle"'),
        html.indexOf('class="editor-layout"'),
      );
      const promotion = lifecycle.slice(lifecycle.lastIndexOf("<article"));
      expect(promotion).toContain("Ожидает проверки");
      expect(promotion).not.toContain("Заблокирована допуском");
    }
  });
  it("старый artifact не доказывает admission новой сборки", async () => {
    expect(
      await summary(
        artifact({ buildRef: "build_previous", recipeGeneration: 0 }),
      ),
    ).toContain("Ожидает допуска");
  });
  it("сворачивает полные digest в технические сведения, не скрывая verdict", async () => {
    const value = artifact({ admissionVerdict: "REJECTED" });
    const html = await summary(value, true);
    const card = html.slice(
      html.indexOf('class="panel artifact-card"'),
      html.indexOf("</section>", html.indexOf('class="panel artifact-card"')),
    );
    const detailsStart = card.indexOf("<details");
    expect(detailsStart).toBeGreaterThan(0);
    expect(card.slice(0, detailsStart)).toContain('data-state="REJECTED"');
    expect(card).toMatch(/<summary[^>]*>Технические сведения<\/summary>/);
    expect(card).not.toMatch(/<details[^>]*\sopen(?:[\s=>])/);
    const details = card.slice(detailsStart, card.indexOf("</details>"));
    expect(details).toContain(value.manifestDigest);
    expect(details).toContain(value.provenanceSha256);
  });
  it("допуск прежнего поколения не переносится на изменённый рецепт", async () => {
    recipe.generation = 2;
    expect(await summary(artifact({ recipeGeneration: 1 }))).toContain(
      "Ожидает допуска",
    );
  });
  it("PROMOTED artifact без owner readiness ещё не объявляет публикацию", async () => {
    const html = await summary(artifact({ promotionState: "PROMOTED" }));
    expect(html).toContain("Ожидает публикации");
    expect(html).not.toContain('data-state="PROMOTED"');
  });
  it("после перезагрузки показывает подтверждённую публикацию в сведениях об образе", async () => {
    recipe.promotedImageReady = true;
    recipe.activeImageArtifactRef = "artifact_synthetic";
    const html = await summary(
      artifact({ promotionState: "PROMOTED", promotionRequested: true }),
      true,
    );
    const start = html.indexOf('class="panel artifact-card"');
    expect(start).toBeGreaterThan(0);
    const card = html.slice(start, html.indexOf("</section>", start));
    expect(card).toContain('data-state="PROMOTED"');
    expect(card).not.toContain(i18n.global.t("roleImages.noPromotedArtifact"));
    expect(html).not.toContain("Ожидает проверки");
    expect(html).not.toContain("Опубликовать образ");
  });
  it("только authoritative promoted readback показывает публикацию", async () => {
    recipe.promotedImageReady = true;
    recipe.activeImageArtifactRef = "artifact_synthetic";
    const html = await summary(artifact({ promotionState: "PROMOTED" }));
    expect(html).toContain("Опубликован");
    expect(html).toContain('data-state="PROMOTED"');
  });
  it("сохраняет архив и активный build lifecycle", async () => {
    recipe.state = "ARCHIVED";
    recipe.nextActions.push("RESTORE");
    const archived = await summary();
    expect(archived).toContain('data-state="ARCHIVED"');
    expect(archived).toContain("Восстановить и собрать");
    recipe.state = "ACTIVE";
    recipe.nextActions = ["OPEN"];
    build.stage = "SOLVING";
    expect(await summary()).toContain('data-state="SOLVING"');
  });
});
