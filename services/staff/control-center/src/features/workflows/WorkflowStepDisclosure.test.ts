import { renderToString } from "@vue/server-renderer";
import { createSSRApp } from "vue";
import { expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import WorkflowStepDisclosure from "./WorkflowStepDisclosure.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

it.each([
  ["ru", "Исполнитель не выбран", "Назначенный сотрудник недоступен"],
  ["en", "No performer selected", "Assigned employee is unavailable"],
] as const)(
  "различает пустое и недоступное назначение исполнителя (%s)",
  async (locale, unassigned, unavailable) => {
    const previous = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    const props = {
      open: false,
      number: 1,
      name: "",
      parallel: false,
      humanGate: false,
      needsAttention: true,
    };
    try {
      const blank = await renderToString(
        createSSRApp(WorkflowStepDisclosure, props).use(i18n),
      );
      expect(blank).toContain(unassigned);
      expect(blank).not.toContain(unavailable);

      const missing = await renderToString(
        createSSRApp(WorkflowStepDisclosure, {
          ...props,
          agentTitle: unavailable,
        }).use(i18n),
      );
      expect(missing).toContain(unavailable);
      expect(missing).not.toContain(unassigned);
    } finally {
      i18n.global.locale.value = previous;
    }
  },
);

it.each([
  [
    "ru",
    "Без зависимостей",
    "После этапа № 1",
    "После этапов № 1, 2",
    "Проверьте зависимости",
    "Последовательно",
  ],
  [
    "en",
    "No dependencies",
    "After stage 1",
    "After stages 1, 2",
    "Check dependencies",
    "Sequential",
  ],
] as const)(
  "показывает зависимости автоматического процесса вместо настроек менеджера (%s)",
  async (locale, root, one, many, invalid, sequential) => {
    const previous = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    try {
      const render = (dependsOn: unknown, parallel = false) =>
        renderToString(
          createSSRApp(WorkflowStepDisclosure, {
            number: 3,
            open: false,
            name: "Проверка",
            parallel,
            parallelGroup: 4,
            humanGate: false,
            needsAttention: false,
            dependencyPlan: { dependsOn, earlier: ["balance", "shift"] },
          }).use(i18n),
        );
      const first = await render([]);
      expect(first).toContain(root);
      expect(first).not.toContain(sequential);
      expect(await render(["balance"], true)).toContain(one);
      expect(await render(["shift", "balance"])).toContain(many);
      for (const deps of [null, ["deleted"], ["balance", "balance"], [""]])
        expect(await render(deps)).toContain(invalid);
    } finally {
      i18n.global.locale.value = previous;
    }
  },
);
