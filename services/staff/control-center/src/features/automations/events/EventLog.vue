<script setup lang="ts">
import { ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import type {
  AutomationAction,
  AutomationRule,
  AutomationEvent,
} from "@/shared/api/generated/openapi/types.gen";
import { runPath } from "@/shared/routes";
import { eventLabel, keepEventFocus } from "./history";
import { eventRuleMessages } from "./messages";
import RuleStatus from "./RuleStatus.vue";
const props = defineProps<{
  projectRef: string;
  items: AutomationEvent[];
  rules: AutomationRule[];
  busy: boolean;
  allowed: boolean;
  more: boolean;
}>();
defineEmits<{
  more: [];
  rule: [ref: string];
  command: [event: AutomationEvent, action: "CANCEL" | "REPROCESS"];
  retry: [action: AutomationAction];
}>();
const { t, locale } = useI18n();
const log = ref<HTMLElement>();
watch(
  () => props.items,
  () => {
    if (log.value) void keepEventFocus(log.value);
  },
);
function date(value: string) {
  return new Date(value).toLocaleString(locale.value);
}
function explain(reason: string, status = 0) {
  if (
    reason === "WORKFLOW_DELIVERY_REJECTED" &&
    [301, 302, 303, 307, 308].includes(status)
  ) {
    return t("eventRules.redirectBlocked");
  }
  return Object.hasOwn(eventRuleMessages.ru.reason, reason)
    ? t("eventRules.reason." + reason)
    : t("eventRules.unknownReason");
}
</script>
<template>
  <div ref="log" class="rule-log" tabindex="-1">
    <p v-if="!items.length && !busy">{{ t("eventRules.emptyHistory") }}</p>
    <article v-for="event in items" :key="event.ref" tabindex="-1">
      <div class="event-row">
        <time :datetime="event.createdAt">{{ date(event.createdAt) }}</time>
        <strong>{{ eventLabel(event, t) }}</strong>
        <RuleStatus :state="event.state" />
        <button
          class="button"
          type="button"
          :disabled="busy"
          @click="$emit('rule', event.ruleRef)"
        >
          {{
            rules.find((item) => item.ref === event.ruleRef)?.name ??
            t("eventRules.revision")
          }}
          · {{ t("eventRules.version", { n: event.revision }) }}
        </button>
      </div>
      <p v-if="event.reason">
        {{
          event.parentRunRef && event.reason === "EVENT_TYPE"
            ? t("eventRules.outcomeFiltered")
            : explain(event.reason)
        }}
      </p>
      <RouterLink
        v-if="event.parentRunRef"
        :to="runPath(event.parentRunRef, projectRef)"
        >{{ t("eventRules.parent") }}</RouterLink
      >
      <div
        v-for="action in event.actions"
        :key="action.ref"
        class="rule-log__branch"
      >
        <div class="event-row">
          <strong
            >{{ t("eventRules.branchLabel") }} · {{ action.branchKey }}</strong
          >
          <RuleStatus :state="action.state" />
          <span
            v-if="
              action.reason && action.reason !== action.attempts.at(-1)?.code
            "
            >{{ explain(action.reason) }}</span
          >
          <RouterLink
            v-if="action.runRef"
            :to="runPath(action.runRef, projectRef)"
            >{{ t("eventRules.child") }}</RouterLink
          >
          <button
            v-if="allowed && action.nextActions.includes('RETRY')"
            type="button"
            class="button"
            :disabled="busy"
            :aria-label="
              t('eventRules.retryBranch', { branch: action.branchKey })
            "
            @click="$emit('retry', action)"
          >
            {{ t("eventRules.command.RETRY") }}
          </button>
        </div>
        <small v-if="action.deliveryRef"
          >{{ t("eventRules.delivery") }} ·
          <code>{{ action.deliveryRef }}</code></small
        >
        <small v-if="action.nextAttemptAt"
          >{{ t("eventRules.retryAt") }} ·
          {{ date(action.nextAttemptAt) }}</small
        >
        <ol v-if="action.attempts.length">
          <li
            v-for="attempt in action.attempts"
            :key="attempt.attempt"
            class="event-row"
          >
            <span>{{ t("eventRules.attempt", { n: attempt.attempt }) }}</span>
            <RuleStatus :state="attempt.outcome" />
            <time :datetime="attempt.createdAt">{{
              date(attempt.createdAt)
            }}</time>
            <span v-if="attempt.httpStatus">HTTP {{ attempt.httpStatus }}</span>
            <small v-if="attempt.code">{{
              explain(attempt.code, attempt.httpStatus)
            }}</small>
          </li>
        </ol>
      </div>
      <details>
        <summary>{{ t("common.advanced") }}</summary>
        <p>
          {{ t("eventRules.event") }} · <code>{{ event.ref }}</code>
        </p>
        <p>
          {{ t("eventRules.revision") }} · <code>{{ event.ruleRef }}</code>
        </p>
        <p v-if="event.chainRef">
          {{ t("eventRules.chain") }} · <code>{{ event.chainRef }}</code> ·
          {{ t("eventRules.depth", { depth: event.depth }) }}
        </p>
      </details>
      <div v-if="allowed" class="event-row">
        <template v-for="key in ['CANCEL', 'REPROCESS'] as const" :key="key">
          <button
            v-if="event.nextActions.includes(key)"
            type="button"
            class="button"
            :disabled="busy"
            @click="$emit('command', event, key)"
          >
            {{ t("eventRules.command." + key) }}
          </button>
        </template>
      </div>
    </article>
    <button
      v-if="more"
      class="button"
      type="button"
      :disabled="busy"
      @click="$emit('more')"
    >
      {{ t("eventRules.more") }}
    </button>
  </div>
</template>
<style scoped>
.rule-log,
.rule-log article,
.rule-log__branch {
  display: grid;
  min-width: 0;
  gap: 8px;
  overflow-wrap: anywhere;
}
.rule-log article {
  padding-block: 14px;
  border-top: 1px solid var(--border);
}
.rule-log__branch {
  padding: 10px;
  border-inline-start: 3px solid var(--border);
}
.rule-log ol,
.rule-log p {
  padding: 0;
  margin: 0;
}
.rule-log time,
.rule-log small {
  font-size: 0.875rem;
  color: var(--muted);
}
.rule-log summary {
  cursor: pointer;
  min-height: 32px;
}
</style>
