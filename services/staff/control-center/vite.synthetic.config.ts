import { fileURLToPath, URL } from "node:url";
import { mergeConfig } from "vite";
import base from "./vite.config";

export default mergeConfig(base, {
  preview: {
    allowedHosts: ["kodex.test"],
    // Несколько страниц получают модули через один клиент Playwright.
    // Не переиспользуем простаивающие соединения с локальным сервером статики.
    headers: { Connection: "close" },
  },
  build: {
    outDir: "dist-synthetic",
    rolldownOptions: {
      input: {
        sshCredentialInput: fileURLToPath(
          new URL("./e2e/fixtures/ssh-credential-input.html", import.meta.url),
        ),
        kubernetesStreamInput: fileURLToPath(
          new URL(
            "./e2e/fixtures/kubernetes-stream-input.html",
            import.meta.url,
          ),
        ),
        personalEmail: fileURLToPath(
          new URL("./e2e/fixtures/personal-email.html", import.meta.url),
        ),
        telegramNotifications: fileURLToPath(
          new URL(
            "./e2e/fixtures/telegram-notifications.html",
            import.meta.url,
          ),
        ),
        observabilityPackages: fileURLToPath(
          new URL(
            "./e2e/fixtures/observability-packages.html",
            import.meta.url,
          ),
        ),
        modelDiscovery: fileURLToPath(
          new URL("./e2e/fixtures/model-discovery.html", import.meta.url),
        ),
        modelMeasurements: fileURLToPath(
          new URL("./e2e/fixtures/model-measurements.html", import.meta.url),
        ),
        filesVfs: fileURLToPath(
          new URL("./e2e/fixtures/files-vfs.html", import.meta.url),
        ),
        runGraph: fileURLToPath(
          new URL("./e2e/fixtures/run-graph.html", import.meta.url),
        ),
        workflowResults: fileURLToPath(
          new URL("./e2e/fixtures/workflow-results.html", import.meta.url),
        ),
        assistantRetry: fileURLToPath(
          new URL("./e2e/fixtures/assistant-retry.html", import.meta.url),
        ),
        assistantConcurrency: fileURLToPath(
          new URL("./e2e/fixtures/assistant-concurrency.html", import.meta.url),
        ),
        assistantEnvironment: fileURLToPath(
          new URL("./e2e/fixtures/assistant-environment.html", import.meta.url),
        ),
        uiPopulated: fileURLToPath(
          new URL("./e2e/fixtures/ui-populated.html", import.meta.url),
        ),
        bootstrapCancel: fileURLToPath(
          new URL("./e2e/fixtures/bootstrap-cancel.html", import.meta.url),
        ),
        settingsLayout: fileURLToPath(
          new URL("./e2e/fixtures/settings-layout.html", import.meta.url),
        ),
        modalPattern: fileURLToPath(
          new URL("./e2e/fixtures/modal-pattern.html", import.meta.url),
        ),
        uiProof: fileURLToPath(
          new URL("./e2e/fixtures/ui-proof.html", import.meta.url),
        ),
        realtimeRetirement: fileURLToPath(
          new URL("./e2e/fixtures/realtime-retirement.html", import.meta.url),
        ),
        sttActivation: fileURLToPath(
          new URL("./e2e/fixtures/stt-activation.html", import.meta.url),
        ),
        cards: fileURLToPath(
          new URL("./e2e/fixtures/cards.html", import.meta.url),
        ),
        assistantRoleImageBuild: fileURLToPath(
          new URL(
            "./e2e/fixtures/assistant-role-image-build.html",
            import.meta.url,
          ),
        ),
        personalConnections: fileURLToPath(
          new URL("./e2e/fixtures/personal-connections.html", import.meta.url),
        ),
        credentialPolicy: fileURLToPath(
          new URL("./e2e/fixtures/credential-policy.html", import.meta.url),
        ),
        resourceSelection: fileURLToPath(
          new URL("./e2e/fixtures/resource-selection.html", import.meta.url),
        ),
        configurationProjectScope: fileURLToPath(
          new URL(
            "./e2e/fixtures/configuration-project-scope.html",
            import.meta.url,
          ),
        ),
        documentFetchTransport: fileURLToPath(
          new URL(
            "./e2e/fixtures/document-fetch-transport.html",
            import.meta.url,
          ),
        ),
        automationPreview: fileURLToPath(
          new URL("./e2e/fixtures/automation-preview.html", import.meta.url),
        ),
        gateNavigation: fileURLToPath(
          new URL("./e2e/fixtures/gate-navigation.html", import.meta.url),
        ),
        accessCheck: fileURLToPath(
          new URL("./e2e/fixtures/access-check.html", import.meta.url),
        ),
        sttCatalog: fileURLToPath(
          new URL("./e2e/fixtures/stt-catalog.html", import.meta.url),
        ),
        mailbox: fileURLToPath(
          new URL("./e2e/fixtures/mailbox.html", import.meta.url),
        ),
        runtimeDetail: fileURLToPath(
          new URL("./e2e/fixtures/runtime-detail.html", import.meta.url),
        ),
        checkpoint: fileURLToPath(
          new URL("./e2e/fixtures/checkpoint.html", import.meta.url),
        ),
        application: fileURLToPath(new URL("./index.html", import.meta.url)),
        voice: fileURLToPath(
          new URL("./e2e/fixtures/voice.html", import.meta.url),
        ),
        models: fileURLToPath(
          new URL("./e2e/fixtures/models.html", import.meta.url),
        ),
        impact: fileURLToPath(
          new URL("./e2e/fixtures/impact.html", import.meta.url),
        ),
      },
    },
  },
});
