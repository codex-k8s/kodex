<script setup lang="ts">
import { inject, ref, watch } from "vue";
import { asProblem } from "@/shared/api/problem";
import { usePlatformStore } from "@/features/platform/store";
import { useSessionStore } from "@/features/session/store";
import { enterSupportView } from "@/features/session/support-api";
import {
  rememberSupportTarget,
  takeSupportTarget,
  switchSupportContext,
} from "@/features/session/support-switch";
import type { AccessSubject } from "@/shared/api/generated/openapi/types.gen";
import ModalDialog from "@/shared/ui/ModalDialog.vue";

const props = defineProps<{ subject: AccessSubject }>();
const canStart = inject("kodex-support-allowed", ref(false));
const platform = usePlatformStore();
const session = useSessionStore();
const open = ref(false);
const confirmed = ref(false);
const busy = ref(false);
const failure = ref("");
const reason = ref("");
watch(
  [canStart, () => platform.bootstrap],
  ([allowed, actor]) => {
    if (!allowed || !actor || actor.currentUser.ref === props.subject.ref) {
      open.value = false;
      return;
    }
    if (takeSupportTarget(sessionStorage, actor, props.subject.ref)) {
      confirmed.value = true;
      open.value = true;
    }
  },
  { immediate: true },
);
async function submit() {
  const actor = platform.bootstrap;
  if (!actor || busy.value || !canStart.value) return;
  busy.value = true;
  failure.value = "";
  try {
    if (!confirmed.value) {
      rememberSupportTarget(sessionStorage, actor, props.subject.ref);
      await session.beginLogin(
        "/administration/access/participants?memberRef=" +
          encodeURIComponent(props.subject.ref),
        true,
      );
      return;
    }
    const result = await enterSupportView(
      props.subject.ref,
      reason.value.trim(),
    );
    if (result.state !== "ACTIVE" || result.subjectRef !== props.subject.ref)
      throw new Error("Member view changed");
    switchSupportContext(true);
  } catch (error) {
    failure.value =
      asProblem(error).code === "FRESH_AUTHENTICATION_REQUIRED"
        ? "supportView.freshRequired"
        : "supportView.failed";
    confirmed.value = false;
  } finally {
    busy.value = false;
  }
}
function close() {
  if (busy.value) return;
  open.value = confirmed.value = false;
  failure.value = "";
  reason.value = "";
}
</script>
<template>
  <button
    v-if="
      canStart &&
      platform.bootstrap &&
      platform.bootstrap.currentUser.ref !== subject.ref
    "
    type="button"
    class="button"
    @click="open = true"
  >
    {{ $t("supportView.start") }}
  </button>
  <ModalDialog
    v-if="open"
    :title="$t('supportView.confirm')"
    :busy="busy"
    @close="close"
  >
    <form class="support-action" @submit.prevent="submit">
      <p>{{ $t("supportView.explanation", { name: subject.displayName }) }}</p>
      <label v-if="confirmed" class="field"
        >{{ $t("supportView.reason") }}
        <input
          v-model="reason"
          required
          maxlength="500"
          :disabled="busy"
          :placeholder="$t('supportView.placeholder')"
          autocomplete="off"
        />
      </label>
      <p v-else>{{ $t("supportView.reauth") }}</p>
      <p v-if="failure" role="alert">{{ $t(failure) }}</p>
      <div class="support-actions">
        <button class="button" :disabled="busy" type="button" @click="close">
          {{ $t("supportView.cancel") }}
        </button>
        <button
          class="button button--primary"
          :disabled="busy || (confirmed && !reason.trim())"
          type="submit"
        >
          {{ $t(confirmed ? "supportView.enter" : "supportView.signIn") }}
        </button>
      </div>
    </form>
  </ModalDialog>
</template>
<style scoped>
.support-action {
  display: grid;
  gap: 14px;
  overflow-wrap: anywhere;
}
.support-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
}
</style>
