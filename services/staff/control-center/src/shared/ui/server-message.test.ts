import { describe, expect, it, vi } from "vitest";
import { createSSRApp, h } from "vue";
import { renderToString } from "vue/server-renderer";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
import { i18n } from "@/app/i18n";
import SafeSummary from "./SafeSummary.vue";
import SafeMarkdown from "./SafeMarkdown.vue";
import SafeStructuredData from "./SafeStructuredData.vue";
import { serverMessageKey } from "./server-message";
describe("Closed server message keys", () => {
  it.each(["ru", "en"] as const)(
    "показывает понятную причину нехватки памяти в %s",
    async (locale) => {
      i18n.global.locale.value = locale;
      const content = "i18n:RUNTIME_MEMORY_EXHAUSTED";
      const app = createSSRApp({ render: () => h(SafeSummary, { content }) });
      app.use(i18n);
      const html = await renderToString(app);
      expect(html).toContain(
        locale === "ru"
          ? "Исполнителю не хватило памяти"
          : "The executor ran out of memory",
      );
      expect(html).not.toContain("i18n:");
      expect(html).not.toContain("RUNTIME_MEMORY_EXHAUSTED");
      i18n.global.locale.value = "ru";
    },
  );
  it.each(["ru", "en"] as const)(
    "различает отказ входных файлов и неизвестную init-причину в %s",
    async (locale) => {
      i18n.global.locale.value = locale;
      try {
        const app = createSSRApp({
          render: () =>
            h("main", [
              h(SafeSummary, {
                content:
                  "i18n:RUNTIME_INIT_ARTIFACT_TRANSFER_AUTHORITY_REJECTED",
              }),
              h(SafeMarkdown, { content: "i18n:RUNTIME_INIT_UNKNOWN_UNKNOWN" }),
            ]),
        });
        app.use(i18n);
        const html = await renderToString(app);
        expect(html).toContain(
          locale === "ru"
            ? "Доступ к источнику отклонён."
            : "Source access was denied.",
        );
        expect(html).toContain(
          locale === "ru" ? "Причина неизвестна." : "The cause is unknown.",
        );
        expect(html).not.toContain("i18n:");
        expect(html).not.toContain("RUNTIME_INIT_");
        expect(html).not.toContain("serverMessages.unsupported");
      } finally {
        i18n.global.locale.value = "ru";
      }
    },
  );

  it.each([
    ["ru", "WORKFLOW_REJECTED", "Результат этапа отклонён"],
    ["en", "WORKFLOW_REJECTED", "The step result was rejected"],
    ["ru", "RUNTIME_WORKSPACE_INVALID", "рабочую папку"],
    ["en", "RUNTIME_WORKSPACE_INVALID", "workspace"],
    ["ru", "RUNTIME_RESULT_INVALID", "результат работы"],
    ["en", "RUNTIME_RESULT_INVALID", "the result"],
    ["ru", "RUNTIME_WORKLOAD_EXITED", "Исполнитель завершил работу с ошибкой"],
    ["en", "RUNTIME_WORKLOAD_EXITED", "The worker exited with an error"],
    ["ru", "RUNTIME_INTERRUPTED", "Исполнение прервано"],
    ["en", "RUNTIME_INTERRUPTED", "Execution was interrupted"],
    ["ru", "RUNTIME_TEMP_STORAGE_EXHAUSTED", "лимит временного диска"],
    ["en", "RUNTIME_TEMP_STORAGE_EXHAUSTED", "temporary storage limit"],
    ["ru", "RUNTIME_ENVIRONMENT_EVICTED", "Окружение исполнения выселено"],
    [
      "en",
      "RUNTIME_ENVIRONMENT_EVICTED",
      "The execution environment was evicted",
    ],
  ] as const)(
    "показывает закрытую диагностику %s/%s",
    async (locale, token, expected) => {
      i18n.global.locale.value = locale;
      const app = createSSRApp({
        render: () => h(SafeSummary, { content: `i18n:${token}` }),
      });
      app.use(i18n);
      const html = await renderToString(app);
      expect(html).toContain(expected);
      expect(html).not.toContain(token);
      expect(html).not.toContain("i18n:");
      expect(html).not.toContain("provider");
      i18n.global.locale.value = "ru";
    },
  );
  it("сохраняет literal intent без перевода токенов, статусов и скрытия похожих refs", async () => {
    const app = createSSRApp({
      render: () =>
        h(SafeStructuredData, {
          literal: true,
          value: {
            fields: [
              { key: "title", value: "i18n:INTERACTION_AUTHORITY_CHANGED" },
              { key: "body", value: "agt_literal123" },
            ],
            state: "READY",
            enabled: false,
          },
        }),
    });
    app.use(i18n);
    const html = await renderToString(app);
    expect(html).toContain("i18n:INTERACTION_AUTHORITY_CHANGED");
    expect(html).toContain("agt_literal123");
    expect(html).toContain("READY");
    expect(html).toContain("false");
    expect(html).not.toContain("status-badge");
  });
  it.each(["ru", "en"] as const)(
    "не раскрывает неизвестный server token в %s",
    async (locale) => {
      i18n.global.locale.value = locale;
      const content = "i18n:UNKNOWN_FUTURE_SERVER_MESSAGE";
      const app = createSSRApp({
        render: () =>
          h("main", [
            h(SafeSummary, { content }),
            h(SafeMarkdown, { content }),
            h(SafeStructuredData, { value: { message: content } }),
            h(SafeSummary, { content: "Owner content i18n:UNKNOWN" }),
          ]),
      });
      app.use(i18n);
      const html = await renderToString(app);
      expect(
        html.split(i18n.global.t("serverMessages.unsupported")),
      ).toHaveLength(4);
      expect(html).not.toContain(content);
      expect(html).toContain("Owner content i18n:UNKNOWN");
      i18n.global.locale.value = "ru";
    },
  );
  it.each(["ru", "en"] as const)(
    "переводит generic result до обработки markdown в %s",
    async (locale) => {
      i18n.global.locale.value = locale;
      const content = "i18n:INTERACTION_DELIVERY_APPROVAL_REQUIRED";
      const app = createSSRApp({
        render: () =>
          h("main", [
            h(SafeSummary, { content }),
            h(SafeMarkdown, { content }),
            h(SafeStructuredData, { value: { message: content } }),
          ]),
      });
      app.use(i18n);
      const html = await renderToString(app);
      const translated = i18n.global.t(
        "serverMessages.INTERACTION_DELIVERY_APPROVAL_REQUIRED",
      );
      expect(html.split(translated)).toHaveLength(4);
      expect(html).not.toContain("i18n:");
      i18n.global.locale.value = "ru";
    },
  );
  it.each([
    "GATE_CONSEQUENCE_CONTINUE",
    "GATE_CONSEQUENCE_EXTERNAL_EFFECT",
    "GATE_CONSEQUENCE_REJECT_RUN",
    "GATE_CONSEQUENCE_REJECT_EFFECT",
    "GATE_CONSEQUENCE_CANCEL_RUN",
    "GATE_CONSEQUENCE_CANCEL_EFFECT",
    "GATE_CONSEQUENCE_REQUEST_CHANGES",
    "INTERACTION_AUTHORITY_CHANGED",
    "INTERACTION_DELIVERY_GATE_TITLE",
    "INTERACTION_DELIVERY_GATE_PROMPT",
    "INTERACTION_DELIVERY_APPROVAL_REQUIRED",
  ])("переводит только явный серверный префикс %s", (key) => {
    expect(serverMessageKey(`i18n:${key}`)).toBe(`serverMessages.${key}`);
    expect(serverMessageKey(key)).toBeUndefined();
  });
  it.each([
    "i18n:common.delete",
    "i18n:UNKNOWN",
    "Owner content i18n:INTERACTION_DELIVERY_GATE_TITLE",
  ])("сохраняет произвольный текст %s", (value) => {
    expect(serverMessageKey(value)).toBeUndefined();
  });
});
