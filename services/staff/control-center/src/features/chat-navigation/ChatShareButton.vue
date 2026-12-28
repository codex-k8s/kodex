<script setup lang="ts">
import { Copy, Share2 } from "@lucide/vue";
import { computed, ref, onBeforeUnmount } from "vue";
import { useRouter } from "vue-router";
import { systemChatPath } from "./model";
import {
  getChatShare,
  replaceChatShare,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  ChatShare,
  ChatShareInput,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { mutateWithRetry } from "@/shared/api/mutation";
import { asProblem, unwrap, type AppProblem } from "@/shared/api/problem";
import { versionedMutationHeaders } from "@/shared/api/versioned-mutation-headers";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const props = defineProps<{ sessionRef: string }>();
const router = useRouter();
const opened = ref(false);
const busy = ref(false);
const current = ref<ChatShare>();
const draft = ref<ChatShareInput>({ audience: "PRIVATE", recipients: [] });
const filter = ref("");
const problem = ref<AppProblem>();
const copyStatus = ref("");
const modes = ["PRIVATE", "PROJECT", "MEMBERS"] as const;
const visible = computed(() =>
  current.value?.members.filter((m) =>
    m.name
      .toLocaleLowerCase()
      .includes(filter.value.trim().toLocaleLowerCase()),
  ),
);
const selected = computed(
  () =>
    current.value?.members.filter((m) =>
      draft.value.recipients.includes(m.ref),
    ) ?? [],
);
const changed = computed(
  () =>
    current.value &&
    (current.value.audience !== draft.value.audience ||
      (draft.value.audience === "MEMBERS" &&
        (draft.value.recipients.length !== current.value.recipients.length ||
          draft.value.recipients.some(
            (r) => !current.value?.recipients.includes(r),
          )))),
);
const url = computed(
  () =>
    new URL(
      router.resolve({
        path: systemChatPath,
        query: { sharedChat: props.sessionRef },
      }).href,
      location.origin,
    ).href,
);
let controller: AbortController | undefined;
function close() {
  controller?.abort();
  opened.value = false;
  current.value = undefined;
  filter.value = "";
  copyStatus.value = "";
}
onBeforeUnmount(close);
async function update(save = false) {
  if (busy.value && opened.value) return;
  const path = { sessionRef: props.sessionRef };
  const active = new AbortController();
  controller = active;
  busy.value = true;
  opened.value = true;
  problem.value = undefined;
  copyStatus.value = "";
  const snapshot = current.value;
  const body: ChatShareInput = {
    audience: draft.value.audience,
    recipients:
      draft.value.audience === "MEMBERS" ? [...draft.value.recipients] : [],
  };
  try {
    const response =
      save && snapshot
        ? await mutateWithRetry(
            (headers) =>
              replaceChatShare({
                body,
                path,
                headers: versionedMutationHeaders(headers),
                signal: requestSignal(active.signal),
              }),
            snapshot.version,
          )
        : await unwrap(
            getChatShare({ path, signal: requestSignal(active.signal) }),
          );
    if (active.signal.aborted) return;
    current.value = response.data;
    draft.value = {
      audience: response.data.audience,
      recipients: [...response.data.recipients],
    };
    filter.value = "";
  } catch (error) {
    if (!active.signal.aborted) {
      current.value = undefined;
      problem.value = asProblem(error);
    }
  } finally {
    if (!active.signal.aborted) busy.value = false;
  }
}
async function copy() {
  try {
    await navigator.clipboard.writeText(url.value);
    copyStatus.value = "copied";
  } catch {
    copyStatus.value = "manual";
  }
}
</script>
<template>
  <button
    class="icon-button"
    type="button"
    :title="$t('chatShare.manage')"
    :aria-label="$t('chatShare.manage')"
    @click="update()"
  >
    <Share2 :size="18" aria-hidden="true" />
  </button>
  <Teleport to="body"
    ><ModalDialog
      v-if="opened"
      :title="$t('chatShare.manage')"
      :busy="busy"
      @close="close"
    >
      <ProblemNotice
        v-if="problem"
        :problem="problem"
        :on-retry="() => update()"
      />
      <p v-else-if="!current" role="status">{{ $t("common.loading") }}</p>
      <div v-else class="share-form">
        <strong role="status">{{
          $t("chatShare.current", { mode: $t("chatShare." + current.audience) })
        }}</strong>
        <p>{{ $t("chatShare.hint") }}</p>
        <label v-for="mode in modes" :key="mode"
          ><input
            v-model="draft.audience"
            type="radio"
            :value="mode"
            :disabled="busy"
          />{{ $t("chatShare." + mode) }}</label
        >
        <template v-if="draft.audience === 'MEMBERS'">
          <input
            v-model="filter"
            type="search"
            :placeholder="$t('common.search')"
            :aria-label="$t('common.search')"
          />
          <div class="members">
            <label v-for="m in visible" :key="m.ref"
              ><input
                v-model="draft.recipients"
                :value="m.ref"
                type="checkbox"
                :disabled="
                  busy ||
                  (!draft.recipients.includes(m.ref) && selected.length >= 500)
                "
              />{{ m.name }}
              <small
                v-if="
                  current.members.some(
                    (o) => o.ref !== m.ref && o.name === m.name,
                  )
                "
                >{{ m.ref }}</small
              ></label
            >
            <p v-if="!visible?.length">{{ $t("common.empty") }}</p>
          </div>
          <p>
            {{ $t("chatShare.selected", { count: selected.length }) }}
            {{ selected.map((m) => m.name).join(", ") }}
          </p>
        </template>
        <p v-if="draft.audience === 'PROJECT'">
          {{ $t("chatShare.future", { count: current.members.length }) }}
        </p>
        <template v-if="current.audience !== 'PRIVATE' && !changed">
          <button class="button" type="button" @click="copy">
            <Copy :size="16" />{{ $t("chatShare.copy") }}
          </button>
          <span v-if="copyStatus" role="status">{{
            $t("chatShare." + copyStatus)
          }}</span>
          <input
            v-if="copyStatus === 'manual'"
            :value="url"
            readonly
            :aria-label="$t('chatShare.copy')"
          />
        </template>
      </div>
      <template #actions>
        <button class="button" type="button" :disabled="busy" @click="close">
          {{ $t("common.close") }}
        </button>
        <button
          v-if="changed"
          class="button button--primary"
          type="button"
          :disabled="busy || (draft.audience === 'MEMBERS' && !selected.length)"
          @click="update(true)"
        >
          {{
            $t(
              draft.audience === "PRIVATE"
                ? "chatShare.revoke"
                : "common.confirm",
            )
          }}
        </button>
      </template>
    </ModalDialog></Teleport
  >
</template>
<style scoped>
.share-form,
.members {
  display: grid;
  gap: 12px;
  overflow-wrap: anywhere;
}
.members {
  max-height: 14rem;
  overflow: auto;
}
.share-form label {
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
}
.share-form p {
  margin: 0;
  color: var(--muted);
}
</style>
