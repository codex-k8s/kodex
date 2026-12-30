import { renderToString } from "@vue/server-renderer";
import { describe, expect, it, vi } from "vitest";
import { createSSRApp, h } from "vue";

import { i18n } from "@/app/i18n";
import type {
  AccessBinding,
  AccessRole,
  PermissionDefinition,
} from "@/shared/api/generated/openapi/types.gen";
import BindingEditorDialog from "./BindingEditorDialog.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

describe("редактор назначения роли", () => {
  it("сохраняет закреплённую версию при изменении условий назначения", async () => {
    const date = "2026-09-03T08:13:18Z";
    const permission: PermissionDefinition = {
      key: "project.read",
      nameKey: "access.permissionsRegistry.project.read.name",
      descriptionKey: "access.permissionsRegistry.project.read.description",
      risk: "READ",
      allowedScopes: ["ORGANIZATION"],
      resourceKinds: ["ORGANIZATION"],
      ownerConditionSupported: true,
    };
    const binding: AccessBinding = {
      ref: "binding",
      version: 1,
      state: "ACTIVE",
      managementKind: "DIRECT",
      subject: {
        ref: "person",
        kind: "USER",
        displayName: "Участник",
        active: true,
        oidcGroupRefs: [],
      },
      roleVersion: {
        ref: "role_v1",
        roleRef: "role",
        revision: 1,
        name: "Читатель",
        description: "Доступ к чтению",
        permissionKeys: [permission.key],
        allowedScopes: ["ORGANIZATION"],
        changeComment: "Начальная версия",
        createdAt: date,
        createdBy: { ref: "admin", displayName: "Администратор" },
      },
      scope: { kind: "ORGANIZATION" },
      conditions: {
        validFrom: "2026-09-03T08:13:18.123456Z",
        validUntil: "2026-09-03T08:13:53.654321Z",
        requireOwner: false,
      },
      createdAt: date,
      updatedAt: date,
    };
    const latest: AccessRole = {
      ref: "role",
      version: 2,
      kind: "CUSTOM",
      state: "ACTIVE",
      currentVersion: {
        ...binding.roleVersion,
        ref: "role_v2",
        revision: 2,
        name: "Редактор",
        permissionKeys: ["project.write"],
        allowedScopes: ["PROJECT"],
      },
      bindingCount: 1,
      updatedAt: date,
    };
    const app = createSSRApp(() =>
      h(BindingEditorDialog, {
        binding,
        subjects: [binding.subject],
        roles: [latest],
        permissions: [permission],
        projects: [],
        agents: [],
        workflows: [],
        integrations: [],
      }),
    ).use(i18n);
    const html = await renderToString(app);

    expect(html).toMatch(/selected-role-summary[\s\S]*Читатель[\s\S]*v1/);
    expect(html).not.toContain("Редактор");
    const submit = html.match(/<button[^>]+form="access-binding-form"[^>]*>/);
    expect(submit?.[0]).toBeDefined();
    expect(submit?.[0]).not.toContain("disabled");
  });
});
