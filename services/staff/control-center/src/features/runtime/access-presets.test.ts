import { describe, expect, it } from "vitest";
import { applyAccessPreset } from "./access-presets";
import { defaultRuntimeEnvironmentPolicy } from "./environment-form";
describe("Профили доступа", () => {
  it("меняет только черновик, не расширяет права кластера и сохраняет квоты", () => {
    const original = defaultRuntimeEnvironmentPolicy();
    const open = applyAccessPreset(original, "open");
    expect(open.resources.workspacePackages?.mode).toBe("PUBLIC");
    expect(open.resources.workspaceCommands?.mode).toBe("YOLO");
    expect(open.kubernetesAccess).toBe("NONE");
    expect(original).toEqual(defaultRuntimeEnvironmentPolicy());
    expect(applyAccessPreset(open, "isolated")).toEqual({
      ...original,
      managedWorkspace: false,
    });
  });
  it("сохраняет исключения при переходе в публичный режим и снимает доступ при запрете", () => {
    const current = applyAccessPreset(
      defaultRuntimeEnvironmentPolicy(),
      "open",
    );
    current.webAccess.excludedDomains = ["example.org"];
    const ro = applyAccessPreset(current, "publicReader");
    expect(ro.webAccess).toEqual({
      mode: "PUBLIC_READ_ONLY",
      rules: [],
      excludedDomains: ["example.org"],
    });
    expect(ro.resources.workspacePackages).toBeUndefined();
    const limited = applyAccessPreset(ro, "reader");
    expect(limited.resources.workspacePermissions).toEqual({
      read: true,
      create: false,
      update: false,
      remove: false,
      publishFiles: false,
      publishFolders: false,
    });
    expect(limited.webAccess.mode).toBe("NONE");
    expect(
      applyAccessPreset(ro, "corporate").resources.workspaceCommands,
    ).toEqual({ mode: "CORPORATE" });
  });
});
