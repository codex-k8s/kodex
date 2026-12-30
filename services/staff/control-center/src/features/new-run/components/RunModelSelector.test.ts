import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type { RunModelChoice } from "@/shared/api/generated/openapi/types.gen";
import RunModelSelector from "./RunModelSelector.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const first = {
  ref: "choice_" + "b".repeat(64),
  model: "model",
  provider: "shared",
  current: false,
};
const other = { ...first, ref: "choice_" + "c".repeat(64), provider: "other" };
const second = { ...first, ref: "choice_" + "a".repeat(64) };

async function options(choices: RunModelChoice[], modelValue = "") {
  const app = createSSRApp({
    render: () =>
      h(RunModelSelector, {
        choices,
        modelValue,
        continuation: choices.some((item) => item.current),
        disabled: false,
      }),
  });
  app.use(i18n);
  const previous = i18n.global.locale.value;
  i18n.global.locale.value = "ru";
  try {
    const html = await renderToString(app);
    return [
      ...html.matchAll(/<option\b[^>]*value="([^"]*)"[^>]*>([^<]*)<\/option>/g),
    ].map(([, value, label]) => [value, label?.trim()]);
  } finally {
    i18n.global.locale.value = previous;
  }
}

it("нумерует только одинаковые подписи в порядке публикации, сохраняя значение выбора", async () => {
  expect(await options([first, other, second], second.ref)).toEqual([
    ["", "Автоматически"],
    [first.ref, "(1) model · shared"],
    [other.ref, "model · other"],
    [second.ref, "(2) model · shared"],
  ]);
});

it("сохраняет номера при переносе текущей модели в начало списка", async () => {
  expect(await options([first, { ...second, current: true }])).toEqual([
    ["", "(2) model · shared (Оставить текущую)"],
    [first.ref, "(1) model · shared"],
  ]);
  expect(await options([{ ...first, current: true }, second])).toEqual([
    ["", "(1) model · shared (Оставить текущую)"],
    [second.ref, "(2) model · shared"],
  ]);
});
