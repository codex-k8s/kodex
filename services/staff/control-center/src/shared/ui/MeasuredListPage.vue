<script setup lang="ts">
import { ref, watch } from "vue";

// Свёрнутый блок сохраняет измеренную высоту. Свойство columns сохраняет
// семантику tbody и фиксированную сетку столбцов при прокрутке.
// В сгруппированном каталоге новая порция может пополнить любую из групп.
// При изменении числа карточек измеряем блок заново без смены его ключа.
const props = defineProps<{
  enabled: boolean;
  plain?: boolean;
  columns?: number;
  listSize?: number;
}>();
const element = ref<HTMLElement>();
const height = ref(0);
watch(
  [element, () => props.enabled, () => props.listSize],
  ([current, enabled], _, onCleanup) => {
    height.value = 0;
    if (!current || !enabled || typeof IntersectionObserver === "undefined")
      return;
    // При быстром движении Chrome может отложить уведомление на несколько
    // экранов. Восстанавливаем соседние строки заранее в обоих направлениях.
    const margin = Math.min(8192, Math.max(1200, 8 * window.innerHeight));
    let disposed = false;
    // Быстрый жест или переход по клавише может опередить уведомление
    // IntersectionObserver. Слушаем прокрутку только пока блок свёрнут.
    const reveal = () => {
      height.value = 0;
      window.removeEventListener("scroll", onScroll, { capture: true });
    };
    const onScroll = () => {
      if (disposed || !height.value) return;
      const { top, bottom } = current.getBoundingClientRect();
      if (bottom < -window.innerHeight || top > 2 * window.innerHeight) return;
      reveal();
      active.unobserve(current);
      active.observe(current);
    };
    const active = new IntersectionObserver(
      (entries) => {
        if (disposed) return;
        const entry = entries.at(-1);
        if (!entry || entry.target !== current) return;
        if (entry.isIntersecting) {
          reveal();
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
        if (height.value)
          window.addEventListener("scroll", onScroll, {
            capture: true,
            passive: true,
          });
      },
      { rootMargin: `${String(margin)}px 0px` },
    );
    onCleanup(() => {
      disposed = true;
      active.disconnect();
      reveal();
    });
    active.observe(current);
  },
  { flush: "post" },
);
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
  <ul v-else-if="listSize !== undefined" ref="element">
    <li
      v-if="height"
      data-measured-spacer
      aria-hidden="true"
      :style="{ height: `${height}px`, padding: 0, border: 0 }"
    />
    <slot v-else />
  </ul>
  <div v-else ref="element" :role="plain ? undefined : 'rowgroup'">
    <div v-if="height" aria-hidden="true" :style="{ height: `${height}px` }" />
    <slot v-else />
  </div>
</template>
