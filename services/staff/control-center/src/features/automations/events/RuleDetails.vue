<script setup lang="ts">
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
function targetName(kind: string, ref: string | undefined) {
  if (!ref) return;
  const item =
    kind === "AGENT"
      ? platform.agents[ref]
      : kind === "WORKFLOW"
        ? platform.workflows[ref]
        : props.receivers.find((item) => item.ref === ref);
  return item?.projectRef === props.projectRef ? item.name : ref;
}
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
      {{ targetName(rule.source.targetType ?? "", rule.source.targetRef) }} ·
      v{{ rule.source.targetVersion }}
      <span v-for="state in rule.source.outcomes" :key="state">
        · {{ t("states." + state) }}</span
      >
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
          v-for="target in rule.targets.filter(
            (item) => item.key === branch.key,
          )"
          :key="target.key"
        >
          <p>
            {{ t("eventRules.actionKind." + target.kind) }} ·
            {{
              targetName(target.kind, target.connectionRef || target.targetRef)
            }}
            · v{{ target.connectionVersion ?? target.targetVersion }}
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
        </template>
        <p v-for="field in branch.fields" :key="field.key">
          <code
            >{{ field.entire ? t("eventRules.entire") : field.path }} →
            {{ field.key }}</code
          >
          · {{ t("eventRules.type." + field.kind)
          }}<span v-if="field.fallbackJson">
            · {{ t("eventRules.fallback") }} {{ field.fallbackJson }}</span
          ><span v-if="field.required"> · {{ t("eventRules.required") }}</span>
        </p>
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
