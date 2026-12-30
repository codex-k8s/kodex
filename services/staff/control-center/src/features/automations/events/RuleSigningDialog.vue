<script setup lang="ts">
import { computed, ref, useId, onBeforeUnmount } from "vue";
import { useI18n } from "vue-i18n";
import type { AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import {
  type Registration,
  type SigningMaterial,
  type SigningMode,
  takeSigningMaterial,
  validDestination,
} from "./signing";

const props = defineProps<{
  mode: "NEW" | "INCOMING" | "OUTGOING";
  initial?: Registration;
  title?: string;
  busy: boolean;
  problem?: AppProblem;
  submit: (
    material: SigningMaterial,
    registration?: Registration,
  ) => Promise<void>;
}>();
const emit = defineEmits<{ close: [] }>();
const { t } = useI18n();
const prefix = "event-signing-" + useId();
const name = ref(props.initial?.name ?? "");
const origin = ref(props.initial?.origin ?? "");
const path = ref(props.initial?.path ?? "");
const idempotent = ref(props.initial?.idempotent ?? false);
const auth = ref<SigningMode>(props.initial?.authScheme ?? "HMAC_SHA256");
const signing = ref<HTMLInputElement>();
const bearer = ref<HTMLInputElement>();
const invalid = ref<"address" | "key">();
const withRegistration = computed(() => props.mode !== "INCOMING");
const heading = computed(() =>
  props.mode === "NEW"
    ? t("eventRules.newConnection")
    : props.mode === "OUTGOING"
      ? t("eventRules.editConnection")
      : t("eventRules.rotateKey"),
);
function clear() {
  if (signing.value) signing.value.value = "";
  if (bearer.value) bearer.value.value = "";
}
onBeforeUnmount(clear);
async function save() {
  if (props.busy || !signing.value) return;
  if (
    withRegistration.value &&
    (!name.value.trim() || !validDestination(origin.value, path.value))
  ) {
    invalid.value = "address";
    return;
  }
  if (auth.value === "HMAC_SHA256_BEARER" && !bearer.value) return;
  const keys = takeSigningMaterial(
    signing.value,
    auth.value === "HMAC_SHA256_BEARER" ? bearer.value : undefined,
  );
  if (!keys) {
    invalid.value = "key";
    signing.value.focus();
    return;
  }
  invalid.value = undefined;
  await props.submit(
    keys,
    withRegistration.value
      ? {
          name: name.value.trim(),
          origin: origin.value,
          path: path.value,
          authScheme: auth.value,
          idempotent: idempotent.value,
        }
      : undefined,
  );
}
function close() {
  if (props.busy) return;
  clear();
  emit("close");
}
</script>
<template>
  <ModalDialog :title="heading" :busy="busy" @close="close">
    <form
      :id="prefix"
      class="rule-recipient"
      autocomplete="off"
      :inert="busy"
      @submit.prevent="save"
    >
      <template v-if="withRegistration">
        <label class="field"
          ><span>{{ t("common.name") }}</span
          ><input
            v-model="name"
            required
            maxlength="160"
            data-dialog-initial-focus
        /></label>
        <label class="field"
          ><span>{{ t("eventRules.origin") }}</span
          ><input
            v-model="origin"
            type="url"
            required
            maxlength="256"
            placeholder="https://receiver.example.org"
            spellcheck="false"
        /></label>
        <label class="field"
          ><span>{{ t("eventRules.endpointPath") }}</span
          ><input
            v-model="path"
            required
            maxlength="512"
            placeholder="/hooks/results"
            spellcheck="false"
        /></label>
        <small>{{ t("eventRules.destinationHint") }}</small>
        <label class="field">
          <span>{{ t("eventRules.authentication") }}</span>
          <select v-model="auth" @change="clear">
            <option value="HMAC_SHA256">HMAC-SHA256</option>
            <option value="HMAC_SHA256_BEARER">HMAC-SHA256 + Bearer</option>
          </select>
        </label>
        <label class="rule-recipient__confirmation">
          <input v-model="idempotent" type="checkbox" />
          <span>{{ t("eventRules.idempotent") }}</span>
        </label>
      </template>
      <template v-if="mode !== 'NEW'">
        <strong>{{ title }}</strong>
        <p>{{ t("eventRules.rotationHint") }}</p>
      </template>
      <label class="field">
        <span>{{ t("eventRules.signingKey") }}</span>
        <input
          ref="signing"
          type="password"
          autocomplete="new-password"
          spellcheck="false"
          required
        />
      </label>
      <label v-if="auth === 'HMAC_SHA256_BEARER'" class="field">
        <span>{{ t("eventRules.bearer") }}</span>
        <input
          ref="bearer"
          type="password"
          autocomplete="new-password"
          spellcheck="false"
          maxlength="8192"
          required
        />
      </label>
      <small>{{ t("eventRules.signingHint") }}</small>
      <p v-if="invalid" role="alert" class="field-error">
        {{ t("eventRules.invalid." + invalid) }}
      </p>
      <ProblemNotice v-if="problem" :problem="problem" compact />
    </form>
    <template #actions>
      <button type="button" class="button" :disabled="busy" @click="close">
        {{ t("common.cancel") }}
      </button>
      <button
        type="submit"
        class="button button--primary"
        :form="prefix"
        :disabled="busy"
      >
        {{ heading }}
      </button>
    </template>
  </ModalDialog>
</template>
<style scoped>
.rule-recipient {
  display: grid;
  gap: 12px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.rule-recipient small {
  font-size: 0.875rem;
  color: var(--muted);
}
.rule-recipient__confirmation {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}
</style>
