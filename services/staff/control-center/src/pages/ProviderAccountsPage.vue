<script setup lang="ts">
import { ArrowLeft } from "@lucide/vue";
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";
import ProviderAccountsWorkspace from "@/features/providers/ProviderAccountsWorkspace.vue";
import ModelDiscoveryCatalog from "@/features/providers/ModelDiscoveryCatalog.vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
defineProps<{ personal?: boolean }>();
const route = useRoute();
const router = useRouter();
const modelAccount = computed(() =>
  typeof route.query.modelAccount === "string" &&
  /^pacc_[A-Za-z0-9_-]{1,80}$/.test(route.query.modelAccount)
    ? route.query.modelAccount
    : undefined,
);
const modelId = computed(() =>
  typeof route.query.model === "string"
    ? route.query.model.slice(0, 256)
    : undefined,
);
function closeModelAccount(): void {
  if (!modelAccount.value) return;
  const query = { ...route.query };
  delete query.modelAccount;
  void router.replace({ query });
}
const returnTo = computed(() => {
  const value = route.query.returnTo;
  if (
    typeof value !== "string" ||
    !value.startsWith("/") ||
    value.startsWith("//") ||
    value.includes("\\")
  )
    return undefined;
  const url = new URL(value, window.location.origin);
  return url.origin === window.location.origin
    ? `${url.pathname}${url.search}${url.hash}`
    : undefined;
});
</script>

<template>
  <PageFrame
    :title="
      $t(personal ? 'providers.personalTitle' : 'modelDiscovery.offer.section')
    "
    :subtitle="
      $t(personal ? 'providers.personalSubtitle' : 'providers.subtitle')
    "
  >
    <template #actions
      ><RouterLink
        v-if="returnTo"
        class="icon-button"
        :to="returnTo"
        :aria-label="$t('vfs.back')"
        :title="$t('vfs.back')"
        ><ArrowLeft :size="18" /></RouterLink
    ></template>
    <ProviderAccountsWorkspace
      :key="personal ? 'personal' : 'shared'"
      :personal="personal"
      :model-account="modelAccount"
      :model-id="modelId"
      @close-model-account="closeModelAccount"
    >
      <template
        v-if="!personal"
        #model-catalog="{
          enabled,
          pending,
          missing,
          connect,
          prepareEnabled,
          prepare,
        }"
      >
        <ModelDiscoveryCatalog
          :connect-enabled="enabled"
          :connect-pending="pending"
          :connect-missing="missing"
          :prepare-enabled="prepareEnabled"
          @connect="connect"
          @prepare="prepare"
        />
      </template>
    </ProviderAccountsWorkspace>
  </PageFrame>
</template>
