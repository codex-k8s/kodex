<script setup lang="ts">
import { onScopeDispose, ref } from "vue";
import { Globe } from "@lucide/vue";
import { requestSignal } from "@/shared/api/client";
import {
  listSearchServices,
  setSearchService,
} from "@/shared/api/generated/openapi/sdk.gen";
import type { SearchServiceStatus } from "@/shared/api/generated/openapi/types.gen";
import { mutate } from "@/shared/api/mutation";
import { asProblem, unwrap, type AppProblem } from "@/shared/api/problem";
import { versionedMutationHeaders } from "@/shared/api/versioned-mutation-headers";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import SearchProfile from "./SearchProfile.vue";
import { searchServiceAction } from "./search-services";

const names = { searxng: "SearXNG", crawl4ai: "Crawl4AI" };
const opened = ref(false);
const writing = ref(false);
const loading = ref(false);
const confirmStop = ref("");
const services = ref<SearchServiceStatus[]>([]);
const problem = ref<AppProblem>();
let request: AbortController | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;

function cancelRead() {
  clearTimeout(timer);
  request?.abort();
  request = undefined;
}
function close() {
  opened.value = false;
  services.value = [];
  confirmStop.value = "";
  cancelRead();
}
onScopeDispose(close);
async function read(attempt = 0, writeProblem?: AppProblem) {
  cancelRead();
  const controller = new AbortController();
  request = controller;
  problem.value = writeProblem;
  loading.value = true;
  opened.value = true;
  try {
    const { data } = await unwrap(
      listSearchServices({ signal: requestSignal(controller.signal) }),
    );
    if (controller.signal.aborted) return;
    const items: SearchServiceStatus[] = [...data.items];
    if (
      items.length !== 2 ||
      !items.some((item) => item.service === "searxng") ||
      !items.some((item) => item.service === "crawl4ai")
    )
      throw new Error("Invalid search service inventory");
    services.value = items;
    if (
      !writeProblem &&
      attempt < 40 &&
      items.some((item) => ["STARTING", "STOPPING"].includes(item.state))
    ) {
      timer = setTimeout(() => void read(attempt + 1), 3000);
    }
  } catch (error) {
    if (controller.signal.aborted) return;
    services.value = [];
    problem.value = asProblem(error);
  } finally {
    if (!controller.signal.aborted) loading.value = false;
  }
}
async function change(item: SearchServiceStatus) {
  const action = searchServiceAction(item);
  if (
    !action ||
    !item.version ||
    !item.revision ||
    writing.value ||
    loading.value
  )
    return;
  cancelRead();
  if (action === "stop" && confirmStop.value !== item.service) {
    confirmStop.value = item.service;
    return;
  }
  confirmStop.value = "";
  const body = {
    service: item.service,
    revision: item.revision,
    enabled: action === "start",
  };
  writing.value = true;
  problem.value = undefined;
  let failure: AppProblem | undefined;
  try {
    await mutate(
      (headers) =>
        setSearchService({ headers: versionedMutationHeaders(headers), body }),
      item.version,
    );
  } catch (error) {
    failure = asProblem(error);
  } finally {
    writing.value = false;
  }
  if (opened.value) await read(0, failure);
}
</script>

<template>
  <button type="button" class="button" @click="read()">
    <Globe :size="16" aria-hidden="true" />{{ $t("searchServices.title") }}
  </button>
  <Teleport to="body">
    <ModalDialog
      v-if="opened"
      :title="$t('searchServices.title')"
      size="lg"
      :busy="writing"
      @close="close"
    >
      <div class="stack">
        <p>{{ $t("searchServices.purpose") }}</p>
        <ProblemNotice v-if="problem" :problem="problem" />
        <p v-if="loading && !services.length" role="status">
          {{ $t("searchServices.loading") }}
        </p>
        <article v-for="item in services" :key="item.service" class="service">
          <div>
            <strong>{{ names[item.service] }}</strong>
            <p>{{ $t(`searchServices.${item.service}`) }}</p>
            <code>https://{{ item.service }}.kodex-integrations.svc</code>
          </div>
          <div class="controls">
            <span role="status">{{
              $t(`searchServices.state.${item.state}`)
            }}</span>
            <button
              v-if="searchServiceAction(item)"
              type="button"
              class="button"
              :class="{ 'button--primary': item.state === 'STOPPED' }"
              :disabled="
                loading ||
                writing ||
                (!!confirmStop && confirmStop !== item.service)
              "
              @click="change(item)"
            >
              {{
                $t(
                  item.state === "STOPPED"
                    ? "searchServices.start"
                    : "searchServices.stop",
                )
              }}
              {{ names[item.service] }}
            </button>
            <button
              v-if="confirmStop === item.service"
              type="button"
              class="button"
              @click="
                confirmStop = '';
                read();
              "
            >
              {{ $t("common.cancel") }}
            </button>
          </div>
          <p v-if="confirmStop === item.service" role="alert">
            {{ $t("searchServices.shutdown") }}
          </p>
        </article>
        <p
          v-if="
            services.some((item) =>
              ['UNAVAILABLE', 'UNMANAGED'].includes(item.state),
            )
          "
        >
          {{ $t("searchServices.setup") }}
        </p>
        <SearchProfile v-if="services.length" />
        <p>{{ $t("searchServices.instructions") }}</p>
        <p>{{ $t("searchServices.check") }}</p>
      </div>
      <template #actions>
        <button
          type="button"
          class="button"
          :disabled="loading || writing"
          @click="
            confirmStop = '';
            read();
          "
        >
          {{ $t("searchServices.refresh") }}
        </button>
      </template>
    </ModalDialog>
  </Teleport>
</template>

<style scoped>
.service {
  padding: 1rem;
  border: 1px solid var(--border);
  border-radius: 12px;
  overflow-wrap: anywhere;
}
.service p {
  margin: 0.35rem 0;
}
.controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-top: 0.75rem;
}
.controls span {
  margin-inline-end: auto;
}
</style>
