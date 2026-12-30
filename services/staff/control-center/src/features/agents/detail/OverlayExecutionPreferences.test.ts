import {
  createSSRApp,
  defineComponent,
  reactive,
  ssrContextKey,
  type SetupContext,
} from "vue";
import { renderToString } from "@vue/server-renderer";
import { afterEach, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { overlaySchemaFixture as schema } from "@/test-utils/runtime-catalog-fixture";
import type { ConfigOverlaySchema } from "@/shared/api/generated/openapi/types.gen";
import { parse } from "smol-toml";
import Component from "./OverlayExecutionPreferences.vue";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
const disposers: (() => void)[] = [];
afterEach(() => {
  for (const dispose of disposers.splice(0)) dispose();
});
function mount(content: string, disabled = false, config = schema) {
  const props = reactive({
    content,
    publishedContent: "",
    schema: config,
    disabled,
    hideThinkingBudget: false,
  });
  const changes: string[] = [];
  let state!: { change(key: string, event: Event): void };
  const renderer = createNoopRenderer();
  const app = renderer
    .createApp(
      defineComponent({
        setup(_, context) {
          state = (
            Component as unknown as {
              setup(props: object, context: SetupContext): typeof state;
            }
          ).setup(props, {
            ...context,
            emit: (_name: string, value: string) => {
              changes.push(value);
              props.content = value;
            },
          });
          return () => null;
        },
      }),
    )
    .use(i18n);
  app.provide(ssrContextKey, {});
  app.mount({});
  disposers.push(() => app.unmount());
  function change(key: string, value: string, badInput = false) {
    const event = new Event("change");
    Object.defineProperty(event, "target", {
      value: { value, validity: { badInput } },
    });
    state.change(key, event);
  }
  return { props, changes, change };
}
it("публикует редактируемый TOML только через существующее событие черновика", () => {
  const editor = mount(
    'model_reasoning_effort = "high"\n[context]\nprune = false',
  );
  editor.change("cache.no_reuse", "true");
  expect(editor.changes).toHaveLength(1);
  expect(parse(editor.props.content)).toEqual({
    model_reasoning_effort: "high",
    context: { prune: false },
    cache: { no_reuse: true },
  });
  editor.change("cache.no_reuse", "");
  expect(parse(editor.props.content).cache).toEqual({});
});
it("не меняет readonly документ и не нормализует запрещённые поля", () => {
  const locked = mount("", true);
  locked.change("context.prune", "false");
  expect(locked.changes).toEqual([]);
  const bad = mount('cache.qualification = "SUPPORTED"');
  bad.change("cache.no_reuse", "true");
  expect(bad.changes).toEqual([]);
});
it("показывает семь настроек, наследование и предупреждение о гарантиях", async () => {
  const html = await renderToString(
    createSSRApp(Component, {
      content: "",
      publishedContent: "",
      schema,
      disabled: true,
    }).use(i18n),
  );
  expect(html.match(/<select\b/g) ?? []).toHaveLength(7);
  expect(html).toContain("disabled");
  expect(html).toContain("Из настройки маршрута");
  expect(html).toContain(
    "Провайдер может продолжать кеширование и без подсказок.",
  );
  expect(html).toContain("Опубликовано с наследованием");
  expect(html).toContain("Сбросить к настройке маршрута");
  expect(html).not.toContain("web_search");
});

it("окно показывает requested/inherit и не публикует invalid DOM number как inherit", async () => {
  const editor = mount("");
  editor.change("context.window_tokens", "16384");
  expect(parse(editor.props.content)).toEqual({
    context: { window_tokens: 16384 },
  });
  for (const invalid of ["NaN", "Infinity", "1e4", "1.5", "9007199254740993"]) {
    editor.change("context.window_tokens", invalid);
    expect(editor.changes).toHaveLength(1);
  }
  editor.change("context.window_tokens", "", true);
  expect(editor.changes).toHaveLength(1);
  editor.change("context.window_tokens", "");
  expect(parse(editor.props.content)).toEqual({ context: {} });
  const html = await renderToString(
    createSSRApp(Component, {
      content: "",
      publishedContent: "",
      schema,
      disabled: false,
    }).use(i18n),
  );
  expect(html).toContain('type="text"');
  expect(html).toContain('data-minimum="2049"');
  expect(html).toContain('data-maximum="32768"');
  expect(html).toContain("32768");
});

const thinkingBudgetKey = "model_thinking_budget_tokens";
const thinkingBudgetSchema: ConfigOverlaySchema = {
  ...schema,
  fields: [
    ...schema.fields,
    {
      key: thinkingBudgetKey,
      valueType: "integer",
      allowedValues: [],
      defaultValue: "4096",
      description: "Бюджет Anthropic Messages",
      completion: `${thinkingBudgetKey} = `,
      hover: "Наследование профиля подключения",
      minimum: 1024,
      maximum: 4096,
    },
  ],
};

it("бюджет использует серверные границы и сброс удаляет только его из черновика", async () => {
  const editor = mount("[context]\nprune = false", false, thinkingBudgetSchema);
  editor.change(thinkingBudgetKey, "1024");
  expect(parse(editor.props.content)).toEqual({
    model_thinking_budget_tokens: 1024,
    context: { prune: false },
  });
  editor.change(thinkingBudgetKey, "4096");
  expect(parse(editor.props.content).model_thinking_budget_tokens).toBe(4096);
  for (const invalid of ["1023", "4097", "1e4", "1024.5"]) {
    editor.change(thinkingBudgetKey, invalid);
    expect(editor.changes).toHaveLength(2);
  }
  editor.change(thinkingBudgetKey, "");
  expect(parse(editor.props.content)).toEqual({ context: { prune: false } });

  const html = await renderToString(
    createSSRApp(Component, {
      ...editor.props,
      publishedContent: `${thinkingBudgetKey} = 2048`,
    }).use(i18n),
  );
  expect(html).toContain("Бюджет рассуждений");
  expect(html).toContain('data-minimum="1024"');
  expect(html).toContain('data-maximum="4096"');
  expect(html).toContain("Допустимый бюджет в токенах — от 1024 до 4096.");
  expect(html).toContain("Из профиля подключения · 4096 токенов");
  expect(html).toContain("Опубликовано · 2048 токенов");
});

it("бюджет недоступен без утверждённых границ или при смене подключения", async () => {
  const unavailable = mount("");
  unavailable.change(thinkingBudgetKey, "2048");
  expect(unavailable.changes).toEqual([]);
  const pending = mount("", false, thinkingBudgetSchema);
  pending.props.hideThinkingBudget = true;
  pending.change(thinkingBudgetKey, "2048");
  expect(pending.changes).toEqual([]);
  const html = await renderToString(
    createSSRApp(Component, pending.props).use(i18n),
  );
  expect(html).not.toContain("Бюджет рассуждений");
  pending.props.content = `${thinkingBudgetKey} = 2048`;
  const withOverride = await renderToString(
    createSSRApp(Component, pending.props).use(i18n),
  );
  expect(withOverride).toContain(
    "Сбросьте прежний бюджет перед сменой модели или профиля.",
  );
  pending.change(thinkingBudgetKey, "");
  expect(parse(pending.props.content)).toEqual({});
});

it("показывает окно опубликованной модели и не предлагает два поля для одной настройки", async () => {
  const localSelection = "opencode-local/team/model.1";
  const config: ConfigOverlaySchema = {
    ...schema,
    fields: [
      ...schema.fields,
      {
        key: "context.local_windows",
        valueType: "integer",
        minimum: 1025,
        maximum: 2000000,
        defaultValue: "8192",
        description: "",
        completion: "",
        hover: "",
        allowedValues: [],
      },
    ],
  };
  const html = await renderToString(
    createSSRApp(Component, {
      content:
        '[context.local_windows]\n"opencode-local/team/model.1" = 262144',
      publishedContent: "",
      schema: config,
      disabled: false,
      localSelection,
    }).use(i18n),
  );
  expect(html).toContain(localSelection);
  expect(html).toContain("Окно локальной модели");
  expect(html).toContain('value="262144"');
  expect(html).not.toContain("context.window_tokens");
});
