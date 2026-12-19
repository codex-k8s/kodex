import { computed, ref, shallowRef } from "vue";
import type { SystemAssistant } from "@/shared/api/generated/openapi/types.gen";

// Ограничение команды updateAssistantInstructions применяется до удаления пробелов.
export const ownerInstructionLimit = 20000;

export function ownerInstructionBytes(text: string): number {
  return new TextEncoder().encode(text).length;
}

// Версия связана с исходным текстом. Обновления других вкладок не изменяют черновик.
export function useOwnerInstructions() {
  const text = ref("");
  const source = shallowRef<Pick<SystemAssistant, "ref" | "version">>();
  const bytes = computed(() => ownerInstructionBytes(text.value));
  const valid = computed(
    () => !!source.value && bytes.value <= ownerInstructionLimit,
  );

  function reset(value?: SystemAssistant) {
    text.value = value?.ownerInstructions ?? "";
    source.value = value
      ? { ref: value.ref, version: value.version }
      : undefined;
  }
  return { text, bytes, valid, source, reset };
}
