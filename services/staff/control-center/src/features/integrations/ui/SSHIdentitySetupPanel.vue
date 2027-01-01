<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useSSHIdentitySetup } from "../ssh-identity-setup";
import type { SSHSetupContext } from "../ssh-identity-setup-api";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import IntegrationCredentialField from "./IntegrationCredentialField.vue";

const props = defineProps<{ context: SSHSetupContext; disabled?: boolean }>();
const emit = defineEmits<{ changed: [] }>();
const { t } = useI18n();
const prefix = useId();
const model = useSSHIdentitySetup(() => props.context);
const {
  privateKey,
  fileSelected,
  fileError,
  setup,
  busy,
  problem,
  needsReadback,
  pendingBeginKey,
  unavailable,
} = model;
const locked = computed(
  () => props.disabled || busy.value || unavailable.value,
);
const picker = ref<HTMLInputElement>();
let activePicker: HTMLInputElement | undefined;

function chooseFile() {
  if (locked.value || privateKey.value || !picker.value) return;
  activePicker = picker.value;
  activePicker.click();
}
function acceptFile(event: Event) {
  const input = event.currentTarget as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (activePicker !== input) return;
  activePicker = undefined;
  if (!locked.value && file) model.selectFile(file);
}
function resetPicker() {
  activePicker = undefined;
  if (picker.value) picker.value.value = "";
}
function suspend() {
  resetPicker();
  model.suspend();
}
function submit() {
  if (!locked.value) void model.submit();
}
const statusKey = computed(
  () => `integrations.sshSetupStates.${setup.value?.state ?? "PREPARED"}`,
);
watch(
  () => JSON.stringify(props.context),
  () => {
    resetPicker();
    model.resetContext();
  },
  { flush: "sync" },
);
watch(
  () => props.disabled,
  (disabled) => {
    if (disabled) suspend();
  },
  { flush: "sync" },
);
watch(
  () =>
    setup.value?.state === "COMPLETED"
      ? `${setup.value.ref}:${String(setup.value.version)}`
      : "",
  (value, previous) => {
    if (value && value !== previous) emit("changed");
  },
);
onMounted(() => window.addEventListener("pagehide", suspend));
onBeforeUnmount(() => {
  resetPicker();
  window.removeEventListener("pagehide", suspend);
});
</script>

<template>
  <section class="ssh-setup card" :aria-labelledby="`${prefix}-title`">
    <h3 :id="`${prefix}-title`">{{ t("integrations.sshSetupTitle") }}</h3>
    <p class="muted">{{ t("integrations.sshSetupBoundary") }}</p>
    <p>
      {{
        t(
          context.policy === "PROJECT_SHARED"
            ? "integrations.sshSetupShared"
            : "integrations.sshSetupPersonal",
        )
      }}
    </p>
    <ProblemNotice v-if="problem" :problem="problem" />
    <p v-if="setup" role="status">{{ t(statusKey) }}</p>
    <p v-if="needsReadback" class="muted">
      {{ t("integrations.sshSetupNeedsReadback") }}
    </p>
    <p v-if="unavailable">{{ t("integrations.sshSetupOwnerChanged") }}</p>
    <form @submit.prevent="submit">
      <div class="ssh-setup-actions">
        <input
          ref="picker"
          type="file"
          hidden
          :disabled="locked || !!privateKey"
          @change="acceptFile"
          @cancel="resetPicker"
        />
        <button
          type="button"
          class="button"
          :disabled="locked || !!privateKey"
          :aria-describedby="`${prefix}-file-help`"
          @click="fileSelected ? model.clearFile() : chooseFile()"
        >
          {{
            t(
              fileSelected
                ? "integrations.sshSetupRemoveFile"
                : "integrations.sshSetupChooseFile",
            )
          }}
        </button>
      </div>
      <p :id="`${prefix}-file-help`" class="muted" aria-live="polite">
        {{
          t(
            fileSelected
              ? "integrations.sshSetupFileSelected"
              : "integrations.sshSetupFileHelp",
          )
        }}
      </p>
      <p v-if="fileError" role="alert" class="field-error">
        {{
          t(
            fileError === "size"
              ? "integrations.sshSetupFileSize"
              : "integrations.sshSetupFileRead",
          )
        }}
      </p>
      <IntegrationCredentialField
        v-if="!fileSelected"
        v-model="privateKey"
        multiline
        :disabled="locked"
        @update:model-value="model.clearFile()"
      />
      <button
        class="button button--primary"
        type="submit"
        :disabled="locked || (!privateKey && !fileSelected)"
      >
        {{ t("integrations.sshSetupUpload") }}
      </button>
    </form>
    <div v-if="setup || pendingBeginKey" class="ssh-setup-actions">
      <button
        class="button"
        type="button"
        :disabled="busy || unavailable"
        @click="model.refresh()"
      >
        {{ t("integrations.sshSetupRead") }}
      </button>
      <button
        v-if="model.canObserve()"
        class="button"
        type="button"
        :disabled="disabled || busy || unavailable"
        @click="model.observe()"
      >
        {{ t("integrations.sshSetupObserve") }}
      </button>
      <button
        v-if="
          setup && ['PREPARED', 'ATTEMPTING', 'UNKNOWN'].includes(setup.state)
        "
        class="button"
        type="button"
        :disabled="busy || unavailable"
        @click="model.cancel()"
      >
        {{ t("integrations.sshSetupCancel") }}
      </button>
    </div>
  </section>
</template>

<style scoped>
.ssh-setup {
  display: grid;
  gap: 12px;
}
.ssh-setup h3,
.ssh-setup p {
  margin: 0;
}
.ssh-setup form {
  display: grid;
  gap: 12px;
}
.ssh-setup-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
