<script setup lang="ts">
import type { ValueKind } from "./form";
defineProps<{ kind: ValueKind; label: string }>();
const value = defineModel<string>({ required: true });
</script>
<template>
  <label v-if="kind !== 'NULL'" class="field">
    <span>{{ label }}</span>
    <select v-if="kind === 'BOOLEAN'" v-model="value" required>
      <option disabled value="">{{ $t("eventRules.chooseValue") }}</option>
      <option value="true">{{ $t("eventRules.true") }}</option>
      <option value="false">{{ $t("eventRules.false") }}</option>
    </select>
    <textarea
      v-else-if="kind === 'LIST' || kind === 'OBJECT'"
      v-model="value"
      spellcheck="false"
      :placeholder="kind === 'LIST' ? '[]' : '{}'"
      rows="2"
      required
      maxlength="8192"
    ></textarea>
    <input
      v-else
      v-model="value"
      type="text"
      :inputmode="kind === 'NUMBER' ? 'decimal' : 'text'"
      :required="kind === 'NUMBER'"
      :maxlength="kind === 'NUMBER' ? 128 : 8192"
      autocomplete="off"
    />
  </label>
</template>
