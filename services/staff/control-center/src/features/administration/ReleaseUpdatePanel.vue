<script setup lang="ts">
import { computed, useId } from "vue";
import { useI18n } from "vue-i18n";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{ update: ReleaseUpdateStatus }>();
const { locale, t } = useI18n();
const titleId = useId();
const releaseGuideURL =
  "https://github.com/codex-k8s/kodex/blob/main/docs/operations/image-only-upgrade-2067.md";
const checkGuideURL = `${releaseGuideURL}#периодическое-обнаружение-релиза`;
const tones = {
  NOT_CHECKED: "neutral",
  REPORT_UNAVAILABLE: "warning",
  CHECK_FAILED: "warning",
  STALE_CHECK: "warning",
  NO_RELEASE_TAGS: "neutral",
  NO_NEWER_RELEASE: "success",
  INSTALLED_VERSION_UNKNOWN: "warning",
  PROFILE_MISMATCH: "warning",
  SCHEMA_CHANGE_REQUIRES_PLAN: "accent",
  SAME_SCHEMA_CANDIDATE: "accent",
} as const satisfies Record<
  ReleaseUpdateStatus["status"],
  "neutral" | "warning" | "success" | "accent"
>;
const checkedAtLabel = computed(() => {
  if (!props.update.checkedAt) return undefined;
  const date = new Date(props.update.checkedAt);
  if (Number.isNaN(date.getTime())) return undefined;
  return new Intl.DateTimeFormat(locale.value, {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(date);
});
const guide = computed(() => {
  const { status, currentTag, candidateTag } = props.update;
  if (status === "SAME_SCHEMA_CANDIDATE" && currentTag && candidateTag)
    return {
      href: `${releaseGuideURL}#подготовка-выбранного-релиза-оператором`,
      label: t("administration.releaseUpdate.prepareGuide"),
    };
  if (status === "INSTALLED_VERSION_UNKNOWN" && !currentTag && candidateTag)
    return {
      href: `${releaseGuideURL}#подтверждение-установленной-версии`,
      label: t("administration.releaseUpdate.confirmVersionGuide"),
    };
  if (
    [
      "NOT_CHECKED",
      "REPORT_UNAVAILABLE",
      "CHECK_FAILED",
      "STALE_CHECK",
    ].includes(status)
  )
    return {
      href: checkGuideURL,
      label: t("administration.releaseUpdate.checkGuide"),
    };
  return undefined;
});
</script>

<template>
  <section class="panel release-update-panel" :aria-labelledby="titleId">
    <header>
      <h2 :id="titleId">{{ t("administration.releaseUpdate.title") }}</h2>
      <StatusBadge
        :state="update.status"
        :label="t(`administration.releaseUpdate.status.${update.status}`)"
        :tone="tones[update.status]"
        variant="message"
      />
    </header>
    <dl v-if="update.channel || checkedAtLabel">
      <div v-if="update.channel">
        <dt>{{ t("administration.releaseUpdate.channel") }}</dt>
        <dd>
          {{ t(`administration.releaseUpdate.channels.${update.channel}`) }}
        </dd>
      </div>
      <div v-if="update.currentTag || update.candidateTag">
        <dt>{{ t("administration.releaseUpdate.current") }}</dt>
        <dd>
          <code v-if="update.currentTag">{{ update.currentTag }}</code>
          <span v-else>{{
            t("administration.releaseUpdate.unknownVersion")
          }}</span>
        </dd>
      </div>
      <div v-if="update.candidateTag">
        <dt>{{ t("administration.releaseUpdate.candidate") }}</dt>
        <dd>
          <code>{{ update.candidateTag }}</code>
        </dd>
      </div>
      <div v-if="checkedAtLabel">
        <dt>{{ t("administration.releaseUpdate.checkedAt") }}</dt>
        <dd>
          <time :datetime="update.checkedAt">{{ checkedAtLabel }}</time>
        </dd>
      </div>
    </dl>
    <a v-if="guide" :href="guide.href" class="release-update-guide">
      {{ guide.label }}
    </a>
  </section>
</template>

<style scoped>
.release-update-panel,
.release-update-panel header {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.release-update-panel h2,
.release-update-panel dl,
.release-update-panel dd {
  margin: 0;
}
.release-update-panel dl {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 24px;
}
.release-update-panel dl > div {
  min-width: 0;
}
.release-update-panel dt {
  margin-bottom: 4px;
  color: var(--muted);
  font-size: 0.75rem;
}
.release-update-panel dd {
  overflow-wrap: anywhere;
}
.release-update-guide {
  justify-self: start;
  color: var(--accent);
}
</style>
