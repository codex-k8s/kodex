<script setup lang="ts">
import {
  computed,
  inject,
  onBeforeUnmount,
  onMounted,
  ref,
  useId,
  watch,
  watchEffect,
} from "vue";

import { createSearchScheduler } from "@/features/access/search-scheduler";
import { useAccessCursorList } from "@/features/access/use-access-cursor-list";
import {
  fetchAccessSubjects,
  fetchPlatformMembershipPage,
} from "@/features/access/api";
import { useParticipantLookup } from "@/features/access/use-participant-lookup";

import {
  membershipForSubject,
  subjectBindings,
  subjectProjectBindings,
} from "@/features/access/model";

import type {
  AccessBinding,
  AccessSubject,
  Membership,
  OidcGroup,
  Project,
} from "@/shared/api/generated/openapi/types.gen";
import type { AppProblem } from "@/shared/api/problem";
import AsyncState from "@/shared/ui/AsyncState.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import SupportAction from "./SupportAction.vue";
import ParticipantOrganization from "./ParticipantOrganization.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{
  subjects: AccessSubject[];
  groups: OidcGroup[];
  projects: Project[];
  bindings: AccessBinding[];
  bindingsUnavailable?: boolean;
  bindingsNextPageToken?: string;
  platformMemberships: Membership[];
  projectMemberships: Membership[];
  projectRef?: string;
  initialQuery?: string;
  selectedSubjectRef?: string;
  platformMembershipsUnavailable?: boolean;
  platformMembershipNextPageToken?: string;
  projectMembershipsUnavailable?: boolean;
  loading?: boolean;
  problem?: AppProblem;
  nextPageToken?: string;
  mutationBusy?: boolean;
}>();
const emit = defineEmits<{
  search: [query: string, pageSize: number];
  more: [query: string, pageSize: number];
  bind: [subject: AccessSubject];
  "inspect-effective": [subject: AccessSubject];
  "edit-platform-membership": [membership: Membership];
  "revoke-platform-membership": [membership: Membership];
  "edit-membership": [membership: Membership];
  "revoke-membership": [membership: Membership];
  retry: [];
  moreBindings: [];
}>();
const query = ref(props.initialQuery ?? "");
const selectedRef = ref(props.selectedSubjectRef ?? "");
const linkedRef = ref(props.selectedSubjectRef);
watch(
  () => props.selectedSubjectRef,
  (current) => {
    linkedRef.value = current;
  },
);
function selectParticipant(subjectRef: string) {
  // Поздний ответ по ссылке не должен заменять явный выбор человека.
  if (subjectRef !== linkedRef.value) linkedRef.value = undefined;
  selectedRef.value = subjectRef;
}
const canStart = inject("kodex-support-allowed", ref(false));
const supportAvailable = computed(
  () =>
    canStart.value &&
    !props.projectRef &&
    !props.problem &&
    !props.platformMembershipsUnavailable,
);
const platformMembershipsPartial = computed(
  () => !!props.platformMembershipNextPageToken,
);
// После повторного входа в ссылке есть только идентификатор. Не подменяем
// выбранного участника первой строкой или одноимённым пользователем.
const {
  found: linkedSubject,
  loading: readingSubject,
  problem: subjectProblem,
  retry: retrySubject,
} = useParticipantLookup<AccessSubject>(
  () => {
    const ref = linkedRef.value;
    const cursor = props.nextPageToken;
    if (
      supportAvailable.value &&
      !props.loading &&
      !query.value.trim() &&
      ref &&
      cursor &&
      !props.subjects.some((subject) => subject.ref === ref)
    )
      return { ref, cursor };
  },
  (pageToken, signal) =>
    fetchAccessSubjects({ pageToken, pageSize: 100, signal }),
  (subject) => (subject.kind === "USER" ? subject.ref : undefined),
);
const visibleSubjects = computed(() =>
  linkedSubject.value
    ? [linkedSubject.value, ...props.subjects]
    : props.subjects,
);
const searchId = useId();
const listRoot = ref<HTMLElement>();
const sentinel = ref<HTMLElement>();
const pageSize = useAccessCursorList({
  listRoot,
  sentinel,
  itemSelector: ".access-table__row",
  itemCount: () => visibleSubjects.value.length,
  estimatedItemHeight: 88,
  cursor: () => props.nextPageToken,
  enabled: () =>
    Boolean(props.nextPageToken) && !props.loading && !props.problem,
  loadMore: (size) => emit("more", query.value.trim(), size),
});

const now = ref(Date.now());
onMounted(() => {
  watchEffect((onCleanup) => {
    now.value = Date.now();
    let next = Infinity;
    for (const { conditions } of props.bindings) {
      for (const time of [conditions.validFrom, conditions.validUntil]) {
        if (!time) continue;
        const boundary = Date.parse(time);
        if (boundary > now.value) next = Math.min(next, boundary);
      }
    }
    if (!Number.isFinite(next)) return;
    const timer = setTimeout(
      () => {
        now.value = Date.now();
      },
      Math.min(next - Date.now(), 2147483647),
    );
    onCleanup(() => clearTimeout(timer));
  });
});
const assignmentsIncomplete = computed(() =>
  Boolean(props.bindingsUnavailable || props.bindingsNextPageToken),
);

const groupNames = computed(
  () => new Map(props.groups.map((group) => [group.ref, group.displayName])),
);
function projectBindings(subject: AccessSubject): AccessBinding[] {
  return subjectProjectBindings(
    subject,
    props.bindings,
    props.projectRef,
    now.value,
  );
}
function groupsFor(subject: AccessSubject): string {
  return subject.oidcGroupRefs
    .map((ref) => groupNames.value.get(ref))
    .filter(Boolean)
    .join(", ");
}

function organizationRoles(subject: AccessSubject): AccessBinding[] {
  return subjectBindings(subject, props.bindings, now.value).filter(
    (binding) =>
      binding.scope.kind === "ORGANIZATION" &&
      binding.managementKind === "DIRECT",
  );
}

function platformMembership(subject: AccessSubject): Membership | undefined {
  return membershipForSubject(subject, props.platformMemberships);
}

function canCreateBinding(subject: AccessSubject): boolean {
  if (!subject.active) return false;
  if (subject.kind !== "USER") return true;
  return (
    !props.platformMembershipsUnavailable &&
    platformMembership(subject)?.active === true
  );
}

function projectMembership(subject: AccessSubject): Membership | undefined {
  return membershipForSubject(subject, props.projectMemberships);
}

function scopedBindings(subject: AccessSubject): AccessBinding[] {
  return projectBindings(subject).filter(
    (binding) =>
      binding.scope.kind === "RESOURCE_KIND" ||
      binding.scope.kind === "RESOURCE_INSTANCE",
  );
}

function assignedRoleNames(subject: AccessSubject): string[] {
  const roleNames = projectBindings(subject).map(
    (binding) => binding.roleVersion.name,
  );
  return [...new Set(roleNames)].slice(0, 2);
}

function permissionCount(subject: AccessSubject): number {
  return projectMembership(subject)?.permissions.length ?? 0;
}

const selectedSubject = computed(() =>
  visibleSubjects.value.find((subject) => subject.ref === selectedRef.value),
);
const selectedMembership = computed(() =>
  selectedSubject.value ? projectMembership(selectedSubject.value) : undefined,
);
const selectedPlatformMembership = computed(() =>
  selectedSubject.value
    ? membershipForSubject(selectedSubject.value, props.platformMemberships)
    : undefined,
);
const {
  found: linkedMembership,
  loading: readingMembership,
  problem: membershipProblem,
  retry: retryMembership,
} = useParticipantLookup<Membership>(
  () => {
    const subject = selectedSubject.value;
    const cursor = props.platformMembershipNextPageToken;
    if (
      supportAvailable.value &&
      subject?.active &&
      subject.kind === "USER" &&
      !selectedPlatformMembership.value &&
      cursor
    )
      return { ref: subject.ref, cursor };
  },
  fetchPlatformMembershipPage,
  (membership) => (!membership.projectRef ? membership.user.ref : undefined),
);
// Дочитанная карточка нужна для просмотра. Редактирование и отзыв по-прежнему
// зависят от действий, полученных в основном списке членств.
const supportMembership = computed(
  () =>
    selectedPlatformMembership.value ??
    (linkedMembership.value?.user.ref === selectedSubject.value?.ref
      ? linkedMembership.value
      : undefined),
);
const canViewSelected = computed(() => {
  const subject = selectedSubject.value;
  const membership = supportMembership.value;
  return (
    supportAvailable.value &&
    !props.bindingsUnavailable &&
    subject?.active &&
    subject.kind === "USER" &&
    membership?.active &&
    membership.user.ref === subject.ref &&
    !membership.projectRef &&
    ["MEMBER", "OPERATOR", "AUDITOR"].includes(membership.platformRole) &&
    !organizationRoles(subject).some((binding) =>
      binding.roleVersion.permissionKeys.some((key) =>
        [
          "support.view",
          "chat.overview",
          "access.manage",
          "organization.manage",
        ].includes(key),
      ),
    )
  );
});
const selectedBindings = computed(() =>
  selectedSubject.value
    ? subjectBindings(selectedSubject.value, props.bindings, now.value)
    : [],
);
function bindingSource(binding: AccessBinding): string {
  return binding.subject.kind === "OIDC_GROUP"
    ? (groupNames.value.get(binding.subject.ref) ?? binding.subject.displayName)
    : "";
}
function bindingScope(binding: AccessBinding): string {
  return (
    props.projects.find((project) => project.ref === binding.scope.projectRef)
      ?.name ?? ""
  );
}

function bindingPresentationKey(binding: AccessBinding): string {
  if (binding.managementKind === "PLATFORM_MEMBERSHIP") {
    return "access.bindingsWorkspace.assignmentKinds.PLATFORM_ROLE";
  }
  if (binding.managementKind === "PROJECT_MEMBERSHIP") {
    return "access.bindingsWorkspace.assignmentKinds.PROJECT_MEMBERSHIP";
  }
  return "access.participants.directBinding";
}

watch(
  [visibleSubjects, linkedRef, canStart, query],
  ([subjects, preferred]) => {
    if (
      preferred &&
      (subjects.some((subject) => subject.ref === preferred) ||
        (canStart.value && !props.projectRef && !query.value.trim()))
    ) {
      selectedRef.value = preferred;
    } else if (!subjects.some((subject) => subject.ref === selectedRef.value)) {
      selectedRef.value =
        subjects.find((subject) => subject.kind === "USER")?.ref ??
        subjects[0]?.ref ??
        "";
    }
  },
  { immediate: true },
);

const searchScheduler = createSearchScheduler((value) =>
  emit("search", value, pageSize.value),
);

watch(query, (value) => {
  if (value === (props.initialQuery ?? "")) return;
  searchScheduler.schedule(value);
});
watch(
  () => props.initialQuery,
  (value) => {
    query.value = value ?? "";
  },
);
onBeforeUnmount(() => searchScheduler.cancel());
</script>

<template>
  <section class="participants-workspace">
    <header class="section-toolbar">
      <label class="search-field" :for="searchId">
        <span class="sr-only">{{ $t("access.participants.search") }}</span>
        <input
          :id="searchId"
          v-model="query"
          :name="searchId"
          type="search"
          autocomplete="off"
          :placeholder="$t('access.participants.searchPlaceholder')"
        />
      </label>
      <span class="participants-count">{{
        $t("access.participants.loadedCount", { count: visibleSubjects.length })
      }}</span>
    </header>

    <AsyncState
      :loading="loading"
      :problem="problem"
      :empty="
        visibleSubjects.length === 0 && !readingSubject && !subjectProblem
      "
      :empty-title="
        $t(
          query
            ? 'access.participants.searchEmpty'
            : 'access.participants.empty',
        )
      "
      :empty-text="
        $t(
          query
            ? 'access.participants.searchEmptyHint'
            : 'access.participants.emptyHint',
        )
      "
      @retry="emit('retry')"
    >
      <div class="participants-layout">
        <div
          ref="listRoot"
          class="access-table"
          role="table"
          :aria-label="$t('access.participants.title')"
        >
          <div class="access-table__head" role="row">
            <span>{{ $t("access.participants.participant") }}</span>
            <span>{{ $t("access.participants.platformRole") }}</span>
            <span>{{ $t("access.participants.identity") }}</span>
            <span>{{ $t("access.participants.projectAccess") }}</span>
            <span>{{ $t("access.participants.account") }}</span>
            <span class="sr-only">{{ $t("common.actions") }}</span>
          </div>
          <article
            v-for="subject in visibleSubjects"
            :key="subject.ref"
            class="access-table__row"
            :class="{
              'access-table__row--selected': subject.ref === selectedRef,
            }"
            role="row"
            :aria-selected="subject.ref === selectedRef"
            tabindex="0"
            @click="selectParticipant(subject.ref)"
            @keydown.enter="selectParticipant(subject.ref)"
            @keydown.space.prevent="selectParticipant(subject.ref)"
          >
            <div>
              <strong>{{ subject.displayName }}</strong>
              <small
                >{{ $t(`access.subjectKinds.${subject.kind}`)
                }}<template v-if="subject.kind === 'USER'">
                  · {{ $t("access.participants.oidcSource") }}</template
                ></small
              >
            </div>
            <ParticipantOrganization
              :subject="subject"
              :membership="platformMembership(subject)"
              :memberships-unavailable="
                platformMembershipsUnavailable ||
                (platformMembershipsPartial && !platformMembership(subject))
              "
              :assignments="organizationRoles(subject)"
              :assignments-incomplete="
                assignmentsIncomplete || Boolean(projectRef)
              "
            />
            <div>
              <span v-if="groupsFor(subject)">{{ groupsFor(subject) }}</span>
              <span v-else class="muted">{{
                $t("access.participants.directIdentity")
              }}</span>
            </div>
            <div class="assignment-summary">
              <span
                v-if="projectRef && projectMembershipsUnavailable"
                class="unavailable"
                >{{ $t("access.participants.presentationUnavailable") }}</span
              >
              <template v-else-if="projectRef && projectMembership(subject)">
                <strong>{{
                  $t("access.participants.permissionCount", {
                    count: permissionCount(subject),
                  })
                }}</strong>
                <small v-if="scopedBindings(subject).length">{{
                  $t("access.participants.scopedBindingCount", {
                    count: scopedBindings(subject).length,
                  })
                }}</small>
              </template>
              <template v-else-if="assignedRoleNames(subject).length">
                <strong>{{ assignedRoleNames(subject).join(", ") }}</strong>
                <small>{{
                  $t("access.participants.bindingCount", {
                    count: projectBindings(subject).length,
                  })
                }}</small>
              </template>
              <span v-else-if="assignmentsIncomplete" class="muted">{{
                $t("access.participants.assignmentsIncomplete")
              }}</span>
              <span v-else class="muted">{{
                $t("access.participants.noProjectAccess")
              }}</span>
            </div>
            <StatusBadge :state="subject.active ? 'ACTIVE' : 'DISABLED'" />
            <div class="access-table__actions">
              <button
                class="button"
                type="button"
                :aria-label="
                  $t('access.participants.inspectEffectiveFor', {
                    name: subject.displayName,
                  })
                "
                @click.stop="emit('inspect-effective', subject)"
              >
                {{ $t("access.participants.access") }}
              </button>
            </div>
          </article>
        </div>
        <aside
          class="participant-detail"
          :aria-label="$t('access.participants.selectedSubject')"
        >
          <ProblemNotice
            v-if="!selectedSubject && subjectProblem"
            :problem="subjectProblem"
            @retry="retrySubject"
          />
          <p v-else-if="!selectedSubject && readingSubject" role="status">
            {{ $t("common.loading") }}
          </p>
          <template v-else-if="selectedSubject">
            <header class="participant-detail__header">
              <div>
                <h3>{{ selectedSubject.displayName }}</h3>
                <small
                  >{{ $t(`access.subjectKinds.${selectedSubject.kind}`)
                  }}<template v-if="selectedSubject.kind === 'USER'">
                    · {{ $t("access.participants.oidcSource") }}</template
                  ></small
                >
              </div>
              <StatusBadge
                :state="selectedSubject.active ? 'ACTIVE' : 'DISABLED'"
              />
            </header>
            <div class="participant-detail__body">
              <dl>
                <div>
                  <dt>{{ $t("access.participants.subjectIdentifier") }}</dt>
                  <dd>
                    <code>{{ selectedSubject.ref }}</code>
                  </dd>
                </div>
                <div>
                  <dt>{{ $t("access.participants.platformRole") }}</dt>
                  <dd>
                    <ParticipantOrganization
                      :subject="selectedSubject"
                      :membership="supportMembership"
                      :memberships-unavailable="
                        platformMembershipsUnavailable ||
                        (platformMembershipsPartial && !supportMembership)
                      "
                      :assignments="organizationRoles(selectedSubject)"
                      :assignments-incomplete="
                        assignmentsIncomplete || Boolean(projectRef)
                      "
                    />
                  </dd>
                </div>
                <div>
                  <dt>{{ $t("access.participants.identity") }}</dt>
                  <dd>
                    {{
                      groupsFor(selectedSubject) ||
                      $t("access.participants.directIdentity")
                    }}
                  </dd>
                </div>
                <div v-if="projectRef">
                  <dt>{{ $t("access.participants.projectAccess") }}</dt>
                  <dd v-if="projectMembershipsUnavailable">
                    {{ $t("access.participants.presentationUnavailable") }}
                  </dd>
                  <dd v-else-if="selectedMembership">
                    {{
                      $t("access.participants.permissionCount", {
                        count: selectedMembership.permissions.length,
                      })
                    }}
                  </dd>
                  <dd v-else>
                    {{
                      assignedRoleNames(selectedSubject).join(", ") ||
                      $t(
                        assignmentsIncomplete
                          ? "access.participants.assignmentsIncomplete"
                          : "access.participants.noProjectAccess",
                      )
                    }}
                  </dd>
                </div>
              </dl>
              <h4>
                {{ $t("access.participants.loadedBindings") }} ·
                {{ selectedBindings.length }}
              </h4>
              <ul v-if="selectedBindings.length" class="participant-bindings">
                <li v-for="binding in selectedBindings" :key="binding.ref">
                  <strong>{{ binding.roleVersion.name }}</strong>
                  <span>{{
                    bindingScope(binding) ||
                    $t(`access.scope.values.${binding.scope.kind}`)
                  }}</span>
                  <small>{{
                    bindingSource(binding) ||
                    $t(bindingPresentationKey(binding))
                  }}</small>
                </li>
              </ul>
              <p v-else-if="!assignmentsIncomplete" class="muted">
                {{ $t("access.participants.noBindings") }}
              </p>
              <p v-if="assignmentsIncomplete" class="muted">
                {{ $t("access.participants.assignmentsIncomplete") }}
                <button
                  v-if="bindingsNextPageToken && !bindingsUnavailable"
                  type="button"
                  class="button"
                  @click="emit('moreBindings')"
                >
                  {{ $t("access.loadMore") }}
                </button>
              </p>
            </div>
            <footer class="participant-detail__actions">
              <ProblemNotice
                v-if="membershipProblem"
                :problem="membershipProblem"
                @retry="retryMembership"
              />
              <p v-if="readingMembership" role="status">
                {{ $t("common.loading") }}
              </p>
              <SupportAction
                v-if="canViewSelected"
                :key="selectedSubject.ref"
                :subject="selectedSubject"
              />
              <button
                class="button"
                type="button"
                @click="emit('inspect-effective', selectedSubject)"
              >
                {{ $t("access.sections.effective") }}
              </button>
              <button
                v-if="
                  !projectRef &&
                  selectedPlatformMembership?.nextActions.includes('EDIT')
                "
                class="button"
                type="button"
                :disabled="mutationBusy"
                @click="
                  emit('edit-platform-membership', selectedPlatformMembership!)
                "
              >
                {{ $t("access.participants.editPlatformRole") }}
              </button>
              <button
                v-if="
                  !projectRef &&
                  selectedPlatformMembership?.nextActions.includes('REVOKE')
                "
                class="button button--danger"
                type="button"
                :disabled="mutationBusy"
                @click="
                  emit(
                    'revoke-platform-membership',
                    selectedPlatformMembership!,
                  )
                "
              >
                {{ $t("access.participants.removeFromOrganization") }}
              </button>
              <button
                class="button button--primary"
                type="button"
                :disabled="!canCreateBinding(selectedSubject) || mutationBusy"
                @click="emit('bind', selectedSubject)"
              >
                {{ $t("access.participants.createBinding") }}
              </button>
              <button
                v-if="
                  projectRef && selectedMembership?.nextActions.includes('EDIT')
                "
                class="button"
                type="button"
                :disabled="mutationBusy"
                @click="emit('edit-membership', selectedMembership!)"
              >
                {{ $t("access.projectMembershipEditor.edit") }}
              </button>
              <button
                v-if="
                  projectRef &&
                  selectedMembership?.nextActions.includes('REVOKE')
                "
                class="button button--danger"
                type="button"
                :disabled="mutationBusy"
                @click="emit('revoke-membership', selectedMembership!)"
              >
                {{ $t("access.projectMembershipEditor.revoke") }}
              </button>
            </footer>
          </template>
          <p v-else class="muted">{{ $t("access.participants.selectHint") }}</p>
        </aside>
      </div>
      <div v-if="nextPageToken" ref="sentinel" class="cursor-sentinel" />
    </AsyncState>
  </section>
</template>

<style scoped>
.participants-workspace {
  container: access-panel / inline-size;
  min-width: 0;
  overflow-wrap: anywhere;
}

.participants-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 320px;
  align-items: start;
  gap: 16px;
  min-width: 0;
}
.participant-detail {
  display: flex;
  flex-direction: column;
  min-width: 0;
  max-height: max(380px, calc(100dvh - 355px));
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.participant-detail__header,
.participant-detail__body,
.participant-detail__actions {
  padding: 14px 16px;
}
.participant-detail__header,
.participant-detail__actions {
  flex: 0 0 auto;
}
.participant-detail__body {
  min-height: 0;
  overflow-y: auto;
}
.participant-detail__header {
  display: flex;
  align-items: start;
  justify-content: space-between;
  gap: 10px;
  border-bottom: 1px solid var(--border);
}
.participant-detail__header h3 {
  margin: 0;
  font-size: 1rem;
  overflow-wrap: anywhere;
}
.participant-detail__header small {
  color: var(--muted);
}
</style>

<style scoped src="./access-detail-body.css"></style>

<style scoped>
.participant-bindings {
  padding: 0;
  margin: 0;
  list-style: none;
}
.participant-bindings li {
  display: grid;
  gap: 3px;
  padding: 9px 0;
  border-top: 1px solid var(--border);
}
.participant-bindings li span,
.participant-bindings li small {
  color: var(--muted);
}
.participant-detail__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  border-top: 1px solid var(--border);
}
.participants-count {
  color: var(--muted);
  font-size: 0.82rem;
}
.access-table__row--selected {
  background: var(--accent-soft);
  box-shadow: inset 3px 0 var(--accent);
}
.access-table__row {
  cursor: pointer;
}
.access-table__row:hover:not(.access-table__row--selected) {
  background: var(--panel);
}
.access-table__row:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: -2px;
}
.section-toolbar {
  display: flex;
  align-items: end;
  justify-content: space-between;
  gap: 18px;
  margin-bottom: 12px;
}
.section-toolbar h2,
.section-toolbar p {
  margin: 0;
}
.section-toolbar p,
.muted,
.access-table small {
  color: var(--muted);
}
.search-field {
  width: min(360px, 100%);
}
.access-table {
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.access-table__head,
.access-table__row {
  display: grid;
  grid-template-columns:
    minmax(150px, 1.1fr) minmax(130px, 0.8fr)
    minmax(130px, 0.8fr) minmax(145px, 1fr) 96px 100px;
  align-items: center;
  gap: 14px;
  padding: 10px 13px;
}
.access-table__head {
  color: var(--muted);
  background: #f4f6f8;
  font-size: 0.78rem;
  font-weight: 600;
}
.access-table__row + .access-table__row {
  border-top: 1px solid var(--border);
}
.access-table__row > div:first-child {
  min-width: 0;
}
.access-table__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  justify-content: flex-end;
}
.access-table__row small {
  display: block;
  margin-top: 2px;
}
.assignment-summary {
  min-width: 0;
}
.assignment-summary strong,
.assignment-summary small {
  display: block;
}
.assignment-summary strong {
  overflow-wrap: anywhere;
}
.assignment-summary .unavailable {
  display: block;
  width: fit-content;
  padding: 2px 6px;
  border-radius: 6px;
  color: var(--warning);
  background: var(--warning-soft);
  font-size: 0.75rem;
}
.load-more {
  display: flex;
  margin: 14px auto 0;
}
@container access-panel (width < 1220px) {
  .participants-layout {
    grid-template-columns: minmax(0, 1fr);
  }
}
@container access-panel (width < 884px) {
  .participant-detail__header,
  .participant-detail__actions {
    flex-wrap: wrap;
  }
  .section-toolbar {
    align-items: stretch;
    flex-direction: column;
  }
  .search-field {
    width: 100%;
  }
  .access-table__head {
    display: none;
  }
  .access-table__row {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .access-table__row > :first-child,
  .access-table__row > :nth-child(4),
  .access-table__row > :nth-child(2),
  .access-table__row > :nth-child(3) {
    grid-column: 1 / -1;
  }
}
</style>
