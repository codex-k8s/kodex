import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type { LogicalWorkSession } from "@/shared/api/generated/openapi/types.gen";
import RunChatSessions from "./RunChatSessions.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const first: LogicalWorkSession = {
  title: "Ревьюер",
  agentRef: "agent_example",
  sessionRef: "session_a",
  runRef: "run_example",
  state: "RUNNING",
  lastUsedAt: "2026-10-04T10:00:00Z",
};

function render(sessions: LogicalWorkSession[], selection?: string) {
  return renderToString(
    createSSRApp({
      render: () => h(RunChatSessions, { sessions, selection }),
    }).use(i18n),
  );
}

describe("Участники чата запуска", () => {
  it("считает сотрудника один раз и сохраняет номера сессий при изменении активности", async () => {
    const second = { ...first, sessionRef: "session_b" };
    const other = {
      ...first,
      title: "Редактор",
      agentRef: "agent_other",
      sessionRef: "session_c",
    };
    for (const sessions of [
      [first, second, other],
      [second, other, first],
    ]) {
      const html = await render(sessions, first.sessionRef);
      expect(html).toContain("Участники · 2");
      expect(html).toContain("Общий чат");
      expect(html).toContain('title="Сессия 1 · Ревьюер"');
      expect(html).toContain("Сессия 2 · Ревьюер");
      expect(html).toContain(">Редактор</option>");
    }
  });
  it("скрывает единственную сессию в общем чате и сохраняет обратный путь по прямой ссылке", async () => {
    expect(await render([first])).not.toContain("<select");
    const direct = await render([first], first.sessionRef);
    expect(direct).not.toContain("<select");
    expect(direct).toContain("Общий чат");
    expect(
      await render([first, { ...first, sessionRef: "session_b" }]),
    ).toContain("Сессия 2");
  });
  it("не показывает переключатель до получения участников", async () => {
    expect(await render([])).not.toContain("<select");
  });
});
