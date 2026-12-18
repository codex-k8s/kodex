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
        "project.locale",
        "workflow.ref",
        "step.key",
        "user.name",
      ])
        expect(source).toContain("." + field);
      expect(source).toContain("workspace_download_public_file");
      expect(source).not.toContain("source_url");
    },
  );
});
