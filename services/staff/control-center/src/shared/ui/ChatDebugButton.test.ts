import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { expect, it, vi } from "vitest";

import { i18n } from "@/app/i18n";
import ChatDebugButton from "./ChatDebugButton.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

it.each([false, true])(
  "отражает состояние отладки %s и сохраняет название кнопки для клавиатуры",
  async (enabled) => {
    const app = createSSRApp({
      render: () => h(ChatDebugButton, { modelValue: enabled }),
    }).use(i18n);
    const html = await renderToString(app);
    expect(html).toContain('type="button"');
    expect(html).toContain(`aria-pressed="${String(enabled)}"`);
    expect(html).toContain(`aria-label="${i18n.global.t("runs.debugMode")}"`);
    expect(html).toContain("<svg");
    expect(html).not.toContain("<input");
  },
);
