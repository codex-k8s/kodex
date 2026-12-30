<script setup lang="ts">
import { useI18n } from "vue-i18n";
import type {
  AutomationReceiver,
  AutomationRule,
} from "@/shared/api/generated/openapi/types.gen";
import RuleStatus from "./RuleStatus.vue";
const props = defineProps<{
  items: AutomationReceiver[];
  allowed: boolean;
  busy: boolean;
  selected?: AutomationRule;
}>();
defineEmits<{
  sign: [receiver?: AutomationReceiver];
  toggle: [receiver: AutomationReceiver];
  test: [receiver: AutomationReceiver, key: string];
}>();
const { t } = useI18n();
function tests(item: AutomationReceiver) {
  if (
    props.selected?.currentRevision?.rule.source.kind !== "RUN_FINISHED" ||
    !item.enabled ||
    !item.nextActions.includes("TEST")
  )
    return [];
  return props.selected.currentRevision.rule.targets.filter(
    (target) =>
      target.kind === "WEBHOOK" &&
      target.connectionRef === item.ref &&
      target.connectionVersion === item.version,
  );
}
</script>
<template>
  <section class="rule-receivers">
    <div class="event-row">
      <h3>{{ t("eventRules.connections") }}</h3>
      <button
        v-if="allowed"
        class="button button--primary"
        type="button"
        :disabled="busy"
        @click="$emit('sign')"
      >
        {{ t("eventRules.newConnection") }}
      </button>
    </div>
    <p>{{ t("eventRules.recipientsHint") }}</p>
    <p v-if="!items.length && !busy">{{ t("eventRules.emptyRecipients") }}</p>
    <article v-for="item in items" :key="item.ref">
      <div class="event-row">
        <strong>{{ item.name }}</strong>
        <small>v{{ item.version }}</small>
        <RuleStatus :state="item.enabled ? 'ENABLED' : 'DISABLED'" />
      </div>
      <code>{{ item.origin }}{{ item.path }}</code>
      <small
        >{{
          item.authScheme === "HMAC_SHA256_BEARER"
            ? "HMAC-SHA256 + Bearer"
            : "HMAC-SHA256"
        }}
        ·
        {{
          t(item.idempotent ? "eventRules.deduplicates" : "eventRules.noDedup")
        }}</small
      >
      <div v-if="allowed" class="event-row">
        <button
          v-if="item.nextActions.includes('EDIT')"
          :disabled="busy"
          class="button"
          type="button"
          @click="$emit('sign', item)"
        >
          {{ t("eventRules.editConnection") }}
        </button>
        <button
          v-if="item.nextActions.includes(item.enabled ? 'DISABLE' : 'ENABLE')"
          :disabled="busy"
          class="button"
          type="button"
          @click="$emit('toggle', item)"
        >
          {{
            t(
              item.enabled
                ? "eventRules.command.DISABLE"
                : "eventRules.command.ENABLE",
            )
          }}
        </button>
        <button
          v-for="target in tests(item)"
          :key="target.key"
          class="button"
          type="button"
          :disabled="busy"
          @click="$emit('test', item, target.key)"
        >
          {{ t("eventRules.testDelivery") }} · {{ target.key }}
        </button>
      </div>
      <small
        v-if="
          allowed &&
          item.enabled &&
          item.nextActions.includes('TEST') &&
          !tests(item).length
        "
        >{{ t("eventRules.testUnavailable") }}</small
      >
    </article>
  </section>
</template>
<style scoped>
.rule-receivers,
.rule-receivers article {
  display: grid;
  min-width: 0;
  gap: 10px;
  overflow-wrap: anywhere;
}
.rule-receivers article {
  padding-block: 14px;
  border-top: 1px solid var(--border);
}
.rule-receivers small {
  color: var(--muted);
}
.rule-receivers h3,
.rule-receivers p {
  margin: 0;
}
</style>
