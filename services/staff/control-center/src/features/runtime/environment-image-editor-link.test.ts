import { describe, expect, it } from "vitest";
import {
  environmentImageEditorLink,
  environmentImageRevision,
} from "./environment-image-editor-link";

const project = { kind: "PROJECT", projectRef: "prj_fixture" } as const;
const system = {
  kind: "ORGANIZATION",
  organizationRef: "org_fixture",
} as const;
const image = {
  artifactRef: "imgart_historical",
  recipeRef: "imgrec_fixture",
  recipeGeneration: 3,
};
const recipe: Parameters<typeof environmentImageEditorLink>[2] = {
  ref: image.recipeRef,
  scopeKind: "PROJECT",
  projectRef: project.projectRef,
  organizationRef: system.organizationRef,
  nextActions: ["OPEN", "UPDATE"],
};
const query = {
  environmentImageRecipe: image.recipeRef,
  environmentImageArtifact: image.artifactRef,
  environmentImageGeneration: "3",
  environmentImageSource: "pinned",
};

describe("Переход к рецепту образа окружения", () => {
  it("передаёт точную закреплённую ревизию в проектный редактор", () => {
    expect(environmentImageEditorLink(project, image, recipe, true)).toEqual({
      label: "roleImages.editImage",
      to: {
        name: "role-image",
        params: { projectRef: project.projectRef, recipeRef: recipe.ref },
        query,
      },
    });
    expect(environmentImageRevision(query, recipe.ref)).toEqual({
      artifactRef: image.artifactRef,
      generation: 3,
      pinned: true,
    });
  });

  it("открывает системный рецепт для просмотра при наличии только OPEN", () => {
    expect(
      environmentImageEditorLink(
        system,
        image,
        {
          ...recipe,
          scopeKind: "ORGANIZATION",
          projectRef: "",
          nextActions: ["OPEN"],
        },
        false,
      ),
    ).toEqual({
      label: "roleImages.viewImage",
      to: {
        name: "system-role-image",
        params: { recipeRef: recipe.ref },
        query: { ...query, environmentImageSource: "selection" },
      },
    });
  });

  it("отклоняет чужую область, другой рецепт и недоступное действие", () => {
    expect(
      environmentImageEditorLink(system, image, recipe, true),
    ).toBeUndefined();
    expect(
      environmentImageEditorLink(
        project,
        image,
        {
          ...recipe,
          ref: "imgrec_other",
        },
        true,
      ),
    ).toBeUndefined();
    expect(
      environmentImageEditorLink(
        project,
        image,
        {
          ...recipe,
          nextActions: ["UPDATE"],
        },
        true,
      ),
    ).toBeUndefined();
    expect(environmentImageRevision(query, "imgrec_other")).toBeUndefined();
    expect(
      environmentImageRevision(
        { ...query, environmentImageGeneration: "1e4" },
        recipe.ref,
      ),
    ).toBeUndefined();
  });
});
