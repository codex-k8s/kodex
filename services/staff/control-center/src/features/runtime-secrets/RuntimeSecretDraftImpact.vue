<script setup lang="ts">
import {
  computed,
  onBeforeUnmount,
  onMounted,
  ref,
  shallowRef,
  useId,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useSessionStore } from "@/features/session/store";
import { idempotencyKey } from "@/shared/api/mutation";
import type { RuntimeSecret } from "./model";
import { readRuntimeSecret } from "./api";
import {
  runtimeResourceAddressFromIdentity,
  type RuntimeResourceAddress,
} from "@/features/runtime/resource-scope";
import type { AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import {
  readSecretDraft,
  safeDraftProblem,
  type RuntimeSecretDraft,
} from "./draft-api";
import {
  prepareDraftImpact,
  readDraftImpact,
  restoreDraftImpact,
  publishSecretDraft,
  checkedPlan,
  type RuntimeSecretDraftImpactPlan,
  type RuntimeSecretDraftImpactPage,
} from "./draft-impact";

const props = defineProps<{
  draft: RuntimeSecretDraft;
  resourceScope?: RuntimeResourceAddress;
  initialPlanRef?: string;
}>();
const resourceScope = computed(
  () => props.resourceScope ?? runtimeResourceAddressFromIdentity(props.draft),
);
const fieldPrefix = `runtime-secret-draft-impact-${useId()}`;
const emit = defineEmits<{
  published: [draft: RuntimeSecretDraft, secret: RuntimeSecret];
  working: [busy: boolean];
  uncertain: [value: boolean];
  prepared: [planRef: string];
}>();
const { t } = useI18n();
async function reauthenticate(): Promise<void> {
  try {
    await useSessionStore().beginRuntimeSecretDraftReauth({
      projectRef: resourceScope.value,
      target: "draft",
      targetRef: props.draft.ref,
    });
  } catch (error) {
    problem.value = safeDraftProblem(error);
  }
}
const plan = shallowRef<RuntimeSecretDraftImpactPlan>();
const page = shallowRef<RuntimeSecretDraftImpactPage>();
const busy = ref(false);
const problem = shallowRef<AppProblem>();
const query = ref("");
const impactList = ref<HTMLElement>();
const impactSentinel = ref<HTMLElement>();
const selected = ref<string[]>([]);
const selectionReady = ref(false);
const pending = ref(false);
let prepareAttempt: { draft: RuntimeSecretDraft; key: string } | undefined;
let publishAttempt:
  | {
      draft: RuntimeSecretDraft;
      plan: RuntimeSecretDraftImpactPlan;
      selected: string[];
      key: string;
    }
  | undefined;
let controller: AbortController | undefined;
let disposed = false;
const isActive = () => !disposed;
let searchTimer: ReturnType<typeof setTimeout> | undefined;
const cursors = new Set<string>();
const impactPageSize = useAdaptiveCursorPageSize({
  container: impactList,
  itemSelector: ".draft-impact__item",
  itemCount: () => page.value?.items.length ?? 0,
  estimatedViewportHeight: 360,
  estimatedItemHeight: 84,
  minimum: 6,
  maximum: 100,
});
const canPublish = computed(
  () =>
    !busy.value &&
    (pending.value ||
      (plan.value?.state === "PREPARED" &&
        selectionReady.value &&
        Boolean(page.value) &&
        !problem.value)),
);
function working(value: boolean): void {
  busy.value = value;
  emit("working", value);
}

async function selectAvailable(): Promise<void> {
  if (!plan.value || !page.value || plan.value.state !== "PREPARED") return;
  const signal = AbortSignal.any([
    controller?.signal ?? new AbortController().signal,
    AbortSignal.timeout(15_000),
  ]);
  let current = query.value.trim()
    ? await readDraftImpact(
        plan.value,
        signal,
        "",
        undefined,
        40,
        props.draft.organizationRef,
      )
    : page.value;
  const expectedTotal = current.total;
  const refs = new Set<string>();
  const seen = new Set<string>();
  for (let index = 0; index < 26; index += 1) {
    if (current.plan.state !== "PREPARED" || current.total !== expectedTotal)
      throw new Error("Secret draft default selection snapshot changed");
    for (const item of current.items) {
      if (refs.has(item.ref))
        throw new Error("Secret draft default selection repeated");
      refs.add(item.ref);
    }
    if (refs.size > 1000 || refs.size > expectedTotal)
      throw new Error("Secret draft default selection exceeds limit");
    if (!current.nextPageToken) {
      if (refs.size !== expectedTotal)
        throw new Error("Secret draft default selection is incomplete");
      if (!disposed) {
        selected.value = [...refs];
        selectionReady.value = true;
      }
      return;
    }
    if (seen.has(current.nextPageToken))
      throw new Error("Secret draft default selection cursor repeated");
    seen.add(current.nextPageToken);
    current = await readDraftImpact(
      plan.value,
      signal,
      "",
      current.nextPageToken,
      40,
      props.draft.organizationRef,
    );
  }
  throw new Error("Secret draft default selection page limit exceeded");
}

async function load(more = false): Promise<void> {
  if (!plan.value || (more && !page.value?.nextPageToken)) return;
  const before = page.value;
  controller?.abort();
  controller = new AbortController();
  const result = await readDraftImpact(
    plan.value,
    controller.signal,
    query.value,
    more ? before?.nextPageToken : undefined,
    impactPageSize.value,
    props.draft.organizationRef,
  );
  if (disposed) return;
  if (more && before) {
    if (
      result.plan.state !== before.plan.state ||
      result.total !== before.total ||
      (result.nextPageToken && cursors.has(result.nextPageToken))
    )
      throw new Error("Secret draft impact cursor snapshot changed");
    const items = [...before.items, ...result.items];
    if (
      new Set(items.map((item) => item.ref)).size !== items.length ||
      items.length > result.total
    )
      throw new Error("Secret draft impact items repeated");
    result.items = items;
    cursors.add(before.nextPageToken);
  } else cursors.clear();
  page.value = result;
  plan.value = result.plan;
}

async function prepare(): Promise<void> {
  if (busy.value || publishAttempt) return;
  working(true);
  problem.value = undefined;
  try {
    if (!prepareAttempt) {
      controller?.abort();
      controller = new AbortController();
      const current = await readSecretDraft(
        resourceScope.value,
        props.draft.ref,
        controller.signal,
      );
      if (disposed) return;
      prepareAttempt = { draft: current, key: idempotencyKey() };
    }
    const result = await prepareDraftImpact(
      prepareAttempt.draft,
      prepareAttempt.key,
    );
    if (disposed) return;
    prepareAttempt = undefined;
    plan.value = result;
    selected.value = [];
    selectionReady.value = false;
    page.value = undefined;
    await load();
    await selectAvailable();
  } catch (error) {
    if (!disposed) problem.value = safeDraftProblem(error);
  } finally {
    if (!disposed) {
      working(false);
      if (plan.value) emit("prepared", plan.value.ref);
    }
  }
}

async function refresh(more = false): Promise<void> {
  if (busy.value || !plan.value) return;
  working(true);
  problem.value = undefined;
  try {
    await load(more);
    if (!selectionReady.value && plan.value.state === "PREPARED")
      await selectAvailable();
    if (publishAttempt && plan.value.state === "APPLIED") {
      controller?.abort();
      controller = new AbortController();
      const current = await readSecretDraft(
        resourceScope.value,
        props.draft.ref,
        controller.signal,
      );
      if (disposed) return;
      if (current.state !== "PUBLISHED")
        throw new Error("Secret draft publication recovery is not terminal");
      const secret = await readRuntimeSecret(
        current.secretRef,
        resourceScope.value,
        controller.signal,
      );
      if (isActive()) {
        publishAttempt = undefined;
        pending.value = false;
        emit("uncertain", false);
        emit("published", current, secret);
      }
    } else if (["EXPIRED", "CANCELLED"].includes(plan.value.state)) {
      publishAttempt = undefined;
      pending.value = false;
      emit("uncertain", false);
    }
  } catch (error) {
    if (!disposed) problem.value = safeDraftProblem(error);
  } finally {
    if (!disposed) working(false);
  }
}

useCursorInfiniteScroll({
  cursor: () => page.value?.nextPageToken,
  root: impactList,
  sentinel: impactSentinel,
  enabled: () =>
    Boolean(page.value?.nextPageToken) && !busy.value && !problem.value,
  loadMore: () => refresh(true),
});

async function publish(replace = true): Promise<void> {
  if (!canPublish.value || !plan.value) return;
  const retrying = Boolean(publishAttempt);
  working(true);
  problem.value = undefined;
  try {
    if (!publishAttempt) {
      controller?.abort();
      controller = new AbortController();
      const current = await readSecretDraft(
        resourceScope.value,
        props.draft.ref,
        controller.signal,
      );
      if (disposed) return;
      if (
        plan.value.draftVersion !== current.version ||
        plan.value.secretVersion !== current.secretVersion
      ) {
        plan.value = undefined;
        page.value = undefined;
        selected.value = [];
        throw new Error("Secret draft impact pins changed");
      }
      checkedPlan(plan.value, current);
      publishAttempt = {
        draft: current,
        plan: plan.value,
        selected: replace ? [...selected.value] : [],
        key: idempotencyKey(),
      };
    }
    const request = publishAttempt;
    const result = await publishSecretDraft(
      request.draft,
      request.plan,
      request.selected,
      request.key,
    );
    if (disposed) return;
    publishAttempt = undefined;
    pending.value = false;
    emit("uncertain", false);
    emit("published", result.draft, result.secret);
    // APPLIED меняет привязку cursor; результаты читаются с первой страницы.
    query.value = "";
    await load();
  } catch (error) {
    if (!disposed) {
      const publicationProblem = safeDraftProblem(error);
      problem.value = publicationProblem;
      if (
        publishAttempt &&
        ![400, 401, 403, 404, 412, 422].includes(publicationProblem.status)
      ) {
        try {
          const current = await readSecretDraft(
            resourceScope.value,
            props.draft.ref,
            new AbortController().signal,
          );
          if (
            current.state === "PUBLISHED" &&
            current.ref === publishAttempt.draft.ref &&
            current.secretRef === publishAttempt.draft.secretRef &&
            current.publishedRevision > 0
          ) {
            const secret = await readRuntimeSecret(
              current.secretRef,
              resourceScope.value,
              new AbortController().signal,
            );
            if (isActive()) {
              publishAttempt = undefined;
              pending.value = false;
              problem.value = undefined;
              emit("uncertain", false);
              emit("published", current, secret);
              try {
                await load();
              } catch (refreshError) {
                if (isActive()) problem.value = safeDraftProblem(refreshError);
              }
            }
            return;
          }
        } catch {
          // При неопределённом исходе остаётся только read-only восстановление.
        }
      }
      if (
        !retrying &&
        [400, 401, 403, 404, 412, 422].includes(publicationProblem.status)
      ) {
        publishAttempt = undefined;
        plan.value = undefined;
        page.value = undefined;
        selected.value = [];
      }
      pending.value = Boolean(publishAttempt);
      emit("uncertain", pending.value);
    }
  } finally {
    if (!disposed) working(false);
  }
}

function toggle(ref: string): void {
  if (busy.value || pending.value || plan.value?.state !== "PREPARED") return;
  if (selected.value.includes(ref))
    selected.value = selected.value.filter((item) => item !== ref);
  else if (selected.value.length < 1000) selected.value.push(ref);
}
watch(query, () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => {
    if (!busy.value) void refresh();
  }, 500);
});
onBeforeUnmount(() => {
  disposed = true;
  controller?.abort();
  clearTimeout(searchTimer);
});
async function restore(): Promise<void> {
  if (!props.initialPlanRef || busy.value) return;
  working(true);
  problem.value = undefined;
  controller?.abort();
  controller = new AbortController();
  try {
    const result = await restoreDraftImpact(
      props.draft,
      props.initialPlanRef,
      controller.signal,
    );
    if (!disposed) {
      plan.value = result.plan;
      page.value = result;
      await selectAvailable();
    }
  } catch (error) {
    if (!disposed) problem.value = safeDraftProblem(error);
  } finally {
    if (!disposed) working(false);
  }
}
onMounted(() => void restore());
</script>

<template>
  <section class="draft-impact">
    <h3>{{ t("runtimeSecrets.draft.impactTitle") }}</h3>
    <ProblemNotice v-if="problem" :problem="problem" compact />
    <button
      v-if="problem?.code === 'FRESH_AUTHENTICATION_REQUIRED'"
      class="button"
      type="button"
      @click="reauthenticate"
    >
      {{ t("runtimeSecrets.draft.reauthenticate") }}
    </button>
    <button
      v-if="initialPlanRef && !plan"
      class="button"
      :disabled="busy"
      @click="restore"
    >
      {{ t("runtimeSecrets.draft.restorePlan") }}
    </button>
    <p v-if="!plan || plan.total > 0">
      {{
        t(
          draft.state === "PUBLISHED" || plan?.state === "APPLIED"
            ? "runtimeSecrets.draft.publishedHelp"
            : "runtimeSecrets.draft.impactHelp",
        )
      }}
    </p>
    <button
      v-if="
        draft.state === 'VALID' &&
        (!plan || ['EXPIRED', 'CANCELLED'].includes(plan.state))
      "
      class="button"
      :disabled="busy || pending"
      @click="prepare"
    >
      {{ t("runtimeSecrets.draft.prepare") }}
    </button>
    <template v-if="plan">
      <p>
        {{
          t(
            plan.state === "PREPARED"
              ? "runtimeSecrets.draft.planTotal"
              : "runtimeSecrets.draft.planResultTotal",
            {
              total: plan.total,
              selected: selected.length,
            },
          )
        }}
        <StatusBadge :state="plan.state" />
      </p>
      <p v-if="plan.total === 0">
        {{ t("runtimeSecrets.draft.emptyPlan") }}
      </p>
      <button
        v-if="plan.state === 'PREPARED' && selected.length"
        class="button"
        :disabled="busy || pending"
        @click="selected = []"
      >
        {{ t("runtimeSecrets.draft.clearSelection") }}
      </button>
      <label v-if="plan.total > 0" class="field"
        ><span>{{ t("runtimeSecrets.draft.searchConsumers") }}</span
        ><input
          v-model="query"
          :id="`${fieldPrefix}-search`"
          :name="`${fieldPrefix}-search`"
          type="search"
          :disabled="busy || pending"
      /></label>
      <button
        v-if="plan.total > 0"
        class="button"
        :disabled="busy"
        @click="refresh()"
      >
        {{ t("runtimeSecrets.draft.refreshConsumers") }}
      </button>
      <p v-if="page && plan.total > 0">
        {{ t("runtimeSecrets.draft.visibleTotal", { total: page.total }) }}
      </p>
      <ul
        v-if="page && plan.total > 0"
        ref="impactList"
        class="draft-impact__items"
      >
        <li
          v-for="(item, index) in page.items"
          :key="item.ref"
          class="draft-impact__item"
        >
          <label>
            <input
              v-if="plan.state === 'PREPARED'"
              :id="`${fieldPrefix}-item-${index}`"
              :name="`${fieldPrefix}-item-${index}`"
              type="checkbox"
              :checked="selected.includes(item.ref)"
              :disabled="busy || pending"
              @change="toggle(item.ref)"
            />
            <span
              >{{ item.consumer.environmentRef }} ·
              {{ item.consumer.environmentVersionRef }}<br />{{
                item.consumer.consumer?.agentRef ??
                t("runtimeSecrets.draft.environmentOnly")
              }}</span
            >
          </label>
          <span>{{ t(`runtimeSecrets.draft.outcomes.${item.outcome}`) }}</span>
          <small v-if="item.resultEnvironmentVersionRef">{{
            item.resultEnvironmentVersionRef
          }}</small>
          <small v-if="item.resultBindingRef"
            >{{ item.resultBindingRef }} ·
            {{ item.resultBindingVersion }}</small
          >
        </li>
        <li
          v-if="page.nextPageToken"
          ref="impactSentinel"
          class="draft-impact__sentinel"
          aria-hidden="true"
        />
      </ul>
      <div
        v-if="plan.state === 'PREPARED' || pending"
        class="draft-impact__actions"
      >
        <button
          class="button button--primary"
          :disabled="!canPublish"
          @click="publish(selected.length > 0)"
        >
          {{
            pending
              ? t("runtimeSecrets.draft.retry")
              : selected.length
                ? t("runtimeSecrets.draft.publish")
                : t("runtimeSecrets.draft.publishOnly")
          }}
        </button>
        <button
          v-if="!pending && selected.length > 0"
          class="button"
          :disabled="!canPublish"
          @click="publish(false)"
        >
          {{ t("runtimeSecrets.draft.publishOnly") }}
        </button>
      </div>
    </template>
  </section>
</template>

<style scoped>
.draft-impact {
  display: grid;
  gap: 12px;
  min-width: 0;
}
.draft-impact__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}
.draft-impact__items {
  display: grid;
  gap: 8px;
  padding: 0;
  list-style: none;
  max-height: 360px;
  overflow: auto;
}
.draft-impact__items li {
  display: grid;
  gap: 6px;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
  overflow-wrap: anywhere;
}
.draft-impact__items .draft-impact__sentinel {
  min-height: 1px;
  padding: 0;
  border: 0;
}
.draft-impact__items label {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}
</style>
