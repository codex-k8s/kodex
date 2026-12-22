<script setup lang="ts">
import { computed, ref } from "vue";
import { useI18n } from "vue-i18n";
import type { VerifiedBundle } from "./ReleaseUpdatePanelComparison";
import { compareImages } from "./ReleaseUpdatePanelHandoff";
import { handoffMessages } from "./ReleaseUpdatePanelHandoffMessages";

const props = defineProps<{
  release: VerifiedBundle;
  previous?: VerifiedBundle;
}>();
const { t } = useI18n({ useScope: "local", messages: handoffMessages });
const includeAll = ref(false);
const rows = computed(() =>
  compareImages(props.release.images, props.previous?.images),
);
const changed = computed(() =>
  rows.value.filter((row) => row.change !== "unchanged"),
);
const visible = computed(() => (includeAll.value ? rows.value : changed.value));
</script>
<template>
  <details class="release-images" :open="!!previous">
    <summary>
      {{
        previous
          ? t("changes", { count: changed.length, total: rows.length })
          : t("list", { total: rows.length })
      }}
    </summary>
    <template v-if="previous">
      <small>{{ t("compareHint") }}</small>
      <label v-if="changed.length && changed.length !== rows.length">
        <input type="checkbox" v-model="includeAll" />{{ t("all") }}
      </label>
    </template>
    <details
      v-for="row in changed.length ? visible : rows"
      :key="row.release.component"
    >
      <summary>
        <code dir="ltr">{{ row.release.component }}</code>
        <span v-if="previous">{{ t(row.change) }}</span>
      </summary>
      <dl>
        <template
          v-for="(image, index) in [row.prior, row.release]"
          :key="index"
        >
          <template v-if="image">
            <dt>{{ t(index === 0 ? "before" : "after") }}</dt>
            <dd>
              <code dir="ltr">{{ image.pullRef }}</code>
            </dd>
            <template v-if="image.payloadSHA256">
              <dt>{{ t("payload") }}</dt>
              <dd>
                <code dir="ltr">{{ image.payloadSHA256 }}</code>
              </dd>
              <dt>{{ t("source") }}</dt>
              <dd>
                <code dir="ltr">{{ image.sourceSHA256 }}</code>
              </dd>
            </template>
          </template>
        </template>
      </dl>
    </details>
  </details>
</template>
<style scoped>
.release-images {
  min-width: 0;
  overflow-wrap: anywhere;
}
summary {
  cursor: pointer;
  color: var(--accent);
  padding-block: 5px;
}
details details {
  border-top: 1px solid var(--border);
}
details details summary {
  color: inherit;
}
span,
label {
  margin-inline-start: 6px;
}
label,
small {
  display: block;
  margin-block: 8px;
}
small,
dt,
span {
  color: var(--muted);
}
dl,
dd {
  margin: 0 0 8px;
}
code {
  white-space: normal;
  overflow-wrap: anywhere;
  user-select: all;
}
</style>
