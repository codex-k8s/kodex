import type { LocationQuery, RouteLocationRaw } from "vue-router";
import type {
  RoleImageRecipe,
  RuntimeEnvironmentImage,
} from "@/shared/api/generated/openapi/types.gen";
import type {
  RuntimeResourceScope,
  RuntimeScopedResourceIdentity,
} from "./resource-scope";

export type EnvironmentImagePin = Pick<
  RuntimeEnvironmentImage,
  "artifactRef" | "recipeRef" | "recipeGeneration"
>;

export type EnvironmentImageEditorRecipe = RuntimeScopedResourceIdentity &
  Pick<RoleImageRecipe, "ref" | "nextActions">;

const opaqueRef = /^[A-Za-z0-9_-]{8,96}$/;

export function validEnvironmentImagePin(image: EnvironmentImagePin): boolean {
  return (
    opaqueRef.test(image.artifactRef) &&
    opaqueRef.test(image.recipeRef) &&
    Number.isSafeInteger(image.recipeGeneration) &&
    image.recipeGeneration > 0
  );
}

export function environmentImageEditorLink(
  scope: RuntimeResourceScope,
  image: EnvironmentImagePin,
  recipe: EnvironmentImageEditorRecipe,
  pinned: boolean,
) {
  if (
    !validEnvironmentImagePin(image) ||
    recipe.ref !== image.recipeRef ||
    recipe.scopeKind !== scope.kind ||
    (scope.kind === "PROJECT"
      ? recipe.projectRef !== scope.projectRef
      : recipe.organizationRef !== scope.organizationRef ||
        Boolean(recipe.projectRef)) ||
    !recipe.nextActions.includes("OPEN")
  )
    return undefined;

  const to: RouteLocationRaw = {
    ...(scope.kind === "PROJECT"
      ? {
          name: "role-image",
          params: { projectRef: scope.projectRef, recipeRef: image.recipeRef },
        }
      : { name: "system-role-image", params: { recipeRef: image.recipeRef } }),
    query: {
      environmentImageRecipe: image.recipeRef,
      environmentImageArtifact: image.artifactRef,
      environmentImageGeneration: String(image.recipeGeneration),
      environmentImageSource: pinned ? "pinned" : "selection",
    },
  };
  const label = recipe.nextActions.includes("UPDATE")
    ? "roleImages.editImage"
    : "roleImages.viewImage";
  return { to, label } as const;
}

export function environmentImageRevision(
  query: LocationQuery | undefined,
  recipeRef: string | undefined,
) {
  if (!query || !recipeRef || query.environmentImageRecipe !== recipeRef)
    return undefined;
  const artifactRef = query.environmentImageArtifact;
  const rawGeneration = query.environmentImageGeneration;
  const source = query.environmentImageSource;
  if (
    typeof artifactRef !== "string" ||
    !opaqueRef.test(artifactRef) ||
    (source !== "pinned" && source !== "selection") ||
    typeof rawGeneration !== "string" ||
    !/^[1-9][0-9]*$/.test(rawGeneration)
  )
    return undefined;
  const generation = Number(rawGeneration);
  return Number.isSafeInteger(generation)
    ? { artifactRef, generation, pinned: source === "pinned" }
    : undefined;
}
