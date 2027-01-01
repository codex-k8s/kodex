<script setup lang="ts">
import { computed } from "vue";
import {
  newTest,
  newField,
  newTarget,
  type BranchForm,
  type SourceTarget,
  type RecipientOption,
  recipientAvailable,
} from "./form";
import { usePlatformStore } from "@/features/platform/store";
import { ruleTargetView } from "./ruleTargets";
import RuleFields from "./RuleFields.vue";
import RuleCondition from "./RuleCondition.vue";
import RuleTargetPicker from "./RuleTargetPicker.vue";

const props = defineProps<{
  projectRef: string;
  pathList: string;
  index: number;
  count: number;
  hasDefault: boolean;
  supportFiles: boolean;
  recipients: readonly RecipientOption[];
}>();
defineEmits<{ remove: []; move: [offset: number] }>();
const branch = defineModel<BranchForm>({ required: true });
const platform = usePlatformStore();
const inputs = computed(() =>
  branch.value.kind === "WORKFLOW"
    ? ruleTargetView(platform, props.projectRef, branch.value.target)?.inputs
    : undefined,
);
const mode = computed({
  get: () =>
    branch.value.default ? "DEFAULT" : branch.value.when ? "WHEN" : "ALWAYS",
  set: (value: string) => {
    branch.value.default = value === "DEFAULT";
    branch.value.when = value === "WHEN" ? newTest() : undefined;
  },
});
function destination(event: Event) {
  const kind = (event.target as HTMLSelectElement).value;
  if (kind !== "WEBHOOK" && kind !== "WORKFLOW" && kind !== "AGENT") return;
  if (kind === "WEBHOOK" && !props.supportFiles) return;
  branch.value = {
    ...branch.value,
    kind,
    connectionRef: "",
    connectionVersion: undefined,
    target: newTarget(kind === "WORKFLOW" ? "WORKFLOW" : "AGENT"),
    automationText: "",
    files: [],
  };
}
function chooseRecipient(event: Event) {
  const option = props.recipients.find(
    (item) => item.ref === (event.target as HTMLSelectElement).value,
  );
  branch.value.connectionRef = option?.ref ?? "";
  branch.value.connectionVersion = option?.version;
}
function mapInputs(inputs: SourceTarget["inputs"]) {
  if (!inputs || branch.value.fields.length) return;
  branch.value.fields = inputs.map((input) => ({
    ...newField(),
    key: input.key,
    kind: input.type,
    required: input.required,
  }));
}
</script>
<template>
  <fieldset class="rule-branch">
    <legend>{{ $t("eventRules.branch", { number: index + 1 }) }}</legend>
    <div class="rule-row">
      <button
        type="button"
        class="button"
        :disabled="!index || branch.default"
        @click="$emit('move', -1)"
      >
        {{ $t("eventRules.up") }}
      </button>
      <button
        type="button"
        class="button"
        :disabled="index >= count - (hasDefault ? 2 : 1)"
        @click="$emit('move', 1)"
      >
        {{ $t("eventRules.down") }}
      </button>
      <button
        type="button"
        class="button"
        :disabled="count === 1 || (count === 2 && hasDefault && !index)"
        @click="$emit('remove')"
      >
        {{ $t("eventRules.removeBranch") }}
      </button>
    </div>
    <div class="rule-grid">
      <label class="field">
        <span>{{ $t("eventRules.branchKey") }}</span>
        <input
          v-model="branch.key"
          required
          maxlength="64"
          autocomplete="off"
        />
      </label>
      <label class="field">
        <span>{{ $t("eventRules.selectWhen") }}</span>
        <select v-model="mode">
          <option value="ALWAYS">{{ $t("eventRules.always") }}</option>
          <option value="WHEN">{{ $t("eventRules.byTest") }}</option>
          <option
            value="DEFAULT"
            :disabled="index === 0 || index !== count - 1"
          >
            {{ $t("eventRules.otherwise") }}
          </option>
        </select>
      </label>
    </div>
    <RuleCondition
      v-if="branch.when"
      v-model="branch.when"
      :depth="0"
      :path-list="pathList"
    />
    <div class="rule-grid">
      <label class="field">
        <span>{{ $t("eventRules.action") }}</span>
        <select :value="branch.kind" @change="destination">
          <option
            v-for="kind in supportFiles
              ? ['AGENT', 'WORKFLOW', 'WEBHOOK']
              : ['AGENT', 'WORKFLOW']"
            :key="kind"
            :value="kind"
          >
            {{ $t("eventRules.actionKind." + kind) }}
          </option>
        </select>
      </label>
      <RuleTargetPicker
        v-if="branch.kind !== 'WEBHOOK'"
        v-model="branch.target"
        :project-ref="projectRef"
        :label="$t('common.target')"
      />
      <label v-else class="field">
        <span>{{ $t("eventRules.recipient") }}</span>
        <select
          :value="
            recipientAvailable(branch, recipients) ? branch.connectionRef : ''
          "
          required
          @change="chooseRecipient"
        >
          <option disabled value="">
            {{ $t("eventRules.chooseRecipient") }}
          </option>
          <option v-for="item in recipients" :key="item.ref" :value="item.ref">
            {{ item.name }} · v{{ item.version }}
          </option>
        </select>
        <small
          v-if="branch.connectionRef && !recipientAvailable(branch, recipients)"
          class="field-error"
          >{{ $t("eventRules.changedConnection") }}</small
        >
        <small v-if="!recipients.length">{{
          $t("eventRules.noRecipients")
        }}</small>
      </label>
    </div>
    <label v-if="branch.kind === 'AGENT'" class="field">
      <span>{{ $t("eventRules.task") }}</span>
      <textarea
        v-model="branch.automationText"
        rows="3"
        maxlength="8000"
        required
      ></textarea>
    </label>
    <div v-if="inputs?.length">
      <h4>{{ $t("eventRules.workflowInputs") }}</h4>
      <ul>
        <li v-for="field in inputs" :key="field.key">
          {{ field.label }} · <code>{{ field.key }}</code> ·
          {{ $t("eventRules.type." + field.type)
          }}<template v-if="field.required">
            · {{ $t("eventRules.required") }}</template
          >
        </li>
      </ul>
      <button
        type="button"
        class="button"
        :disabled="!!branch.fields.length"
        @click="mapInputs(inputs)"
      >
        {{ $t("eventRules.copyInputs") }}
      </button>
    </div>
    <RuleFields
      v-model="branch.fields"
      :path-list="pathList"
      :inputs="inputs"
    />
    <section v-if="supportFiles">
      <h4>{{ $t("eventRules.files") }}</h4>
      <p>{{ $t("eventRules.fileHint") }}</p>
      <div v-for="(file, i) in branch.files" :key="i" class="rule-grid">
        <label class="field">
          <span>{{ $t("eventRules.relativePath") }}</span>
          <input
            v-model="file.path"
            required
            maxlength="512"
            placeholder="report.xlsx"
          />
        </label>
        <label v-if="branch.kind === 'WEBHOOK'" class="field">
          <span>{{ $t("eventRules.deliveryMode") }}</span>
          <select v-model="file.mode">
            <option value="INLINE">{{ $t("eventRules.inline") }}</option>
            <option value="LINK">{{ $t("eventRules.link") }}</option>
          </select>
        </label>
        <label
          ><input v-model="file.required" type="checkbox" />{{
            $t("eventRules.required")
          }}</label
        >
        <button type="button" class="button" @click="branch.files.splice(i, 1)">
          {{ $t("eventRules.removeFile") }}
        </button>
      </div>
      <button
        type="button"
        class="button"
        @click="branch.files.push({ path: '', mode: 'INLINE', required: true })"
      >
        {{ $t("eventRules.addFile") }}
      </button>
    </section>
  </fieldset>
</template>
<style scoped>
.rule-branch {
  display: grid;
  min-width: 0;
  margin: 0;
  padding: 16px;
  gap: 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius, 10px);
}
.rule-branch legend {
  font-weight: 600;
  padding-inline: 5px;
}
.rule-branch > section {
  display: grid;
  gap: 10px;
  min-width: 0;
}
.rule-branch > section > .button {
  justify-self: start;
}
</style>
