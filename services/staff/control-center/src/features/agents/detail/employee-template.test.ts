import { describe, expect, it } from "vitest";
import {
  taskMarker,
  taskPosition,
} from "@/features/managed-configurations/task-message";
import { employeeTemplate } from "./employee-template";

describe("шаблон нового сотрудника", () => {
  it.each(["ru", "ru-RU", "en", "en-US"])(
    "выдаёт редактируемый исходник для %s",
    (locale) => {
      const source = employeeTemplate(locale);
      expect(
        source.startsWith(locale.startsWith("ru") ? "# Кто я" : "# Identity"),
      ).toBe(true);
      expect(taskPosition(source).valid).toBe(true);
      expect(source.endsWith(taskMarker)).toBe(true);
      expect(source.split(taskMarker)).toHaveLength(2);
      for (const field of [
        "agent.description",
        "agent.name",
        "agent.purpose",
        "runtime.policy",
        "runtime.delegator",
        "user.locale",
        "installation.locale",
        "project.locale",
        "workflow.ref",
        "step.key",
        "user.name",
      ])
        expect(source).toContain("." + field);
      for (const tool of [
        "workspace_download_public_file",
        "workspace_install_workspace_package",
        "workspace_run_workspace_tool",
        "workspace_create_workspace_directory",
        "workspace_remove_workspace_entry",
        "workspace_write_workspace_file",
      ])
        expect(source).toContain(tool);
      expect(source).not.toContain("source_url");
    },
  );
});
