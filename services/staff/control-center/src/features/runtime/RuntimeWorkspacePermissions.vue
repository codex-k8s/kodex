<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type {
  RuntimeEnvironmentPolicyInput,
  RuntimeWorkspacePermissions,
} from "@/shared/api/generated/openapi/types.gen";
import {
  copyRights,
  publishRights,
  readOnlyPermissions,
} from "./workspace-permissions";

const props = defineProps<{
  policy: RuntimeEnvironmentPolicyInput;
  disabled: boolean;
}>();
const emit = defineEmits<{
  "update:policy": [policy: RuntimeEnvironmentPolicyInput];
}>();
const permissions = computed(() => props.policy.resources.workspacePermissions);
const { t } = useI18n({
  useScope: "local",
  messages: {
    ru: {
      custom: "Настроить права на файлы и папки",
      standard:
        "По умолчанию агент читает и меняет рабочую копию, может передавать файлы и папки. Удаление возможно через разрешённые команды.",
      copy: "Рабочая копия",
      read: "Читать файлы и просматривать папки",
      create: "Создавать папки и файлы, скачивать файлы",
      update: "Изменять существующие файлы",
      remove: "Удалять файлы и пустые папки",
      limited:
        "Запуск команд отключён. Для него нужны все четыре права на рабочую копию.",
      publish: "Передача результатов",
      publishFiles: "Публиковать отдельные файлы",
      publishFolders: "Публиковать папки с содержимым",
      note: "Права действуют внутри рабочей копии. Оригиналы вложений остаются без изменений.",
    },
    en: {
      custom: "Customize file and folder permissions",
      standard:
        "By default the agent can read and modify the working copy and publish files and folders. Allowed commands may delete entries.",
      copy: "Working copy",
      read: "Read files and list folders",
      create: "Create files and folders and download files",
      update: "Edit existing files",
      remove: "Delete files and empty folders",
      limited:
        "Commands are disabled. They require all four working copy permissions.",
      publish: "Result delivery",
      publishFiles: "Publish individual files",
      publishFolders: "Publish folders with their contents",
      note: "These permissions apply inside the working copy. Original attachments remain unchanged.",
    },
  },
});
function change(event: Event, key?: keyof RuntimeWorkspacePermissions) {
  if (
    props.disabled ||
    !props.policy.managedWorkspace ||
    !(event.target instanceof HTMLInputElement)
  )
    return;
  const resources = { ...props.policy.resources };
  if (key) {
    if (!resources.workspacePermissions) return;
    resources.workspacePermissions = {
      ...resources.workspacePermissions,
      [key]: event.target.checked,
    };
  } else if (event.target.checked) {
    resources.workspacePermissions = readOnlyPermissions();
  } else delete resources.workspacePermissions;
  emit("update:policy", { ...props.policy, resources });
}
</script>
<template>
  <div v-if="policy.managedWorkspace" class="workspace-rights">
    <label
      ><input
        type="checkbox"
        :checked="!!permissions"
        :disabled="disabled"
        @change="change($event)"
      /><strong>{{ t("custom") }}</strong></label
    >
    <p v-if="!permissions">{{ t("standard") }}</p>
    <template v-else>
      <p>{{ t("note") }}</p>
      <div class="workspace-rights-groups">
        <fieldset
          v-for="group in [
            { label: 'copy', keys: copyRights },
            { label: 'publish', keys: publishRights },
          ]"
          :key="group.label"
          :disabled="disabled"
        >
          <legend>{{ t(group.label) }}</legend>
          <label v-for="key in group.keys" :key="key"
            ><input
              type="checkbox"
              :name="key"
              :checked="permissions[key]"
              @change="change($event, key)"
            />{{ t(key) }}</label
          >
        </fieldset>
      </div>
      <p v-if="!copyRights.every((key) => permissions?.[key])" role="status">
        {{ t("limited") }}
      </p>
    </template>
  </div>
</template>
<style scoped>
.workspace-rights {
  display: grid;
  grid-column: 1/-1;
  gap: 8px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.workspace-rights-groups {
  display: grid;
  gap: 12px;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 260px), 1fr));
}
.workspace-rights fieldset {
  margin: 0;
  padding: 0;
  border: 0;
  min-width: 0;
}
.workspace-rights legend {
  font-weight: 600;
  padding: 0;
}
.workspace-rights label {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 5px 0;
  cursor: pointer;
}
.workspace-rights input[type="checkbox"] {
  width: 1rem;
  height: 1rem;
  flex: none;
  margin: 0.15rem 0 0;
}
.workspace-rights p {
  margin: 0;
  color: var(--text-secondary);
}
</style>
