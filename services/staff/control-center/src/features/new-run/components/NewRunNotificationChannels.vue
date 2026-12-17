<script setup lang="ts">
import { Bell } from "@lucide/vue";
import ChatChoiceDropdown from "@/shared/ui/ChatChoiceDropdown.vue";
import { useId } from "vue";
import { useI18n } from "vue-i18n";

const props = defineProps<{
  channels: { ref: string; label: string }[];
  modelValue: string[];
  base: string;
  baseOnly: string;
  disabled?: boolean;
  chat?: boolean;
}>();
const emit = defineEmits<{ "update:modelValue": [refs: string[]] }>();
const { t } = useI18n();
const name = useId();

function toggle(ref: string, checked: boolean): void {
  emit(
    "update:modelValue",
    checked
      ? [...props.modelValue, ref]
      : props.modelValue.filter((selected) => selected !== ref),
  );
}
</script>

<template>
  <ChatChoiceDropdown
    v-if="chat"
    :label="t('runs.notifications')"
    :summary="t('runs.notifications') + ' · ' + (modelValue.length || baseOnly)"
    :options="channels"
    :model-value="modelValue"
    :disabled="disabled"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <template #icon><Bell :size="16" aria-hidden="true" /></template>
    <template #hint
      ><small>{{ base }}</small></template
    >
    <template #footer><slot /></template>
  </ChatChoiceDropdown>
  <fieldset
    v-else-if="channels.length === 1 && channels[0]"
    class="channels"
    :disabled="disabled"
  >
    <legend class="sr-only">{{ t("runs.notifications") }}</legend>
    <label class="channels__option">
      <input
        type="radio"
        :name="name"
        :checked="modelValue.length === 0"
        @change="emit('update:modelValue', [])"
      />
      {{ baseOnly }}
    </label>
    <label class="channels__option">
      <input
        type="radio"
        :name="name"
        :checked="modelValue.includes(channels[0].ref)"
        @change="toggle(channels[0].ref, true)"
      />
      {{
        t("runs.newRun.controlCenterAndChannels", {
          base,
          channels: channels[0].label,
        })
      }}
    </label>
  </fieldset>
  <div v-else-if="channels.length > 1" class="channels">
    <strong>{{ base }}</strong>
    <details class="channels__select">
      <summary>
        {{ t("runs.newRun.selectExtraChannels", { count: modelValue.length }) }}
      </summary>
      <fieldset class="channels" :disabled="disabled">
        <legend class="sr-only">{{ t("runs.newRun.extraChannels") }}</legend>
        <label
          v-for="channel in channels"
          :key="channel.ref"
          class="channels__option"
        >
          <input
            type="checkbox"
            :checked="modelValue.includes(channel.ref)"
            @change="
              toggle(channel.ref, ($event.target as HTMLInputElement).checked)
            "
          />
          {{ channel.label }}
        </label>
      </fieldset>
    </details>
  </div>
</template>

<style scoped>
.channels {
  display: grid;
  gap: 6px;
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}
.channels__option {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 36px;
  padding: 6px 9px;
  border: 1px solid var(--border);
  border-radius: 6px;
  cursor: pointer;
  overflow-wrap: anywhere;
}
.channels__option input {
  flex: none;
  width: 16px;
  height: 16px;
  min-height: 16px;
  margin: 0;
  accent-color: var(--accent);
}
.channels__option:has(input:checked) {
  border-color: var(--accent);
  background: var(--accent-soft);
}
.channels__select {
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
}
.channels__select summary {
  cursor: pointer;
}
.channels__select[open] summary {
  margin-bottom: 8px;
}
</style>
