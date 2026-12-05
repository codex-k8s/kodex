<script setup lang="ts">
import { computed, ref } from "vue";
import TemplateVariableCatalog from "../../src/features/agents/detail/TemplateVariableCatalog.vue";
import EmailMailboxCredentialPanel from "../../src/features/integrations/ui/EmailMailboxCredentialPanel.vue";
import type {
  EmailMailboxOwnership,
  IntegrationConnection,
} from "../../src/shared/api/generated/openapi/types.gen";
const agentRef = ref("agent_first");
const selected = ref("");
const credentialSaved = ref(false);
const connection = ref<IntegrationConnection>({
  ref: "connection_synthetic",
  version: 3,
  definitionKey: "email",
  name: "Email",
  state: "CONNECTED",
  credentialPolicy: "PROJECT_SHARED",
  credentialsConfigured: true,
  credentialsHint: "",
  capabilities: [],
  grants: [],
  nextActions: ["CONFIGURE_CREDENTIAL"],
  definitionVersion: "1",
  definitionDigest: "a".repeat(64),
  publicConfiguration: {},
});
const ownership = computed<EmailMailboxOwnership>(() => ({
  connectionRef: connection.value.ref,
  connectionVersion: connection.value.version,
  deliveryKind: "MAILBOX_CONFIGURATION",
  policy: "PROJECT_SHARED",
  state: "ACTIVE",
  generation: 1,
  ownerEligible: true,
  serviceSubjectRef: "subject_synthetic",
}));

function acceptRefreshedConnection(): void {
  connection.value = { ...connection.value, version: 4 };
  credentialSaved.value = false;
}
</script>
<template>
  <main class="checkpoint-fixture">
    <button class="button" @click="agentRef = 'agent_second'">
      Другой агент
    </button>
    <TemplateVariableCatalog
      project-ref="project_synthetic"
      :agent-ref="agentRef"
      :disabled="false"
      @select="selected = $event.id"
    />
    <output>{{ selected }}</output>
    <EmailMailboxCredentialPanel
      :connection="connection"
      :ownership="ownership"
      @saved="credentialSaved = true"
    />
    <button
      v-if="credentialSaved"
      type="button"
      class="button"
      @click="acceptRefreshedConnection"
    >
      Принять новую версию подключения
    </button>
  </main>
</template>
<style scoped>
.checkpoint-fixture {
  max-width: 1000px;
  padding: 16px;
  margin: 0 auto;
}
</style>
