import { createSSRApp, defineComponent, h, type VNode } from "vue";
import { createI18n } from "vue-i18n";
import { renderToString } from "@vue/server-renderer";
import { describe, it, expect, vi } from "vitest";
import type { AutomationEvent } from "@/shared/api/generated/openapi/types.gen";
import { eventRuleMessages } from "./messages";
import RuleSigningDialog from "./RuleSigningDialog.vue";
import EventLog from "./EventLog.vue";
import RuleEditor from "./RuleEditor.vue";
import { newRule } from "./form";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
function html(render: () => VNode) {
  const app = createSSRApp({ render });
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          common: {
            cancel: "Отмена",
            close: "Закрыть",
            advanced: "Показать ещё",
            name: "Имя",
            unknownStatus: "Неизвестно",
          },
          eventRules: eventRuleMessages.ru,
          automations: { chooseTarget: "Выберите цель" },
          states: {
            SUCCEEDED: "Выполнено",
            FAILED: "Ошибка",
            CANCELLED: "Отменено",
          },
        },
      },
    }),
  );
  app.component(
    "RouterLink",
    defineComponent({
      props: ["to"],
      render() {
        return h("a", this.$slots.default?.());
      },
    }),
  );
  return renderToString(app);
}
describe("Автоматизация событий", () => {
  it("для ротации запрашивает новые значения в скрытых полях", async () => {
    const view = await html(() =>
      h(RuleSigningDialog, {
        mode: "OUTGOING",
        initial: {
          authScheme: "HMAC_SHA256_BEARER",
          origin: "https://reports.test",
          name: "Отчёты",
          path: "/daily",
          idempotent: true,
        },
        busy: false,
        submit: async () => {},
      }),
    );
    const fields = view.match(/<input[^>]*type="password"[^>]*>/g);
    expect(fields).toHaveLength(2);
    for (const field of fields ?? []) {
      expect(field).not.toContain("value=");
      expect(field).toContain('autocomplete="new-password"');
    }
  });
  it("входящий ключ не запрашивает данные получателя", async () => {
    const view = await html(() =>
      h(RuleSigningDialog, {
        mode: "INCOMING",
        title: "Заявки",
        busy: false,
        submit: async () => {},
      }),
    );
    expect(view.match(/type="password"/g)).toHaveLength(1);
    expect(view).not.toContain(eventRuleMessages.ru.origin);
  });
  it("показывает форму цепочки с опубликованной целью и без чтения секретов", async () => {
    const initial = newRule();
    initial.name = "Цепочка";
    initial.source = "RUN_FINISHED";
    const view = await html(() =>
      h(RuleEditor, {
        projectRef: "project_report",
        initial,
        busy: false,
        recipients: [],
        preview: () => Promise.resolve([]),
      }),
    );
    expect(view).toContain("Цепочка");
    expect(view).toContain(eventRuleMessages.ru.sourceTarget);
    expect(view).not.toContain('type="password"');
    expect(view).not.toContain("eventRules.");
  });
  it.each([true, false])(
    "ограничивает команды и показывает результат попытки, управление %s",
    async (allowed) => {
      const event: AutomationEvent = {
        ref: "event_test",
        version: 2,
        ruleRef: "rule_test",
        revision: 1,
        eventType: "ticket",
        state: "FAILED",
        reason: "",
        parentRunRef: "run_parent",
        nextActions: ["REPROCESS"],
        createdAt: "2026-01-01T10:00:00Z",
        depth: 1,
        actions: [
          {
            ref: "action_test",
            version: 1,
            reason: "SELECTED",
            state: "FAILED",
            branchKey: "report",
            runRef: "run_child",
            attempt: 1,
            nextActions: ["RETRY"],
            attempts: [
              {
                attempt: 1,
                outcome: "FAILED",
                code: "NUMBER_PRECISION",
                httpStatus: 400,
                createdAt: "2026-01-01T10:00:00Z",
              },
            ],
          },
        ],
      };
      const view = await html(() =>
        h(EventLog, {
          busy: false,
          allowed,
          items: [event],
          rules: [],
          projectRef: "project_report",
          more: false,
        }),
      );
      expect(view).toContain("HTTP 400");
      expect(view).toContain("Передайте точное значение строкой");
      expect(view).toContain(eventRuleMessages.ru.child);
      expect(view.includes(eventRuleMessages.ru.command.RETRY)).toBe(allowed);
      expect(view.includes(eventRuleMessages.ru.command.REPROCESS)).toBe(
        allowed,
      );
      expect(view).not.toContain(eventRuleMessages.ru.command.CANCEL);
    },
  );
});
