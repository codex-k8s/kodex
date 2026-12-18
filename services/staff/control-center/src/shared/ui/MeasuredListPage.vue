<script setup lang="ts">
import { onScopeDispose, ref, watch } from "vue";

// Свёрнутый блок сохраняет измеренную высоту. Свойство columns сохраняет
// семантику tbody и фиксированную сетку столбцов при прокрутке.
const props = defineProps<{ enabled: boolean; columns?: number }>();
const element = ref<HTMLElement>();
const height = ref(0);
let observer: IntersectionObserver | undefined;
watch(
  [element, () => props.enabled],
  ([current, enabled]) => {
    observer?.disconnect();
    observer = undefined;
    height.value = 0;
    if (!current || !enabled || typeof IntersectionObserver === "undefined")
      return;
    const active = new IntersectionObserver(
      (entries) => {
        if (observer !== active) return;
        const entry = entries.at(-1);
        if (!entry || entry.target !== current) return;
        if (entry.isIntersecting) {
          height.value = 0;
          return;
        }
        // Не удаляем фокус, текст выделения и раскрытые пользователем сведения.
        if (
          height.value ||
          current.matches(":focus-within") ||
          current.querySelector("details[open]") ||
          window.getSelection()?.containsNode(current, true)
        )
          return;
        height.value = entry.boundingClientRect.height;
      },
      { rootMargin: "1200px 0px" },
    );
    observer = active;
    active.observe(current);
  },
  { flush: "post" },
);
onScopeDispose(() => {
  observer?.disconnect();
  observer = undefined;
});
</script>

<template>
  <tbody v-if="columns" ref="element">
    <tr
      v-if="height"
      data-measured-spacer
      aria-hidden="true"
      :style="{ height: `${height}px`, padding: 0, border: 0 }"
    >
      <td :colspan="columns" style="border: 0; padding: 0" />
    </tr>
    <slot v-else />
  </tbody>
  <div v-else ref="element" role="rowgroup">
    <div v-if="height" aria-hidden="true" :style="{ height: `${height}px` }" />
    <slot v-else />
  </div>
</template>
