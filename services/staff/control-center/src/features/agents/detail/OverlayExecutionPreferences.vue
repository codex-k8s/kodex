<script setup lang="ts">
import { computed, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import type {
  ConfigOverlayField,
  ConfigOverlaySchema,
} from "@/shared/api/generated/openapi/types.gen";
import { changeOverlayPreference, overlayPreference } from "./overlay-editor";

const props = defineProps<{
  content: string;
  publishedContent: string;
  schema: ConfigOverlaySchema;
  disabled: boolean;
  hideThinkingBudget?: boolean;
  localSelection?: string;
}>();
const emit = defineEmits<{ "update:content": [value: string] }>();
const prefix = useId();
const { t } = useI18n();
const invalid = ref<string>();
const thinkingBudgetKey = "model_thinking_budget_tokens";
const copy: Readonly<Record<string, string>> = {
  [thinkingBudgetKey]: "thinkingBudget",
  "context.auto_compaction": "compaction",
  "context.prune": "prune",
  "context.window_tokens": "window",
  "context.local_windows": "localWindow",
  "cache.optimization": "optimization",
  "cache.reuse_scope": "reuseScope",
  "cache.no_reuse": "noReuse",
  "cache.no_store": "noStore",
  "cache.required": "required",
};
const hasLocalWindow = computed(() =>
  props.schema.fields.some((item) => item.key === "context.local_windows"),
);
const preferences = computed(() =>
  props.schema.fields
    .filter(
      (field) =>
        field.key.startsWith("context.") ||
        field.key.startsWith("cache.") ||
        (field.key === thinkingBudgetKey && hasThinkingBudgetBounds(field)),
    )
    .map((field) => ({
      field,
      draft: overlayPreference(
        props.content,
        props.schema,
        field.key,
        props.localSelection,
      ),
      published: overlayPreference(
        props.publishedContent,
        props.schema,
        field.key,
        props.localSelection,
      ),
    }))
    .filter(
      ({ field, draft, published }) =>
        field.key !== "context.window_tokens" ||
        !hasLocalWindow.value ||
        draft !== "" ||
        published !== "",
    ),
);

const showThinkingBudget = computed(() =>
  preferences.value.some(({ field }) => field.key === thinkingBudgetKey),
);
const resetBeforeModelChange = computed(
  () =>
    props.hideThinkingBudget &&
    Boolean(overlayPreference(props.content, props.schema, thinkingBudgetKey)),
);

function hasThinkingBudgetBounds(field: ConfigOverlayField): boolean {
  const { minimum, maximum, defaultValue } = field;
  const inherited = Number(defaultValue);
  return (
    !props.hideThinkingBudget &&
    field.valueType === "integer" &&
    minimum !== undefined &&
    maximum !== undefined &&
    Number.isSafeInteger(minimum) &&
    Number.isSafeInteger(maximum) &&
    Number.isSafeInteger(inherited) &&
    minimum > 0 &&
    minimum <= inherited &&
    inherited <= maximum
  );
}

function description(
  field: ConfigOverlayField,
  part: "label" | "help",
): string {
  const name = copy[field.key];
  if (name) return t(`runtimeOverlay.fields.${name}.${part}`);
  return part === "label" ? field.description : field.hover;
}

function displayValue(
  field: ConfigOverlayField,
  value: string | undefined,
): string {
  if (value === undefined) return t("runtimeOverlay.repairPreferences");
  const effective = value || field.defaultValue;
  if (!effective) return t("runtimeOverlay.routeDefaultUnknown");
  return field.valueType === "integer"
    ? t("runtimeOverlay.tokenCount", { value: effective })
    : t(`runtimeOverlay.preferenceValues.${effective}`);
}

watch(
  () => [props.content, props.schema, props.hideThinkingBudget],
  () => {
    invalid.value = undefined;
  },
);
function change(key: string, event: Event) {
  const input = event.target as HTMLInputElement;
  if (
    props.schema.fields.find((field) => field.key === key)?.valueType ===
      "integer" &&
    input.validity.badInput
  ) {
    invalid.value = key;
    return;
  }
  setPreference(
    key,
    (event.target as HTMLInputElement | HTMLSelectElement).value,
  );
}
function setPreference(key: string, requested: string) {
  if (
    props.disabled ||
    (key === thinkingBudgetKey &&
      !showThinkingBudget.value &&
      !(requested === "" && resetBeforeModelChange.value))
  )
    return;
  try {
    const value = changeOverlayPreference(
      props.content,
      props.schema,
      key,
      requested,
      props.localSelection,
    );
    invalid.value = undefined;
    emit("update:content", value);
  } catch {
    invalid.value = key;
  }
}
</script>

<template>
  <fieldset
    v-if="preferences.length"
    class="execution-preferences"
    :disabled="disabled"
  >
    <legend>
      {{
        $t(
          showThinkingBudget
            ? "runtimeOverlay.executionPreferencesWithThinking"
            : "runtimeOverlay.executionPreferences",
        )
      }}
    </legend>
    <p>{{ $t("runtimeOverlay.preferencesHelp") }}</p>
    <p v-if="resetBeforeModelChange" role="status">
      {{ $t("runtimeOverlay.resetThinkingBudgetBeforeChange") }}
      <button
        class="button"
        type="button"
        @click="setPreference(thinkingBudgetKey, '')"
      >
        {{ $t("runtimeOverlay.resetThinkingBudget") }}
      </button>
    </p>
    <div
      v-for="{ field, draft, published } in preferences"
      :key="field.key"
      class="execution-preferences__field"
    >
      <label :for="`${prefix}-${field.key}`"
        >{{ description(field, "label")
        }}<template v-if="field.key === 'context.local_windows'">
          · {{ localSelection }}</template
        ></label
      >
      <div
        v-if="field.valueType === 'integer'"
        class="execution-preferences__reset"
      >
        <input
          :id="`${prefix}-${field.key}`"
          type="text"
          inputmode="numeric"
          pattern="[0-9]*"
          :data-minimum="field.minimum"
          :data-maximum="field.maximum"
          :aria-invalid="invalid === field.key"
          :placeholder="field.defaultValue"
          :value="draft ?? ''"
          :aria-describedby="
            field.key === thinkingBudgetKey
              ? `${prefix}-${field.key}-help ${prefix}-${field.key}-range`
              : `${prefix}-${field.key}-help`
          "
          @change="change(field.key, $event)"
        />
        <button
          type="button"
          class="button"
          :disabled="draft === ''"
          @click="setPreference(field.key, '')"
        >
          {{
            $t(
              field.key === thinkingBudgetKey
                ? "runtimeOverlay.resetThinkingBudget"
                : "runtimeOverlay.resetRoute",
            )
          }}
        </button>
      </div>
      <select
        v-else
        :id="`${prefix}-${field.key}`"
        :value="draft ?? '__invalid__'"
        :aria-invalid="invalid === field.key"
        :aria-describedby="`${prefix}-${field.key}-help`"
        @change="change(field.key, $event)"
      >
        <option value="">{{ $t("runtimeOverlay.inheritRoute") }}</option>
        <option v-if="draft === undefined" value="__invalid__" disabled>
          {{ $t("runtimeOverlay.repairPreferences") }}
        </option>
        <option
          v-for="value in field.allowedValues"
          :key="value"
          :value="value"
        >
          {{ $t(`runtimeOverlay.preferenceValues.${value}`) }}
        </option>
      </select>
      <small :id="`${prefix}-${field.key}-help`">{{
        description(field, "help")
      }}</small>
      <small
        v-if="
          field.key === 'context.window_tokens' &&
          !hasLocalWindow &&
          field.defaultValue &&
          draft !== undefined
        "
        >{{
          $t("runtimeOverlay.windowBudget", {
            effective: draft || field.defaultValue,
            catalog: field.defaultValue,
            minimum: field.minimum,
          })
        }}</small
      >
      <small
        v-else-if="field.key === thinkingBudgetKey"
        :id="`${prefix}-${field.key}-range`"
        >{{
          $t("runtimeOverlay.thinkingBudgetRange", {
            minimum: field.minimum,
            maximum: field.maximum,
          })
        }}</small
      >
      <div class="execution-preferences__values">
        <small>{{
          $t(
            field.key === thinkingBudgetKey
              ? "runtimeOverlay.thinkingBudgetDefault"
              : "runtimeOverlay.routeDefault",
            { value: displayValue(field, "") },
          )
        }}</small>
        <small>{{
          $t(
            published === ""
              ? "runtimeOverlay.publishedInherited"
              : "runtimeOverlay.publishedValue",
            {
              value: displayValue(
                field,
                field.key === "context.local_windows" && published === ""
                  ? overlayPreference(
                      props.publishedContent,
                      props.schema,
                      "context.window_tokens",
                    )
                  : published,
              ),
            },
          )
        }}</small>
      </div>
      <small v-if="invalid === field.key || draft === undefined" role="alert">
        {{
          $t(
            (field.key === thinkingBudgetKey ||
              field.key === "context.local_windows") &&
              draft !== undefined
              ? "runtimeOverlay.thinkingBudgetInvalid"
              : "runtimeOverlay.repairPreferences",
          )
        }}
      </small>
    </div>
  </fieldset>
</template>

<style scoped>
.execution-preferences {
  display: grid;
  gap: 1rem;
  margin: 1rem 0;
  padding: 1rem;
  border: 1px solid var(--border-color, #aaa);
  border-radius: 0.5rem;
}
.execution-preferences__field {
  display: grid;
  gap: 0.35rem;
}
.execution-preferences__reset,
.execution-preferences__values {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  align-items: center;
}
.execution-preferences__reset input {
  flex: 1 1 8rem;
  min-width: 0;
}
.execution-preferences__values {
  color: var(--muted);
}
.execution-preferences select,
.execution-preferences input {
  width: 100%;
  padding: 0.5rem;
  font: inherit;
}
</style>
