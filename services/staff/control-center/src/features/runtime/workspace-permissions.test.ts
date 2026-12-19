import { describe, expect, it } from "vitest";
import {
  defaultRuntimeEnvironmentPolicy,
  validateEnvironmentInput,
} from "./environment-form";
import {
  copyRights,
  publishRights,
  readOnlyPermissions,
  validWorkspacePermissions,
} from "./workspace-permissions";

describe("права рабочей копии", () => {
  it("различает запрет, отсутствующее поле и недопустимое значение", () => {
    const rights = readOnlyPermissions();
    expect(validWorkspacePermissions({ ...rights, read: false })).toBe(true);
    for (const key of [...copyRights, ...publishRights]) {
      const incomplete = Object.fromEntries(
        Object.entries(rights).filter(([name]) => name !== key),
      );
      expect(validWorkspacePermissions(incomplete)).toBe(false);
      expect(validWorkspacePermissions({ ...rights, [key]: "false" })).toBe(
        false,
      );
    }
    expect(validWorkspacePermissions({ ...rights, execute: true })).toBe(false);
  });
  it("требует управляемую рабочую область и допускает запись без передачи", () => {
    const policy = defaultRuntimeEnvironmentPolicy();
    policy.resources.workspacePermissions = {
      ...readOnlyPermissions(),
      create: true,
    };
    const form = {
      name: "Проверка",
      description: "",
      imageArtifactRef: "img_fixture",
      values: [],
      tools: [],
      secretBindings: [],
      policy,
    };
    expect(validateEnvironmentInput(form)).toContainEqual({
      field: "policy.resources.workspacePermissions",
      message: "runtime.errors.workspacePermissions",
    });
    policy.managedWorkspace = true;
    expect(validateEnvironmentInput(form)).toEqual([]);
  });
});
