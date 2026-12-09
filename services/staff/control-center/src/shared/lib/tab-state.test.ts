import { effectScope, ref } from "vue";
import { describe, expect, it } from "vitest";
import { tabOwnerKey, tabString, useTabValue } from "./tab-state";

function memoryStorage() {
  const values = new Map<string, string>();
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
  };
}

describe("состояние вкладки", () => {
  it("восстанавливает черновик только во вкладке и в контексте владельца", () => {
    const scope = effectScope();
    scope.run(() => {
      const user = ref("user-fixture");
      const organization = ref("organization-fixture");
      const chat = ref("chat-first");
      const storage = memoryStorage();
      const createDraft = (currentStorage = storage) =>
        useTabValue(
          () => tabOwnerKey(organization.value, user.value),
          () => chat.value,
          "draft",
          "",
          tabString,
          () => currentStorage,
        );
      const firstTab = createDraft();
      const secondTab = createDraft(memoryStorage());
      firstTab.value = "Черновик";
      expect(secondTab.value).toBe("");
      expect(createDraft().value).toBe("Черновик");
      chat.value = "chat-second";
      expect(firstTab.value).toBe("");
      firstTab.value = "Другой черновик";
      chat.value = "chat-first";
      expect(firstTab.value).toBe("Черновик");
      user.value = "user-other-fixture";
      expect(firstTab.value).toBe("");
      user.value = "user-fixture";
      expect(firstTab.value).toBe("Черновик");
      organization.value = "organization-other-fixture";
      expect(firstTab.value).toBe("");
    });
    scope.stop();
  });
});
