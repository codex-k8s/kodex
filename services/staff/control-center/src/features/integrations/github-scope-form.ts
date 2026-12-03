import type {
  IntegrationDefinition,
  IntegrationConfigurationField,
} from "@/shared/api/generated/openapi/types.gen";

export function githubScopeForm(
  definition: IntegrationDefinition | undefined,
  shared = false,
): readonly IntegrationConfigurationField[] {
  const fields = definition?.configurationFields ?? [];
  if (!definition?.capabilities.some((c) => c.resourceKind === "GITHUB_SCOPE"))
    return fields;
  return fields
    .filter(
      (field) =>
        field.key !== "repositories" &&
        field.key !== "scope_kind" &&
        (field.key !== "service_identity" || shared),
    )
    .map((field) =>
      field.key === "service_identity"
        ? {
            ...field,
            required: true,
          }
        : field,
    );
}

export function isPersonalGitHubScope(
  definition: IntegrationDefinition | undefined,
): boolean {
  return (
    definition?.key === "github" &&
    definition.capabilities.some((c) => c.resourceKind === "GITHUB_SCOPE")
  );
}
