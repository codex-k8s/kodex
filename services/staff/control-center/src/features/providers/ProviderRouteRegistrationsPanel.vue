<script setup lang="ts">
import { useId } from "vue";
import type { AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import type { ProviderRouteRegistration } from "./route-registration";

defineProps<{
  canDecide?: boolean;
  items: readonly ProviderRouteRegistration[];
  loading: boolean;
  problem?: AppProblem;
  cancelProblem?: AppProblem;
  cancellingRef?: string;
}>();
const emit = defineEmits<{
  refresh: [];
  decide: [item: ProviderRouteRegistration, decline: boolean];
  cancel: [item: ProviderRouteRegistration];
  verify: [item: ProviderRouteRegistration];
}>();
const titleId = useId();
</script>

<template>
  <section
    class="route-registrations"
    :aria-labelledby="titleId"
    :aria-busy="loading || undefined"
  >
    <header class="route-registrations__row">
      <h2 :id="titleId">{{ $t("providers.registration.requests.title") }}</h2>
      <button
        class="button button--secondary"
        type="button"
        :disabled="loading"
        @click="emit('refresh')"
      >
        {{ $t("providers.registration.requests.refresh") }}
      </button>
    </header>
    <ProblemNotice v-if="problem" :problem="problem" />
    <ProblemNotice v-if="cancelProblem" :problem="cancelProblem" />
    <p v-if="loading && !items.length" role="status">
      {{ $t("common.loading") }}
    </p>
    <p v-else-if="!problem && !items.length">
      {{ $t("providers.registration.requests.empty") }}
    </p>
    <ul v-if="items.length" class="route-registrations__list">
      <li
        v-for="item in items"
        :key="item.ref"
        class="route-registrations__row"
      >
        <div>
          <strong>{{
            item.review?.baseUrl?.startsWith("http://")
              ? item.review.baseUrl
              : item.providerId
          }}</strong>
          <p>
            {{ $t(`providers.registration.requests.states.${item.state}`) }}
          </p>
          <p
            v-if="
              item.review &&
              !['PUBLISHED', 'DECLINED', 'CANCELLED'].includes(item.state)
            "
          >
            {{
              $t(
                item.review.step === "CHECKING" &&
                  item.review.baseUrl?.startsWith("http://")
                  ? "routeReview.local.checking"
                  : `routeReview.steps.${item.review.step}`,
              )
            }}
          </p>
          <p v-if="item.review?.reasonCode">
            {{ $t(`routeReview.reasons.${item.review.reasonCode}`) }}
          </p>
          <p class="muted">
            {{ $t("providers.registration.requests.reference") }}
            <code>{{ item.ref }}</code>
          </p>
          <p
            v-if="
              item.problemCode &&
              !(
                item.problemCode === 'DECLINED_BY_OPERATOR' &&
                item.review?.reasonCode
              )
            "
            class="muted"
          >
            {{
              $t(`providers.registration.requests.problems.${item.problemCode}`)
            }}
          </p>
        </div>
        <div class="route-registrations__row">
          <template v-if="canDecide && item.state === 'SUBMITTED'">
            <button
              type="button"
              class="button button--primary"
              :disabled="Boolean(cancellingRef)"
              @click="emit('decide', item, false)"
            >
              {{
                $t(
                  item.review?.step === "VERIFIED"
                    ? "routeReview.approve"
                    : "routeReview.title",
                )
              }}
            </button>
            <button
              type="button"
              class="button button--secondary"
              :disabled="Boolean(cancellingRef)"
              @click="emit('decide', item, true)"
            >
              {{ $t("routeReview.decline") }}
            </button>
          </template>
          <button
            v-if="item.state === 'SUBMITTED'"
            class="button button--secondary"
            type="button"
            :disabled="Boolean(cancellingRef)"
            @click="emit('cancel', item)"
          >
            {{ $t("providers.registration.requests.cancel") }}
          </button>
          <button
            v-else-if="
              item.state === 'PUBLISHED' &&
              (canDecide || !item.review?.baseUrl?.startsWith('http://'))
            "
            class="button button--secondary"
            type="button"
            @click="emit('verify', item)"
          >
            {{ $t("providers.registration.connectPublished") }}
          </button>
        </div>
      </li>
    </ul>
  </section>
</template>

<style scoped>
.route-registrations {
  display: grid;
  gap: 8px;
}
.route-registrations__row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.route-registrations__list {
  display: grid;
  gap: 8px;
  list-style: none;
  padding: 0;
  margin: 0;
}
.route-registrations__list li {
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.route-registrations h2,
.route-registrations p {
  margin: 0;
}
.route-registrations strong,
.route-registrations code {
  overflow-wrap: anywhere;
}
</style>
