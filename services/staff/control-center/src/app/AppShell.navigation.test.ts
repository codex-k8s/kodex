import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { transpileModule } from "typescript";
import { runDefaultTaskTitleKey } from "@/features/workboard/model";

import { describe, expect, it } from "vitest";

const source = readFileSync(new URL("./AppShell.vue", import.meta.url), "utf8");
const bootstrapSource = readFileSync(
  new URL("../main.ts", import.meta.url),
  "utf8",
);

describe("AppShell navigation", () => {
  it("breadcrumb использует тот же PROJECT default resolver и сохраняет остальные названия", () => {
    expect(source).toContain("runName: runDisplayTitle(platform.runs[runRef])");
    const start = source.indexOf("function runDisplayTitle(");
    const end = source.indexOf("const breadcrumbs = computed", start);
    expect(start).toBeGreaterThanOrEqual(0);
    const compiled = transpileModule(source.slice(start, end), {}).outputText;
    const value = {
      title: "Команда системному помощнику",
      titleSource: "SERVER_DEFAULT" as const,
      source: "SYSTEM_ASSISTANT" as const,
      projectRef: "project_own",
      target: {
        type: "SYSTEM_ASSISTANT" as const,
        ref: "assistant_own",
        displayName: "Помощник",
        version: 1,
      },
      assistantPin: {
        scope: "PROJECT" as const,
        projectRef: "project_own",
        organizationRef: "organization_own",
        assistantRef: "assistant_own",
        profileRef: "profile_own",
        conversationRef: "conversation_own",
      },
    };
    const display = (run: Parameters<typeof runDefaultTaskTitleKey>[0]) =>
      runInNewContext(`${compiled}\nrunDisplayTitle(value);`, {
        value: run,
        runDefaultTaskTitleKey,
        t: () => "Команда помощнику проекта",
      }) as unknown;
    expect(display(value)).toBe("Команда помощнику проекта");
    for (const candidate of [
      { ...value, titleSource: "USER_EDITED" as const },
      { ...value, titleSource: "AGENT_PROPOSED" as const },
      { ...value, assistantPin: undefined },
      {
        ...value,
        assistantPin: { ...value.assistantPin, scope: "SYSTEM" as const },
      },
      {
        ...value,
        assistantPin: { ...value.assistantPin, projectRef: "project_other" },
      },
      {
        ...value,
        assistantPin: {
          ...value.assistantPin,
          assistantRef: "assistant_other",
        },
      },
    ])
      expect(display(candidate)).toBe(value.title);
  });
  it("передаёт подпись окружения из уже загруженного exact owner state без новых запросов", () => {
    const context = source.slice(
      source.indexOf("const assistantContext = computed"),
      source.indexOf("const assistantRunEvents = computed"),
    );
    expect(context).toContain("environments: runtime.environments");
    expect(context).toContain(
      "organizationRef: platform.bootstrap?.organizationRef",
    );
    expect(context).toContain(
      "runtime.loading[`environment:${route.params.environmentRef}`]",
    );
    expect(context).toContain(
      "runtime.problems[`environment:${route.params.environmentRef}`]",
    );
    expect(context).not.toContain("loadEnvironment");
    expect(context).not.toContain("allowedOperations:");
  });
  it("PROJECT configuration detail сохраняет project picker и sidebar в том же query scope", () => {
    expect(source).toContain(
      "configurationRouteProjectRef(route.name, route.params, route.query)",
    );
    expect(source.indexOf("routeProjectRef(route.params) ??")).toBeLessThan(
      source.indexOf(
        "configurationRouteProjectRef(route.name, route.params, route.query)",
      ),
    );
  });
  it("даёт глобальному поиску стабильное имя поля", () => {
    expect(source).toContain('name="global-search"');
    expect(source).toContain("useAdaptiveCursorPageSize");
    expect(source).toContain("useCursorInfiniteScroll");
    expect(source).toContain("platform.searchNextPageToken");
    expect(source).toContain("platform.loadMoreSearch(searchPageSize.value)");
  });

  it("переиспользует помощника для drawer и полного чата", () => {
    expect(source).not.toContain("assistant-entry");
    expect(source).toContain("<AssistantWorkspace");
    expect(source).toContain(':embedded="embeddedAssistant"');
    expect(source).toContain("<ChatNavigation");
  });

  it("сливает realtime-снимок помощника без повторной загрузки открытого чата", () => {
    expect(source).toContain("assistantStore.applyRealtimeSnapshot(");
    expect(source).toContain(
      'platform.realtimeSnapshot("SYSTEM_ASSISTANT", assistantStore.projectRef)',
    );
    expect(source).toContain(
      'platform.assistantRealtimeScopeKey !== (assistantStore.projectRef ?? "")',
    );
    expect(source).toContain("assistantStore.clearRealtimeState()");
    expect(source).not.toContain(
      ':refresh-revision="assistantRefreshRevision"',
    );
  });

  it("запускает realtime без catalog readback и не загружает полный каталог Проектов в оболочке", () => {
    expect(source).toContain("<RealtimeStatus");
    expect(source).toContain("router.isReady().then");
    expect(source).toContain("selectProjectRef(projectRef.value)");
    expect(source).toContain('route.name === "configuration-catalog"');
    expect(source).toContain('route.name === "onboarding"');
    expect(source).toContain("routeProjectRef(route.query)");
    expect(source).toContain("realtime.openPlatform()");
    expect(source).toContain("synchronizeSessionBootstrap(session, platform)");
    expect(
      source.indexOf("synchronizeSessionBootstrap(session, platform)"),
    ).toBeLessThan(source.indexOf("realtime.openPlatform()"));
    expect(source).not.toContain("platform.loadPendingGateCount()");
    expect(source).not.toContain("platform.loadBootstrap()");
    expect(source).not.toContain("platform.loadGates()");
    expect(source).not.toContain("platform.loadProjects()");
    expect(source).not.toContain("platform.loadProject(value)");
    expect(source).not.toContain("]).finally(() => {");
    expect(source).not.toContain("offline-banner");
    expect(source).not.toContain("location.reload");
  });

  it("не перезагружает страницу автоматически при ошибке загрузки chunk", () => {
    expect(bootstrapSource).toContain('new Event("kodex:preload-error")');
    expect(bootstrapSource).not.toContain("window.location.reload");
    expect(bootstrapSource).not.toContain("preloadRecoveryKey");
    expect(source).toContain('v-if="preloadFailed"');
    expect(source).toContain("refreshAfterPreloadFailure");
  });

  it("держит async project picker между брендом и поиском", () => {
    expect(source).not.toContain('id="sidebar-project-switcher"');
    expect(source).toContain("<ProjectPicker");
    expect(source.indexOf('class="topbar-project-picker"')).toBeLessThan(
      source.indexOf('class="global-search-wrap"'),
    );
    expect(source).toContain('class="global-search-wrap"');
  });

  it("выходит из удалённого или недоступного Проекта по авторитетному realtime-снимку", () => {
    expect(source).toContain(
      'platform.realtimeSnapshot("PROJECT", projectRef.value)?.scopeKey',
    );
    expect(source).toContain('void router.replace("/projects")');
  });
});
