import type { IntegrationDefinition } from "@/shared/api/generated/openapi/types.gen";
import { useI18n } from "vue-i18n";

const descriptionPath = "integrationsRedesign.packageDescriptions";

export function useIntegrationPackageDescriptions() {
  const { t, te, tm, locale } = useI18n();

  return {
    description(definition: IntegrationDefinition): string {
      const key = `${descriptionPath}.${definition.key}`;
      return definition.builtIn && te(key) ? t(key) : definition.description;
    },
    matchingKeys(query: string): string[] {
      const needle = query.trim().toLocaleLowerCase(locale.value);
      if (!needle) return [];
      return Object.keys(tm(descriptionPath)).filter((key) => {
        const path = `${descriptionPath}.${key}`;
        return (
          te(path) && t(path).toLocaleLowerCase(locale.value).includes(needle)
        );
      });
    },
  };
}
