import { computed, ref, watch } from "vue";
import type { PersonalIntegrationConnection } from "@/shared/api/generated/openapi/types.gen";
import { isSSHBrokerDefinition } from "./ssh-identity-setup-context";

// Только представление для списка и открытой карточки. Сервер проверяет
// действительность доступа независимо от часов браузера.
export function usePersonalConnectionDisplay(
  source: () => readonly PersonalIntegrationConnection[],
) {
  const now = ref(Date.now());
  const deadlines = computed(() =>
    source().map(({ credential }) =>
      credential?.state === "READY" && credential.expiresAt !== undefined
        ? Date.parse(credential.expiresAt)
        : Infinity,
    ),
  );
  watch(
    deadlines,
    (values, _, onCleanup) => {
      let timer: ReturnType<typeof setTimeout> | undefined;
      function schedule() {
        now.value = Date.now();
        let next = Infinity;
        for (const value of values) {
          if (value > now.value && value < next) next = value;
        }
        if (Number.isFinite(next)) {
          timer = setTimeout(
            schedule,
            Math.min(next - now.value, 2_147_483_647),
          );
        }
      }
      schedule();
      onCleanup(() => clearTimeout(timer));
    },
    { immediate: true },
  );
  return computed(() =>
    source().map((connection, index): PersonalIntegrationConnection => {
      const credential = connection.credential;
      if (
        !credential ||
        (credential.state !== "EXPIRED" &&
          (credential.state !== "READY" ||
            (deadlines.value[index] ?? Infinity) > now.value))
      )
        return connection;
      // У SSH ограничен срок подтверждения входа, а не самого ключа.
      return {
        ...connection,
        credential: {
          ...credential,
          state: isSSHBrokerDefinition(connection.definitionKey)
            ? "CHECK_REQUIRED"
            : "EXPIRED",
          verifiedCapabilityKeys: [],
        },
      };
    }),
  );
}
