import { describe, expect, it } from "vitest";
import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";
import {
  canAttachGateFiles,
  assertGateScope,
  gateScopeKey,
  hasValidGateScope,
} from "./gate-scope";

const project = {
  scopeKind: "PROJECT",
  organizationRef: "org_test",
  projectRef: "project_test",
} as OwnerGate;
const organization = {
  scopeKind: "ORGANIZATION",
  organizationRef: "org_test",
} as OwnerGate;

describe("явная область решения владельца", () => {
  it("различает проект и организацию и сверяет exact owner boundary", () => {
    expect(hasValidGateScope(project, "org_test")).toBe(true);
    expect(hasValidGateScope(organization, "org_test")).toBe(true);
    expect(gateScopeKey(project)).not.toBe(gateScopeKey(organization));
    expect(hasValidGateScope(organization, "org_other")).toBe(false);
  });
  it.each([
    { ...organization, scopeKind: undefined },
    { ...organization, scopeKind: "UNKNOWN" },
    { ...organization, organizationRef: "" },
    { ...organization, projectRef: "project_test" },
    { ...organization, projectRef: "" },
    { ...project, projectRef: undefined },
    { ...project, projectRef: " " },
  ])("не угадывает область по пустому projectRef", (gate) => {
    expect(hasValidGateScope(gate as OwnerGate)).toBe(false);
    expect(() => assertGateScope(gate as OwnerGate)).toThrow(
      "Invalid owner gate scope",
    );
  });
});

it("показывает вложения только для доступного решения с загрузкой в его проект", () => {
  const gate: OwnerGate = {
    ...project,
    state: "OPEN",
    nextActions: ["RESOLVE_GATE"],
  };
  const projects = {
    project_test: {
      ref: "project_test",
      nextActions: ["UPLOAD_ARTIFACT" as const],
    },
  };
  expect(canAttachGateFiles(gate, projects)).toBe(true);
  expect(canAttachGateFiles(gate, {})).toBe(false);
  expect(
    canAttachGateFiles(gate, {
      project_test: { ref: "project_test", nextActions: ["OPEN"] },
    }),
  ).toBe(false);
  expect(canAttachGateFiles({ ...gate, projectRef: "other" }, projects)).toBe(
    false,
  );
  expect(canAttachGateFiles({ ...gate, nextActions: [] }, projects)).toBe(
    false,
  );
  expect(canAttachGateFiles({ ...gate, state: "APPROVED" }, projects)).toBe(
    false,
  );
});
