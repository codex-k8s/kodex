import { createSSRApp, h } from "vue";
import { createI18n } from "vue-i18n";
import { createMemoryHistory, createRouter } from "vue-router";
import { renderToString } from "@vue/server-renderer";
import { describe, expect, it } from "vitest";

import AgentCatalog from "./AgentCatalog.vue";
import type { Agent } from "@/shared/api/generated/openapi/types.gen";

const agent: Agent = {
  ref: "agent_sales",
  version: 1,
  projectRef: "project_sales",
  name: "Аналитик продаж",
  purpose: "Проверяет обращения",
  roleDescription: "Работает с фактами",
  state: "READY",
  enabled: true,
  system: false,
  runtimeRef: "runtime_standard",
  runtimeName: "Стандартный runtime",
  runtimeReady: true,
  capabilities: [],
  integrations: [],
  knowledgeArtifactRefs: [],
  updatedAt: "2026-08-30T10:00:00Z",
  nextActions: [],
};

async function renderCatalog(agents: Agent[]) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/:pathMatch(.*)*", component: { render: () => null } }],
  });
  await router.push("/");
  await router.isReady();
  const app = createSSRApp({
    render: () =>
      h(AgentCatalog, {
        agents,
        projectRef: "project_sales",
        query: "аналитик",
        pageSize: 20,
        nextPageToken: "next",
        loadingMore: false,
      }),
  });
  app.use(router);
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          agents: {
            title: "ИИ-сотрудники",
            catalogSearch: "Поиск сотрудников",
            catalogSearchPlaceholder: "Найти сотрудника",
            catalogClearSearch: "Очистить поиск",
            catalogLoaded: "Загружено: {count}",
            catalogLoadMore: "Загрузить ещё",
            catalogLoadingMore: "Загрузка",
            catalogView: "Вид",
            catalogGrid: "Карточки",
            catalogTable: "Таблица",
            currentActivity: "Сейчас",
          },
          common: { empty: "Пусто", open: "Открыть", unknownStatus: "—" },
          states: { READY: "Готов" },
        },
      },
    }),
  );

  return renderToString(app);
}

describe("AgentCatalog", () => {
  it("сохраняет сквозные номера и все строки при разбиении длинной таблицы", async () => {
    const agents = Array.from({ length: 103 }, (_, index) => ({
      ...agent,
      ref: `agent_${String(index)}`,
      name: `Сотрудник ${String(index).padStart(3, "0")}`,
    }));
    const html = await renderCatalog(agents);
    expect(html.match(/<tbody\b/g)).toHaveLength(4);
    const indices = Array.from(
      html.matchAll(/aria-rowindex="(\d+)"/g),
      (match) => Number(match[1]),
    );
    expect(indices).toEqual(agents.map((_, index) => index + 2));
    const links = Array.from(
      html.matchAll(/href="\/projects\/project_sales\/agents\/(agent_\d+)"/g),
      (match) => match[1],
    );
    expect([...new Set(links)]).toEqual(agents.map((item) => item.ref));
  });

  it("показывает серверный query и метку подгрузки при прокрутке", async () => {
    const html = await renderCatalog([agent]);
    expect(html).toContain('value="аналитик"');
    expect(html).toContain("Загружено: 1");
    expect(html).not.toContain("Загрузить ещё");
    expect(html).toContain("agent-catalog__pagination");
    expect(html).not.toContain("agent-catalog__filter");
  });
});
