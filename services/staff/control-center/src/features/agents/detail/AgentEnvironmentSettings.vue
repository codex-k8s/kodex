<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { RuntimeEnvironmentSet } from "@/shared/api/generated/openapi/types.gen";
import WorkspaceCommandSummary from "@/features/runtime/WorkspaceCommandSummary.vue";
import {
  publicationFields,
  runtimeTimeoutFields,
} from "@/features/runtime/environment-form";
import { agentDetailCopy } from "./copy";

const props = defineProps<{ environment: RuntimeEnvironmentSet }>();
const { locale } = useI18n();
const copy = computed(() => agentDetailCopy(locale.value).environment);
// Для закреплённой версии не используем сегодняшние настройки каталога.
const policy = computed(() => props.environment.currentVersion.policy);
const limits = computed(() => policy.value.resources.workspaceLimits);
const configuredQuotas = computed(() =>
  publicationFields.filter((key) => limits.value?.[key] !== undefined),
);
</script>

<template>
  <div class="agent-settings">
    <dl>
      <div>
        <dt>{{ copy.scope }}</dt>
        <dd>
          {{
            environment.scopeKind === "PROJECT"
              ? copy.project
              : copy.organization
          }}
        </dd>
      </div>
      <WorkspaceCommandSummary :policy="policy" />
      <div>
        <dt>{{ $t("runtime.webAccessMode") }}</dt>
        <dd>
          {{
            $t(`runtime.webAccessModeLabel.${policy.network.webAccess.mode}`)
          }}
        </dd>
      </div>
    </dl>
    <p v-if="policy.managedWorkspace" class="muted">
      {{ $t("runtime.commandLimits") }}
    </p>
    <strong>{{ $t("runtime.timeouts") }}</strong>
    <dl>
      <div v-for="key in runtimeTimeoutFields" :key="key">
        <dt>{{ $t("runtime." + key) }}</dt>
        <dd v-if="policy.resources[key] !== undefined">
          {{ policy.resources[key] }} {{ $t("runtime.secondUnit") }} ·
          {{ $t("runtime.environmentSource") }}
        </dd>
        <dd v-else>{{ $t("runtime.defaultDuration") }}</dd>
      </div>
    </dl>
    <strong>{{ $t("runtime.resultLimits.title") }}</strong>
    <dl v-if="configuredQuotas.length">
      <div v-for="key in configuredQuotas" :key="key">
        <dt>{{ $t(`runtime.resultLimits.${key}`) }}</dt>
        <dd>{{ limits?.[key] }}</dd>
      </div>
    </dl>
    <p v-else class="muted">{{ copy.noResultQuota }}</p>
  </div>
</template>

<style scoped>
.agent-settings,
.agent-settings dl {
  display: grid;
  min-width: 0;
  gap: 8px;
  margin: 0;
}
.agent-settings :deep(dl > div) {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr);
  gap: 12px;
  overflow-wrap: anywhere;
}
.agent-settings :deep(dt) {
  color: var(--muted);
}
.agent-settings :deep(dd) {
  margin: 0;
}
.agent-settings p {
  margin: 0;
  font-size: 0.82rem;
}
</style>
