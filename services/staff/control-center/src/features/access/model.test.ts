import { describe, expect, it } from "vitest";

import {
  accessResourceKinds,
  bindingLocalMinute,
  emptyBindingDraft,
  isExactAgentScope,
  membershipForSubject,
  roleInput,
  simulationRoleForScope,
  subjectBindings,
  subjectProjectBindings,
  toAccessScope,
  toBindingInput,
  uniquePermissionKeys,
  validBindingWindow,
  validScope,
} from "@/features/access/model";
import type {
  AccessBinding,
  AccessSubject,
  Membership,
  PermissionDefinition,
} from "@/shared/api/generated/openapi/types.gen";

const subject: AccessSubject = {
  ref: "subject_alice",
  kind: "USER",
  displayName: "Алиса",
  active: true,
  oidcGroupRefs: ["group_sales"],
};

function binding(
  ref: string,
  subjectRef: string,
  permissionKeys: string[],
  state: AccessBinding["state"] = "ACTIVE",
): AccessBinding {
  return {
    ref,
    version: 1,
    state,
    managementKind: "DIRECT",
    subject: {
      ref: subjectRef,
      kind: subjectRef.startsWith("group_") ? "OIDC_GROUP" : "USER",
      displayName: subjectRef,
      active: true,
      oidcGroupRefs: [],
    },
    roleVersion: {
      ref: `role_version_${ref}`,
      roleRef: `role_${ref}`,
      revision: 1,
      name: ref,
      description: "",
      permissionKeys,
      allowedScopes: ["PROJECT"],
      changeComment: "",
      createdAt: "2026-08-29T00:00:00Z",
      createdBy: { ref: "user_owner", displayName: "Владелец" },
    },
    scope: { kind: "PROJECT", projectRef: "project_sales" },
    conditions: { requireOwner: false },
    createdAt: "2026-08-29T00:00:00Z",
    updatedAt: "2026-08-29T00:00:00Z",
  };
}

describe("enterprise RBAC UI model", () => {
  it("моделирует сохранённую роль по действующим полномочиям выбранной области", () => {
    const role = {
      permissionKeys: ["project.view", "artifact.manage", "audit.view"],
      allowedScopes: ["PROJECT", "ORGANIZATION"],
    } as const;
    const permissions: Pick<PermissionDefinition, "key" | "allowedScopes">[] = [
      { key: "project.view", allowedScopes: ["PROJECT"] },
      { key: "audit.view", allowedScopes: ["ORGANIZATION"] },
    ];
    const version = {
      permissionKeys: [...role.permissionKeys],
      allowedScopes: [...role.allowedScopes],
    };
    expect(simulationRoleForScope(version, "PROJECT", permissions)).toEqual({
      permissionKeys: ["project.view"],
      allowedScopes: ["PROJECT"],
      ignoredCount: 2,
    });
    expect(
      simulationRoleForScope(version, "RESOURCE_INSTANCE", permissions),
    ).toBeUndefined();
    expect(
      simulationRoleForScope(version, "PROJECT", [])?.permissionKeys,
    ).toEqual([]);
    expect(version.permissionKeys).toEqual(role.permissionKeys);
    expect(version.allowedScopes).toEqual(role.allowedScopes);
  });

  it("предлагает instance-level окружения и секреты из канонического каталога", () => {
    expect(accessResourceKinds).toContain("RUNTIME_ENVIRONMENT");
    expect(accessResourceKinds).toContain("ROLE_IMAGE");
    expect(accessResourceKinds).toContain("SESSION");
    expect(accessResourceKinds).toContain("SECRET");
  });

  it("создаёт обязательную точную область одного ИИ-сотрудника", () => {
    const scope = toAccessScope({
      kind: "RESOURCE_INSTANCE",
      projectRef: "project_sales",
      resourceKind: "AGENT",
      resourceRef: "agent_analyst",
    });

    expect(scope).toEqual({
      kind: "RESOURCE_INSTANCE",
      projectRef: "project_sales",
      resourceKind: "AGENT",
      resourceRef: "agent_analyst",
    });
    expect(isExactAgentScope(scope)).toBe(true);
  });

  it("не принимает instance scope без точного ресурса", () => {
    expect(
      validScope({
        kind: "RESOURCE_INSTANCE",
        projectRef: "project_sales",
        resourceKind: "AGENT",
        resourceRef: "",
      }),
    ).toBe(false);
  });

  it("сохраняет точность обеих границ и изменяет только выбранную дату", () => {
    const previous = {
      validFrom: "2026-09-03T11:13:18.123456+03:00",
      validUntil: "2026-09-03T08:13:18.123457Z",
      requireOwner: false,
    };
    const draft = {
      ...emptyBindingDraft(),
      validFrom: bindingLocalMinute(previous.validFrom),
      validUntil: bindingLocalMinute(previous.validUntil),
      requireOwner: true,
    };
    expect(draft.validFrom).toEqual(draft.validUntil);
    expect(validBindingWindow(draft, previous)).toBe(true);
    expect(toBindingInput(draft, previous).conditions).toEqual({
      ...previous,
      requireOwner: true,
    });
    const until = "2026-09-04T08:13:00.000Z";
    draft.validUntil = bindingLocalMinute(until);
    expect(toBindingInput(draft, previous).conditions).toEqual({
      validFrom: previous.validFrom,
      validUntil: until,
      requireOwner: true,
    });
    draft.validFrom = draft.validUntil;
    expect(validBindingWindow(draft, previous)).toBe(false);
    draft.validUntil = "";
    expect(toBindingInput(draft, previous).conditions).toEqual({
      validFrom: until,
      requireOwner: true,
    });
  });

  it("строит version-pinned binding без старой checkbox-модели membership", () => {
    expect(
      toBindingInput({
        subjectKind: "OIDC_GROUP",
        subjectRef: "subject_sales",
        roleVersionRef: "role_version_launchers_v2",
        scope: {
          kind: "RESOURCE_INSTANCE",
          projectRef: "project_sales",
          resourceKind: "AGENT",
          resourceRef: "agent_analyst",
        },
        validFrom: "",
        validUntil: "",
        requireOwner: false,
      }),
    ).toEqual({
      subjectKind: "OIDC_GROUP",
      subjectRef: "subject_sales",
      roleVersionRef: "role_version_launchers_v2",
      scope: {
        kind: "RESOURCE_INSTANCE",
        projectRef: "project_sales",
        resourceKind: "AGENT",
        resourceRef: "agent_analyst",
      },
      conditions: { requireOwner: false },
    });
  });

  it("нормализует новую immutable-версию роли", () => {
    expect(
      roleInput(
        "  Оператор продаж  ",
        "  Запускает выбранных сотрудников  ",
        ["agent.launch", "agent.view", "agent.launch"],
        ["RESOURCE_INSTANCE", "PROJECT", "RESOURCE_INSTANCE"],
        "  Уточнена область  ",
      ),
    ).toEqual({
      name: "Оператор продаж",
      description: "Запускает выбранных сотрудников",
      permissionKeys: ["agent.launch", "agent.view"],
      allowedScopes: ["PROJECT", "RESOURCE_INSTANCE"],
      changeComment: "Уточнена область",
    });
  });

  it("разделяет прямые и унаследованные от OIDC-группы assignments", () => {
    const assignments = subjectBindings(subject, [
      binding("direct", subject.ref, ["agent.view"]),
      binding("group", "group_sales", ["agent.launch"]),
      binding("other", "group_other", ["agent.manage"]),
      binding("revoked", subject.ref, ["workflow.view"], "REVOKED"),
    ]);

    expect(assignments.map((item) => item.ref)).toEqual(["direct", "group"]);
    expect(uniquePermissionKeys(assignments)).toEqual([
      "agent.launch",
      "agent.view",
    ]);
  });

  it("показывает проектные назначения и без прямого членства в проекте", () => {
    const direct = binding("direct", subject.ref, ["project.view"]);
    const group = binding("group", "group_sales", ["agent.view"]);
    const another = binding("another", subject.ref, ["project.view"]);
    another.scope = { kind: "PROJECT", projectRef: "project_another" };
    const organization = binding("org", subject.ref, ["project.view"]);
    organization.scope = { kind: "ORGANIZATION" };
    const revoked = binding("old", subject.ref, ["project.view"], "REVOKED");
    const roles = [direct, group, another, organization, revoked];
    expect(subjectProjectBindings(subject, roles, "project_sales")).toEqual([
      direct,
      group,
    ]);
    expect(subjectProjectBindings(subject, roles)).toEqual([
      direct,
      group,
      another,
    ]);
  });

  it("берёт platform role только из реального membership presentation", () => {
    const memberships: Membership[] = [
      {
        ref: "membership_alice",
        version: 2,
        user: {
          ref: subject.ref,
          displayName: subject.displayName,
        },
        platformRole: "OPERATOR",
        permissions: [],
        active: true,
        nextActions: [],
      },
    ];

    expect(membershipForSubject(subject, memberships)?.platformRole).toBe(
      "OPERATOR",
    );
  });
});
