<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { RuntimeEnvironmentSet } from "@/shared/api/generated/openapi/types.gen";
import WorkspaceCommandSummary from "@/features/runtime/WorkspaceCommandSummary.vue";
import WorkspaceResultSummary from "@/features/runtime/WorkspaceResultSummary.vue";
import { durationDays } from "@/features/runtime/runtime-duration";
import { runtimeTimeoutFields } from "@/features/runtime/environment-form";
import { agentDetailCopy } from "./copy";

const props = defineProps<{ environment: RuntimeEnvironmentSet }>();
const { locale } = useI18n();
const copy = computed(() => agentDetailCopy(locale.value).environment);
// Для закреплённой версии не используем сегодняшние настройки каталога.
const policy = computed(() => props.environment.currentVersion.policy);
const limits = computed(() => policy.value.resources.workspaceLimits);
const web = computed(() => policy.value.network.webAccess);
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
      <WorkspaceCommandSummary
        :version="environment.currentVersion"
        commands-only
      />
      <div>
        <dt>{{ $t("runtime.webAccessMode") }}</dt>
        <dd>
          {{ $t(`runtime.webAccessModeLabel.${web.mode}`) }}
        </dd>
      </div>
      <div v-if="web.excludedDomains?.length">
        <dt>{{ $t("runtime.exclusions") }}</dt>
        <dd>{{ web.excludedDomains.join(", ") }}</dd>
      </div>
      <div v-if="web.rules.length">
        <dt>{{ $t("capabilityAuthority.webRules") }}</dt>
        <dd>
          <ul>
            <li v-for="rule in web.rules" :key="rule.domainPattern">
              <strong>{{ rule.domainPattern }}</strong>
              <code
                >{{ rule.protocol }} {{ rule.port }} ·
                {{ rule.httpMethods.join(", ") }}</code
              >
            </li>
          </ul>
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
          {{ policy.resources[key] }} {{ $t("runtime.secondUnit")
          }}{{ durationDays(policy.resources[key], locale) }} ·
          {{ $t("runtime.environmentSource") }}
        </dd>
        <dd v-else>{{ $t("runtime.defaultDuration") }}</dd>
      </div>
    </dl>
    <strong>{{ $t("runtime.resultLimits.title") }}</strong>
    <WorkspaceResultSummary :limits="limits" />
  </div>
</template>

<style scoped>
.agent-settings {
  container-type: inline-size;
}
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
.agent-settings ul {
  display: grid;
  gap: 6px;
  list-style: none;
  margin: 0;
  padding: 0;
}
.agent-settings code {
  display: block;
  font-size: 0.85em;
}
.agent-settings p {
  margin: 0;
  font-size: 0.82rem;
}
@container (max-width: 380px) {
  .agent-settings :deep(dl > div) {
    grid-template-columns: minmax(0, 1fr);
    gap: 2px;
  }
}
</style>
