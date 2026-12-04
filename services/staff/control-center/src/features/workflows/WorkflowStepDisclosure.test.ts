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
