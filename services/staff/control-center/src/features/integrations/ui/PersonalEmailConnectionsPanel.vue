<script setup lang="ts">
import { useId } from "vue";
import { useI18n } from "vue-i18n";
import { RouterLink } from "vue-router";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import type { usePersonalEmailConnections } from "../personal-email-connections";
const { t } = useI18n(),
  prefix = useId();
const emit = defineEmits<{ open: [] }>();
const { model } = defineProps<{
  model: ReturnType<typeof usePersonalEmailConnections>;
}>();
const {
  name,
  nameValid,
  sender,
  busy,
  loading,
  requiresRefresh,
  problem,
  pending,
  createdRef,
} = model;
</script>

<template>
  <div class="stack">
    <header class="stack">
      <p>{{ t("personalEmail.description") }}</p>
    </header>
    <ProblemNotice v-if="problem" :problem="problem" />
    <p v-if="requiresRefresh" role="status">
      {{ t("personalEmail.refreshRequired") }}
    </p>
    <div v-if="pending" class="stack" role="alert">
      <p>{{ t("personalEmail.pending") }}</p>
      <button
        class="button"
        type="button"
        :disabled="busy || loading"
        @click="model.recover()"
      >
        {{ t("personalEmail.recover") }}
      </button>
    </div>
    <div v-if="createdRef" role="status" class="stack">
      <p>{{ t("personalEmail.created") }}</p>
      <RouterLink
        class="button"
        @click="emit('open')"
        :to="{
          name: 'integrations',
          query: { section: 'personal', connectionRef: createdRef },
        }"
        >{{ t("personalEmail.open") }}</RouterLink
      >
    </div>
    <form class="stack" @submit.prevent="model.create()">
      <label class="field" :for="`${prefix}-name`"
        ><span>{{ t("personalEmail.name") }}</span
        ><input
          :id="`${prefix}-name`"
          v-model="name"
          required
          maxlength="320"
          :aria-invalid="Boolean(name) && !nameValid"
          :disabled="busy || loading"
      /></label>
      <label class="field" :for="`${prefix}-sender`"
        ><span>{{ t("personalEmail.sender") }}</span
        ><input
          :id="`${prefix}-sender`"
          v-model="sender"
          type="email"
          autocomplete="email"
          required
          maxlength="320"
          :disabled="busy || loading"
      /></label>
      <button
        class="button button--primary"
        type="submit"
        :disabled="
          busy || loading || requiresRefresh || !nameValid || !sender.trim()
        "
      >
        {{ t("personalEmail.create") }}
      </button>
      <p class="muted">{{ t("personalEmail.noRights") }}</p>
    </form>
  </div>
</template>
