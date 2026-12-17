<script setup lang="ts">
import RuntimeSchedulingSummary from "./RuntimeSchedulingSummary.vue";
import { Cpu, Network, Plus, Trash2 } from "@lucide/vue";
import { computed, ref, useId } from "vue";
import WorkspacePackageHelp from "./WorkspacePackageHelp.vue";
import {
  isByteQuota,
  quotaFieldValue,
  quotaUnits,
  quotaWarnings,
  type ByteQuota,
  type QuotaUnit,
} from "./workspace-quotas";
import { useI18n } from "vue-i18n";
import { addSearchSource, searchSources } from "./search-sources";

import {
  emptyRuntimeVolume,
  emptyRuntimeWebAccessRule,
  effectiveRuntimeResources,
  mandatoryRuntimeNetworkDestinations,
  runtimeTimeoutFields,
  runtimeResourceBounds,
  runtimeResourceProblems,
  runtimeWebMethodsForMode,
  runtimeVolumeBounds,
  validWorkspaceCommands,
  publicationFields,
  validWorkspaceLimits,
} from "@/features/runtime/environment-form";
import type {
  RuntimeEnvironmentPolicyInput,
  RuntimeVolumeInput,
  RuntimeWebAccessMode,
  RuntimeWebAccessRule,
} from "@/shared/api/generated/openapi/types.gen";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = withDefaults(
  defineProps<{
    policy: RuntimeEnvironmentPolicyInput;
    disabled: boolean;
    managedWorkspaceAvailable?: boolean;
    resourceDefaultsAvailable?: boolean;
  }>(),
  { managedWorkspaceAvailable: true, resourceDefaultsAvailable: true },
);
const emit = defineEmits<{
  "update:policy": [value: RuntimeEnvironmentPolicyInput];
}>();
const { locale } = useI18n();
function useSource(host: (typeof searchSources)[number]) {
  const webAccess = addSearchSource(props.policy.webAccess, host);
  if (!props.disabled && webAccess !== props.policy.webAccess)
    emit("update:policy", { ...props.policy, webAccess });
}
const fieldPrefix = `runtime-policy-${useId()}`;
const effectiveResources = computed(() =>
  effectiveRuntimeResources(props.policy.resources),
);
const problemsByResource = computed(
  () =>
    new Map(
      runtimeResourceProblems(props.policy.resources).map((problem) => [
        problem.field,
        problem.message,
      ]),
    ),
);

const resourceFields = [
  {
    key: "cpuRequestMilli",
    label: "runtime.cpuRequest",
    range: "runtime.cpuRequestRange",
    step: 100,
  },
  {
    key: "cpuLimitMilli",
    label: "runtime.cpuLimit",
    range: "runtime.cpuLimitRange",
    step: 100,
  },
  {
    key: "memoryRequestMib",
    label: "runtime.memoryRequest",
    range: "runtime.memoryRequestRange",
    step: 128,
  },
  {
    key: "memoryLimitMib",
    label: "runtime.memoryLimit",
    range: "runtime.memoryLimitRange",
    step: 128,
  },
  {
    key: "ephemeralStorageRequestMib",
    label: "runtime.ephemeralStorageRequest",
    range: "runtime.ephemeralStorageRequestRange",
    step: 256,
  },
  {
    key: "ephemeralStorageLimitMib",
    label: "runtime.ephemeralStorageLimit",
    range: "runtime.ephemeralStorageLimitRange",
    step: 256,
  },
] as const;

function changeManagedWorkspace(event: Event): void {
  const target = event.target;
  if (
    props.disabled ||
    !(target instanceof HTMLInputElement) ||
    (!props.managedWorkspaceAvailable && target.checked)
  )
    return;
  const resources = { ...props.policy.resources };
  if (!target.checked) delete resources.workspaceCommands;
  emit("update:policy", {
    ...props.policy,
    resources,
    managedWorkspace: target.checked,
  });
}

const units = ref<Record<ByteQuota, QuotaUnit>>({
  resultFileBytes: "B",
  resultTotalBytes: "B",
});
const resultLimits = computed(() => props.policy.resources.workspaceLimits);
function updateLimit(key: (typeof publicationFields)[number], event: Event) {
  const input = event.currentTarget;
  if (props.disabled || !(input instanceof HTMLInputElement)) return;
  const resources = { ...props.policy.resources };
  const limits = {
    ...(resources.workspaceLimits ?? { maxFiles: 10000, maxBytes: 1073741824 }),
  };
  if (input.value === "" && !input.validity.badInput)
    Reflect.deleteProperty(limits, key);
  else if (key === "resultExtensions")
    limits.resultExtensions = input.value
      .toLowerCase()
      .replace(/\s*,\s*/g, ",");
  else
    limits[key] =
      input.valueAsNumber *
      (isByteQuota(key) ? quotaUnits[units.value[key]] : 1);
  if (
    limits.maxBytes === 1073741824 &&
    limits.maxFiles === 10000 &&
    publicationFields.every((name) => limits[name] === undefined)
  )
    delete resources.workspaceLimits;
  else resources.workspaceLimits = limits;
  emit("update:policy", { ...props.policy, resources });
}
const commands = computed(() => props.policy.resources.workspaceCommands);
const commandMode = computed(() => commands.value?.mode ?? "CORPORATE");

function changeCommandMode(event: Event): void {
  const target = event.target;
  if (
    props.disabled ||
    !props.managedWorkspaceAvailable ||
    !props.policy.managedWorkspace ||
    !(target instanceof HTMLSelectElement)
  )
    return;
  const mode = target.value;
  if (mode !== "DENYLIST" && mode !== "CORPORATE" && mode !== "YOLO") return;
  emit("update:policy", {
    ...props.policy,
    resources: {
      ...props.policy.resources,
      workspaceCommands:
        mode === "DENYLIST" ? { mode, deniedCommands: [] } : { mode },
    },
  });
}

function changeDeniedCommands(event: Event): void {
  const target = event.target;
  if (
    props.disabled ||
    !props.managedWorkspaceAvailable ||
    !props.policy.managedWorkspace ||
    commandMode.value !== "DENYLIST" ||
    !(target instanceof HTMLTextAreaElement)
  )
    return;
  const lines = target.value.split("\n");
  const deniedCommands =
    event.type === "change"
      ? lines.map((line) => line.trim()).filter(Boolean)
      : lines;
  emit("update:policy", {
    ...props.policy,
    resources: {
      ...props.policy.resources,
      workspaceCommands: { mode: "DENYLIST", deniedCommands },
    },
  });
}

function changeResource(
  key: keyof typeof runtimeResourceBounds,
  event: Event,
): void {
  if (props.disabled) return;
  const target = event.target;
  if (!(target instanceof HTMLInputElement)) return;
  const value =
    target.value === "" &&
    (props.resourceDefaultsAvailable ||
      runtimeTimeoutFields.some((field) => field === key))
      ? undefined
      : Number(target.value);
  emit("update:policy", {
    ...props.policy,
    resources: { ...props.policy.resources, [key]: value },
  });
}

function changeVolume(
  index: number,
  key: keyof RuntimeVolumeInput,
  event: Event,
): void {
  if (props.disabled) return;
  const target = event.target;
  if (
    !(target instanceof HTMLInputElement || target instanceof HTMLSelectElement)
  )
    return;
  emit("update:policy", {
    ...props.policy,
    volumes: props.policy.volumes.map((volume, current) =>
      current === index
        ? {
            ...volume,
            [key]: key === "sizeMib" ? Number(target.value) : target.value,
          }
        : volume,
    ),
  });
}

function addVolume(): void {
  if (
    props.disabled ||
    props.policy.volumes.length >= runtimeVolumeBounds.maxItems
  )
    return;
  emit("update:policy", {
    ...props.policy,
    volumes: [...props.policy.volumes, emptyRuntimeVolume()],
  });
}

function removeVolume(index: number): void {
  if (props.disabled) return;
  emit("update:policy", {
    ...props.policy,
    volumes: props.policy.volumes.filter((_, current) => current !== index),
  });
}

function changeWebAccessMode(event: Event): void {
  if (props.disabled) return;
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  const mode = target.value as RuntimeWebAccessMode;
  const allowedMethods = runtimeWebMethodsForMode(mode);
  const rules =
    mode === "NONE" || mode === "FULL_PUBLIC"
      ? []
      : props.policy.webAccess.rules.length
        ? props.policy.webAccess.rules.map((rule) => {
            const retained = rule.httpMethods.filter((method) =>
              allowedMethods.includes(method),
            );
            return {
              ...rule,
              httpMethods: retained.length ? retained : [...allowedMethods],
            };
          })
        : [emptyRuntimeWebAccessRule(mode)];
  emit("update:policy", { ...props.policy, webAccess: { mode, rules } });
}

function toggleWebMethod(
  index: number,
  method: RuntimeWebAccessRule["httpMethods"][number],
  event: Event,
): void {
  if (props.disabled) return;
  const target = event.target;
  if (!(target instanceof HTMLInputElement)) return;
  emit("update:policy", {
    ...props.policy,
    webAccess: {
      ...props.policy.webAccess,
      rules: props.policy.webAccess.rules.map((rule, current) => {
        if (current !== index) return rule;
        const selected = target.checked
          ? [...rule.httpMethods, method]
          : rule.httpMethods.filter((value) => value !== method);
        return {
          ...rule,
          httpMethods: runtimeWebMethodsForMode(
            props.policy.webAccess.mode,
          ).filter((value) => selected.includes(value)),
        };
      }),
    },
  });
}

function addWebRule(): void {
  if (props.disabled || props.policy.webAccess.rules.length >= 64) return;
  emit("update:policy", {
    ...props.policy,
    webAccess: {
      ...props.policy.webAccess,
      rules: [
        ...props.policy.webAccess.rules,
        emptyRuntimeWebAccessRule(props.policy.webAccess.mode),
      ],
    },
  });
}

function removeWebRule(index: number): void {
  if (props.disabled) return;
  emit("update:policy", {
    ...props.policy,
    webAccess: {
      ...props.policy.webAccess,
      rules: props.policy.webAccess.rules.filter(
        (_, current) => current !== index,
      ),
    },
  });
}

function changeWebRule(index: number, event: Event): void {
  if (props.disabled) return;
  const target = event.target;
  if (!(target instanceof HTMLInputElement)) return;
  emit("update:policy", {
    ...props.policy,
    webAccess: {
      ...props.policy.webAccess,
      rules: props.policy.webAccess.rules.map((rule, current) =>
        current === index ? { ...rule, domainPattern: target.value } : rule,
      ),
    },
  });
}
</script>

<template>
  <div class="runtime-policy-fields">
    <section
      v-if="managedWorkspaceAvailable || policy.managedWorkspace"
      class="policy-group"
    >
      <label class="managed-workspace-option">
        <input
          type="checkbox"
          name="managed-workspace"
          :checked="policy.managedWorkspace ?? false"
          :disabled="
            disabled || (!managedWorkspaceAvailable && !policy.managedWorkspace)
          "
          :aria-describedby="`${fieldPrefix}-workspace-help`"
          @change="changeManagedWorkspace"
        />
        <span>{{ $t("runtime.managedWorkspaceEnable") }}</span>
      </label>
      <div :id="`${fieldPrefix}-workspace-help`" class="managed-workspace-help">
        <p>{{ $t("runtime.managedWorkspaceHelp") }}</p>
        <small v-if="!policy.managedWorkspace">{{
          $t("runtime.managedWorkspaceOff")
        }}</small>
        <small v-if="!managedWorkspaceAvailable">{{
          $t("runtime.managedWorkspaceUnavailable")
        }}</small>
        <small v-else-if="disabled">{{
          $t("runtime.managedWorkspaceReadOnly")
        }}</small>
      </div>
      <template v-if="policy.managedWorkspace && managedWorkspaceAvailable">
        <label class="field">
          <span>{{ $t("runtime.commandMode") }}</span>
          <select
            name="workspace-command-mode"
            :value="commandMode"
            :disabled="disabled"
            @change="changeCommandMode"
            :aria-describedby="`${fieldPrefix}-commands-help`"
          >
            <option
              v-for="mode in ['CORPORATE', 'YOLO', 'DENYLIST']"
              :key="mode"
              :value="mode"
            >
              {{ $t(`runtime.commandModes.${mode}`) }}
            </option>
          </select>
        </label>
        <div
          :id="`${fieldPrefix}-commands-help`"
          class="managed-workspace-help"
        >
          <p>{{ $t(`runtime.commandModeHelp.${commandMode}`) }}</p>
          <small>{{ $t("runtime.commandLimits") }}</small>
        </div>
        <WorkspacePackageHelp />
        <label v-if="commandMode === 'DENYLIST'" class="field">
          <span>{{ $t("runtime.deniedCommands") }}</span>
          <textarea
            name="workspace-denied-commands"
            :disabled="disabled"
            rows="4"
            spellcheck="false"
            :value="commands?.deniedCommands?.join('\n') ?? ''"
            :aria-invalid="!validWorkspaceCommands(commands)"
            @input="changeDeniedCommands"
            @change="changeDeniedCommands"
          />
          <small v-if="!validWorkspaceCommands(commands)" class="field-error">{{
            $t("runtime.errors.workspaceCommands")
          }}</small>
        </label>
      </template>
    </section>
    <section class="policy-group">
      <div class="section-header">
        <div>
          <h3>{{ $t("runtime.resultLimits.title") }}</h3>
          <p>{{ $t("runtime.resultLimits.help") }}</p>
        </div>
      </div>
      <div class="resource-grid">
        <div class="field" v-for="key in publicationFields" :key="key">
          <label :for="fieldPrefix + '-' + key">{{
            $t("runtime.resultLimits." + key)
          }}</label>
          <div class="quota-field">
            <input
              :id="fieldPrefix + '-' + key"
              :type="key === 'resultExtensions' ? 'text' : 'number'"
              :name="key"
              :disabled="disabled"
              :min="
                isByteQuota(key)
                  ? 1 / quotaUnits[units[key]]
                  : key === 'resultCount'
                    ? 1
                    : undefined
              "
              :max="
                isByteQuota(key)
                  ? 1073741824 / quotaUnits[units[key]]
                  : key === 'resultCount'
                    ? 100000
                    : undefined
              "
              :step="isByteQuota(key) ? 'any' : undefined"
              :placeholder="
                key === 'resultExtensions'
                  ? 'pdf,docx,xlsx'
                  : $t('runtime.resultLimits.optional')
              "
              :value="
                isByteQuota(key)
                  ? quotaFieldValue(resultLimits?.[key], units[key])
                  : (resultLimits?.[key] ?? '')
              "
              @input="updateLimit(key, $event)"
            />
            <select
              v-if="isByteQuota(key)"
              v-model="units[key]"
              :disabled="disabled"
              :aria-label="
                $t('runtime.resultLimits.unit', {
                  field: $t('runtime.resultLimits.' + key),
                })
              "
            >
              <option v-for="(_, unit) in quotaUnits" :key="unit" :value="unit">
                {{ unit }}
              </option>
            </select>
          </div>
        </div>
      </div>
      <small>{{ $t("runtime.resultLimits.transport") }}</small>
      <small
        v-for="warning in quotaWarnings(resultLimits)"
        :key="warning"
        role="status"
      >
        {{ $t("runtime.resultLimits." + warning) }}
      </small>
      <small
        class="field-error"
        v-if="resultLimits && !validWorkspaceLimits(resultLimits)"
        >{{ $t("runtime.errors.resultLimits") }}</small
      >
    </section>
    <section class="policy-group">
      <div class="section-header">
        <div>
          <h3>{{ $t("runtime.resources") }}</h3>
          <p>{{ $t("runtime.resourcesHelp") }}</p>
          <p v-if="resourceDefaultsAvailable">
            {{ $t("runtime.resourcePolicyRequired") }}
          </p>
          <p v-else>{{ $t("runtime.resourceExplicitRequired") }}</p>
        </div>
        <Cpu :size="20" aria-hidden="true" />
      </div>
      <div class="resource-grid">
        <label v-for="field in resourceFields" :key="field.key" class="field">
          <span>{{ $t(field.label) }}</span>
          <input
            type="number"
            :name="`runtime-resource-${field.key}`"
            :value="policy.resources[field.key] ?? ''"
            :min="runtimeResourceBounds[field.key].min"
            :max="runtimeResourceBounds[field.key].max"
            :step="field.step"
            :disabled="disabled"
            :required="!resourceDefaultsAvailable"
            :placeholder="
              resourceDefaultsAvailable
                ? $t('runtime.resourceDefault', {
                    value: effectiveResources[field.key],
                  })
                : undefined
            "
            :aria-invalid="
              problemsByResource.has(`policy.resources.${field.key}`)
            "
            :aria-describedby="`${fieldPrefix}-${field.key}-help`"
            @input="changeResource(field.key, $event)"
          />
          <small :id="`${fieldPrefix}-${field.key}-help`">
            {{ $t(field.range) }}
            <span
              v-if="problemsByResource.has(`policy.resources.${field.key}`)"
              class="resource-problem"
              >{{
                $t(
                  problemsByResource.get(`policy.resources.${field.key}`) ?? "",
                )
              }}</span
            >
            <span v-else>{{
              $t("runtime.resourceEffective", {
                value: effectiveResources[field.key],
              })
            }}</span>
          </small>
        </label>
      </div>
    </section>

    <section class="policy-group">
      <h3 data-timeouts-heading tabindex="-1">{{ $t("runtime.timeouts") }}</h3>
      <p>{{ $t("runtime.timeoutsHelp") }}</p>
      <RuntimeSchedulingSummary :resources="effectiveResources" editing />
      <div class="resource-grid timeout-grid">
        <label v-for="key in runtimeTimeoutFields" :key="key" class="field">
          <span>{{ $t("runtime." + key) }}</span>
          <input
            type="number"
            step="1"
            :name="`runtime-timeout-${key}`"
            :min="runtimeResourceBounds[key].min"
            :max="runtimeResourceBounds[key].max"
            :value="policy.resources[key] ?? ''"
            :placeholder="$t('runtime.defaultDuration')"
            :disabled="disabled"
            :aria-invalid="problemsByResource.has(`policy.resources.${key}`)"
            :aria-describedby="
              key === 'podStartupSeconds'
                ? `${fieldPrefix}-${key}-help ${fieldPrefix}-startup-window`
                : `${fieldPrefix}-${key}-help`
            "
            @input="changeResource(key, $event)"
          />
          <small
            :id="`${fieldPrefix}-${key}-help`"
            :class="{
              'resource-problem': problemsByResource.has(
                `policy.resources.${key}`,
              ),
            }"
            >{{ runtimeResourceBounds[key].min }}–{{
              runtimeResourceBounds[key].max
            }}
            {{ $t("runtime.secondUnit") }}
            <span
              v-if="problemsByResource.has(`policy.resources.${key}`)"
              role="alert"
            >
              {{ $t("runtime.timeoutRangeError") }}
            </span>
            <span v-else-if="policy.resources[key] !== undefined">
              · {{ $t("runtime.environmentSource") }}
            </span>
          </small>
        </label>
      </div>
      <p :id="`${fieldPrefix}-startup-window`">
        {{ $t("runtime.podStartupHelp") }}
        {{ $t("runtime.coldStartupStages") }}
      </p>
    </section>
    <section class="policy-group">
      <div class="section-header">
        <div>
          <h3>{{ $t("runtime.ephemeralVolumes") }}</h3>
          <p>{{ $t("runtime.ephemeralVolumesHelp") }}</p>
        </div>
        <button
          class="button"
          type="button"
          :disabled="
            disabled || policy.volumes.length >= runtimeVolumeBounds.maxItems
          "
          @click="addVolume"
        >
          <Plus :size="15" aria-hidden="true" />
          {{ $t("runtime.addVolume") }}
        </button>
      </div>
      <div v-if="policy.volumes.length" class="volume-list">
        <article
          v-for="(volume, index) in policy.volumes"
          :key="index"
          class="volume-row"
        >
          <label class="field">
            <span>{{ $t("common.name") }}</span>
            <input
              :value="volume.name"
              :name="`runtime-volume-name-${index}`"
              :disabled="disabled"
              placeholder="workspace-cache"
              @input="changeVolume(index, 'name', $event)"
            />
          </label>
          <label class="field">
            <span>{{ $t("runtime.volumeKind") }}</span>
            <select
              :value="volume.kind"
              :name="`runtime-volume-kind-${index}`"
              :disabled="disabled"
              @change="changeVolume(index, 'kind', $event)"
            >
              <option value="EPHEMERAL_DISK">
                {{ $t("runtime.volumeKindLabel.EPHEMERAL_DISK") }}
              </option>
              <option value="EPHEMERAL_MEMORY">
                {{ $t("runtime.volumeKindLabel.EPHEMERAL_MEMORY") }}
              </option>
            </select>
          </label>
          <label class="field">
            <span>{{ $t("runtime.volumeSize") }}</span>
            <input
              type="number"
              :name="`runtime-volume-size-${index}`"
              :value="volume.sizeMib"
              :min="runtimeVolumeBounds.minSizeMib"
              :max="runtimeVolumeBounds.maxSizeMib"
              step="16"
              :disabled="disabled"
              @input="changeVolume(index, 'sizeMib', $event)"
            />
          </label>
          <div class="volume-mount">
            <span>{{ $t("runtime.mountPath") }}</span>
            <code>{{
              volume.name ? `/workspace/.kodex/volumes/${volume.name}` : "—"
            }}</code>
          </div>
          <button
            class="icon-button icon-button--danger"
            type="button"
            :aria-label="$t('common.delete')"
            :disabled="disabled"
            @click="removeVolume(index)"
          >
            <Trash2 :size="16" aria-hidden="true" />
          </button>
        </article>
      </div>
      <p v-else class="secondary-text">
        {{ $t("runtime.noEphemeralVolumes") }}
      </p>
    </section>

    <section class="policy-group">
      <div class="section-header">
        <div>
          <h3>{{ $t("runtime.networkPolicy") }}</h3>
          <p>{{ $t("runtime.networkPolicyHelp") }}</p>
        </div>
        <Network :size="20" aria-hidden="true" />
      </div>
      <div class="destination-list">
        <article
          v-for="destination in mandatoryRuntimeNetworkDestinations"
          :key="destination"
          class="destination-row"
        >
          <div>
            <strong>{{
              $t(`runtime.networkDestination.${destination}`)
            }}</strong>
            <p>{{ $t(`runtime.networkDestinationHelp.${destination}`) }}</p>
          </div>
          <StatusBadge
            state="REQUIRED"
            :label="$t('runtime.mandatoryDestination')"
          />
        </article>
      </div>
      <div class="web-access-editor">
        <label class="field">
          <span>{{ $t("runtime.webAccessMode") }}</span>
          <select
            name="runtime-web-access-mode"
            :value="policy.webAccess.mode"
            :disabled="disabled"
            @change="changeWebAccessMode"
          >
            <option value="NONE">
              {{ $t("runtime.webAccessModeLabel.NONE") }}
            </option>
            <option value="ALLOWLIST_READ_ONLY">
              {{ $t("runtime.webAccessModeLabel.ALLOWLIST_READ_ONLY") }}
            </option>
            <option value="ALLOWLIST_FULL">
              {{ $t("runtime.webAccessModeLabel.ALLOWLIST_FULL") }}
            </option>
            <option value="FULL_PUBLIC">
              {{ $t("runtime.webAccessModeLabel.FULL_PUBLIC") }}
            </option>
          </select>
        </label>
        <p class="secondary-text">
          {{ $t(`runtime.webAccessModeHelp.${policy.webAccess.mode}`) }}
          {{ $t("runtime.webAccessToolBoundary") }}
        </p>
        <div
          v-if="policy.webAccess.mode === 'ALLOWLIST_READ_ONLY'"
          class="search-sources"
        >
          <strong>{{
            locale.startsWith("ru") ? "Источники поиска" : "Search sources"
          }}</strong>
          <p class="secondary-text">
            {{
              locale.startsWith("ru")
                ? "Кнопка добавит GET для одного домена. Для Яндекса, DuckDuckGo или Google добавьте домен своего сервера SearXNG с выдачей JSON и разрешите GET. После публикации выберите поисковик в инструкциях сотрудника."
                : "Each button adds GET for one host. For Yandex, DuckDuckGo or Google, allow GET for your own JSON-enabled SearXNG host. After publishing, select the search engine in employee instructions."
            }}
          </p>
          <button
            v-for="host in searchSources"
            :key="host"
            type="button"
            class="button"
            :disabled="
              disabled ||
              addSearchSource(policy.webAccess, host) === policy.webAccess
            "
            @click="useSource(host)"
          >
            <Plus :size="15" aria-hidden="true" />{{ host }}
          </button>
        </div>
        <template v-if="policy.webAccess.mode.startsWith('ALLOWLIST')">
          <article
            v-for="(rule, index) in policy.webAccess.rules"
            :key="index"
            class="web-rule-row"
          >
            <label class="field web-rule-domain">
              <span>{{ $t("runtime.webAccessDomain") }}</span>
              <input
                :name="`runtime-web-domain-${index}`"
                :value="rule.domainPattern"
                placeholder="api.example.com или **.example.com"
                :disabled="disabled"
                @input="changeWebRule(index, $event)"
              />
            </label>
            <div class="web-rule-transport">
              <span>HTTPS</span><code>443</code>
            </div>
            <div
              class="method-list"
              :aria-label="$t('runtime.webAccessMethods')"
            >
              <span class="method-list__label">{{
                $t("runtime.webAccessMethods")
              }}</span>
              <label
                v-for="method in runtimeWebMethodsForMode(
                  policy.webAccess.mode,
                )"
                :key="method"
                class="method-option"
              >
                <input
                  type="checkbox"
                  :checked="rule.httpMethods.includes(method)"
                  :disabled="disabled"
                  @change="toggleWebMethod(index, method, $event)"
                />
                <code>{{ method }}</code>
              </label>
            </div>
            <button
              class="icon-button icon-button--danger"
              type="button"
              :aria-label="$t('common.delete')"
              :disabled="disabled"
              @click="removeWebRule(index)"
            >
              <Trash2 :size="16" aria-hidden="true" />
            </button>
          </article>
          <button
            class="button web-rule-add"
            type="button"
            :disabled="disabled || policy.webAccess.rules.length >= 64"
            @click="addWebRule"
          >
            <Plus :size="15" aria-hidden="true" />
            {{ $t("runtime.addWebAccessRule") }}
          </button>
        </template>
      </div>
    </section>
  </div>
</template>

<style scoped>
.runtime-policy-fields,
.policy-group,
.volume-list,
.destination-list {
  display: grid;
  gap: 12px;
}
.policy-group {
  padding-bottom: 18px;
  border-bottom: 1px solid var(--hairline);
}
.policy-group:last-of-type {
  padding-bottom: 0;
  border-bottom: 0;
}
.managed-workspace-option {
  display: flex;
  align-items: center;
  gap: 8px;
  width: fit-content;
  cursor: pointer;
}
.managed-workspace-option input {
  flex: none;
  margin: 0;
}
.managed-workspace-help {
  display: grid;
  gap: 5px;
  color: var(--text-secondary);
}
.managed-workspace-help p {
  margin: 0;
}
.resource-grid small span {
  display: block;
  margin-top: 3px;
}
.resource-problem {
  color: #722020;
}
.section-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
}
.section-header > div {
  flex: 1;
  min-width: 0;
}
.section-header > :is(svg, button) {
  flex: none;
}
.section-header h3,
.section-header p {
  margin: 0;
}
.section-header p,
.secondary-text {
  color: var(--text-secondary);
}
.quota-field {
  display: flex;
  gap: 6px;
  min-width: 0;
}
.quota-field input {
  flex: 1;
  min-width: 0;
}
.quota-field select {
  width: auto;
  min-width: 5.5em;
}
.resource-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}
[data-timeouts-heading] {
  scroll-margin-block-start: 76px;
}
.resource-grid.timeout-grid {
  grid-template-columns: repeat(
    auto-fit,
    minmax(min(100%, max(202px, 30%)), 1fr)
  );
  align-items: start;
}
.timeout-grid .field {
  min-width: 0;
}
.timeout-grid .field > span {
  overflow-wrap: anywhere;
}
.resource-grid .field small,
.volume-mount span {
  color: var(--text-secondary);
}
</style>

<style scoped src="./runtime-policy-rows.css"></style>

<style scoped>
.search-sources {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}
.search-sources p {
  flex: 1 0 100%;
  margin: 0;
}
.web-access-editor {
  min-width: 0;
  grid-template-columns: minmax(0, 1fr);
  container: web-access / inline-size;
  display: grid;
  gap: 10px;
  padding: 13px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.web-rule-row {
  display: grid;
  grid-template-columns: minmax(240px, 1.2fr) auto minmax(360px, 1fr) 36px;
  align-items: end;
  gap: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--hairline);
}
.web-rule-transport {
  display: flex;
  align-items: center;
  gap: 6px;
  min-height: 38px;
}
.method-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 10px;
  margin: 0;
  padding: 0;
}
.method-list__label {
  width: 100%;
  color: var(--text-secondary);
}
.method-option {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
}
.method-option input {
  margin: 0;
}
.method-option code {
  padding: 3px 6px;
  border-radius: 5px;
  background: var(--surface-subtle);
  font-size: 12px;
}
.web-rule-add {
  justify-self: start;
}
@container web-access (max-width: 810px) {
  .web-rule-row {
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
  }
  .web-rule-transport {
    grid-column: 1;
    grid-row: 2;
  }
  .method-list {
    grid-column: 1 / -1;
    min-width: 0;
  }
  .web-rule-row button {
    grid-column: 2;
    grid-row: 1;
  }
  .web-rule-domain {
    min-width: 0;
  }
}
@media (max-width: 1040px) {
  .volume-row {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
@media (max-width: 700px) {
  .resource-grid,
  .volume-row {
    grid-template-columns: 1fr;
  }
}
</style>
