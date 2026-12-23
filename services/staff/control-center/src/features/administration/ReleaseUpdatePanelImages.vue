<script setup lang="ts">
import { computed, ref } from "vue";
import { useI18n } from "vue-i18n";
import type { VerifiedBundle } from "./ReleaseUpdatePanelComparison";
import { compareImages } from "./ReleaseUpdatePanelHandoff";

const props = defineProps<{
  release: VerifiedBundle;
  previous?: VerifiedBundle;
}>();
const { t } = useI18n();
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
          ? t("administration.releaseUpdate.handoff.changes", {
              count: changed.length,
              total: rows.length,
            })
          : t("administration.releaseUpdate.handoff.list", {
              total: rows.length,
            })
      }}
    </summary>
    <template v-if="previous">
      <small>{{ t("administration.releaseUpdate.handoff.compareHint") }}</small>
      <label v-if="changed.length && changed.length !== rows.length">
        <input type="checkbox" v-model="includeAll" />{{
          t("administration.releaseUpdate.handoff.all")
        }}
      </label>
    </template>
    <details
      v-for="row in changed.length ? visible : rows"
      :key="row.release.component"
    >
      <summary>
        <code dir="ltr">{{ row.release.component }}</code>
        <span v-if="previous">{{
          t("administration.releaseUpdate.handoff." + row.change)
        }}</span>
      </summary>
      <dl>
        <template
          v-for="(image, index) in [row.prior, row.release]"
          :key="index"
        >
          <template v-if="image">
            <dt>
              {{
                t(
                  index === 0
                    ? "administration.releaseUpdate.handoff.before"
                    : "administration.releaseUpdate.handoff.after",
                )
              }}
            </dt>
            <dd>
              <code dir="ltr">{{ image.pullRef }}</code>
            </dd>
            <template v-if="image.payloadSHA256">
              <dt>{{ t("administration.releaseUpdate.handoff.payload") }}</dt>
              <dd>
                <code dir="ltr">{{ image.payloadSHA256 }}</code>
              </dd>
              <dt>{{ t("administration.releaseUpdate.handoff.source") }}</dt>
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
