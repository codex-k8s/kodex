import { describe, expect, it } from "vitest";
import { gitSourceRestriction, gitSourceScope } from "./git-source-scope";

function check(
  publicConfiguration: Record<string, unknown>,
  repository = "team/packages",
  definitionKey = "github",
) {
  return gitSourceRestriction(
    gitSourceScope({ definitionKey, publicConfiguration }),
    repository,
  );
}
describe("область источника Git перед чтением пакета", () => {
  it("сверяет владельца и имя, в том числе при ручном вводе после выбора", () => {
    const connection = { owner: "team", repository: "app" };
    expect(check(connection, "")).toBeUndefined();
    expect(check(connection)).toBe("gitSource.otherRepository");
    expect(check(connection, "team/app")).toBeUndefined();
    expect(check(connection, "other/app")).toBe("gitSource.otherRepository");
    expect(
      check({ project_path: "team/packages" }, "team/packages", "gitlab"),
    ).toBeUndefined();
    expect(
      check({ project_path: "other/packages" }, "team/packages", "gitlab"),
    ).toBe("gitSource.otherRepository");
  });
  it("сверяет полный путь с явно выбранным списком и служебной идентичностью", () => {
    const selection = {
      scope_kind: "SELECTED",
      repositories: JSON.stringify([
        { id: 1, full_name: "team/app" },
        { id: 2, full_name: "team/packages" },
      ]),
      service_identity: "reader",
    };
    expect(check(selection)).toBeUndefined();
    expect(check(selection, "team/package")).toBe("gitSource.otherRepository");
    expect(check({ ...selection, service_identity: "" })).toBe(
      "gitSource.explicitScope",
    );
    expect(check({ ...selection, scope_kind: "ALL_ACCESSIBLE" })).toBe(
      "gitSource.explicitScope",
    );
    expect(check({ ...selection, repositories: "[" })).toBe(
      "gitSource.explicitScope",
    );
  });
  it("допускает только область отдельного проекта GitLab", () => {
    const project = { scope_kind: "PROJECT", project_path: "team/packages" };
    expect(check(project, "team/packages", "gitlab")).toBeUndefined();
    for (const scope_kind of ["GROUP", "INSTANCE"]) {
      expect(check({ scope_kind }, "team/packages", "gitlab")).toBe(
        "packageFile.gitlabProjectRequired",
      );
      expect(check({ ...project, scope_kind }, "team/packages", "gitlab")).toBe(
        "packageFile.gitlabProjectRequired",
      );
    }
    expect(check({}, "team/packages", "gitlab")).toBeUndefined();
  });
  it("не объявляет отсутствие доступа при неполной проекции", () => {
    expect(check({})).toBeUndefined();
    expect(check({ owner: {}, repository: "app" })).toBeUndefined();
  });
});
