import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { createI18n } from "vue-i18n";
import { describe, expect, it, vi } from "vitest";

import type {
  Project,
  Workflow,
} from "@/shared/api/generated/openapi/types.gen";
import ResourceIconEditor from "./ResourceIconEditor.vue";

const project = {
  ref: "project_demo",
  name: "Демо",
  nextActions: ["EDIT", "UPLOAD_ARTIFACT"],
} as Project;
const workflow = {
  ref: "workflow_demo",
  name: "План",
  projectRef: project.ref,
  nextActions: ["EDIT"],
} as Workflow;

vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => ({ projects: { [project.ref]: project } }),
}));

function render(target: Project | Workflow): Promise<string> {
  const app = createSSRApp({ render: () => h(ResourceIconEditor, { target }) });
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          avatarLibrary: { open: "Из библиотеки" },
          chatNavigation: {
            uploadIcon: "Загрузить иконку",
            removeIcon: "Удалить иконку",
          },
        },
      },
    }),
  );
  return renderToString(app);
}

describe("Редактор иконок проекта и процесса", () => {
  it("предлагает оба способа загрузки при совместном разрешении", async () => {
    for (const target of [project, workflow]) {
      const html = await render(target);
      expect(html).toContain("Из библиотеки");
      expect(html).toContain("Загрузить иконку");
      expect(html).toContain("chat-avatar__default");
      expect(html).not.toContain("Удалить иконку");
    }
  });

  it("закрывает загрузки при отсутствии любого разрешения или проекта процесса", async () => {
    for (const target of [
      { ...project, nextActions: [] },
      { ...workflow, nextActions: [] },
      { ...workflow, projectRef: "project_other" },
    ]) {
      const html = await render(target);
      expect(html).not.toContain("Из библиотеки");
      expect(html).not.toContain('type="file"');
      expect(html).not.toContain("Загрузить иконку");
    }
  });

  it("позволяет вернуть встроенную иконку с правом редактирования без загрузки", async () => {
    const iconContentPath =
      "/api/v1/artifacts/art_fixture/revisions/arv_fixture/content?purpose=PREVIEW";
    const html = await render({
      ...project,
      nextActions: ["EDIT"],
      iconContentPath,
    });
    expect(html).toContain(iconContentPath);
    expect(html).toContain("Удалить иконку");
    expect(html).not.toContain("Из библиотеки");
    expect(html).not.toContain('type="file"');
  });
});
