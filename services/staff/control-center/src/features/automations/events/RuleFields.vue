<script setup lang="ts">
import { computed } from "vue";
import {
  fieldKinds,
  maxFields,
  newField,
  type MappingForm,
  type SourceTarget,
} from "./form";
import RuleLiteral from "./RuleLiteral.vue";
const props = defineProps<{
  pathList: string;
  inputs?: SourceTarget["inputs"];
}>();
const labels = computed(
  () => new Map(props.inputs?.map(({ key, label }) => [key, label])),
);
const fields = defineModel<MappingForm[]>({ required: true });
function chooseEntire(field: MappingForm) {
  field.kind = field.entire ? "OBJECT" : "STRING";
  field.path = "";
  field.useFallback = false;
  field.fallback = "";
}
</script>
<template>
  <section class="rule-fields">
    <h4>{{ $t("eventRules.mapping") }}</h4>
    <p>{{ $t("eventRules.mappingHint") }}</p>
    <div v-for="(field, index) in fields" :key="index" class="rule-field">
      <div class="rule-grid">
        <label class="field">
          <span>
            {{ $t("eventRules.key") }}
            <template v-if="labels.get(field.key)">
              · {{ labels.get(field.key) }}</template
            >
          </span>
          <input
            v-model="field.key"
            type="text"
            maxlength="64"
            required
            autocomplete="off"
            placeholder="amount"
          />
        </label>
        <template v-if="!field.entire">
          <label class="field">
            <span>{{ $t("eventRules.path") }}</span>
            <input
              v-model="field.path"
              :list="pathList"
              maxlength="512"
              required
              placeholder="/request/amount"
              autocomplete="off"
            />
          </label>
          <label class="field">
            <span>{{ $t("eventRules.kind") }}</span>
            <select v-model="field.kind" @change="field.fallback = ''">
              <option v-for="kind in fieldKinds" :key="kind" :value="kind">
                {{ $t("eventRules.type." + kind) }}
              </option>
            </select>
          </label>
        </template>
      </div>
      <div class="rule-row">
        <label
          ><input v-model="field.required" type="checkbox" />{{
            $t("eventRules.required")
          }}</label
        >
        <label v-if="!field.entire"
          ><input
            v-model="field.useFallback"
            type="checkbox"
            @change="field.fallback = ''"
          />{{ $t("eventRules.useDefault") }}</label
        >
        <label
          ><input
            v-model="field.entire"
            type="checkbox"
            @change="chooseEntire(field)"
          />{{ $t("eventRules.entire") }}</label
        >
        <button type="button" class="button" @click="fields.splice(index, 1)">
          {{ $t("eventRules.removeField") }}
        </button>
      </div>
      <p v-if="field.entire" class="field-error">
        {{ $t("eventRules.entireWarning") }}
      </p>
      <RuleLiteral
        v-if="field.useFallback"
        v-model="field.fallback"
        :kind="field.kind"
        :label="$t('eventRules.fallback')"
      />
    </div>
    <button
      type="button"
      class="button"
      :disabled="fields.length >= maxFields"
      @click="fields.push(newField())"
    >
      {{ $t("eventRules.addField") }}
    </button>
  </section>
</template>
<style scoped>
.rule-fields,
.rule-field {
  display: grid;
  gap: 10px;
  min-width: 0;
}
.rule-field {
  padding: 10px 0;
  border-top: 1px solid var(--border);
}
.rule-fields > .button {
  justify-self: start;
}
</style>
