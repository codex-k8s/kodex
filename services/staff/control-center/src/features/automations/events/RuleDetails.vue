<script setup lang="ts">
import { computed } from "vue";
import { ruleTargetStatus } from "./ruleTargets";
import type {
  AutomationCondition,
  AutomationDefinition,
  AutomationReceiver,
} from "@/shared/api/generated/openapi/types.gen";
import { useI18n } from "vue-i18n";
import { usePlatformStore } from "@/features/platform/store";
const props = defineProps<{
  rule: AutomationDefinition;
  projectRef: string;
  receivers: AutomationReceiver[];
}>();
const { t } = useI18n();
const platform = usePlatformStore();
function targetStatus(type?: string, ref?: string, version?: number) {
  if ((type === "AGENT" || type === "WORKFLOW") && ref) {
    return ruleTargetStatus(platform, props.projectRef, {
      type,
      ref,
      version,
      name: "",
    });
  }
}
const source = computed(() => {
  const { targetType, targetRef, targetVersion } = props.rule.source;
  return targetStatus(targetType, targetRef, targetVersion);
});
const targets = computed(() =>
  props.rule.targets.map((item) => {
    const status = targetStatus(item.kind, item.targetRef, item.targetVersion);
    const receiver =
      item.kind === "WEBHOOK"
        ? props.receivers.find(
            (receiver) =>
              receiver.ref === item.connectionRef &&
              receiver.projectRef === props.projectRef &&
              receiver.version === item.connectionVersion,
          )
        : undefined;
    return {
      ...item,
      title:
        item.kind === "WEBHOOK"
          ? (receiver?.name ?? item.connectionRef)
          : (status?.view?.name ?? item.targetRef),
      newerVersion: status?.newerVersion,
      labels: new Map(
        status?.view?.inputs?.map((field) => [field.key, field.label]),
      ),
    };
  }),
);
function describe(test: AutomationCondition): string {
  const operation = t("eventRules.op." + test.op);
  if (test.op === "AND" || test.op === "OR")
    return operation + " (" + (test.terms ?? []).map(describe).join(", ") + ")";
  return [test.path, operation, test.valueJson].filter(Boolean).join(" ");
}
</script>
<template>
  <div class="rule-details">
    <div class="event-row">
      <strong>{{ rule.name }}</strong>
      <span>{{
        t(
          rule.source.kind === "WEBHOOK"
            ? "eventRules.inbound"
            : "eventRules.finished",
        )
      }}</span>
      <span>{{ t("eventRules." + rule.routing.mode) }}</span>
    </div>
    <div v-if="rule.source.kind === 'WEBHOOK'">
      {{ rule.source.eventTypes?.join(", ") }}
    </div>
    <div v-else>
      {{ source?.view?.name ?? rule.source.targetRef }} · v{{
        rule.source.targetVersion
      }}
      <span v-for="state in rule.source.outcomes" :key="state">
        · {{ t("states." + state) }}</span
      >
      <p v-if="source?.newerVersion" class="rule-version-hint">
        {{ t("eventRules.newerTarget", { version: source.newerVersion }) }}
      </p>
    </div>
    <small
      >{{ t("eventRules.limit") }} · {{ rule.maxConcurrent }} ·
      {{ t("eventRules.attempts") }} · {{ rule.maxAttempts }}</small
    >
    <ol>
      <li v-for="branch in rule.routing.branches" :key="branch.key">
        <strong>{{ branch.key }}</strong> ·
        {{
          t(
            branch.default
              ? "eventRules.otherwise"
              : branch.when
                ? "eventRules.byTest"
                : "eventRules.always",
          )
        }}
        <p v-if="branch.when">{{ describe(branch.when) }}</p>
        <template
          v-for="target in targets.filter((item) => item.key === branch.key)"
          :key="target.key"
        >
          <p>
            {{ t("eventRules.actionKind." + target.kind) }} ·
            {{ target.title }}
            · v{{ target.connectionVersion ?? target.targetVersion }}
          </p>
          <p v-if="target.newerVersion" class="rule-version-hint">
            {{ t("eventRules.newerTarget", { version: target.newerVersion }) }}
          </p>
          <p v-if="target.automationText">{{ target.automationText }}</p>
          <p v-for="file in target.files" :key="file.path">
            {{ file.path }} ·
            {{
              t(file.mode === "LINK" ? "eventRules.link" : "eventRules.inline")
            }}<span v-if="file.required">
              · {{ t("eventRules.required") }}</span
            >
          </p>
          <p v-for="field in branch.fields" :key="field.key">
            <code
              >{{ field.entire ? t("eventRules.entire") : field.path }} →
              {{ field.key }}</code
            >
            <template v-if="target.labels.get(field.key)">
              · {{ target.labels.get(field.key) }}</template
            >
            · {{ t("eventRules.type." + field.kind)
            }}<span v-if="field.fallbackJson">
              · {{ t("eventRules.fallback") }} {{ field.fallbackJson }}</span
            ><span v-if="field.required">
              · {{ t("eventRules.required") }}</span
            >
          </p>
        </template>
      </li>
    </ol>
  </div>
</template>
<style scoped>
.rule-details {
  display: grid;
  gap: 7px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.rule-details ol,
.rule-details p {
  margin: 0;
}
.rule-details ol {
  padding-inline-start: 20px;
}
.rule-details li {
  padding-block: 6px;
  border-top: 1px solid var(--border);
}
.rule-details p {
  white-space: pre-wrap;
}
.rule-details small {
  color: var(--muted);
}
</style>
