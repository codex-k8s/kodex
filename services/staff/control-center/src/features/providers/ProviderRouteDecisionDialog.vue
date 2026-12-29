<script setup lang="ts">
import { computed, onScopeDispose, ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import { idempotencyKey } from "@/shared/api/mutation";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import {
  declineReasons,
  type DeclineReason,
  type ProviderRouteRegistration,
} from "./route-registration";
import { decideRoute, type RouteDecision } from "./route-registration-api";

const props = defineProps<{
  item: ProviderRouteRegistration;
  decline: boolean;
  loading: boolean;
}>();
const emit = defineEmits<{
  close: [];
  refresh: [];
  decided: [item: ProviderRouteRegistration];
}>();
const { t, locale } = useI18n();
const busy = ref(false);
const problem = shallowRef<AppProblem>();
const consent = ref(false);
const reason = ref<DeclineReason | "">("");
const review = computed(() => props.item.review);
const local = computed(() => review.value?.baseUrl?.startsWith("http://"));
const now = ref(Date.now());
const expired = computed(() =>
  Boolean(
    review.value?.expiresAt && Date.parse(review.value.expiresAt) <= now.value,
  ),
);
const plan = computed(() =>
  review.value?.step === "VERIFIED" && !expired.value
    ? review.value.planSha256
    : undefined,
);
let attempt: { input: string; key: string } | undefined;
const controller = new AbortController();
const timer = setInterval(() => {
  now.value = Date.now();
}, 1000);
onScopeDispose(() => {
  clearInterval(timer);
  controller.abort();
});
watch(
  () =>
    JSON.stringify([
      props.item.ref,
      props.item.version,
      props.item.registrationSha256,
      review.value,
    ]),
  () => {
    consent.value = false;
    reason.value = "";
    problem.value = undefined;
  },
  { flush: "sync" },
);
const decision = computed<RouteDecision | undefined>(() => {
  if (props.decline)
    return reason.value ? { reasonCode: reason.value } : undefined;
  return consent.value && plan.value ? { planSha256: plan.value } : undefined;
});
async function submit() {
  if (!decision.value || busy.value || props.item.state !== "SUBMITTED") return;
  const input = JSON.stringify([
    props.item.ref,
    props.item.version,
    decision.value,
  ]);
  if (attempt?.input !== input) attempt = { input, key: idempotencyKey() };
  busy.value = true;
  problem.value = undefined;
  try {
    const receipt = await decideRoute(
      props.item,
      decision.value,
      attempt.key,
      controller.signal,
    );
    if (!controller.signal.aborted) emit("decided", receipt);
  } catch (error) {
    if (controller.signal.aborted) return;
    problem.value = asProblem(error);
    consent.value = false;
    emit("refresh");
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <ModalDialog
    :title="t('routeReview.title')"
    :busy="busy"
    @close="emit('close')"
  >
    <div class="route-review">
      <strong>{{ item.providerId }}</strong>
      <p role="status">
        {{
          t(
            local && review?.step === "CHECKING"
              ? "routeReview.local.checking"
              : `routeReview.steps.${review?.step ?? "WAITING"}`,
          )
        }}
      </p>
      <p v-if="review?.reasonCode">
        {{ t(`routeReview.reasons.${review.reasonCode}`) }}
      </p>
      <dl v-if="review">
        <dt>{{ t("routeReview.endpoint") }}</dt>
        <dd>{{ review.baseUrl }} · {{ review.protocol }}</dd>
        <dt>{{ t("routeReview.models") }}</dt>
        <dd>
          {{
            review.modelIds?.join(", ") ||
            t("routeReview.local.afterConnection")
          }}
        </dd>
        <template v-if="review.addresses?.length">
          <dt>{{ t("routeReview.network") }}</dt>
          <dd>{{ review.addresses.join(", ") }}</dd>
        </template>
      </dl>
      <label v-if="decline" class="field"
        >{{ t("routeReview.reason") }}
        <select v-model="reason" :disabled="busy">
          <option value="" disabled>{{ t("routeReview.choose") }}</option>
          <option v-for="code in declineReasons" :key="code" :value="code">
            {{ t(`routeReview.reasons.${code}`) }}
          </option>
        </select></label
      >
      <template v-else>
        <p v-if="local" class="safe-warning">
          {{ t("routeReview.local.warning") }}
        </p>
        <p class="muted">{{ t("routeReview.notice") }}</p>
        <p v-if="expired" role="alert">{{ t("routeReview.expired") }}</p>
        <template v-if="plan && review?.expiresAt">
          <p>
            {{
              t("routeReview.expires", {
                time: new Date(review.expiresAt).toLocaleString(locale),
              })
            }}
          </p>
          <label
            ><input v-model="consent" type="checkbox" :disabled="busy" />
            {{ t("routeReview.confirm") }}</label
          >
        </template>
      </template>
      <ProblemNotice v-if="problem" :problem="problem" />
    </div>
    <template #actions>
      <button
        type="button"
        class="button button--secondary"
        :disabled="busy"
        @click="emit('close')"
      >
        {{ t("common.cancel") }}
      </button>
      <button
        v-if="!decline && !plan"
        type="button"
        class="button button--secondary"
        :disabled="busy || loading"
        @click="emit('refresh')"
      >
        {{ t("providers.registration.requests.refresh") }}
      </button>
      <button
        type="button"
        class="button button--primary"
        :disabled="busy || !decision"
        @click="submit"
      >
        {{ t(decline ? "routeReview.decline" : "routeReview.approve") }}
      </button>
    </template>
  </ModalDialog>
</template>
<style scoped>
.route-review {
  display: grid;
  gap: 12px;
  overflow-wrap: anywhere;
}
.route-review :is(dl, p, dd) {
  margin: 0;
}
.route-review dt {
  font-weight: 600;
}
.route-review dd + dt {
  margin-top: 8px;
}
.route-review select {
  width: 100%;
  min-width: 0;
}
</style>
