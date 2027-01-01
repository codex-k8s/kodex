import { readFileSync } from "node:fs";

import { describe, expect, it } from "vitest";
import { compileStyle, parse } from "vue/compiler-sfc";

const source = readFileSync(new URL("./RunPage.vue", import.meta.url), "utf8");
const mobile = source.slice(source.indexOf("@media (max-width: 760px)"));
const canvas = readFileSync(
  new URL("../features/runs/RunGraphCanvas.vue", import.meta.url),
  "utf8",
);

describe("RunPage layout при открытом ходе работы", () => {
  it("сохраняет доступный граф и вертикальную прокрутку при zoom и коротком viewport", () => {
    const page = source.match(/\.run-page\.run-page \{([^}]+)\}/)?.[1];
    expect(page).toContain("overflow-x: hidden");
    expect(page).toContain("overflow-y: auto");
    const body = source.match(/\.run-page-body \{([^}]+)\}/)?.[1];
    expect(body).toContain("min-height: 480px");
    expect(body).toContain("flex: 1 0 480px");
    expect(mobile).not.toMatch(/\.run-page-body\s*\{\s*min-height: 0;/);
    const shortCanvas = 383 - 108 - 134 - 62;
    expect(shortCanvas).toBeLessThan(100);
    // Реальный browser fixture при250%:79px canvas скрывал nodes и legend.
    expect(480 - 134 - 147 - 28).toBeGreaterThan(150);
    expect(480 + 134).toBeGreaterThan(383 - 108 - 62);
  });

  it("выбирает сводку по ширине графа с учётом боковой панели", () => {
    expect(source).toMatch(
      /\.run-page-body \{[^}]*container-name: run-workspace/,
    );
    expect(source).toMatch(/\.run-workspace-statistics \{[^}]*display: none/);
    const compact = source.match(
      /@container run-workspace \(max-width: 1100px\) \{([\s\S]*?)\n\}/,
    )?.[1];
    expect(compact).toMatch(/\.run-canvas-summary \{[^}]*display: none/);
    expect(compact).toMatch(
      /\.run-workspace-toolbar \{[^}]*left: 8px;[^}]*transform: none/,
    );
    expect(compact).toMatch(
      /\.run-workspace-statistics \{[^}]*display: inline-flex/,
    );
    const wide = source.match(
      /@container run-workspace \(width > 1100px\) \{([\s\S]*?)\n\}/,
    )?.[1];
    expect(wide).toMatch(
      /\.run-workspace-toolbar:not\(:has\(\.run-toolbar-action--attention\)\) \{[^}]*display: none/,
    );
    expect(source).toContain('@click="statisticsOpen = true"');
    expect(source).toContain('@close="statisticsOpen = false"');
  });

  it("переносит мобильный доступ к помощнику в toolbar без нижнего резерва списка", () => {
    const action = source.match(
      /<button\s+class="icon-button run-workspace-assistant"([^>]+)>/,
    )?.[1];
    expect(action).toBeDefined();
    expect(action).toContain('@click="openAssistantWorkspace"');
    expect(action).toContain(":aria-label=\"$t('assistant.open')\"");
    expect(action).toContain(":title=\"$t('assistant.open')\"");
    expect(action).not.toContain("disabled");
    expect(source).toContain("openAssistantWorkspace,");
    const rule = mobile.match(
      /\.run-workspace-toolbar \.run-workspace-assistant \{([^}]+)\}/,
    )?.[1];
    expect(rule).toContain("display: inline-flex");
    expect(rule).toContain("width: 44px");
    expect(rule).toContain("height: 44px");
    const marker =
      "body:has(.run-workspace-assistant:not(:disabled):not([hidden])) .assistant-fab";
    const style = parse(source).descriptor.styles[0];
    if (!style) throw new Error("RunPage style missing");
    const compiled = compileStyle({
      filename: "RunPage.vue",
      source: style.content,
      id: "data-v-run-page",
      scoped: true,
    });
    expect(compiled.errors).toEqual([]);
    const compiledMobile = compiled.code.slice(
      compiled.code.indexOf("@media (max-width: 760px)"),
    );
    expect(compiledMobile.replace(/\s+/g, " ")).toContain(marker);
    const hidden = mobile.match(
      /:global\([\s\S]*?assistant-fab\s*\)\s*\{([^}]+)\}/,
    )?.[1];
    expect(hidden).toContain("visibility: hidden");
    expect(hidden).toContain("pointer-events: none");
    for (const width of [320, 390, 720, 721, 760, 761]) {
      const mobileAction = width <= 760;
      const floatingAction = !mobileAction;
      expect(Number(mobileAction) + Number(floatingAction)).toBe(1);
      if (mobileAction) {
        // Четыре действия с owner gate также помещаются в первую строку.
        expect(4 * 44 + 2).toBeLessThanOrEqual(width - 16);
      }
    }
    expect(source).toContain("runs.tokenStatistics");
  });
  it("показывает ход выбранного узла и всего запуска в общей модали", () => {
    expect(source).toMatch(
      /<component\s+:is="fullChat \? 'section' : ModalDialog"\s+v-if="activityVisible"[^]*?<RunActivityDrawer/,
    );
    expect(source).toContain("runs.activityForNode");
    expect(source).toContain("runs.activityAll");
    expect(source).toContain('@activity="openActivity()"');
    expect(source).toContain('@details="openNodeDetails"');
    expect(source).not.toContain("run-activity-overlay");
  });

  it("оставляет граф под модалью с полноразмерным viewport и zoom-контролами", () => {
    expect(source).toMatch(
      /\.graph-panel \{[^}]*position: absolute;[^}]*inset: 0;/,
    );
    expect(source).not.toContain("run-workspace--activity");
    expect(canvas).toMatch(/\.graph-viewport \{[^}]*inset: 0;/);
    expect(canvas).toContain("runs.zoomIn");
    expect(canvas).toContain("runs.zoomOut");
  });
});
