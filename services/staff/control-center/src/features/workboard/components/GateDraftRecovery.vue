<script setup lang="ts">
import { proxySignInHome } from "@/shared/api/proxy-session-recovery";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import type { useGateDraftRecovery } from "../gate-draft-recovery";

defineProps<{ recovery: ReturnType<typeof useGateDraftRecovery> }>();
</script>
<template>
  <ModalDialog :title="$t('decisions.verifySession')" size="sm" busy>
    <p v-if="recovery.state.value === 'discarded'" role="alert">
      {{ $t("decisions.draftDiscarded") }}
    </p>
    <template v-else>
      <p role="status">{{ $t("decisions.draftPaused") }}</p>
      <p v-if="recovery.state.value === 'login'" role="alert">
        {{ $t("decisions.loginRequired") }}
        <a :href="proxySignInHome" target="_blank" rel="noopener noreferrer">
          {{ $t("decisions.loginSeparate") }}
        </a>
      </p>
      <p v-if="recovery.state.value === 'unavailable'" role="alert">
        {{ $t("decisions.verifyUnavailable") }}
      </p>
    </template>
    <template #actions>
      <button
        v-if="recovery.state.value !== 'discarded'"
        type="button"
        class="button button--primary"
        :disabled="recovery.state.value === 'checking'"
        @click="recovery.check"
      >
        {{
          recovery.state.value === "checking"
            ? $t("common.loading")
            : $t("decisions.verifySession")
        }}
      </button>
      <button type="button" class="button" @click="recovery.discard">
        {{
          recovery.state.value === "discarded"
            ? $t("common.refresh")
            : $t("decisions.discardDraft")
        }}
      </button>
    </template>
  </ModalDialog>
</template>
