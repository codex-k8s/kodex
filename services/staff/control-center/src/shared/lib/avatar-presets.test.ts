import { renderToString } from "@vue/server-renderer";
import { h } from "vue";
import { describe, expect, it } from "vitest";

import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import {
  businessGroups,
  defaultAvatar,
  portraitPresets,
  randomPortrait,
} from "./avatar-presets";

describe("Библиотека аватаров", () => {
  it("предлагает разные портреты и иконки для каждого направления", () => {
    expect(portraitPresets.length).toBeGreaterThanOrEqual(20);
    expect(businessGroups.map(({ id }) => id)).toEqual(
      expect.arrayContaining([
        "accounting",
        "marketing",
        "sales",
        "logistics",
        "technology",
      ]),
    );
    for (const { items } of businessGroups)
      expect(items.length).toBeGreaterThan(1);
    const all = [
      ...portraitPresets,
      ...businessGroups.flatMap(({ items }) => items),
    ];
    expect(new Set(all.map(({ source }) => source)).size).toBe(all.length);
    for (const item of all) {
      expect(item.source).toMatch(/^data:image\/svg\+xml,/u);
      expect(decodeURIComponent(item.source)).not.toMatch(
        /<script|href=|onload=/iu,
      );
    }
    for (const portrait of portraitPresets) {
      const next = randomPortrait(portrait);
      expect(next).not.toBe(portrait);
      expect(portraitPresets).toContain(next);
    }
  });

  it("выбирает встроенную картинку по виду и ссылке, сохраняя её при смене имени", async () => {
    const entityRef = "agent_example";
    for (const kind of ["agent", "project", "workflow", "kodex"] as const) {
      const source = defaultAvatar(kind, entityRef);
      if (!source) throw new Error("Missing built-in avatar");
      for (const name of ["Пример", "Обновление"]) {
        const html = await renderToString(
          h(ChatAvatar, { kind, entityRef, name }),
        );
        expect(html).toContain(`src="${source}"`);
        expect(html).toContain('aria-hidden="true"');
      }
    }
    expect(defaultAvatar("workflow", entityRef)).not.toBe(
      defaultAvatar("project", entityRef),
    );
    expect(portraitPresets.map(({ source }) => source)).toContain(
      defaultAvatar("agent", entityRef),
    );
  });

  it("оставляет инициалы у пользователя и отклоняет произвольные источники картинок", async () => {
    for (const imageUrl of [
      "https://example.invalid/avatar",
      "data:image/svg+xml,bad",
      "//external.invalid/logo",
    ]) {
      const user = await renderToString(
        h(ChatAvatar, { name: "Тестовый пользователь", imageUrl }),
      );
      expect(user).toContain("ТП");
      expect(user).not.toContain("<img");
      const agent = await renderToString(
        h(ChatAvatar, { kind: "agent", name: "Тест", imageUrl }),
      );
      expect(agent).not.toContain(imageUrl);
      expect(agent).toContain("chat-avatar__default");
    }
  });

  it("показывает снимок из API и требует точную ревизию для иконки проекта и процесса", async () => {
    const plain = "/api/v1/artifacts/art_fixture/content?purpose=PREVIEW";
    const versioned = plain.replace(
      "/content",
      "/revisions/arv_fixture/content",
    );
    const agent = await renderToString(
      h(ChatAvatar, { kind: "agent", name: "Тест", imageUrl: plain }),
    );
    expect(agent).toContain(plain);
    expect(agent).not.toContain("chat-avatar__default");
    for (const kind of ["project", "workflow"] as const) {
      for (const imageUrl of [plain, versioned]) {
        const html = await renderToString(
          h(ChatAvatar, { kind, name: "Тест", imageUrl }),
        );
        expect(html.includes(imageUrl)).toBe(imageUrl === versioned);
      }
    }
  });
});
