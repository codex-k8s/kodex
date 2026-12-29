import { readFileSync } from "node:fs";
import { createSSRApp, h } from "vue";
import { createI18n } from "vue-i18n";
import { renderToString } from "@vue/server-renderer";
import { afterEach, describe, expect, it, vi } from "vitest";

import SafeMarkdown from "@/shared/ui/SafeMarkdown.vue";
import ChatReplyCopy from "@/shared/ui/ChatReplyCopy.vue";
import { captureSetupState } from "@/test-utils/setup-harness";

async function render(content: string, preview = false): Promise<string> {
  const app = createSSRApp({
    render: () => h(SafeMarkdown, { content, preview }),
  });
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          runs: { openSourceRun: "Открыть исходный запуск" },
          common: {
            status: "Состояние",
            result: "Результат",
            yes: "Да",
            no: "Нет",
          },
          states: {
            SUCCEEDED: "Завершён",
            NEEDS_ATTENTION: "Требует внимания",
            FAILED: "Ошибка",
            CANCELLED: "Отменён",
          },
        },
      },
    }),
  );
  return renderToString(app);
}

describe("SafeMarkdown", () => {
  it("скрывает идентификатор целиком, включая конечный дефис", async () => {
    const html = await render("Поручение run_1234567890abcdef-.");
    expect(html).toContain("Поручение —.");
    expect(html).not.toContain("—-");
  });

  it("скрывает версию и заявку процесса во всех представлениях", async () => {
    const version = "wfv_9Dw3bS7-1Mc_mUvrYPiVjOP-";
    const launch = "wlaunch_Py2bQF9gZTdAQ0TUKP3Bb8N_";
    for (const content of [
      `Запуск ${launch}, версия ${version}.`,
      `**${launch}** и \`${version}\``,
      `_${launch}_ и __${version}__`,
      "__wfv__-2bQF9gZTdAQ0TUKP3Bb8N___",
      `[${launch}](https://example.invalid/${version})`,
      `| Заявка | Версия |\n| --- | --- |\n| ${launch} | ${version} |`,
      `\`\`\`\n${version} ${launch}\n\`\`\``,
      JSON.stringify({ [version]: `Запуск ${launch}.` }),
    ]) {
      for (const preview of [true, false]) {
        const html = await render(content, preview);
        expect(html).toContain("—");
        expect(html).not.toMatch(/wfv_|wlaunch_|9Dw3bS7|2bQF9g|<a /);
      }
    }
  });

  it("не разбивает служебные ссылки курсивом внутри base64url", async () => {
    const suffix = "Py2bQF9g-_TdAQ_-UKP3Bb8N";
    const path = "/runs/run_" + suffix + "?chat=1";
    vi.stubGlobal("location", new URL("https://example.invalid"));
    try {
      const text = `См. ${path}. wlaunch_${suffix} wfv_${suffix} __wfl_${suffix}__`;
      const html = await render(text);
      expect(html).toContain(`href="${path}"`);
      expect(html).not.toMatch(/wlaunch_|wfv_|wfl_|<em/);
      expect(await render(text, true)).not.toMatch(/Py2bQF9g|TdAQ|UKP3Bb8N/);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("сохраняет артикулы и короткие обозначения процессов", async () => {
    const text = "WFV_00123456 wfv_00123456 wlaunch_00000123 SKU-2026-001";
    expect(await render(text)).toContain(text);
  });

  it("оставляет имя инструмента в сообщении и скрывает похожие идентификаторы", async () => {
    const html = await render(
      "Вызови run_workspace_tool или `run_workspace_tool`. run_workspace_tool_other run_workspace_tool-1",
    );
    expect(html.match(/run_workspace_tool/g)).toHaveLength(2);
    expect(html).toContain("Вызови run_workspace_tool");
    expect(html).toContain(">run_workspace_tool</code>");
    expect(html).not.toContain("tool_other");
    expect(html).not.toContain("tool-1");
  });

  it.each([
    ["заголовке", (text: string) => `# ${text}`],
    ["абзаце", (text: string) => text],
    ["цитате", (text: string) => `> ${text}`],
    ["маркированном списке", (text: string) => `- ${text}`],
    ["нумерованном списке", (text: string) => `1. ${text}`],
    ["заголовке таблицы", (text: string) => `| ${text} |\n| --- |\n| Строка |`],
    ["ячейке таблицы", (text: string) => `| Заголовок |\n| --- |\n| ${text} |`],
  ])(
    "одинаково экранирует текст и ограничивает ссылки в %s",
    async (_label, wrap) => {
      const html = await render(
        wrap(
          "**Жирный** _Курсив_ `a<b` <svg/onload=alert(1)> " +
            "[Внешняя](https://example.com/help) [Внутренняя](/projects/example) " +
            "[Якорь](#result) [Письмо](mailto:qa@example.invalid) " +
            "[Опасная](javascript:bad) ![Картинка](https://example.com/image.png) " +
            "[Локальная](/workspace/report.md?private=hidden) run_1234567890abcdef",
        ),
      );
      expect(html).toMatch(/<strong[^>]*>Жирный<\/strong>/);
      expect(html).toMatch(/<em[^>]*>Курсив<\/em>/);
      expect(html).toMatch(/<code[^>]*>a&lt;b<\/code>/);
      expect(html).toContain("&lt;svg/onload=alert(1)&gt;");
      expect(html).not.toContain("<svg");
      expect(html).not.toContain("<img");
      expect(html).toContain("Картинка");
      for (const [href, target] of [
        ["https://example.com/help", "_blank"],
        ["/projects/example", "_self"],
        ["#result", "_self"],
        ["mailto:qa@example.invalid", "_blank"],
      ] as const) {
        expect(html).toContain(
          `href="${href}" rel="noopener noreferrer" target="${target}"`,
        );
      }
      expect(html).not.toContain('href="javascript:');
      expect(html).not.toContain('href="/workspace');
      expect(html).not.toContain("private=hidden");
      expect(html).not.toContain("run_1234567890abcdef");
      expect(html).toMatch(/<code[^>]*>\/workspace\/report\.md<\/code>/);
    },
  );

  it("сужает номер, артикул и сумму, сохраняя перенос длинного описания", async () => {
    const html = await render(
      "| № | Артикул | Цена | Описание |\n| --- | --- | --- | --- |\n| 1 | **ТЕСТ** 25 | 1 200,50 | Длинное название позиции в первом столбце отчёта |",
    );
    expect(html.match(/<th [^>]*markdown-table-compact/g)).toHaveLength(4);
    expect(html.match(/<td [^>]*markdown-table-compact/g)).toHaveLength(3);
    expect(html).toContain("Длинное название позиции");
    expect(html).toContain("1 200,50");
  });

  it("сохраняет читаемые колонки и полный текст в локально прокручиваемой таблице", async () => {
    const longText =
      "Подробное описание результата проверки без усечения ".repeat(12);
    const reference = "sha256:" + "a".repeat(64);
    const html = await render(
      `| Попытка | Результат | Источник |\n| --- | --- | --- |\n| Первая попытка проверки | ${longText} | ${reference} |`,
    );
    expect(html).toMatch(/class="markdown-table-wrap"[^>]*tabindex="0"/);
    expect(html).toMatch(/<th[^>]*>[^]*?Попытка/);
    expect(html).toContain("Первая попытка проверки");
    expect(html).toContain(longText.trim());
    expect(html).toContain(reference);
    expect(html.match(/<td\b/g)).toHaveLength(3);
    const source = readFileSync(
      new URL("./SafeMarkdown.vue", import.meta.url),
      "utf8",
    );
    const wrapper = source.match(/\.markdown-table-wrap\s*\{([^}]*)\}/)?.[1];
    const cells = source.match(
      /\.safe-markdown :where\(th, td\)\s*\{([^}]*)\}/,
    )?.[1];
    expect(wrapper).toContain("min-width: 0");
    expect(wrapper).toContain("max-width: 100%");
    expect(wrapper).toContain("overflow-x: auto");
    expect(cells).toContain("min-width: 10rem");
    expect(cells).not.toMatch(/text-overflow|line-clamp|overflow:\s*hidden/);
  });

  it("не выдаёт локальный отчёт выполнения за маршрут приложения", async () => {
    const path = "/workspace/.kodex/outbox/qa1797-manager-smoke.md";
    const html = await render(`[Отчёт](${path})`);

    expect(html).not.toContain("<a");
    expect(html).toContain("Отчёт");
    expect(html).toMatch(
      /<code[^>]*>\/workspace\/\.kodex\/outbox\/qa1797-manager-smoke\.md<\/code>/,
    );
  });

  it.each([
    "/workspace/report.md",
    "/work%73pace/.kodex/outbox/report.md",
    "/projects/../workspace/.kodex/outbox/report.md",
    ".kodex/outbox/report.md",
    "./.kodex/outbox/report.md",
    "file:///workspace/.kodex/outbox/report.md",
  ])(
    "сохраняет локальный путь %s читаемым без подбора artifact ref",
    async (path) => {
      const html = await render(`[Отчёт](${path})`);

      expect(html).not.toContain("<a");
      expect(html).toContain("Отчёт");
      expect(html).toContain("report.md</code>");
      expect(html).not.toContain("/artifacts/");
    },
  );

  it("не раскрывает query локальной ссылки и сохраняет внешние ссылки с похожим путём", async () => {
    const html = await render(
      "[Отчёт](/workspace/report.md?token=SYNTHETIC_PRIVATE_VALUE#fragment) [документ](https://example.com/workspace/report.md)",
    );

    expect(html).not.toContain("SYNTHETIC_PRIVATE_VALUE");
    expect(html).not.toContain("fragment");
    expect(html).toContain('href="https://example.com/workspace/report.md"');
    expect(html).not.toContain('href="/workspace');
  });

  it("сохраняет подчёркивания внутри имён переменных и обычное выделение", async () => {
    const html = await render(
      "Добавить ASSISTANT_REVISION_TEST=draft и _проверить_ результат.",
    );

    expect(html).toContain("ASSISTANT_REVISION_TEST=draft");
    expect(html).toMatch(/<em[^>]*>проверить<\/em>/);
  });

  it("рендерит пользовательский markdown без исполнения HTML и изображений", async () => {
    const html = await render(`# Итог

**Готово**, файл \`result.md\`.

Внутренняя ссылка: \`run_1234567890abcdef\`.

[Документ](https://example.com/report) [опасная](javascript:alert(1))

![внешняя схема](https://example.com/private.png)

<script>alert("xss")</script>`);

    expect(html).toMatch(/<h1[^>]*>/);
    expect(html).toMatch(/<strong[^>]*>Готово<\/strong>/);
    expect(html).toMatch(/<code[^>]*>result\.md<\/code>/);
    expect(html).toContain('href="https://example.com/report"');
    expect(html).not.toContain('href="javascript:');
    expect(html).not.toContain("<img");
    expect(html).toContain("внешняя схема");
    expect(html).not.toContain("run_1234567890abcdef");
    expect(html).not.toContain("<script>");
    expect(html).toContain("&lt;script&gt;");
  });

  it("показывает JSON как локализованные поля и скрывает opaque ref", async () => {
    const html = await render(
      JSON.stringify({
        status: "blocked",
        run_ref: "run_1234567890abcdef",
        lead_score: null,
        details: { verified: true },
      }),
    );

    expect(html).toContain("Состояние");
    expect(html).toContain("Требует внимания");
    expect(html).toContain("Lead score");
    expect(html).toContain("Да");
    expect(html).not.toContain("run_1234567890abcdef");
    expect(html).not.toContain("&quot;status&quot;");
    expect(html).not.toContain("{&quot;");
  });

  it("открывает подтверждённый переход к проекту в текущей вкладке", async () => {
    const html = await render(
      "[Открыть Marketplace](/projects/prj_marketplace123) [внешняя страница](https://example.com/help) [подмена](//evil.example/project)",
    );

    expect(html).toContain('href="/projects/prj_marketplace123"');
    expect(html).toMatch(
      /href="\/projects\/prj_marketplace123"[^>]*target="_self"/,
    );
    expect(html).toMatch(
      /href="https:\/\/example.com\/help"[^>]*target="_blank"/,
    );
    expect(html).not.toContain('href="//evil.example/project"');
  });
});

describe("исходный запуск в ответе сотрудника", () => {
  const origin = "https://example.invalid";
  const path = "/projects/prj_01ABC234/runs/run_ABc12_-345?chat=1";
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("копирует исходный Markdown без подмены текста подписью перехода", async () => {
    vi.stubGlobal("location", new URL(origin));
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    const markdown =
      origin +
      path +
      ". [Исходный ответ](" +
      path +
      ") " +
      "wlaunch_Py2bQF9gZTdAQ0TUKP3Bb8N_ `wfv_9Dw3bS7-1Mc_mUvrYPiVjOP-`";
    const state = await captureSetupState(ChatReplyCopy, undefined, {
      markdown,
    });
    try {
      expect(await render(markdown, true)).toContain("Открыть исходный запуск");
      expect(await render(markdown)).toContain("Исходный ответ</a>");
      expect(await render(markdown)).not.toMatch(/wlaunch_|wfv_/);
      expect(await render(markdown, true)).not.toMatch(/wlaunch_|wfv_/);
      await (state.copy as () => Promise<void>)();
      expect(writeText).toHaveBeenCalledWith(markdown);
    } finally {
      (state.reset as () => void)();
    }
  });

  it.each([origin, "example.invalid", ""])(
    "распознаёт %s до маскирования и оставляет пунктуацию за ссылкой",
    async (host) => {
      vi.stubGlobal("location", new URL(origin));
      const content =
        "См. (" + host + path + "), затем " + host + path + ". run_1234567890";
      const html = await render(content);
      expect(html.match(/<a href=/g)).toHaveLength(2);
      expect(html).toContain(
        'href="' + path + '" rel="noopener noreferrer" target="_self"',
      );
      expect(html).toContain("Открыть исходный запуск</a>");
      expect(html).toContain("), затем ");
      expect(html).toContain(". —");
      expect(html).not.toContain('tabindex="-1"');
      const preview = await render(content, true);
      expect(preview).toContain("Открыть исходный запуск");
      expect(preview).not.toMatch(/<a |prj_|run_/);
    },
  );

  it("сохраняет подпись Markdown, выбор узла или сессии и не активирует ссылку в коде", async () => {
    vi.stubGlobal("location", new URL(origin));
    const url = origin + path + "&nodeRef=nod_fixture";
    const markdown =
      "[Предложение](" +
      url +
      ") /runs/run_example1?chat=1&sessionRef=ses_first";
    const html = await render(markdown);
    expect(html).toContain('href="' + path + '&amp;nodeRef=nod_fixture"');
    expect(html).toContain("Предложение</a>");
    expect(html).toContain(
      'href="/runs/run_example1?chat=1&amp;sessionRef=ses_first"',
    );
    expect(await render(markdown, true)).not.toContain("<a ");
    expect(await render("\u0060" + url + "\u0060")).not.toContain("<a ");
  });

  it("скрывает параметры отклонённой ссылки в подписи, коде и данных", async () => {
    vi.stubGlobal("location", new URL(origin));
    const url = origin + path + "&token=PRIVATE_VALUE";
    for (const content of [
      "[" + url + "](" + url + ")",
      "![" + url + "](" + url + ")",
      "`" + url + "`",
      "**" + url + "**",
      JSON.stringify({ url }),
    ]) {
      for (const preview of [true, false]) {
        expect(await render(content, preview)).not.toMatch(/PRIVATE_VALUE|<a /);
      }
    }
    const snippet =
      'const src = "' + url + '"; const n = check("?token=example");';
    const html = await render("```js\n" + snippet + "\n```");
    expect(html).toContain("const src = ");
    expect(html).toContain("const n = check(");
    expect(html).toContain("?token=example");
    expect(html).not.toContain("PRIVATE_VALUE");
  });

  it("сохраняет подписи и соседние ссылки при скобках внутри отклонённого адреса", async () => {
    vi.stubGlobal("location", new URL(origin));
    const valid = "[Принято](" + origin + path + ")";
    const invalid =
      "[Проверить](" + origin + path + "&token=(part)PRIVATE_VALUE)";
    const html = await render(
      "(" + valid + ") " + invalid + valid + "[Сайт](https://example.org/help)",
    );
    expect(html.match(/<a href=/g)).toHaveLength(3);
    expect(html).toContain("Проверить");
    expect(html).not.toContain("PRIVATE_VALUE");
    expect(html).toContain('href="https://example.org/help"');
  });

  it("оставляет доступным только разрешённый адрес рядом с отклонённым", async () => {
    vi.stubGlobal("location", new URL(origin));
    const content =
      "См. " +
      origin +
      path +
      ", затем **//example.invalid" +
      path +
      "&token=PRIVATE_VALUE**.";
    const html = await render(content);
    expect(html.match(/<a href=/g)).toHaveLength(1);
    expect(html).toContain('href="' + path + '"');
    expect(html).toContain("<strong>—</strong>");
    expect(html).not.toContain("PRIVATE_VALUE");
    expect(await render(content, true)).not.toMatch(/PRIVATE_VALUE|<a /);
  });

  it.each([
    "url=" + origin + path + "&token=PRIVATE_VALUE",
    "//example.invalid" + path + "&token=PRIVATE_VALUE",
    "//user:PRIVATE_VALUE@example.invalid" + path,
    origin + "/x/.." + path + "#PRIVATE_VALUE",
    "url=" + origin + path + "&token=__PRIVATE__",
    origin + path + "&token=(PRIVATE_VALUE)",
    origin + path + "&token[]=PRIVATE_VALUE",
    origin + path + "&token=(part)PRIVATE_VALUE",
    "url=" + origin + path + "&filter[1]=(part)PRIVATE_VALUE",
    origin + path + "&token=part)PRIVATE_VALUE",
    origin + path + "]&token=PRIVATE_VALUE",
  ])("скрывает недоверенный адрес целиком в %s", async (url) => {
    vi.stubGlobal("location", new URL(origin));
    for (const content of [
      "См. " + url + ", конец",
      "[Проверить](" + url + ")",
      "`" + url + "`",
      "```\n" + url + "\n```",
      JSON.stringify({ url }),
    ]) {
      for (const preview of [true, false]) {
        const html = await render(content, preview);
        expect(html).not.toMatch(/PRIVATE|<a |Открыть исходный запуск/);
      }
    }
  });

  it.each([
    "https://outside.invalid" + path,
    "//example.invalid" + path,
    "javascript:" + origin + path,
    "https://example.invalid@outside.invalid" + path,
    "https://user:PRIVATE_VALUE@example.invalid" + path,
    origin + "/x/.." + path,
    origin + path + "&token=PRIVATE_VALUE",
    origin + path + "&chat=1",
    origin + path + "#PRIVATE_VALUE",
    origin + path + "&nodeRef=run_wrong",
    origin + path + "&redirect=https://example.invalid",
  ])("не создаёт переход для %s", async (url) => {
    vi.stubGlobal("location", new URL(origin));
    const html = await render(url + " [Подпись](" + url + ")");
    expect(html).not.toMatch(/<a |PRIVATE_VALUE|Открыть исходный запуск/);
  });
});
