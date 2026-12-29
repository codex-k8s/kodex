import { h } from "vue";
import { renderToString } from "@vue/server-renderer";
import { afterEach, expect, it, vi } from "vitest";
import { setSupportContext } from "@/shared/api/support-context";
import ChatAvatar from "./ChatAvatar.vue";
import SafeMarkdownInline from "./SafeMarkdownInline.vue";

afterEach(() => {
  setSupportContext("");
  vi.unstubAllGlobals();
});

const path =
  "/api/v1/artifacts/art_fixture/revisions/rev_fixture/content?purpose=PREVIEW";
it("ограничивает прямые запросы аватаров текущим режимом и сохраняет обычный путь после выхода", async () => {
  vi.stubGlobal("window", { location: { origin: "https://kodex.test" } });
  for (const kind of ["agent", "project", "workflow", "user"] as const) {
    const avatar = () =>
      renderToString(h(ChatAvatar, { kind, name: "Участник", imageUrl: path }));
    setSupportContext("support_fixture");
    expect(await avatar()).toContain(
      path + "&amp;supportViewRef=support_fixture",
    );
    setSupportContext("");
    expect(await avatar()).toContain('src="' + path + '"');
  }
});
it("оставляет внешние ссылки и метку завершённого режима без изменений", async () => {
  vi.stubGlobal("window", { location: { origin: "https://kodex.test" } });
  setSupportContext("support_fixture");
  const link = (href: string) =>
    renderToString(
      h(SafeMarkdownInline, { tokens: [{ type: "link", text: "Файл", href }] }),
    );
  expect(await link(path)).toContain(
    path + "&amp;supportViewRef=support_fixture",
  );
  expect(await link("https://outside.test" + path)).not.toContain(
    "supportViewRef",
  );
  expect(await link(path + "&supportViewRef=previous")).not.toContain(
    "support_fixture",
  );
  expect(await link("/projects/project_fixture/files")).not.toContain(
    "supportViewRef",
  );
});
