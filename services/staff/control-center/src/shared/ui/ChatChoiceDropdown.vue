<script setup lang="ts" generic="Option extends { ref: string; label: string }">
import { ChevronDown } from "@lucide/vue";
import { computed, ref, watch } from "vue";
import DismissiblePopover from "./DismissiblePopover.vue";
import { focusableElements } from "./dialog-focus";

const props = defineProps<{
  label: string;
  summary: string;
  options: Option[];
  modelValue: string[];
  disabled?: boolean;
  required?: boolean;
}>();
const emit = defineEmits<{
  "update:modelValue": [refs: string[]];
  open: [];
}>();
const open = ref(false);
const search = ref("");
const menu = ref<HTMLElement>();
const matches = computed(() => {
  const pattern = search.value.trim().toLocaleLowerCase();
  return props.options.filter(({ label }) =>
    label.toLocaleLowerCase().includes(pattern),
  );
});
watch(open, (value) => {
  search.value = "";
  if (value) emit("open");
});
watch(
  () => props.disabled,
  (disabled) => {
    if (disabled) open.value = false;
  },
);

function lastRequired(key: string): boolean {
  return Boolean(
    props.required &&
    props.modelValue.length === 1 &&
    props.modelValue[0] === key,
  );
}

function toggle(key: string): void {
  if (props.disabled || !props.options.some((option) => option.ref === key))
    return;
  const selected = props.modelValue.filter((value) =>
    props.options.some((option) => option.ref === value),
  );
  if (props.required && selected.length === 1 && selected[0] === key) return;
  emit(
    "update:modelValue",
    selected.includes(key)
      ? selected.filter((value) => value !== key)
      : [...selected, key],
  );
}

function navigate(event: KeyboardEvent): void {
  if (event.isComposing || !menu.value) return;
  const target = event.target;
  if (event.key === "Tab") {
    const fields = focusableElements(menu.value);
    if (target === (event.shiftKey ? fields[0] : fields.at(-1))) {
      event.preventDefault();
      event.stopPropagation();
      open.value = false;
    }
    return;
  }
  if (!(target instanceof HTMLInputElement)) return;
  const boxes = Array.from(
    menu.value.querySelectorAll<HTMLInputElement>(
      'input[type="checkbox"]:enabled',
    ),
  );
  const index = boxes.indexOf(target);
  if (event.key === "Enter") {
    event.preventDefault();
    if (index >= 0) target.click();
    else boxes[0]?.click();
    return;
  }
  if (!boxes.length) return;
  if (event.key === "ArrowUp" || event.key === "ArrowDown") {
    event.preventDefault();
    const next =
      event.key === "ArrowUp"
        ? index <= 0
          ? boxes.length - 1
          : index - 1
        : (index + 1) % boxes.length;
    boxes[next]?.focus();
  } else if (index >= 0 && (event.key === "Home" || event.key === "End")) {
    event.preventDefault();
    (event.key === "Home" ? boxes[0] : boxes.at(-1))?.focus();
  }
}
</script>

<template>
  <div v-if="options.length" class="chat-choice">
    <DismissiblePopover
      v-model:open="open"
      :aria-label="label"
      :max-height="340"
    >
      <template #trigger="{ attrs, toggle: toggleMenu }">
        <button
          v-bind="attrs"
          type="button"
          class="chat-choice__trigger"
          :disabled="disabled"
          :title="summary"
          @click="
            ($event.currentTarget as HTMLButtonElement).focus();
            toggleMenu();
          "
          @keydown.down.prevent="open = true"
        >
          <slot name="icon" />
          <span>{{ summary }}</span>
          <ChevronDown :size="15" aria-hidden="true" />
        </button>
      </template>
      <div ref="menu" class="chat-choice__menu" @keydown="navigate">
        <input
          v-model="search"
          class="chat-choice__search"
          type="search"
          :aria-label="$t('common.search')"
          :placeholder="$t('common.search')"
          autocomplete="off"
        />
        <slot name="hint" />
        <label
          v-for="option in matches"
          :key="option.ref"
          class="chat-choice__item"
        >
          <input
            type="checkbox"
            :checked="modelValue.includes(option.ref)"
            :disabled="disabled"
            :aria-disabled="disabled || lastRequired(option.ref)"
            @click="lastRequired(option.ref) && $event.preventDefault()"
            @change="toggle(option.ref)"
          />
          <slot name="option" :option="option">{{ option.label }}</slot>
        </label>
        <small v-if="!matches.length" role="status">{{
          $t("runs.chatNoMatches")
        }}</small>
        <slot name="footer" />
      </div>
    </DismissiblePopover>
  </div>
</template>

<style scoped>
.chat-choice {
  min-width: 0;
  font-size: 0.85rem;
}
.chat-choice__trigger,
.chat-choice__item {
  display: flex;
  align-items: center;
  min-width: 0;
  gap: 7px;
  min-height: 36px;
  padding: 4px 8px;
  border-radius: 7px;
  cursor: pointer;
}
.chat-choice__trigger {
  max-width: 100%;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text);
  font-size: inherit;
}
.chat-choice__trigger > span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.chat-choice__trigger :deep(svg) {
  flex: none;
  color: var(--accent);
}
.chat-choice__trigger:hover,
.chat-choice__trigger[aria-expanded="true"],
.chat-choice__item:hover,
.chat-choice__item:focus-within {
  background: var(--accent-soft);
}
.chat-choice__menu {
  --chat-avatar-size: 28px;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 4px;
  padding: 8px;
  font-size: 0.9rem;
  overflow-wrap: anywhere;
}
.chat-choice__search {
  width: 100%;
  min-width: 0;
  font-size: 16px;
}
.chat-choice__item {
  min-height: 44px;
}
.chat-choice__item input {
  flex: none;
  width: 17px;
  height: 17px;
  min-height: 0;
  margin: 0;
  accent-color: var(--accent);
}
</style>
