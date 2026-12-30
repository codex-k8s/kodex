<script setup lang="ts">
import { computed, defineAsyncComponent } from "vue";
import { useRoute, useRouter } from "vue-router";

import AutomationsWorkspace from "@/features/automations/AutomationsWorkspace.vue";
import { usePlatformStore } from "@/features/platform/store";
import { supportViewRef } from "@/shared/api/support-context";
import PageFrame from "@/shared/ui/PageFrame.vue";

const platform = usePlatformStore();
const EventsWorkspace = defineAsyncComponent(
  () => import("@/features/automations/events/EventsWorkspace.vue"),
);
const route = useRoute();
const assistantForm = computed(() => route.query.assistantForm === "1");
const router = useRouter();
const projectRef = computed(() => String(route.params.projectRef));
const initialScheduleRef = computed(() =>
  typeof route.query.scheduleRef === "string"
    ? route.query.scheduleRef
    : undefined,
);
const canSwitch = computed(
  () =>
    !assistantForm.value &&
    !supportViewRef() &&
    !platform.bootstrap?.supportViewRef &&
    !!platform.projects[projectRef.value]?.nextActions.includes(
      "CREATE_SCHEDULE",
    ),
);
const events = computed(
  () => canSwitch.value && route.query.source === "events",
);
const ruleRef = computed(() =>
  typeof route.query.ruleRef === "string" ? route.query.ruleRef : "",
);
const runRef = computed(() =>
  typeof route.query.runRef === "string" ? route.query.runRef : "",
);
function showEvents(show: boolean) {
  void router.replace({
    query: {
      ...route.query,
      source: show ? "events" : undefined,
      ruleRef: undefined,
      runRef: undefined,
    },
  });
}
function selectRule(ref: string) {
  void router.replace({ query: { ...route.query, ruleRef: ref || undefined } });
}
function selectSchedule(scheduleRef: string): void {
  if (route.query.scheduleRef === scheduleRef) return;
  void router.replace({ query: { ...route.query, scheduleRef } });
}
</script>

<template>
  <Teleport to="#assistant-form-slot" :disabled="!assistantForm" defer>
    <PageFrame
      :title="$t('automations.title')"
      :subtitle="$t(events ? 'eventRules.subtitle' : 'automations.subtitle')"
    >
      <template #actions>
        <nav
          v-if="canSwitch"
          :aria-label="$t('automations.title')"
          class="automation-sources"
        >
          <button
            type="button"
            class="button"
            :class="{ 'button--primary': !events }"
            :aria-pressed="!events"
            @click="showEvents(false)"
          >
            {{ $t("eventRules.calendar") }}
          </button>
          <button
            type="button"
            class="button"
            :class="{ 'button--primary': events }"
            :aria-pressed="events"
            @click="showEvents(true)"
          >
            {{ $t("eventRules.events") }}
          </button>
          <button
            v-if="events && runRef"
            type="button"
            class="button"
            @click="showEvents(true)"
          >
            {{ $t("eventRules.allEvents") }}
          </button>
        </nav>
      </template>
      <EventsWorkspace
        v-if="events"
        :key="projectRef"
        :project-ref="projectRef"
        :rule-ref="ruleRef"
        :run-ref="runRef"
        @select="selectRule"
      />
      <AutomationsWorkspace
        v-else
        :key="projectRef"
        :project-ref="projectRef"
        :initial-schedule-ref="initialScheduleRef"
        @select="selectSchedule"
      />
    </PageFrame>
  </Teleport>
</template>
<style scoped>
.automation-sources {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}
</style>
