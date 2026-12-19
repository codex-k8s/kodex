<script setup lang="ts">
import { computed, ref } from "vue";
import { Download } from "@lucide/vue";
import { downloadBlob } from "@/shared/ui/download-blob";
import {
  bingMarkets,
  searchEngines,
  searchLanguages,
  searchProfile,
  type SearchEngine,
} from "./search-profile";

const engines = ref<SearchEngine[]>(["bing"]);
const language = ref("ru-RU");
const market = ref("");
const secretRevision = ref("");
const profile = computed(() =>
  searchProfile(
    engines.value,
    language.value,
    market.value,
    secretRevision.value,
  ),
);
function download() {
  if (!profile.value) return;
  downloadBlob(
    new Blob([JSON.stringify(profile.value, null, 2) + "\n"], {
      type: "application/json",
    }),
    "searxng-values.json",
  );
}
</script>

<template>
  <details class="search-profile">
    <summary>{{ $t("searchServices.profile") }}</summary>
    <div class="stack">
      <p>{{ $t("searchServices.profileHelp") }}</p>
      <div
        role="group"
        :aria-label="$t('searchServices.sources')"
        class="sources"
      >
        <label v-for="(name, key) in searchEngines" :key="key"
          ><input type="checkbox" v-model="engines" :value="key" />{{
            name
          }}</label
        >
      </div>
      <p v-if="!engines.length" role="alert">
        {{ $t("searchServices.choose") }}
      </p>
      <div class="settings">
        <label class="field"
          ><span>{{ $t("searchServices.language") }}</span>
          <select v-model="language" class="input">
            <option
              v-for="value in searchLanguages"
              :key="value"
              :value="value"
            >
              {{
                value === "auto"
                  ? $t("searchServices.auto")
                  : value === "all"
                    ? $t("searchServices.all")
                    : value
              }}
            </option>
          </select>
        </label>
        <label v-if="engines.includes('bing')" class="field"
          ><span>{{ $t("searchServices.market") }}</span>
          <select v-model="market" class="input">
            <option v-for="value in bingMarkets" :key="value" :value="value">
              {{ value || $t("searchServices.auto") }}
            </option>
          </select>
        </label>
      </div>
      <template v-if="engines.includes('braveapi')">
        <p>{{ $t("searchServices.operator") }}</p>
        <label class="field"
          ><span>{{ $t("searchServices.secretRevision") }}</span>
          <input
            v-model="secretRevision"
            class="input"
            type="text"
            inputmode="numeric"
            pattern="[1-9][0-9]{0,5}"
            maxlength="6"
            autocomplete="off"
            placeholder="1"
            :aria-invalid="!profile"
          />
        </label>
        <code v-if="profile">{{ profile.searxng.braveSecret }}</code>
      </template>
      <button
        class="button"
        type="button"
        :disabled="!profile"
        @click="download"
      >
        <Download :size="16" aria-hidden="true" />{{
          $t("searchServices.download")
        }}
      </button>
    </div>
  </details>
</template>

<style scoped>
summary {
  cursor: pointer;
  font-weight: 600;
}
.stack {
  margin-top: 0.75rem;
}
p {
  margin: 0;
}
.sources,
.sources label {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.sources {
  flex-wrap: wrap;
  column-gap: 1rem;
}
.sources input {
  margin: 0;
}
.settings {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 12rem), 1fr));
  gap: 0.75rem;
}
</style>
