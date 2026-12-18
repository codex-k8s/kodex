<script setup lang="ts">
import { computed, ref, watch } from "vue";

import type { FileLimits } from "@/shared/api/generated/openapi/types.gen";
import { setFileLimits } from "@/shared/api/generated/openapi/sdk.gen";
import { mutateWithRetry } from "@/shared/api/mutation";
import { versionedMutationHeaders } from "@/shared/api/versioned-mutation-headers";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import FileLimitFields from "@/shared/ui/FileLimitFields.vue";
import { validFileLimit } from "@/shared/ui/file-limits";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const props = defineProps<{ settings: FileLimits }>();
const emit = defineEmits<{ refresh: [] }>();
const current = ref(props.settings);
const file = ref<number | "">(current.value.fileSizeLimitMib);
const delivery = ref<number | "">(current.value.deliverySizeLimitMib);
const busy = ref(false);
const problem = ref<AppProblem>();
const dirty = computed(
  () =>
    file.value !== current.value.fileSizeLimitMib ||
    delivery.value !== current.value.deliverySizeLimitMib,
);
const valid = computed(
  () => validFileLimit(file.value, 512) && validFileLimit(delivery.value, 8),
);

function reset(settings: FileLimits) {
  current.value = settings;
  file.value = settings.fileSizeLimitMib;
  delivery.value = settings.deliverySizeLimitMib;
}

watch(
  () => props.settings,
  (next) => {
    if (next.version > current.value.version && !dirty.value) reset(next);
  },
);

async function save() {
  if (
    !file.value ||
    !delivery.value ||
    !valid.value ||
    !dirty.value ||
    busy.value
  )
    return;
  const body = {
    fileSizeLimitMib: file.value,
    deliverySizeLimitMib: delivery.value,
  };
  busy.value = true;
  problem.value = undefined;
  try {
    const { data } = await mutateWithRetry(
      (headers) =>
        setFileLimits({ headers: versionedMutationHeaders(headers), body }),
      current.value.version,
    );
    reset(data);
    emit("refresh");
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <form class="panel" @submit.prevent="save">
    <FileLimitFields
      v-model:file="file"
      v-model:delivery="delivery"
      :disabled="busy"
    />
    <ProblemNotice v-if="problem" :problem="problem" compact />
    <div class="limit-actions">
      <button
        class="button button--primary"
        :disabled="busy || !valid || !dirty"
      >
        {{ $t("common.save") }}
      </button>
      <button
        v-if="dirty"
        type="button"
        class="button"
        :disabled="busy"
        @click="
          reset(settings.version >= current.version ? settings : current);
          problem = undefined;
        "
      >
        {{ $t("common.cancel") }}
      </button>
    </div>
  </form>
</template>

<style scoped>
.limit-actions {
  display: flex;
  gap: 8px;
  margin-top: 12px;
}
</style>
