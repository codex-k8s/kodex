import { describe, expect, it } from "vitest";
import { validWorkspacePackages } from "./workspace-packages";

describe("пакеты в рабочей папке", () => {
  it("принимает публичные источники, отдельные зеркала и запрет", () => {
    expect(validWorkspacePackages({ mode: "NONE", artifactDomains: [] })).toBe(
      true,
    );
    for (const mode of ["NONE", "PUBLIC"])
      expect(validWorkspacePackages({ mode })).toBe(true);
    expect(
      validWorkspacePackages({
        mode: "MIRRORS",
        nodeRegistryUrl: "https://registry.example.org",
        artifactDomains: ["cdn.example.org"],
      }),
    ).toBe(true);
  });
  it("отклоняет посторонние параметры, неявное зеркало, внутренние адреса и секреты", () => {
    for (const object of [
      { mode: "MIRRORS" },
      { mode: "NONE", nodeRegistryUrl: "https://registry.example.org" },
      { mode: "PUBLIC", unknown: true },
      {
        mode: "MIRRORS",
        pythonIndexUrl: "https://pypi.org/simple/",
        artifactDomains: ["*.example.org"],
      },
    ])
      expect(validWorkspacePackages(object)).toBe(false);
    for (const pythonIndexUrl of [
      "http://pypi.org/",
      "https://127.0.0.1/",
      "https://svc.cluster.local/",
      "https://a@pypi.org/",
      "https://pypi.org/../simple",
      "https://pypi.org/simple?param=value",
    ])
      expect(validWorkspacePackages({ mode: "MIRRORS", pythonIndexUrl })).toBe(
        false,
      );
  });
});
