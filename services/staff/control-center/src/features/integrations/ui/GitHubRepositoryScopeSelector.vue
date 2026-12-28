<script setup lang="ts">
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import { computed, ref, toRef, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import type {
  GitHubDiscoveredRepository,
  IntegrationConnection,
  PersonalIntegrationConnection,
} from "@/shared/api/generated/openapi/types.gen";
import { githubConfiguredScope } from "@/shared/api/github-configured-scope";
import { useGitHubRepositoryScope } from "../github-repository-scope";
import { useGitHubSharedRepositoryScope } from "../github-shared-repository-scope";
import { githubSetupText } from "../github-setup-text";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { canEditIntegrationConnection } from "./model";
const props = defineProps<{
  connection?: PersonalIntegrationConnection;
  configuredConnection?: IntegrationConnection;
  sharedConnection?: IntegrationConnection;
}>();
const emit = defineEmits<{
  changed: [];
  confirmed: [];
  scopeUpdated: [];
  snapshot: [connection: IntegrationConnection];
}>();
const prefix = useId();
const { t, locale } = useI18n();
const copy = computed(() => githubSetupText(locale.value));
const shared = props.sharedConnection
  ? useGitHubSharedRepositoryScope(
      toRef(() => {
        if (!props.sharedConnection)
          throw new Error("Missing shared connection");
        return props.sharedConnection;
      }),
      (value) => emit("snapshot", value),
    )
  : undefined;
const model =
  shared ??
  useGitHubRepositoryScope(
    toRef(() => {
      if (!props.connection) throw new Error("Missing personal connection");
      return props.connection;
    }),
    () => emit("changed"),
    toRef(props, "configuredConnection"),
    () => emit("scopeUpdated"),
  );
const { busy, problem, page, selected, kind, saved, canDiscover } = model;
const repositoryList = ref<HTMLElement>();
const nextDiscoveryPage = model.nextDiscoveryPage;
const canChoose = computed(
  () =>
    !shared ||
    shared.current.value.state === "CONNECTED" ||
    (busy.value && !!page.value),
);
const canSave = computed(() =>
  shared
    ? shared.canSave.value
    : !busy.value &&
      (!props.configuredConnection ||
        canEditIntegrationConnection(props.configuredConnection)),
);
const canVerify = computed(() => shared?.canVerify.value ?? false);
const sharedStatus = computed(() => {
  const current = shared?.current.value;
  if (!current) return "";
  if (!current.credentialsConfigured) return copy.value.token;
  if (current.state === "TESTING") return copy.value.testing;
  if (current.state !== "CONNECTED") return copy.value.test;
  return copy.value.ready;
});
const search = ref("");
const repositories = ref<GitHubDiscoveredRepository[]>([]);
watch(
  page,
  (value, previous) => {
    if (!value) {
      repositories.value = [];
      return;
    }
    const known =
      value.page !== 1 && value.identityId === previous?.identityId
        ? repositories.value
        : [];
    repositories.value = [
      ...new Map(
        [...known, ...value.items].map((repo) => [repo.id, repo]),
      ).values(),
    ];
  },
  { immediate: true },
);
watch(
  () => props.connection?.connectionRef,
  () => {
    search.value = "";
  },
);
const visibleRepositories = computed(() => {
  const query = search.value.trim().toLowerCase();
  return repositories.value.filter((repo) =>
    repo.fullName.toLowerCase().includes(query),
  );
});
const effective = computed(() => {
  const value = shared?.current.value ?? props.configuredConnection;
  return value && githubConfiguredScope(value.publicConfiguration);
});
async function save() {
  await model.save();
  if (saved.value) emit("confirmed");
}
</script>
<template>
  <section
    class="github-scope"
    :aria-labelledby="`${prefix}-title`"
    :aria-busy="busy"
  >
    <h4 :id="`${prefix}-title`">
      {{ t("personalConnections.githubScope.title") }}
    </h4>
    <p>
      {{
        shared
          ? copy.sharedScopeHelp
          : t("personalConnections.githubScope.description")
      }}
    </p>
    <p v-if="sharedStatus" role="status">
      <strong>{{ sharedStatus }}</strong>
    </p>
    <p v-if="effective">
      {{ copy.currentScope }}
      <strong>{{
        effective.kind === "ALL_ACCESSIBLE"
          ? copy.allRepositories
          : effective.repositories.map((repo) => repo.fullName).join(", ")
      }}</strong>
    </p>
    <ProblemNotice v-if="problem" :problem="problem" />
    <button
      v-if="canVerify"
      class="button"
      type="button"
      @click="shared?.verifyConnection()"
    >
      {{ t("integrations.testConnection") }}
    </button>
    <button
      v-else-if="shared?.current.value.state === 'TESTING' && !busy"
      class="button"
      type="button"
      @click="shared.resumeVerification()"
    >
      {{ copy.refreshVerification }}
    </button>
    <p v-if="canChoose">{{ copy.discoverPages }}</p>
    <button
      v-if="canChoose"
      class="button"
      type="button"
      :disabled="!canDiscover"
      @click="model.discover(1)"
    >
      {{ t("personalConnections.githubScope.discover") }}
    </button>
    <p v-if="busy" role="status">
      {{ t("personalConnections.githubScope.loading") }}
    </p>
    <p v-if="page">
      {{
        t("personalConnections.githubScope.identity", {
          login: page.login,
          count: repositories.length,
        })
      }}
    </p>
    <fieldset v-if="canChoose" class="github-scope__choices" :disabled="busy">
      <legend>{{ copy.repositories }}</legend>
      <div class="github-scope__modes">
        <label>
          <input
            v-model="kind"
            type="radio"
            :name="`${prefix}-kind`"
            value="ALL_ACCESSIBLE"
          />
          {{ copy.allRepositories }}
        </label>
        <label>
          <input
            v-model="kind"
            type="radio"
            :name="`${prefix}-kind`"
            value="SELECTED"
          />
          {{ t("personalConnections.githubScope.selected") }}
        </label>
      </div>
      <p v-if="kind === 'SELECTED'">
        {{
          t("personalConnections.githubScope.count", { count: selected.length })
        }}
      </p>
      <label v-if="repositories.length" class="github-scope__search">
        {{ copy.searchRepositories }}
        <input v-model="search" type="search" maxlength="201" />
      </label>
      <ul
        v-if="kind === 'SELECTED' && page"
        ref="repositoryList"
        class="github-scope__repositories"
      >
        <li v-for="repo in visibleRepositories" :key="repo.id">
          <label>
            <input
              type="checkbox"
              :checked="selected.some((item) => item.id === repo.id)"
              :disabled="
                kind !== 'SELECTED' ||
                (selected.length >= 100 &&
                  !selected.some((item) => item.id === repo.id))
              "
              @change="model.toggle(repo)"
            />{{ repo.fullName }} ·
            {{
              t(
                `personalConnections.githubScope.${repo.ownerKind === "Organization" ? "organization" : "personal"}`,
              )
            }}<template v-if="repo.private">
              · {{ t("personalConnections.githubScope.private") }}</template
            ><template v-if="repo.archived">
              · {{ t("personalConnections.githubScope.archived") }}</template
            >
          </label>
        </li>
        <li v-if="nextDiscoveryPage">
          <ScrollLoader
            :root="repositoryList"
            :cursor="String(nextDiscoveryPage)"
            :busy="!canDiscover"
            :failed="!!problem"
            @load="model.discover(nextDiscoveryPage)"
          />
        </li>
      </ul>
      <p
        v-if="
          kind === 'SELECTED' &&
          page &&
          !visibleRepositories.length &&
          !busy &&
          !nextDiscoveryPage
        "
        role="status"
      >
        {{
          search.trim()
            ? copy.missingRepository
            : t("personalConnections.githubScope.empty")
        }}
      </p>

      <button
        class="button"
        type="button"
        :disabled="!canSave || (kind === 'SELECTED' && !selected.length)"
        @click="save"
      >
        {{ t("personalConnections.githubScope.save") }}
      </button>
    </fieldset>
    <p v-if="saved" role="status">
      {{ t("personalConnections.githubScope.saved") }}
    </p>
    <p class="muted">{{ t("personalConnections.githubScope.limits") }}</p>
  </section>
</template>

<style scoped>
.github-scope__choices {
  min-width: 0;
  margin: 8px 0;
  padding: 8px 12px 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.github-scope__modes {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 18px;
  margin-bottom: 8px;
}
.github-scope__modes label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.github-scope__search {
  display: grid;
  gap: 5px;
  margin-block: 8px;
}
.github-scope__repositories {
  max-height: 16rem;
  overflow: auto;
  overflow-wrap: anywhere;
}
</style>
