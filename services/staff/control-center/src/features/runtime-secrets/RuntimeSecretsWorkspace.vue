<script setup lang="ts">
import { Eye, Link2, Plus, RotateCw, Search, ShieldX } from "@lucide/vue";
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";

import { useSessionStore } from "@/features/session/store";
import { usePlatformStore } from "@/features/platform/store";
import SecretImpactDialog from "@/features/runtime/SecretImpactDialog.vue";
import AsyncState from "@/shared/ui/AsyncState.vue";
import EntityIcon from "@/shared/ui/EntityIcon.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import { readRuntimeSecret } from "./api";

import type { RuntimeSecret, RuntimeSecretDraftSuggestion } from "./model";
import {
  canRuntimeSecretAction as serverAllowsSecretAction,
  maskedSecretHint,
  type RuntimeSecretAction,
} from "./model";
import { consumeRuntimeSecretReauthSuggestion } from "./reauth-suggestion";
import RuntimeSecretRevealDialog from "./RuntimeSecretRevealDialog.vue";
import RuntimeSecretRevokeDialog from "./RuntimeSecretRevokeDialog.vue";
import RuntimeSecretDraftDialog from "./RuntimeSecretDraftDialog.vue";
import type { RuntimeSecretDraft } from "./draft-api";
import { useRuntimeSecretsStore } from "./store";
import {
  runtimeResourceAddressKey,
  type RuntimeResourceAddress,
} from "@/features/runtime/resource-scope";

const props = defineProps<{
  projectRef?: string;
  organizationScope?: Extract<RuntimeResourceAddress, object>;
  initialSecretRef?: string;
  initialDraftRef?: string;
  initialPlanRef?: string;
}>();
const resourceScope = computed<RuntimeResourceAddress>(() => {
  if (props.organizationScope) return props.organizationScope;
  if (!props.projectRef)
    throw new Error("Runtime secret catalog project scope is unavailable");
  return props.projectRef;
});
const scopeKey = computed(() => runtimeResourceAddressKey(resourceScope.value));
const emit = defineEmits<{
  draftSaved: [draftRef: string];
  planPrepared: [draftRef: string, planRef: string];
}>();
function planPrepared(draftRef: string, planRef: string): void {
  emit("planPrepared", draftRef, planRef);
}
const resumeOpen = ref(false);
function draftSaved(draft: RuntimeSecretDraft): void {
  emit("draftSaved", draft.ref);
}
const store = useRuntimeSecretsStore();
const platform = usePlatformStore();
const route = useRoute();
const router = useRouter();
const searchId = useId();
const session = useSessionStore();
const { locale } = useI18n();
const canCreate = computed(() =>
  props.organizationScope
    ? ["OWNER", "ADMINISTRATOR"].includes(
        platform.bootstrap?.platformRole ?? "",
      )
    : Boolean(
        props.projectRef &&
        platform.projects[props.projectRef]?.nextActions.includes(
          "CREATE_SECRET",
        ),
      ),
);
const canResume = computed(
  () =>
    canCreate.value ||
    store.items.some((item) => serverAllowsSecretAction(item, "ROTATE")),
);
function canRuntimeSecretAction(
  secret: RuntimeSecret,
  action: RuntimeSecretAction,
): boolean {
  return serverAllowsSecretAction(secret, action);
}
const search = ref("");
const scrollRoot = ref<HTMLElement>();
const sentinel = ref<HTMLElement>();
const createOpen = ref(false);
const createSuggestion = ref<RuntimeSecretDraftSuggestion>();
const rotateTarget = ref<RuntimeSecret>();
const revealTarget = ref<RuntimeSecret>();
const revokeTarget = ref<RuntimeSecret>();
const details = ref<RuntimeSecret>();
const impactTarget = ref<RuntimeSecret>();
const detailsProblem = ref<AppProblem>();
let searchTimer: ReturnType<typeof setTimeout> | undefined;
const pageSize = useAdaptiveCursorPageSize({
  container: scrollRoot,
  itemSelector: "tbody tr",
  itemCount: () => store.items.length,
  estimatedItemHeight: 64,
});
const realtimeRevision = computed(() => {
  const snapshot = props.organizationScope
    ? platform.organizationRuntimeSecretPage
    : platform.realtimeSnapshot("RUNTIME_SECRET", props.projectRef);
  return [
    snapshot?.scopeKey ?? "",
    snapshot?.nextPageToken ?? "",
    props.organizationScope
      ? platform.organizationRuntimeSecretRealtimeRevision
      : "",
    ...(props.organizationScope
      ? Object.values(platform.organizationRuntimeSecrets)
      : Object.values(platform.runtimeSecrets).filter(
          (item) => item.projectRef === props.projectRef,
        )
    )
      .sort((left, right) => left.ref.localeCompare(right.ref))
      .map(
        (item) =>
          `${item.ref}:${String(item.version)}:${item.nextActions.join(",")}`,
      ),
  ].join("|");
});

function applyRealtimeSnapshot(): boolean {
  const snapshot = props.organizationScope
    ? platform.organizationRuntimeSecretPage
    : platform.realtimeSnapshot("RUNTIME_SECRET", props.projectRef);
  if (!snapshot) {
    store.prepareRealtimeScope(resourceScope.value);
    store.items = [];
    store.nextPageToken = "";
    return false;
  }
  if (search.value.trim()) return false;
  if (store.projectRef !== scopeKey.value || store.query)
    store.prepareRealtimeScope(resourceScope.value);
  store.applySnapshot(
    resourceScope.value,
    props.organizationScope
      ? Object.values(platform.organizationRuntimeSecrets)
      : Object.values(platform.runtimeSecrets).filter(
          (item) => item.projectRef === props.projectRef,
        ),
    snapshot.nextPageToken,
  );
  return true;
}

async function retryCatalog(): Promise<void> {
  if (search.value.trim()) {
    await store.load(resourceScope.value, search.value, pageSize.value);
    return;
  }
  if (!applyRealtimeSnapshot()) await platform.reloadPlatformState();
}

useCursorInfiniteScroll({
  cursor: () => store.nextPageToken,
  root: scrollRoot,
  sentinel,
  enabled: () =>
    !store.problem && store.hasMore && !store.loading && !store.loadingMore,
  loadMore: () => store.loadMore(pageSize.value),
});

function prepareMutation(): void {
  store.clearMutationProblem();
}

watch(canCreate, (allowed) => {
  if (allowed) return;
  createOpen.value = false;
  createSuggestion.value = undefined;
});

function openCreate(): void {
  if (!canCreate.value) return;
  prepareMutation();
  createSuggestion.value = undefined;
  createOpen.value = true;
}

function resumeCreateAfterReauthentication(): void {
  if (!canCreate.value || route.query.secretCreateAfterReauth !== "1") return;
  createSuggestion.value = consumeRuntimeSecretReauthSuggestion(
    window.sessionStorage,
    { projectRef: resourceScope.value },
  );
  createOpen.value = true;
  void router.replace({
    query: { ...route.query, secretCreateAfterReauth: undefined },
  });
}

function openRotate(secret: RuntimeSecret): void {
  if (!canRuntimeSecretAction(secret, "ROTATE")) return;
  prepareMutation();
  rotateTarget.value = secret;
  details.value = undefined;
}

function openRevoke(secret: RuntimeSecret): void {
  if (!canRuntimeSecretAction(secret, "REVOKE")) return;
  prepareMutation();
  revokeTarget.value = secret;
  details.value = undefined;
}

async function revokeSecret(): Promise<void> {
  if (!revokeTarget.value) return;
  try {
    await store.revoke(revokeTarget.value);
    revokeTarget.value = undefined;
  } catch {
    // Store передаёт безопасную problem-модель в открытый диалог.
  }
}

async function reauthenticateRevoke(): Promise<void> {
  if (!revokeTarget.value) return;
  try {
    await session.beginRuntimeSecretDraftReauth({
      projectRef: resourceScope.value,
      target: "secret",
      targetRef: revokeTarget.value.ref,
    });
  } catch (error) {
    store.mutationProblem = asProblem(error);
  }
}

function formatDate(value: string): string {
  return new Intl.DateTimeFormat(locale.value, {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(new Date(value));
}

function restoreReauthenticatedReveal(): void {
  if (revealTarget.value || !platform.bootstrap) return;
  const secretRef = session.pendingRuntimeSecretReveal(
    resourceScope.value,
    platform.bootstrap.organizationRef,
  );
  if (!secretRef) return;
  const secret = store.items.find((item) => item.ref === secretRef);
  if (secret && canRuntimeSecretAction(secret, "REVEAL"))
    revealTarget.value = secret;
}

watch(
  () => props.initialDraftRef,
  (value) => {
    if (value && !createOpen.value && !rotateTarget.value)
      resumeOpen.value = true;
  },
  { immediate: true },
);
watch(search, (value) => {
  if (searchTimer) clearTimeout(searchTimer);
  if (!value.trim()) {
    applyRealtimeSnapshot();
    return;
  }
  searchTimer = setTimeout(
    () => void store.load(resourceScope.value, value, pageSize.value),
    500,
  );
});
watch(
  () => [scopeKey.value, props.initialSecretRef],
  async (_value, _previous, cleanup) => {
    details.value = undefined;
    detailsProblem.value = undefined;
    if (!props.initialSecretRef) return;
    const controller = new AbortController();
    cleanup(() => controller.abort());
    try {
      const secret = await readRuntimeSecret(
        props.initialSecretRef,
        resourceScope.value,
        controller.signal,
      );
      if (!controller.signal.aborted) details.value = secret;
    } catch (error) {
      if (!controller.signal.aborted) detailsProblem.value = asProblem(error);
    }
  },
  { immediate: true },
);
watch(scopeKey, () => {
  createOpen.value = false;
  rotateTarget.value = undefined;
  revealTarget.value = undefined;
  revokeTarget.value = undefined;
  if (searchTimer) clearTimeout(searchTimer);
  search.value = "";
  store.prepareRealtimeScope(resourceScope.value);
  if (props.organizationScope)
    void store.load(resourceScope.value, "", pageSize.value);
  else applyRealtimeSnapshot();
});
watch(realtimeRevision, () => {
  applyRealtimeSnapshot();
});
watch(
  () => store.items.map((item) => item.ref).join("\u0000"),
  restoreReauthenticatedReveal,
  { immediate: true },
);
onMounted(() => {
  applyRealtimeSnapshot();
  resumeCreateAfterReauthentication();
});
onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer);
  store.dispose();
});
</script>

<template>
  <section class="runtime-secrets">
    <header class="runtime-secrets__toolbar">
      <label class="runtime-secrets__search" :for="searchId">
        <Search :size="17" aria-hidden="true" />
        <span class="sr-only">{{ $t("runtimeSecrets.search") }}</span>
        <input
          :id="searchId"
          v-model="search"
          :name="searchId"
          type="search"
          :placeholder="$t('runtimeSecrets.searchPlaceholder')"
        />
      </label>
      <div class="runtime-secrets__toolbar-meta">
        <span>{{
          $t("runtimeSecrets.shown", { count: store.items.length })
        }}</span>
        <button
          v-if="initialDraftRef && canResume"
          class="button"
          :disabled="createOpen || Boolean(rotateTarget)"
          @click="resumeOpen = true"
        >
          {{ $t("runtimeSecrets.draft.resume") }}
        </button>
        <button
          v-if="canCreate"
          class="button button--primary"
          type="button"
          :disabled="Boolean(store.busyRef)"
          @click="openCreate"
        >
          <Plus :size="16" aria-hidden="true" />
          {{ $t("runtimeSecrets.create") }}
        </button>
      </div>
    </header>
    <ProblemNotice v-if="detailsProblem" :problem="detailsProblem" compact />

    <AsyncState
      :loading="store.loading && !store.items.length"
      :problem="store.items.length ? undefined : store.problem"
      :empty="store.empty"
      :empty-title="
        $t(
          search
            ? 'runtimeSecrets.emptySearchTitle'
            : 'runtimeSecrets.emptyTitle',
        )
      "
      :empty-text="
        search
          ? $t('runtimeSecrets.emptySearchText')
          : $t('runtimeSecrets.emptyText')
      "
      @retry="retryCatalog"
    >
      <template #empty-icon>
        <Search v-if="search" :size="18" aria-hidden="true" />
        <Plus v-else :size="18" aria-hidden="true" />
      </template>
      <ProblemNotice
        v-if="store.problem && store.items.length"
        :problem="store.problem"
        @retry="retryCatalog"
      />
      <div ref="scrollRoot" class="runtime-secrets__scroll">
        <table class="runtime-secrets__table">
          <thead>
            <tr>
              <th>{{ $t("runtimeSecrets.secret") }}</th>
              <th>{{ $t("runtimeSecrets.maskedHint") }}</th>
              <th>{{ $t("runtimeSecrets.valueType") }}</th>
              <th>{{ $t("runtimeSecrets.revision") }}</th>
              <th>{{ $t("runtimeSecrets.updatedAt") }}</th>
              <th>
                <span class="sr-only">{{ $t("common.actions") }}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="secret in store.items" :key="secret.ref">
              <td>
                <div class="runtime-secrets__identity">
                  <EntityIcon kind="SECRET" aria-hidden="true" />
                  <div>
                    <button
                      class="runtime-secrets__name"
                      @click="details = secret"
                    >
                      {{ secret.name }}
                    </button>
                    <p>{{ secret.description || $t("common.noData") }}</p>
                  </div>
                  <StatusBadge :state="secret.state" />
                </div>
              </td>
              <td>
                <code class="runtime-secrets__mask">{{
                  maskedSecretHint(secret)
                }}</code>
              </td>
              <td>{{ $t(`runtimeSecrets.types.${secret.valueType}`) }}</td>
              <td>v{{ secret.currentRevision }}</td>
              <td>{{ formatDate(secret.updatedAt) }}</td>
              <td>
                <div class="runtime-secrets__actions">
                  <button
                    class="icon-button"
                    type="button"
                    :title="$t('runtimeSecrets.reveal')"
                    :aria-label="
                      $t('runtimeSecrets.revealNamed', { name: secret.name })
                    "
                    :disabled="
                      Boolean(store.busyRef) ||
                      !canRuntimeSecretAction(secret, 'REVEAL')
                    "
                    @click="revealTarget = secret"
                  >
                    <Eye :size="17" aria-hidden="true" />
                  </button>
                  <button
                    class="icon-button"
                    type="button"
                    :title="$t('runtimeSecrets.rotate')"
                    :aria-label="
                      $t('runtimeSecrets.rotateNamed', { name: secret.name })
                    "
                    :disabled="
                      Boolean(store.busyRef) ||
                      !canRuntimeSecretAction(secret, 'ROTATE')
                    "
                    @click="openRotate(secret)"
                  >
                    <RotateCw :size="17" aria-hidden="true" />
                  </button>
                  <button
                    class="icon-button icon-button--danger"
                    type="button"
                    :title="$t('runtimeSecrets.revoke')"
                    :aria-label="
                      $t('runtimeSecrets.revokeNamed', { name: secret.name })
                    "
                    :disabled="
                      Boolean(store.busyRef) ||
                      !canRuntimeSecretAction(secret, 'REVOKE')
                    "
                    @click="openRevoke(secret)"
                  >
                    <ShieldX :size="17" aria-hidden="true" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
        <div
          v-if="store.loadingMore"
          class="runtime-secrets__loading"
          role="status"
        >
          {{ $t("common.loading") }}
        </div>
        <div v-if="store.hasMore" ref="sentinel" class="cursor-sentinel" />
      </div>
    </AsyncState>
  </section>
  <ModalDialog
    v-if="details"
    :title="details.name"
    @close="details = undefined"
  >
    <div class="runtime-secret-details">
      <StatusBadge :state="details.state" />
      <p>{{ details.description }}</p>
      <dl>
        <dt>{{ $t("runtimeSecrets.valueType") }}</dt>
        <dd>{{ $t(`runtimeSecrets.types.${details.valueType}`) }}</dd>
        <dt>{{ $t("runtimeSecrets.revision") }}</dt>
        <dd>v{{ details.currentRevision }}</dd>
        <dt>{{ $t("runtimeSecrets.maskedHint") }}</dt>
        <dd>{{ maskedSecretHint(details) }}</dd>
        <dt>{{ $t("runtimeSecrets.updatedAt") }}</dt>
        <dd>{{ formatDate(details.updatedAt) }}</dd>
      </dl>
      <div class="runtime-secret-details__actions">
        <button
          class="button"
          type="button"
          @click="
            impactTarget = details;
            details = undefined;
          "
        >
          <Link2 :size="16" aria-hidden="true" />
          {{ $t("impact.inspect") }}
        </button>
        <button
          v-if="canRuntimeSecretAction(details, 'REVEAL')"
          class="button"
          type="button"
          @click="
            revealTarget = details;
            details = undefined;
          "
        >
          <Eye :size="16" aria-hidden="true" />
          {{ $t("runtimeSecrets.reveal") }}
        </button>
        <button
          v-if="canRuntimeSecretAction(details, 'ROTATE')"
          class="button"
          type="button"
          @click="openRotate(details)"
        >
          <RotateCw :size="16" aria-hidden="true" />
          {{ $t("runtimeSecrets.rotate") }}
        </button>
        <button
          v-if="canRuntimeSecretAction(details, 'REVOKE')"
          class="button button--danger"
          type="button"
          @click="openRevoke(details)"
        >
          <ShieldX :size="16" aria-hidden="true" />
          {{ $t("runtimeSecrets.revoke") }}
        </button>
      </div>
    </div>
  </ModalDialog>
  <SecretImpactDialog
    v-if="impactTarget"
    :key="`${impactTarget.ref}:${impactTarget.currentRevision}`"
    :secret-ref="impactTarget.ref"
    :revision="impactTarget.currentRevision"
    @close="impactTarget = undefined"
  />
  <RuntimeSecretRevealDialog
    v-if="revealTarget"
    :secret="revealTarget"
    @close="revealTarget = undefined"
  />
  <RuntimeSecretDraftDialog
    v-if="createOpen"
    :project-ref="resourceScope"
    :suggestion="createSuggestion"
    @close="createOpen = false"
    @saved="draftSaved"
    @published="store.acceptPublication"
    @plan-prepared="planPrepared"
  />
  <RuntimeSecretDraftDialog
    v-if="rotateTarget"
    :secret="rotateTarget"
    :project-ref="resourceScope"
    @close="rotateTarget = undefined"
    @saved="draftSaved"
    @published="store.acceptPublication"
    @plan-prepared="planPrepared"
  />
  <RuntimeSecretDraftDialog
    v-if="resumeOpen && initialDraftRef && canResume"
    :key="JSON.stringify([initialDraftRef, initialPlanRef])"
    :project-ref="resourceScope"
    :initial-draft-ref="initialDraftRef"
    :initial-plan-ref="initialPlanRef"
    @close="resumeOpen = false"
    @saved="draftSaved"
    @published="store.acceptPublication"
    @plan-prepared="planPrepared"
  />
  <RuntimeSecretRevokeDialog
    v-if="revokeTarget"
    :secret="revokeTarget"
    :busy="store.busyRef === revokeTarget.ref"
    :problem="store.mutationProblem"
    @close="revokeTarget = undefined"
    @confirm="revokeSecret"
    @reauthenticate="reauthenticateRevoke"
  />
</template>

<style scoped>
.runtime-secrets {
  padding: 0;
  overflow: hidden;
}
.runtime-secrets__name {
  border: 0;
  padding: 0;
  background: none;
  color: inherit;
  font-weight: 600;
  text-align: left;
  overflow-wrap: anywhere;
}
.runtime-secrets__name:hover {
  color: var(--accent);
}
.runtime-secret-details {
  overflow-wrap: anywhere;
}
.runtime-secret-details dl {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 8px 16px;
}
.runtime-secret-details dd {
  margin: 0;
}
.runtime-secret-details__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 20px;
}
.runtime-secrets__toolbar {
  display: flex;
  min-height: 62px;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.runtime-secrets__search {
  display: flex;
  width: min(520px, 100%);
  align-items: center;
  gap: 8px;
}
.runtime-secrets__search input {
  width: 100%;
}
.runtime-secrets__toolbar-meta {
  display: flex;
  align-items: center;
  gap: 14px;
  color: var(--text-secondary);
}
.runtime-secrets__scroll {
  max-height: calc(100dvh - 260px);
  overflow: auto;
}
.runtime-secrets__table tbody tr {
  height: 80px;
}
.runtime-secrets__table {
  width: 100%;
  min-width: 980px;
  border-collapse: collapse;
}
.runtime-secrets__table th,
.runtime-secrets__table td {
  padding: 13px 14px;
  border-bottom: 1px solid var(--hairline);
  text-align: left;
  vertical-align: middle;
}
.runtime-secrets__table th {
  position: sticky;
  z-index: 1;
  top: 0;
  background: var(--panel);
  color: var(--text-secondary);
  font-size: 13px;
}
.runtime-secrets__identity {
  display: grid;
  min-width: 280px;
  grid-template-columns: 34px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
}
.runtime-secrets__identity p {
  display: -webkit-box;
  margin: 3px 0 0;
  overflow: hidden;
  color: var(--text-secondary);
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
.runtime-secrets__mask {
  white-space: nowrap;
}
.runtime-secrets__actions {
  display: flex;
  justify-content: flex-end;
  gap: 5px;
}
.icon-button--danger {
  color: var(--danger);
}
.runtime-secrets__loading,
.runtime-secrets__more {
  margin: 14px auto;
}
.runtime-secrets__loading {
  width: max-content;
  color: var(--text-secondary);
}
@media (max-width: 760px) {
  .runtime-secrets__table {
    min-width: 0;
    display: block;
  }
  .runtime-secrets__table thead {
    display: none;
  }
  .runtime-secrets__table tbody {
    display: grid;
  }
  .runtime-secrets__table tr {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    padding: 10px 0;
    border-bottom: 1px solid var(--border);
  }
  .runtime-secrets__table td {
    min-width: 0;
    border: 0;
    padding: 6px 14px;
    overflow-wrap: anywhere;
  }
  .runtime-secrets__table td:first-child,
  .runtime-secrets__table td:last-child {
    grid-column: 1 / -1;
  }
  .runtime-secrets__identity {
    min-width: 0;
  }
  .runtime-secrets__mask {
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .runtime-secrets__toolbar {
    align-items: stretch;
    flex-direction: column;
  }
  .runtime-secrets__toolbar-meta {
    justify-content: space-between;
  }
  .runtime-secrets__toolbar-meta .button {
    flex: 0 0 auto;
  }
  .runtime-secrets__scroll {
    max-height: 1512px;
  }
  .runtime-secrets__table tbody tr {
    height: 252px;
    grid-template-rows: minmax(0, 1fr) 30px 30px 44px;
  }
  .runtime-secrets__name {
    display: -webkit-box;
    overflow: hidden;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
  }
  .runtime-secrets__identity {
    grid-template-columns: 34px minmax(0, 1fr);
  }
  .runtime-secrets__identity > :last-child {
    grid-column: 2;
    justify-self: start;
  }
}
</style>
