<script setup lang="ts">
import { computed, nextTick, useId } from "vue";
import { nativeWorkflowEvidenceProfile } from "@/shared/api/workflow-pdlc";
import {
  missingWorkflowFileAccess,
  workflowArtifactFileNameIssue,
  workflowItem,
  workflowResultKinds,
  newWorkflowStepKey,
} from "./result-contract";

const props = defineProps<{
  evidenceProfile?: string;
  reviewSubjects?: ReadonlySet<string>;
  stepKey: string;
  dependencies: unknown;
  requirements: unknown;
  requiredCapabilities?: unknown;
  predecessors: { key: string; name: string; artifactKeys?: string[] }[];
  disabled: boolean;
}>();
const emit = defineEmits<{
  key: [value: string];
  dependencies: [value: string[]];
  requirements: [value: Record<string, unknown>[]];
}>();
const prefix = `workflow-results-${useId()}`;
const availableKinds = computed(() =>
  workflowResultKinds.filter(
    (kind) =>
      props.evidenceProfile === "GITHUB_PDLC_V1" ||
      !["REPOSITORY_FILE", "PR_COMMENT"].includes(kind),
  ),
);
const control = (index: number, key: string) =>
  `${prefix}-${String(index)}-${key}`;
const text = (value: unknown): string =>
  typeof value === "string" ? value : "";
const deps = computed(() =>
  Array.isArray(props.dependencies) &&
  props.dependencies.every((v) => typeof v === "string")
    ? props.dependencies
    : [],
);
function subjectOptions(kind: unknown): string[] {
  const allowed = props.reviewSubjects;
  if (!allowed || (kind !== "REVIEW" && kind !== "QA")) return deps.value;
  return deps.value.filter((key) => allowed.has(key));
}
const items = computed(() =>
  Array.isArray(props.requirements) && props.requirements.every(workflowItem)
    ? props.requirements
    : undefined,
);
const missingFileAccess = computed(() =>
  missingWorkflowFileAccess(items.value, props.requiredCapabilities),
);
const artifactFileNameIssues = computed(
  () =>
    items.value?.map((item) =>
      item.kind === "ARTIFACT"
        ? workflowArtifactFileNameIssue(text(item.fileName))
        : undefined,
    ) ?? [],
);
const dependencyChoices = computed(() => [
  ...props.predecessors,
  ...deps.value
    .filter((key) => !props.predecessors.some((item) => item.key === key))
    .map((key) => ({ key, name: "" })),
]);
function change(index: number, key: string, value: string): void {
  if (props.disabled || !items.value?.[index]) return;
  emit(
    "requirements",
    items.value.map((item, position) => {
      if (position !== index) return { ...item };
      if (key !== "kind") return { ...item, [key]: value };
      // Смена типа удаляет только поля прежнего типа, сохраняя ключ условия.
      const next: Record<string, unknown> = { key: item.key, kind: value };
      if (value === "ARTIFACT")
        Object.assign(next, { fileName: "", mediaType: "text/markdown" });
      if (
        [
          "PULL_REQUEST",
          "INTEGRATION_RECEIPT",
          "DEPLOYMENT",
          "REPOSITORY_FILE",
          "PR_COMMENT",
        ].includes(value)
      )
        next.repository = "";
      if (value === "REPOSITORY_FILE")
        Object.assign(next, { fileName: "", branch: "" });
      if (
        ["REPOSITORY_FILE", "PR_COMMENT"].includes(value) ||
        (value === "PULL_REQUEST" && props.evidenceProfile === "GITHUB_PDLC_V1")
      )
        next.targetRef = "";
      if (
        [
          "ARTIFACT_REVIEW",
          "REVIEW",
          "QA",
          "INTEGRATION_RECEIPT",
          "DEPLOYMENT",
        ].includes(value)
      )
        next.subjectStepKey = "";
      if (value === "ARTIFACT_REVIEW") next.subjectResultKey = "";
      if (
        value === "QA" &&
        nativeWorkflowEvidenceProfile(props.evidenceProfile)
      )
        next.evidenceKey = "";
      if (value === "INTEGRATION_RECEIPT")
        next.operation = "github.pull_request.merge";
      if (value === "DEPLOYMENT")
        Object.assign(next, { operation: "ssh.compose.deploy", targetRef: "" });
      return next;
    }),
  );
}
function add(): void {
  if (props.disabled || !items.value || items.value.length >= 4) return;
  const typeId = control(items.value.length, "kind");
  emit("requirements", [
    ...items.value.map((item) => ({ ...item })),
    {
      key: newWorkflowStepKey(items.value.map((item) => item.key)),
      kind: "ARTIFACT",
      fileName: "",
      mediaType: "text/markdown",
    },
  ]);
  void nextTick(() => document.getElementById(typeId)?.focus());
}
function remove(index: number): void {
  if (!props.disabled && items.value)
    emit(
      "requirements",
      items.value
        .filter((_, position) => position !== index)
        .map((item) => ({ ...item })),
    );
}
function selectDependencies(event: Event): void {
  if (props.disabled || !(event.target instanceof HTMLSelectElement)) return;
  emit(
    "dependencies",
    Array.from(event.target.selectedOptions, (option) => option.value),
  );
}
</script>

<template>
  <fieldset :disabled="disabled" class="workflow-result-contract">
    <legend>{{ $t("workflowResults.title") }}</legend>
    <label class="field">
      <span>{{ $t("workflowResults.key") }}</span>
      <input
        :id="`${prefix}-key`"
        :name="`${prefix}-key`"
        :value="stepKey"
        maxlength="96"
        @input="
          !disabled && emit('key', ($event.target as HTMLInputElement).value)
        "
      />
    </label>
    <label class="field">
      <span>{{ $t("workflowResults.dependencies") }}</span>
      <select
        :id="`${prefix}-dependencies`"
        :name="`${prefix}-dependencies`"
        multiple
        :value="deps"
        @change="selectDependencies"
      >
        <option
          v-for="prior in dependencyChoices"
          :key="prior.key"
          :value="prior.key"
        >
          {{ prior.name || $t("workflowResults.unknownDependency") }} ·
          {{ prior.key }}
        </option>
      </select>
    </label>
    <p>{{ $t("workflowResults.help") }}</p>
    <p v-if="missingFileAccess" class="field-error" role="status">
      {{ $t("workflowResults.missingFileAccess") }}
    </p>
    <p v-if="!items" class="field-error" role="status">
      {{ $t("workflowResults.invalid") }}
    </p>
    <fieldset v-for="(item, index) in items ?? []" :key="index">
      <legend>{{ $t("workflowResults.result", { number: index + 1 }) }}</legend>
      <label class="field"
        ><span>{{ $t("workflowResults.resultKey") }}</span
        ><input
          :id="control(index, 'key')"
          :name="control(index, 'key')"
          :value="text(item.key)"
          maxlength="96"
          @input="
            change(index, 'key', ($event.target as HTMLInputElement).value)
          "
      /></label>
      <label class="field"
        ><span>{{ $t("workflowResults.kind") }}</span
        ><select
          :id="control(index, 'kind')"
          :name="control(index, 'kind')"
          :value="text(item.kind)"
          @change="
            change(index, 'kind', ($event.target as HTMLSelectElement).value)
          "
        >
          <option v-for="kind in availableKinds" :key="kind" :value="kind">
            {{ $t(`workflowResults.kinds.${kind}`) }}
          </option>
        </select></label
      >
      <template v-if="item.kind === 'ARTIFACT'">
        <div class="field">
          <label :for="control(index, 'fileName')">{{
            $t("workflowResults.fileName")
          }}</label>
          <input
            :id="control(index, 'fileName')"
            :name="control(index, 'fileName')"
            :value="text(item.fileName)"
            maxlength="160"
            :aria-describedby="
              artifactFileNameIssues[index]
                ? control(index, 'fileNameIssue')
                : undefined
            "
            :aria-invalid="
              artifactFileNameIssues[index] === 'format' ||
              artifactFileNameIssues[index] === 'reserved' ||
              undefined
            "
            @input="
              change(
                index,
                'fileName',
                ($event.target as HTMLInputElement).value,
              )
            "
          />
          <small
            :id="control(index, 'fileNameIssue')"
            class="workflow-result-contract__file-feedback"
            :class="{
              'workflow-result-contract__file-error':
                artifactFileNameIssues[index] !== 'required',
            }"
            role="status"
            >{{
              artifactFileNameIssues[index]
                ? $t(
                    `workflowResults.fileNameIssues.${artifactFileNameIssues[index]}`,
                  )
                : ""
            }}</small
          >
        </div>
        <label class="field">
          <span>{{ $t("workflowResults.mediaType") }}</span>
          <input
            :id="control(index, 'mediaType')"
            :name="control(index, 'mediaType')"
            :value="text(item.mediaType)"
            maxlength="160"
            @input="
              change(
                index,
                'mediaType',
                ($event.target as HTMLInputElement).value,
              )
            "
          />
        </label>
      </template>
      <template v-if="item.kind === 'REPOSITORY_FILE'">
        <label
          v-for="field in ['fileName', 'branch']"
          :key="field"
          class="field"
        >
          <span>{{
            $t(
              field === "fileName"
                ? "workflowResults.path"
                : "workflowResults.branch",
            )
          }}</span>
          <input
            :id="control(index, field)"
            :name="control(index, field)"
            :value="text(item[field])"
            :maxlength="field === 'fileName' ? 1024 : 255"
            @input="
              change(index, field, ($event.target as HTMLInputElement).value)
            "
          />
        </label>
      </template>
      <label
        v-if="
          [
            'PULL_REQUEST',
            'INTEGRATION_RECEIPT',
            'DEPLOYMENT',
            'REPOSITORY_FILE',
            'PR_COMMENT',
          ].includes(text(item.kind))
        "
        class="field"
        ><span>{{ $t("workflowResults.repository") }}</span
        ><input
          :id="control(index, 'repository')"
          :name="control(index, 'repository')"
          :value="text(item.repository)"
          maxlength="200"
          @input="
            change(
              index,
              'repository',
              ($event.target as HTMLInputElement).value,
            )
          "
      /></label>
      <label
        v-if="
          [
            'ARTIFACT_REVIEW',
            'REVIEW',
            'QA',
            'INTEGRATION_RECEIPT',
            'DEPLOYMENT',
          ].includes(text(item.kind))
        "
        class="field"
        ><span>{{ $t("workflowResults.subject") }}</span
        ><select
          :id="control(index, 'subject')"
          :name="control(index, 'subject')"
          :value="text(item.subjectStepKey)"
          @change="
            change(
              index,
              'subjectStepKey',
              ($event.target as HTMLSelectElement).value,
            )
          "
        >
          <option value="">{{ $t("workflowResults.missing") }}</option>
          <option
            v-if="
              item.subjectStepKey &&
              !subjectOptions(item.kind).includes(text(item.subjectStepKey))
            "
            disabled
            :value="text(item.subjectStepKey)"
          >
            {{ text(item.subjectStepKey) }} ·
            {{ $t("workflowResults.unknownDependency") }}
          </option>
          <option
            v-for="key in subjectOptions(item.kind)"
            :key="key"
            :value="key"
          >
            {{ predecessors.find((prior) => prior.key === key)?.name || key }}
          </option>
        </select></label
      >
      <p
        v-if="
          reviewSubjects &&
          (item.kind === 'REVIEW' || item.kind === 'QA') &&
          !subjectOptions(item.kind).includes(text(item.subjectStepKey))
        "
        class="field-error"
        role="status"
      >
        {{ $t("workflowResults.reviewSubjectHelp") }}
      </p>
      <label v-if="item.kind === 'ARTIFACT_REVIEW'" class="field">
        <span>{{ $t("workflowResults.subjectResult") }}</span>
        <select
          :id="control(index, 'subject-result')"
          :name="control(index, 'subject-result')"
          :disabled="disabled"
          :value="text(item.subjectResultKey)"
          @change="
            change(
              index,
              'subjectResultKey',
              ($event.target as HTMLSelectElement).value,
            )
          "
        >
          <option value="">{{ $t("workflowResults.missing") }}</option>
          <option
            v-for="key in predecessors.find(
              (prior) => prior.key === item.subjectStepKey,
            )?.artifactKeys ?? []"
            :key="key"
            :value="key"
          >
            {{ key }}
          </option>
          <option
            v-if="
              text(item.subjectResultKey) &&
              !predecessors
                .find((prior) => prior.key === item.subjectStepKey)
                ?.artifactKeys?.includes(text(item.subjectResultKey))
            "
            :value="text(item.subjectResultKey)"
            disabled
          >
            {{ $t("workflowResults.unknownDependency") }} ·
            {{ text(item.subjectResultKey) }}
          </option>
        </select>
      </label>
      <label
        v-if="
          item.kind === 'DEPLOYMENT' ||
          (evidenceProfile === 'GITHUB_PDLC_V1' &&
            ['REPOSITORY_FILE', 'PR_COMMENT', 'PULL_REQUEST'].includes(
              text(item.kind),
            ))
        "
        class="field"
        ><span>{{
          $t(
            item.kind === "DEPLOYMENT"
              ? "workflowResults.target"
              : "workflowResults.pullNumber",
          )
        }}</span
        ><input
          :id="control(index, 'target')"
          :name="control(index, 'target')"
          :value="text(item.targetRef)"
          maxlength="96"
          @input="
            change(
              index,
              'targetRef',
              ($event.target as HTMLInputElement).value,
            )
          "
      /></label>
      <label
        v-if="
          item.kind === 'QA' && nativeWorkflowEvidenceProfile(evidenceProfile)
        "
        class="field"
      >
        <span>{{ $t("workflowResults.evidenceKey") }}</span>
        <select
          :id="control(index, 'evidenceKey')"
          :name="control(index, 'evidenceKey')"
          :value="text(item.evidenceKey)"
          @change="
            change(
              index,
              'evidenceKey',
              ($event.target as HTMLSelectElement).value,
            )
          "
        >
          <option value="">{{ $t("workflowResults.missing") }}</option>
          <option
            v-for="report in items?.filter(
              (value) =>
                value.kind === 'ARTIFACT' &&
                value.mediaType === 'application/json',
            )"
            :key="text(report.key)"
            :value="text(report.key)"
          >
            {{ text(report.key) }}
          </option>
        </select>
      </label>
      <button class="button" type="button" @click="remove(index)">
        {{ $t("workflowResults.remove") }}
      </button>
    </fieldset>
    <button
      class="button"
      type="button"
      :disabled="disabled || !items || items.length >= 4"
      @click="add"
    >
      {{ $t("workflowResults.add") }}
    </button>
  </fieldset>
</template>

<style scoped>
.workflow-result-contract,
.workflow-result-contract fieldset {
  display: grid;
  gap: 12px;
  min-width: 0;
}
.workflow-result-contract select,
.workflow-result-contract input {
  min-width: 0;
  max-width: 100%;
}
.workflow-result-contract__file-feedback:empty {
  position: absolute;
}
.workflow-result-contract__file-error {
  color: var(--danger);
}
</style>
