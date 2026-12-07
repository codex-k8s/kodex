import type { IntegrationDefinition } from "@/shared/api/generated/openapi/types.gen";
import { useI18n } from "vue-i18n";

const descriptionPath = "integrationsRedesign.packageDescriptions";

export function useIntegrationPackageDescriptions() {
  const i18n = useI18n();

  return {
    description: (definition: IntegrationDefinition): string => {
      const key = `${descriptionPath}.${definition.key}`;
      return definition.builtIn && i18n.te(key)
        ? i18n.t(key)
        : definition.description;
    },
    matchingKeys: (query: string): string[] => {
      const needle = query.trim().toLocaleLowerCase(i18n.locale.value);
      if (!needle) return [];
      return Object.keys(i18n.tm(descriptionPath)).filter((key) => {
        const path = `${descriptionPath}.${key}`;
        return (
          i18n.te(path) &&
          i18n.t(path).toLocaleLowerCase(i18n.locale.value).includes(needle)
        );
      });
    },
  };
}
