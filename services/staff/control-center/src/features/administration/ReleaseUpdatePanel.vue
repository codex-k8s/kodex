<script setup lang="ts">
import { computed, useId } from "vue";
import { useI18n } from "vue-i18n";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { isStableUpdateTag } from "@/shared/lib/release-update-tag";
import ReleaseUpdatePanelBundle from "./ReleaseUpdatePanelBundle.vue";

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
function versionKind(tag: string): string {
  return t(
    isStableUpdateTag(tag)
      ? "administration.releaseUpdate.stableVersion"
      : "administration.releaseUpdate.candidateVersion",
  );
}

const guide = computed(() => {
  const { status, currentTag, candidateTag } = props.update;
  if (status === "SAME_SCHEMA_CANDIDATE" && candidateTag)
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
          <template v-if="update.currentTag">
            <code dir="ltr">{{ update.currentTag }}</code>
            <span class="release-version-kind">{{
              versionKind(update.currentTag)
            }}</span>
          </template>
          <span v-else>{{
            t("administration.releaseUpdate.unknownVersion")
          }}</span>
        </dd>
      </div>
      <div v-if="update.candidateTag">
        <dt>{{ t("administration.releaseUpdate.candidate") }}</dt>
        <dd>
          <code dir="ltr">{{ update.candidateTag }}</code>
          <span class="release-version-kind">{{
            versionKind(update.candidateTag)
          }}</span>
        </dd>
      </div>
      <div v-if="checkedAtLabel">
        <dt>{{ t("administration.releaseUpdate.checkedAt") }}</dt>
        <dd>
          <time :datetime="update.checkedAt">{{ checkedAtLabel }}</time>
        </dd>
      </div>
    </dl>
    <div class="release-update-links">
      <a v-if="guide" :href="guide.href" class="release-update-guide">
        {{ guide.label }}
      </a>
      <a
        :href="`${releaseGuideURL}#установка-по-точному-тегу`"
        class="release-update-tag-guide"
      >
        {{ t("administration.releaseUpdate.tagGuide") }}
      </a>
    </div>
    <ReleaseUpdatePanelBundle :update="update" />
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
.release-version-kind {
  margin-inline-start: 0.5rem;
  color: var(--muted);
}
.release-update-links {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 12px;
}
.release-update-guide,
.release-update-tag-guide {
  justify-self: start;
  color: var(--accent);
}
</style>
