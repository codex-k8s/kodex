<script setup lang="ts">
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import { computed, reactive, ref, watch } from "vue";
import { useI18n } from "vue-i18n";

import { accessScopeKinds, roleInput } from "@/features/access/model";
import { permissionMessage } from "@/features/access/presentation";
import type {
  AccessRole,
  AccessRoleInput,
  AccessRoleVersion,
  AccessScopeKind,
  PermissionDefinition,
} from "@/shared/api/generated/openapi/types.gen";
import type { AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{
  role?: AccessRole;
  permissions: PermissionDefinition[];
  versions: AccessRoleVersion[];
  busy?: boolean;
  problem?: AppProblem;
}>();
const emit = defineEmits<{
  close: [];
  save: [input: AccessRoleInput];
}>();
const i18n = useI18n();
const permissionMessages = computed(() =>
  i18n.tm("access.permissionsRegistry"),
);
const form = reactive({
  name: "",
  description: "",
  permissionKeys: [] as string[],
  allowedScopes: [] as AccessScopeKind[],
  changeComment: "",
});

const permissionMode = ref<"catalog" | "selected">("catalog");
const permissionQueries = reactive({ catalog: "", selected: "" });
const permissionQuery = computed({
  get: () => permissionQueries[permissionMode.value],
  set: (query: string) => {
    permissionQueries[permissionMode.value] = query;
  },
});
const permissionSearch = ref<HTMLInputElement>();
const selectedFilterButton = ref<HTMLButtonElement>();
const selectedPermissions = computed(() =>
  props.permissions.filter(({ key }) => form.permissionKeys.includes(key)),
);
const visiblePermissions = computed(() => {
  const permissions =
    permissionMode.value === "selected"
      ? selectedPermissions.value
      : props.permissions;
  const tokens = permissionQuery.value
    .trim()
    .toLocaleLowerCase(i18n.locale.value)
    .split(/\s+/)
    .filter(Boolean);
  if (!tokens.length) return permissions;
  return permissions.filter(({ key }) => {
    const name = permissionMessage(permissionMessages.value, key, "name");
    const description = permissionMessage(
      permissionMessages.value,
      key,
      "description",
    );
    const text = `${name} ${description}`.toLocaleLowerCase(i18n.locale.value);
    return tokens.every((token) => text.includes(token));
  });
});

function clearPermissionQuery(): void {
  permissionQuery.value = "";
  permissionSearch.value?.focus();
}

const unavailablePermissionKeys = computed(() =>
  form.permissionKeys.filter(
    (key) => !props.permissions.some((permission) => permission.key === key),
  ),
);
function unavailablePermissionName(key: string): string {
  const name = permissionMessage(permissionMessages.value, key, "name");
  return name === key ? i18n.t("access.roleEditor.unknownPermission") : name;
}

const compatibleScopes = computed(() => {
  if (form.permissionKeys.length === 0) return accessScopeKinds;
  return accessScopeKinds.filter((scope) =>
    form.permissionKeys.every((key) =>
      props.permissions
        .find((permission) => permission.key === key)
        ?.allowedScopes.includes(scope),
    ),
  );
});
const valid = computed(
  () =>
    form.name.trim().length > 0 &&
    form.permissionKeys.length > 0 &&
    form.allowedScopes.length > 0 &&
    form.allowedScopes.every((scope) => compatibleScopes.value.includes(scope)),
);

function reset(): void {
  const version = props.role?.currentVersion;
  form.name = version?.name ?? "";
  form.description = version?.description ?? "";
  form.permissionKeys = [...(version?.permissionKeys ?? [])];
  form.allowedScopes = [...(version?.allowedScopes ?? [])];
  form.changeComment = "";
  permissionMode.value = "catalog";
  permissionQueries.catalog = "";
  permissionQueries.selected = "";
}

function togglePermission(key: string): void {
  const index = form.permissionKeys.indexOf(key);
  if (index >= 0) form.permissionKeys.splice(index, 1);
  else form.permissionKeys.push(key);
  form.allowedScopes = form.allowedScopes.filter((scope) =>
    compatibleScopes.value.includes(scope),
  );
}

function toggleVisiblePermission(key: string, event: Event): void {
  if (
    permissionMode.value === "selected" &&
    event.currentTarget === document.activeElement
  ) {
    selectedFilterButton.value?.focus();
  }
  togglePermission(key);
}

function toggleScope(scope: AccessScopeKind): void {
  const index = form.allowedScopes.indexOf(scope);
  if (index >= 0) form.allowedScopes.splice(index, 1);
  else form.allowedScopes.push(scope);
}

function submit(): void {
  if (!valid.value || props.busy) return;
  emit(
    "save",
    roleInput(
      form.name,
      form.description,
      form.permissionKeys,
      form.allowedScopes,
      form.changeComment,
    ),
  );
}

watch(() => props.role, reset, { immediate: true });
</script>

<template>
  <ModalDialog
    :title="
      $t(role ? 'access.roleEditor.editTitle' : 'access.roleEditor.createTitle')
    "
    :busy="busy"
    @close="emit('close')"
  >
    <form id="access-role-form" class="role-form" @submit.prevent="submit">
      <section v-if="role" class="version-banner">
        <div>
          <strong>{{ $t("access.roleEditor.newVersion") }}</strong>
          <p>{{ $t("access.roleEditor.newVersionHint") }}</p>
        </div>
        <StatusBadge :state="role.state" />
      </section>

      <label class="field">
        <span>{{ $t("common.name") }}</span>
        <input
          v-model="form.name"
          name="access-role-name"
          data-dialog-initial-focus
          required
          maxlength="160"
          :disabled="busy"
        />
      </label>
      <label class="field">
        <span>{{ $t("access.roleEditor.description") }}</span>
        <VoiceTextarea
          v-model="form.description"
          maxlength="2000"
          :disabled="busy"
          :placeholder="$t('access.roleEditor.descriptionPlaceholder')"
        />
      </label>

      <fieldset class="role-fieldset">
        <legend>{{ $t("access.roleEditor.permissions") }}</legend>
        <p>{{ $t("access.roleEditor.permissionsHint") }}</p>
        <div
          v-if="unavailablePermissionKeys.length"
          class="unavailable-permissions"
          role="alert"
        >
          <strong>{{ $t("access.roleEditor.unavailablePermissions") }}</strong>
          <p>{{ $t("access.roleEditor.unavailablePermissionsHint") }}</p>
          <div
            v-for="key in unavailablePermissionKeys"
            :key="key"
            class="unavailable-permissions__item"
          >
            <span>{{ unavailablePermissionName(key) }}</span>
            <button
              class="button"
              type="button"
              :disabled="busy"
              @click="togglePermission(key)"
            >
              {{ $t("access.roleEditor.removeUnavailablePermission") }}
            </button>
          </div>
        </div>
        <div class="permission-filters">
          <label class="field">
            <span>{{ $t("access.roleEditor.searchPermissions") }}</span>
            <input
              ref="permissionSearch"
              v-model="permissionQuery"
              name="access-role-permissions-search"
              type="search"
              :disabled="busy"
              @keydown.enter.prevent
            />
          </label>
          <button
            ref="selectedFilterButton"
            class="button permission-filter"
            type="button"
            :disabled="busy"
            :aria-pressed="permissionMode === 'selected'"
            @click="
              permissionMode =
                permissionMode === 'selected' ? 'catalog' : 'selected'
            "
          >
            {{
              $t("access.roleEditor.selectedPermissions", {
                count: selectedPermissions.length,
              })
            }}
          </button>
        </div>
        <div v-if="visiblePermissions.length" class="permission-catalog">
          <label
            v-for="permission in visiblePermissions"
            :key="permission.key"
            class="permission-option"
          >
            <input
              name="access-role-permissions"
              type="checkbox"
              :checked="form.permissionKeys.includes(permission.key)"
              :disabled="busy"
              @change="toggleVisiblePermission(permission.key, $event)"
            />
            <span>
              <strong>{{
                permissionMessage(permissionMessages, permission.key, "name")
              }}</strong>
              <small>{{
                permissionMessage(
                  permissionMessages,
                  permission.key,
                  "description",
                )
              }}</small>
            </span>
            <span
              class="risk"
              :class="`risk--${permission.risk.toLowerCase()}`"
              >{{ $t(`access.risk.${permission.risk}`) }}</span
            >
          </label>
        </div>
        <div
          v-else-if="permissionQuery.trim() || permissionMode === 'selected'"
          class="permission-search-empty"
        >
          <span role="status">{{
            $t(
              permissionQuery.trim()
                ? "access.roleEditor.noMatchingPermissions"
                : "access.roleEditor.noSelectedPermissions",
            )
          }}</span>
          <button
            v-if="permissionQuery.trim()"
            type="button"
            class="button"
            @click="clearPermissionQuery"
          >
            {{ $t("access.roleEditor.clearPermissionSearch") }}
          </button>
        </div>
      </fieldset>

      <fieldset class="role-fieldset">
        <legend>{{ $t("access.roleEditor.scopes") }}</legend>
        <p>{{ $t("access.roleEditor.scopesHint") }}</p>
        <div class="scope-options">
          <label v-for="scope in accessScopeKinds" :key="scope">
            <input
              name="access-role-scopes"
              type="checkbox"
              :checked="form.allowedScopes.includes(scope)"
              :disabled="busy || !compatibleScopes.includes(scope)"
              @change="toggleScope(scope)"
            />
            <span>
              <strong>{{ $t(`access.scope.values.${scope}`) }}</strong>
              <small>{{ $t(`access.scope.hints.${scope}`) }}</small>
            </span>
          </label>
        </div>
      </fieldset>

      <label class="field">
        <span>{{ $t("access.roleEditor.changeComment") }}</span>
        <input
          v-model="form.changeComment"
          name="access-role-change-comment"
          maxlength="500"
          :disabled="busy"
          :placeholder="$t('access.roleEditor.changeCommentPlaceholder')"
        />
      </label>

      <details v-if="role" class="version-history">
        <summary>
          {{ $t("access.roleEditor.history", { count: versions.length }) }}
        </summary>
        <article v-for="version in versions" :key="version.ref">
          <strong>{{
            $t("access.roleEditor.revision", { revision: version.revision })
          }}</strong>
          <span>{{
            version.changeComment || $t("access.roleEditor.noComment")
          }}</span>
          <small>{{ new Date(version.createdAt).toLocaleString() }}</small>
        </article>
      </details>

      <ProblemNotice v-if="problem" :problem="problem" compact />
    </form>
    <template #actions>
      <button
        class="button"
        type="button"
        :disabled="busy"
        @click="emit('close')"
      >
        {{ $t("common.cancel") }}
      </button>
      <button
        class="button button--primary"
        type="submit"
        form="access-role-form"
        :disabled="busy || !valid"
      >
        {{
          $t(
            role
              ? "access.roleEditor.publishVersion"
              : "access.roleEditor.create",
          )
        }}
      </button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.unavailable-permissions {
  display: grid;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--warning);
  border-radius: 8px;
  background: var(--warning-soft);
}
.unavailable-permissions p {
  margin: 0;
}
.unavailable-permissions__item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.role-form {
  display: grid;
  gap: 18px;
  width: min(860px, 82vw);
}
.version-banner {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  padding: 12px;
  border: 1px solid #e9d7a1;
  border-radius: 8px;
  background: #fff9e8;
}
.version-banner p,
.role-fieldset > p {
  margin: 4px 0 0;
  color: var(--muted);
}
.role-fieldset {
  display: grid;
  gap: 10px;
  padding: 0;
  border: 0;
}
.role-fieldset legend {
  font-weight: 600;
}
.permission-filters {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: 12px;
}
.permission-filters .field {
  flex: 1 1 14rem;
  min-width: 0;
}
.permission-filter[aria-pressed="true"] {
  border-color: var(--accent);
  color: var(--accent);
  background: var(--accent-soft);
}
.permission-search-empty {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}
.permission-catalog,
.scope-options {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
.permission-option,
.scope-options label {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: start;
  gap: 9px;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 8px;
  font-weight: 400;
}
.permission-option input,
.scope-options input {
  width: auto;
  min-height: auto;
  margin-top: 3px;
}
.permission-option small,
.scope-options small {
  display: block;
  margin-top: 3px;
  color: var(--muted);
}
.risk {
  padding: 2px 6px;
  border-radius: 999px;
  color: var(--muted);
  background: #edf1f5;
  font-size: 0.72rem;
}
.risk--write,
.risk--approve {
  color: #725100;
  background: #fff0c7;
}
.risk--admin {
  color: #8a2626;
  background: #fde2e2;
}
.version-history article {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  gap: 12px;
  padding: 8px 0;
  border-bottom: 1px solid var(--border);
}
.version-history small {
  color: var(--muted);
}
@media (max-width: 760px) {
  .role-form {
    width: auto;
  }
  .permission-catalog,
  .scope-options {
    grid-template-columns: 1fr;
  }
  .version-history article {
    grid-template-columns: 1fr;
  }
}
</style>
