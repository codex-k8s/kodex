import type { IntegrationDefinition } from "@/shared/api/generated/openapi/types.gen";
import { useI18n } from "vue-i18n";

export function useIntegrationPackageDescription() {
  const i18n = useI18n();
  return (definition: IntegrationDefinition): string => {
    const key = `integrationsRedesign.packageDescriptions.${definition.key}`;
    return definition.builtIn && i18n.te(key)
      ? i18n.t(key)
      : definition.description;
  };
}
