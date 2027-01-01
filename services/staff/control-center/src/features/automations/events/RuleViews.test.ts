import { createSSRApp, defineComponent, h, type VNode } from "vue";
import { createI18n } from "vue-i18n";
import { renderToString } from "@vue/server-renderer";
import { describe, it, expect, vi } from "vitest";
import type { AutomationEvent } from "@/shared/api/generated/openapi/types.gen";
import { keepEventFocus } from "./history";
import { eventRuleMessages } from "./messages";
import RuleSigningDialog from "./RuleSigningDialog.vue";
import EventLog from "./EventLog.vue";
import RuleEditor from "./RuleEditor.vue";
import { newBranch, newField, newRule, previewReasons } from "./form";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
function html(render: () => VNode, locale: "ru" | "en" = "ru") {
  const app = createSSRApp({ render });
  app.use(
    createI18n({
      legacy: false,
      locale,
      fallbackLocale: false,
      messages: {
        en: {
          common: { advanced: "Show more", unknownStatus: "Unknown" },
          eventRules: eventRuleMessages.en,
        },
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
  it("подписывает точный ключ в сопоставлении названием поля выбранного процесса", async () => {
    const initial = newRule();
    const branch = newBranch("main");
    initial.branches = [branch];
    branch.kind = "WORKFLOW";
    branch.target = {
      type: "WORKFLOW",
      ref: "workflow_form",
      name: "Заявка",
      version: 3,
      inputs: [
        {
          key: "field-12",
          label: "Номер заявки",
          type: "STRING",
          required: true,
        },
        {
          key: "field-1",
          label: "Адрес <офиса>",
          type: "STRING",
          required: true,
        },
      ],
    };
    branch.fields = ["field-1", "field-123"].map((key) => ({
      ...newField(),
      key,
    }));
    const view = await html(() =>
      h(RuleEditor, {
        projectRef: "project_report",
        initial,
        busy: false,
        recipients: [],
        preview: () => Promise.resolve([]),
      }),
    );
    const rows = view.split('class="rule-field"');
    expect(rows).toHaveLength(3);
    expect(rows[1]).toContain("Адрес &lt;офиса&gt;");
    expect(rows[1]).toContain('value="field-1"');
    expect(rows[1]).not.toContain("Номер заявки");
    expect(rows[2]).toContain('value="field-123"');
    expect(rows[2]).not.toContain("Номер заявки");
    expect(rows[2]).not.toContain("Адрес");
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
      expect(view.includes('aria-label="Повторить ветку report"')).toBe(
        allowed,
      );
      expect(view.includes(eventRuleMessages.ru.command.REPROCESS)).toBe(
        allowed,
      );
      expect(view).not.toContain(eventRuleMessages.ru.command.CANCEL);
    },
  );
});

describe("Журнал событий", () => {
  it("возвращает фокус на событие лишь при исчезновении выбранной команды", async () => {
    const row = { isConnected: true, focus: vi.fn() };
    const action = { isConnected: true, closest: () => row };
    const body = {};
    const doc = { activeElement: action as object, body };
    const focus = vi.fn();
    const log = {
      ownerDocument: doc,
      contains: () => true,
      isConnected: true,
      focus,
    } as unknown as HTMLElement;
    await keepEventFocus(log);
    expect(row.focus).not.toHaveBeenCalled();
    const removed = keepEventFocus(log);
    action.isConnected = false;
    doc.activeElement = body;
    await removed;
    expect(row.focus).toHaveBeenCalledWith({ preventScroll: true });
    doc.activeElement = action;
    const moved = keepEventFocus(log);
    doc.activeElement = {};
    await moved;
    expect(row.focus).toHaveBeenCalledOnce();
    expect(focus).not.toHaveBeenCalled();
  });

  const filtered: AutomationEvent = {
    ref: "event_webhook",
    version: 1,
    ruleRef: "rule_test",
    revision: 1,
    eventType: "ticket.unlisted",
    state: "FILTERED",
    reason: "EVENT_TYPE",
    nextActions: [],
    createdAt: "2027-01-01T10:00:00Z",
    depth: 0,
    actions: [],
  };
  const attempts = (
    [
      ["EXPIRED", 0],
      ["NOT_SENT", 0],
      ["RATE_LIMITED", 429],
      ["UNKNOWN", 503],
      ["REJECTED", 400],
    ] as const
  ).map(([outcome, httpStatus], index) => ({
    attempt: index + 1,
    outcome,
    httpStatus,
    code: `WORKFLOW_DELIVERY_${outcome}` as const,
    createdAt: filtered.createdAt,
  }));
  const deliveryReasons = attempts.map(({ code }) => code);
  function journal(locale: "ru" | "en", items: AutomationEvent[]) {
    return html(
      () =>
        h(EventLog, {
          busy: false,
          allowed: false,
          items,
          rules: [],
          projectRef: "project_report",
          more: false,
        }),
      locale,
    );
  }
  it.each(["ru", "en"] as const)(
    "показывает каждый отказ один раз и объясняет запрет перехода на другой адрес, %s",
    async (locale) => {
      const code = "WORKFLOW_DELIVERY_REJECTED";
      const view = await journal(locale, [
        {
          ...filtered,
          state: "ROUTED",
          reason: "",
          actions: [
            {
              ref: "action",
              version: 3,
              branchKey: "billing",
              state: "REJECTED",
              deliveryRef: "delivery",
              reason: code,
              attempt: 2,
              nextActions: [],
              attempts: [400, 307].map((httpStatus, index) => ({
                attempt: index + 1,
                outcome: "REJECTED",
                code,
                httpStatus,
                createdAt: filtered.createdAt,
              })),
            },
          ],
        },
      ]);
      expect(view).toContain(
        locale === "ru"
          ? "Переход по новому адресу запрещён"
          : "Following redirects is disabled",
      );
      expect(view.split(eventRuleMessages[locale].reason[code])).toHaveLength(
        2,
      );
      expect(view).toContain("HTTP 307");
      expect(view).toContain("HTTP 400");
    },
  );

  it.each(["ru", "en"] as const)(
    "отличает тестовую доставку от пользовательского типа TEST, %s",
    async (locale) => {
      const queued: AutomationEvent = {
        ...filtered,
        state: "ROUTED",
        reason: "",
        eventType: "TEST",
        actions: [
          {
            ref: "action",
            version: 1,
            branchKey: "outgoing",
            state: "QUEUED",
            deliveryRef: "delivery",
            reason: "",
            attempt: 0,
            attempts: [],
            nextActions: [],
          },
        ],
      };
      const view = await journal(locale, [
        queued,
        { ...filtered, ref: "custom", eventType: "TEST" },
        { ...filtered, ref: "markup", eventType: "<i>ticket.updated</i>" },
      ]);
      expect(view).toContain(eventRuleMessages[locale].testDelivery);
      expect(view.match(/>TEST</g)).toHaveLength(1);
      expect(view).toContain("&lt;i&gt;ticket.updated&lt;/i&gt;");
      expect(view).not.toContain("eventRules.");
    },
  );

  it.each(["ru", "en"] as const)(
    "различает фильтр типа и итога запуска, %s",
    async (locale) => {
      const view = await journal(locale, [
        filtered,
        {
          ...filtered,
          ref: "event_run",
          eventType: "FAILED",
          parentRunRef: "run_parent",
        },
        { ...filtered, ref: "event_literal", eventType: "FAILED" },
      ]);
      expect(view).toContain("ticket.unlisted");
      expect(view).toContain(
        locale === "ru"
          ? "Этот тип события не выбран в правиле"
          : "This event type is not selected in the rule",
      );
      expect(view).toContain(
        locale === "ru"
          ? "Этот итог запуска не выбран в правиле"
          : "This run outcome is not selected in the rule",
      );
      expect(view).toContain(eventRuleMessages[locale].sourceState);
      expect(view.match(/>FAILED</g)).toHaveLength(1);
      expect(view).not.toContain("EVENT_TYPE");
      expect(view).not.toContain("eventRules.");
    },
  );
  it.each(["ru", "en"] as const)(
    "объясняет решение по ветке и попытки доставки, %s",
    async (locale) => {
      const view = await journal(locale, [
        {
          ...filtered,
          state: "ROUTED",
          reason: "",
          actions: [
            {
              ref: "skip",
              version: 1,
              branchKey: "aux",
              reason: "PREVIOUS_MATCH",
              state: "SKIPPED",
              attempt: 0,
              nextActions: [],
              attempts: [],
            },
            {
              ref: "send",
              version: 6,
              branchKey: "report",
              reason: "MANUAL_RETRY",
              state: "QUEUED",
              attempt: attempts.length,
              nextActions: [],
              attempts,
            },
          ],
        },
      ]);
      for (const code of [
        "PREVIOUS_MATCH",
        "MANUAL_RETRY",
        ...deliveryReasons,
      ] as const) {
        expect(view).toContain(eventRuleMessages[locale].reason[code]);
        expect(view).not.toContain(code);
      }
      expect(view).toContain("HTTP 429");
      expect(view).toContain("HTTP 503");
      expect(view).not.toContain("HTTP 0");
      expect(view).not.toContain("eventRules.");
    },
  );
  it.each(["ru", "en"] as const)(
    "скрывает неизвестные коды разных форматов, %s",
    async (locale) => {
      const view = await journal(locale, [
        { ...filtered, reason: "UNRECOGNIZED_CODE" },
        { ...filtered, ref: "invalid", reason: "private raw error" },
      ]);
      expect(view).not.toContain("UNRECOGNIZED_CODE");
      expect(view).not.toContain("private raw error");
      expect(view).toContain(eventRuleMessages[locale].unknownReason);
    },
  );
  it("охватывает причины из правил, очереди, дочерних запусков и доставки в обеих локалях", () => {
    const known = [
      ...previewReasons,
      "EVENT_TYPE",
      "RESULT_TOO_LARGE",
      "SOURCE_CHANGED",
      "SOURCE_UNAVAILABLE",
      "INVALID_RULE",
      "TARGET_UNAVAILABLE",
      "FILES_UNAVAILABLE",
      "DESTINATION_UNAVAILABLE",
      "REVISION_RETIRED",
      "QUEUE_EXPIRED",
      "DEPTH_LIMIT",
      "DESCENDANT_LIMIT",
      "CYCLE_DETECTED",
      "CONCURRENCY_LIMIT",
      "RATE_LIMIT",
      "LAUNCH_UNAVAILABLE",
      "LAUNCH_MISMATCH",
      "LAUNCH_REJECTED",
      "TEST",
      "REPROCESS",
      "MANUAL_RETRY",
      "CANCELLED",
      "FAILED",
      "SUCCEEDED",
      ...deliveryReasons,
    ] as const;
    for (const locale of ["ru", "en"] as const) {
      const reasons = eventRuleMessages[locale].reason;
      for (const code of known) {
        expect(reasons[code]).toBeTruthy();
        expect(reasons[code]).not.toBe(code);
      }
    }
  });
});
