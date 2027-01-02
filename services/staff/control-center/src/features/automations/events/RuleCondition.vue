<script setup lang="ts">
import {
  isGroup,
  maxDepth,
  newTest,
  operators,
  needsValue,
  type TestForm,
} from "./form";
import RuleLiteral from "./RuleLiteral.vue";

const props = defineProps<{ depth: number; pathList: string }>();
const test = defineModel<TestForm>({ required: true });
function changeOperator(event: Event) {
  const op = operators.find(
    (value) => value === (event.target as HTMLSelectElement).value,
  );
  if (!op || op === test.value.op) return;
  if (isGroup(op)) {
    if (props.depth >= maxDepth) return;
    test.value = {
      ...newTest(op),
      terms: isGroup(test.value.op) ? test.value.terms : [test.value],
    };
  } else if (isGroup(test.value.op)) {
    test.value = newTest(op);
  } else {
    const compatible =
      op === "EQ" ||
      op === "NE" ||
      test.value.kind === "NUMBER" ||
      !needsValue(op);
    test.value = compatible
      ? { ...test.value, op }
      : { ...newTest(op), path: test.value.path };
  }
}
</script>
<template>
  <div class="rule-condition">
    <div class="rule-grid">
      <label v-if="!isGroup(test.op)" class="field">
        <span>{{ $t("eventRules.path") }}</span>
        <input
          v-model="test.path"
          :list="pathList"
          required
          maxlength="512"
          placeholder="/request/amount"
          autocomplete="off"
        />
      </label>
      <label class="field">
        <span>{{ $t("eventRules.match") }}</span>
        <select :value="test.op" @change="changeOperator">
          <option
            v-for="op in operators"
            :key="op"
            :value="op"
            :disabled="isGroup(op) && depth >= maxDepth"
          >
            {{ $t("eventRules.op." + op) }}
          </option>
        </select>
      </label>
      <template v-if="needsValue(test.op)">
        <label v-if="test.op === 'EQ' || test.op === 'NE'" class="field">
          <span>{{ $t("eventRules.kind") }}</span>
          <select v-model="test.kind" @change="test.value = ''">
            <option
              v-for="kind in ['STRING', 'NUMBER', 'BOOLEAN', 'NULL']"
              :key="kind"
              :value="kind"
            >
              {{ $t("eventRules.type." + kind) }}
            </option>
          </select>
        </label>
        <RuleLiteral
          v-model="test.value"
          :kind="test.kind"
          :label="$t('eventRules.compare')"
        />
      </template>
    </div>
    <template v-if="isGroup(test.op)">
      <div
        v-for="(term, index) in test.terms"
        :key="index"
        class="rule-condition__child"
      >
        <RuleCondition
          v-if="depth < maxDepth"
          :model-value="term"
          @update:model-value="test.terms[index] = $event"
          :depth="depth + 1"
          :path-list="pathList"
        />
        <button
          v-if="test.terms.length > 1"
          type="button"
          class="button"
          @click="test.terms.splice(index, 1)"
        >
          {{ $t("eventRules.removeTest") }}
        </button>
      </div>
      <button type="button" class="button" @click="test.terms.push(newTest())">
        {{ $t("eventRules.addTest") }}
      </button>
    </template>
  </div>
</template>
<style scoped>
.rule-condition,
.rule-condition__child {
  display: grid;
  min-width: 0;
  gap: 8px;
}
.rule-condition__child {
  padding-inline-start: clamp(4px, 1vw, 12px);
  border-inline-start: 2px solid var(--border);
}
.rule-condition .button {
  justify-self: start;
}
</style>
