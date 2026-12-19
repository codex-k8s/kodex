<script setup lang="ts">
import { computed, reactive, useId, watch } from "vue";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import type {
  RoleImageArtifactTool,
  RuntimeEnvironmentTool,
} from "@/shared/api/generated/openapi/types.gen";
import { toolDescriptionProblem } from "./environment-form";

const props = defineProps<{
  tools: RuntimeEnvironmentTool[];
  catalog: RoleImageArtifactTool[];
  imageSelected: boolean;
  disabled: boolean;
  loading?: boolean;
  inventoryAvailable: boolean;
  inventoryInvalid?: boolean;
  commandsBlocked?: boolean;
  expandedMode?: "YOLO" | "DENYLIST";
}>();
const fieldPrefix = `environment-tools-${useId()}`;
const expandedTools = reactive(new Map<string, boolean>());
const selectedTools = computed(
  () => new Map(props.tools.map((tool) => [tool.command, tool])),
);
const descriptionProblems = computed(
  () =>
    new Map(
      props.tools.map((tool) => [
        tool.command,
        toolDescriptionProblem(tool.description),
      ]),
    ),
);
watch(
  () => props.tools,
  (tools) => {
    const names = new Set(tools.map((tool) => tool.command));
    for (const name of expandedTools.keys())
      if (!names.has(name)) expandedTools.delete(name);
    for (const tool of tools)
      if (!expandedTools.has(tool.command))
        expandedTools.set(
          tool.command,
          Boolean(toolDescriptionProblem(tool.description)),
        );
  },
  { immediate: true },
);
const emit = defineEmits<{
  "update:tools": [value: RuntimeEnvironmentTool[]];
}>();

const missingTools = computed(() => {
  if (!props.imageSelected || props.inventoryInvalid || props.loading)
    return [];
  const available = new Set(
    props.inventoryAvailable ? props.catalog.map((tool) => tool.name) : [],
  );
  return props.tools.filter((tool) => !available.has(tool.command));
});

function clearMissingTools(): void {
  if (props.disabled || !missingTools.value.length) return;
  const removed = new Set(missingTools.value);
  emit(
    "update:tools",
    props.tools.filter((tool) => !removed.has(tool)),
  );
}

function selected(command: string): RuntimeEnvironmentTool | undefined {
  return selectedTools.value.get(command);
}
function toggleDetails(command: string, event: Event): void {
  const element = event.currentTarget;
  if (element instanceof HTMLDetailsElement)
    expandedTools.set(command, element.open);
}

function toggle(tool: RoleImageArtifactTool): void {
  if (props.disabled || !props.inventoryAvailable) return;
  const existing = selected(tool.name);
  emit(
    "update:tools",
    existing
      ? props.tools.filter((item) => item.command !== tool.name)
      : [
          ...props.tools,
          {
            name: tool.name,
            command: tool.name,
            description: "",
            usageHint: "",
          },
        ],
  );
}

function update(
  command: string,
  field: "name" | "description" | "usageHint",
  value: string,
): void {
  if (props.disabled) return;
  emit(
    "update:tools",
    props.tools.map((tool) =>
      tool.command === command ? { ...tool, [field]: value } : tool,
    ),
  );
}
</script>

<template>
  <div class="environment-tools-editor">
    <div class="tool-heading">
      <div>
        <h3>
          {{
            $t(
              expandedMode
                ? `runtime.commandModes.${expandedMode}`
                : "runtime.directTools",
            )
          }}
        </h3>
        <p :id="`${fieldPrefix}-help`">
          {{
            $t(
              commandsBlocked
                ? "runtime.filePermissions.limited"
                : expandedMode
                  ? `runtime.commandModeHelp.${expandedMode}`
                  : "runtime.directToolsHelp",
            )
          }}
        </p>
      </div>
      <span v-if="!expandedMode" class="tool-count">
        {{
          inventoryAvailable && !loading && catalog.length > 0
            ? $t("runtime.selectedToolsCount", {
                selected: tools.length,
                total: catalog.length,
              })
            : $t("common.selectedCount", { count: tools.length })
        }}
      </span>
    </div>
    <div v-if="loading" class="secondary-text" role="status">
      {{ $t("common.loading") }}
    </div>
    <div
      v-else-if="expandedMode && !inventoryInvalid && !catalog.length"
      class="secondary-text"
      role="note"
    >
      {{ $t("runtime.commandLimits") }}
    </div>
    <div
      v-else-if="imageSelected && inventoryAvailable === false"
      class="secondary-text"
      role="status"
    >
      {{
        $t(
          inventoryInvalid
            ? "runtime.imageInventoryInvalid"
            : "runtime.imageInventoryUnavailable",
        )
      }}
    </div>
    <div
      v-else-if="catalog.length"
      class="tool-catalog"
      role="region"
      :aria-label="$t('runtime.directTools')"
      :aria-describedby="`${fieldPrefix}-help`"
      tabindex="0"
    >
      <article
        v-for="(tool, index) in catalog"
        :key="tool.name"
        class="tool-option"
      >
        <label>
          <input
            type="checkbox"
            :id="`${fieldPrefix}-${index}-enabled`"
            :name="`${fieldPrefix}-${index}-enabled`"
            :checked="!!selected(tool.name)"
            :disabled="disabled"
            @change="toggle(tool)"
          />
          <span>
            <strong
              ><code>{{ tool.name }}</code></strong
            >
            <small>{{ tool.version }}</small>
          </span>
        </label>
        <details
          v-if="selected(tool.name)"
          class="tool-details"
          :open="expandedTools.get(tool.name)"
          @toggle="toggleDetails(tool.name, $event)"
        >
          <summary :aria-label="`${$t('common.edit')}: ${tool.name}`">
            {{ $t("common.edit") }}
          </summary>
          <div class="tool-fields">
            <label class="field">
              <span>{{ $t("runtime.toolDisplayName") }}</span>
              <input
                :value="selected(tool.name)?.name"
                :id="`${fieldPrefix}-${index}-name`"
                :name="`${fieldPrefix}-${index}-name`"
                maxlength="160"
                :disabled="disabled"
                @input="
                  update(
                    tool.name,
                    'name',
                    ($event.target as HTMLInputElement).value,
                  )
                "
              />
            </label>
            <label class="field">
              <span>{{ $t("runtime.toolCommand") }}</span>
              <input
                :value="tool.name"
                :id="`${fieldPrefix}-${index}-command`"
                :name="`${fieldPrefix}-${index}-command`"
                readonly
              />
            </label>
            <div class="field field--wide">
              <label :for="`${fieldPrefix}-${index}-description`">{{
                $t("common.description")
              }}</label>
              <VoiceTextarea
                class="tool-metadata-editor"
                :disabled="disabled"
                :model-value="selected(tool.name)?.description"
                :id="`${fieldPrefix}-${index}-description`"
                :aria-invalid="Boolean(descriptionProblems.get(tool.name))"
                :aria-describedby="
                  descriptionProblems.get(tool.name)
                    ? `${fieldPrefix}-${index}-description-error`
                    : undefined
                "
                maxlength="500"
                required
                @update:model-value="update(tool.name, 'description', $event)"
              />
              <small
                v-if="descriptionProblems.get(tool.name)"
                :id="`${fieldPrefix}-${index}-description-error`"
                class="field-error"
                >{{ $t(descriptionProblems.get(tool.name) ?? "") }}</small
              >
            </div>
            <label class="field field--wide">
              <span>{{ $t("runtime.toolUsageHint") }}</span>
              <VoiceTextarea
                class="tool-metadata-editor"
                :disabled="disabled"
                :model-value="selected(tool.name)?.usageHint"
                :id="`${fieldPrefix}-${index}-usage-hint`"
                maxlength="500"
                @update:model-value="update(tool.name, 'usageHint', $event)"
              />
            </label>
          </div>
        </details>
      </article>
    </div>
    <p v-else class="secondary-text">
      {{
        imageSelected
          ? $t("runtime.noVerifiedTools")
          : $t("runtime.chooseImageFirst")
      }}
    </p>
    <div v-if="missingTools.length" class="missing-tools" role="status">
      <p>{{ $t("runtime.missingToolSelection") }}</p>
      <code>{{ missingTools.map((tool) => tool.command).join(", ") }}</code>
      <button
        v-if="!disabled"
        class="button"
        type="button"
        @click="clearMissingTools"
      >
        {{ $t("runtime.clearMissingTools") }}
      </button>
    </div>
  </div>
</template>

<style scoped>
.environment-tools-editor {
  display: grid;
  gap: 10px;
  min-width: 0;
}
.missing-tools {
  display: grid;
  justify-items: start;
  gap: 8px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.missing-tools p {
  margin: 0;
}
.tool-catalog {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-height: 360px;
  overflow-y: auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
  padding: 2px;
}
.tool-heading {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding-top: 6px;
  border-top: 1px solid var(--hairline);
}
.tool-heading p {
  margin: 3px 0 0;
  color: var(--text-secondary);
}
.tool-count {
  flex-shrink: 0;
  white-space: nowrap;
}
.tool-heading > span,
.tool-option > label small {
  color: var(--text-secondary);
  font-size: 0.8rem;
}
.tool-option {
  display: grid;
  flex: none;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  min-width: 0;
  min-height: 48px;
  gap: 8px 12px;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.tool-option > label {
  display: flex;
  align-items: center;
  gap: 10px;
  cursor: pointer;
  min-width: 0;
}
.tool-option > label > input {
  flex-shrink: 0;
}
.tool-option > label > span {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 2px 8px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.tool-fields {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  margin-top: 10px;
}
.tool-fields .field--wide {
  grid-column: 1 / -1;
}
.tool-fields .field {
  min-width: 0;
}
.tool-details > summary {
  cursor: pointer;
  color: var(--text-secondary);
  line-height: 32px;
}
.tool-details[open] {
  grid-column: 1 / -1;
}
.tool-details {
  min-width: 0;
}
:deep(textarea.tool-metadata-editor) {
  min-height: 72px;
  height: 72px;
}
@media (max-width: 700px) {
  .tool-heading {
    flex-wrap: wrap;
  }
  .tool-fields {
    grid-template-columns: 1fr;
  }
  .tool-fields .field--wide {
    grid-column: auto;
  }
}
</style>
