<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type {
  RuntimeEnvironmentPolicyInput,
  RuntimeWorkspacePackages,
} from "@/shared/api/generated/openapi/types.gen";
import { validWorkspacePackages } from "./workspace-packages";
const props = defineProps<{
  policy: RuntimeEnvironmentPolicyInput;
  disabled: boolean;
}>();
const emit = defineEmits<{
  "update:policy": [policy: RuntimeEnvironmentPolicyInput];
}>();
const settings = computed(() => props.policy.resources.workspacePackages);
const mode = computed(() => settings.value?.mode ?? "NONE");
const { t } = useI18n({
  useScope: "local",
  messages: {
    ru: {
      title: "Установка пакетов Python и Node.js",
      NONE: "Выключена",
      MIRRORS: "Только одобренные зеркала",
      PUBLIC: "Публичные реестры",
      off: "Установщик недоступен. Команды и интерпретаторы могут самостоятельно размещать код в рабочей папке, если разрешена запись.",
      on: "Укажите имя и версию пакета. Зависимости устанавливаются в новую папку внутри work. Доступны готовые wheel и архивы npm без сценариев установки. Нужны разрешённый запуск python3 или npm, все права на рабочую копию и доступ GET к реестру и архивам.",
      mirrors:
        "Для каждого языка задайте адрес зеркала. Пустое поле отключает установку для этого языка.",
      public:
        "Пустые поля используют PyPI и npm. Ссылки на архивы могут вести на любой разрешённый сетью публичный HTTPS-домен.",
      python: "Индекс Python",
      node: "Реестр npm",
      hosts: "Дополнительные домены архивов через запятую",
      invalid:
        "Проверьте HTTPS-адреса зеркал и домены архивов. Уберите параметры запроса, реквизиты и шаблоны.",
    },
    en: {
      title: "Python and Node.js package installation",
      NONE: "Disabled",
      MIRRORS: "Approved mirrors only",
      PUBLIC: "Public registries",
      off: "The installer is disabled. Programs and interpreters with write access can still place code in the working copy.",
      on: "Specify a package name and version. Dependencies are installed in a new folder under work. Only wheels and npm archives without installation scripts are supported. Requires an allowed python3 or npm command, all four working copy permissions and GET access to the registry and archives.",
      mirrors:
        "Set a mirror URL for each language. An empty field disables installation for that language.",
      public:
        "Empty fields default to PyPI and npm. Archives may come from any public HTTPS domain allowed by the web policy.",
      python: "Python index",
      node: "npm registry",
      hosts: "Additional archive domains, separated by commas",
      invalid:
        "Check HTTPS mirror URLs and archive domains. Remove query parameters, credentials and wildcards.",
    },
  },
});
function change(key: keyof RuntimeWorkspacePackages, event: Event) {
  const target = event.target;
  if (
    props.disabled ||
    !props.policy.managedWorkspace ||
    !(target instanceof HTMLInputElement || target instanceof HTMLSelectElement)
  )
    return;
  const value = target.value.trim();
  let next: RuntimeWorkspacePackages = { mode: mode.value, ...settings.value };
  switch (key) {
    case "mode":
      if (value !== "NONE" && value !== "MIRRORS" && value !== "PUBLIC") return;
      next = value === "NONE" ? { mode: "NONE" } : { ...next, mode: value };
      if (value === "PUBLIC") delete next.artifactDomains;
      break;
    case "artifactDomains":
      if (value)
        next.artifactDomains = value.split(",").map((host) => host.trim());
      else delete next.artifactDomains;
      break;
    case "pythonIndexUrl":
      if (value) next.pythonIndexUrl = value;
      else delete next.pythonIndexUrl;
      break;
    case "nodeRegistryUrl":
      if (value) next.nodeRegistryUrl = value;
      else delete next.nodeRegistryUrl;
  }
  emit("update:policy", {
    ...props.policy,
    resources: { ...props.policy.resources, workspacePackages: next },
  });
}
</script>
<template>
  <fieldset
    v-if="policy.managedWorkspace"
    class="workspace-packages"
    :disabled="disabled"
  >
    <label
      >{{ t("title")
      }}<select :value="mode" @change="change('mode', $event)">
        <option
          v-for="name in ['NONE', 'MIRRORS', 'PUBLIC']"
          :key="name"
          :value="name"
        >
          {{ t(name) }}
        </option>
      </select></label
    >
    <p v-if="mode === 'NONE'">{{ t("off") }}</p>
    <template v-else>
      <p>{{ t("on") }}</p>
      <p>{{ t(mode === "MIRRORS" ? "mirrors" : "public") }}</p>
      <div class="workspace-package-indexes">
        <label
          >{{ t("python")
          }}<input
            type="url"
            autocomplete="off"
            maxlength="512"
            :value="settings?.pythonIndexUrl"
            :placeholder="
              mode === 'PUBLIC'
                ? 'https://pypi.org/simple/'
                : 'https://mirror.example.org/simple/'
            "
            @input="change('pythonIndexUrl', $event)"
        /></label>
        <label
          >{{ t("node")
          }}<input
            type="url"
            autocomplete="off"
            maxlength="512"
            :value="settings?.nodeRegistryUrl"
            :placeholder="
              mode === 'PUBLIC'
                ? 'https://registry.npmjs.org/'
                : 'https://mirror.example.org/npm/'
            "
            @input="change('nodeRegistryUrl', $event)"
        /></label>
      </div>
      <label v-if="mode === 'MIRRORS'"
        >{{ t("hosts")
        }}<input
          type="text"
          autocomplete="off"
          :value="settings?.artifactDomains?.join(', ')"
          placeholder="files.example.org, cdn.example.org"
          @change="change('artifactDomains', $event)"
      /></label>
      <p v-if="!validWorkspacePackages(settings)" role="alert">
        {{ t("invalid") }}
      </p>
    </template>
  </fieldset>
</template>
<style scoped>
.workspace-packages {
  display: grid;
  grid-column: 1/-1;
  gap: 8px;
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
  overflow-wrap: anywhere;
}
.workspace-package-indexes {
  display: grid;
  gap: 12px;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 260px), 1fr));
}
.workspace-packages label {
  display: grid;
  gap: 5px;
  min-width: 0;
}
.workspace-packages input,
.workspace-packages select {
  width: 100%;
  min-width: 0;
}
.workspace-packages p {
  margin: 0;
  color: var(--text-secondary);
}
.workspace-packages p[role="alert"] {
  color: var(--danger);
}
</style>
