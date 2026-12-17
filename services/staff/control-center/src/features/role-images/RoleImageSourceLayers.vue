<script setup lang="ts">
import { LockKeyhole } from "@lucide/vue";
import { computed, onMounted, onScopeDispose, ref, shallowRef } from "vue";
import type { RoleEnvironment } from "@/shared/api/generated/openapi/types.gen";
import { loadRoleEnvironmentCatalog } from "./api";
import { sourceEnvironment } from "./source-layers";

const props = defineProps<{
  source: string;
  environments?: readonly RoleEnvironment[];
  generated?: string;
  preview?: boolean;
  separatePlatform?: boolean;
  systemBase?: boolean;
}>();
const fallbackCatalog = shallowRef<RoleEnvironment[]>([]);
const controller = new AbortController();
onScopeDispose(() => controller.abort());
onMounted(async () => {
  if (props.environments) return;
  try {
    const entries = await loadRoleEnvironmentCatalog(controller.signal);
    if (!controller.signal.aborted) fallbackCatalog.value = entries;
  } catch {
    fallbackCatalog.value = [];
  }
});
const environment = computed(() =>
  sourceEnvironment(
    props.source,
    props.environments ?? fallbackCatalog.value,
    props.systemBase,
  ),
);
const base = computed(() => environment.value?.baseDockerfile);
const platform = computed(
  () =>
    props.generated ||
    (props.preview ? environment.value?.platformDockerfileTemplate : undefined),
);
const baseOpen = ref(false);
const platformOpen = ref(false);
function isOpen(event: Event): boolean {
  return (
    event.currentTarget instanceof HTMLDetailsElement &&
    event.currentTarget.open
  );
}
</script>

<template>
  <div class="source-layers">
    <details v-if="base" @toggle="baseOpen = isOpen($event)">
      <summary>
        <LockKeyhole :size="14" aria-hidden="true" />
        {{ $t("roleImages.baseSource") }}
        <code>{{ base.target }}</code>
      </summary>
      <dl>
        <div>
          <dt>{{ $t("roleImages.baseDigest") }}</dt>
          <dd>
            <code>{{ base.imageDigest }}</code>
          </dd>
        </div>
        <div>
          <dt>Git</dt>
          <dd>
            <code>{{ base.sourceRevision }}</code>
          </dd>
        </div>
        <div>
          <dt>Dockerfile SHA-256</dt>
          <dd>
            <code>{{ base.dockerfileSha256 }}</code>
          </dd>
        </div>
      </dl>
      <pre
        v-if="baseOpen"
        tabindex="0"
        :aria-label="$t('roleImages.baseSource')"
      ><code>{{base.dockerfile}}</code></pre>
    </details>
    <p v-else class="hint">{{ $t("roleImages.baseSourceMissing") }}</p>
    <slot>
      <strong>{{ $t("roleImages.dockerfile") }}</strong>
      <pre
        tabindex="0"
        :aria-label="$t('roleImages.dockerfile')"
      ><code>{{source}}</code></pre>
    </slot>
    <details v-if="platform" @toggle="platformOpen = isOpen($event)">
      <summary>
        <LockKeyhole :size="14" aria-hidden="true" />
        {{
          $t(
            generated
              ? "roleImages.generatedBuildDockerfile"
              : "roleImages.platformSource",
          )
        }}
      </summary>
      <p v-if="!generated" class="hint">
        {{ $t("roleImages.platformPreview") }}
      </p>
      <pre
        v-if="platformOpen"
        tabindex="0"
        :aria-label="$t('roleImages.platformSource')"
      ><code>{{platform}}</code></pre>
    </details>
    <p v-else-if="!separatePlatform" class="hint">
      {{ $t("roleImages.platformSourceMissing") }}
    </p>
  </div>
</template>

<style scoped>
.source-layers {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 10px;
  min-width: 0;
  max-width: 100%;
}
details {
  min-width: 0;
  background: var(--surface);
  color: var(--text);
  border: 1px solid var(--border);
  border-radius: 8px;
}
summary {
  padding: 10px 12px;
  cursor: pointer;
  font-size: 0.85rem;
  font-weight: 600;
  overflow-wrap: anywhere;
}
summary > svg {
  vertical-align: middle;
  margin: 0 5px;
}
summary code {
  margin-inline-start: 0.5rem;
  color: var(--muted);
}
dl {
  display: grid;
  gap: 6px;
  padding: 0 12px;
  margin: 0;
}
dl div {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
dd,
dt {
  margin: 0;
  min-width: 0;
  font-size: 0.8rem;
  overflow-wrap: anywhere;
}
dt {
  color: var(--muted);
}
pre {
  min-width: 0;
  margin: 0;
  max-height: min(480px, 60dvh);
  overflow: auto;
  background: var(--canvas);
  padding: 12px;
  line-height: 1.55;
  border-radius: 6px;
}
details pre {
  margin: 10px;
}
code {
  font: 0.78rem var(--font-mono);
}
pre code {
  white-space: pre;
  line-height: inherit;
}
.hint {
  color: var(--text-secondary);
  font-size: 0.82rem;
  margin: 0;
  overflow-wrap: anywhere;
}
details .hint {
  padding-inline: 12px;
}
</style>
