import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type {
  AccessBinding,
  AccessSubject,
  Membership,
} from "@/shared/api/generated/openapi/types.gen";
import ParticipantsPanel from "./ParticipantsPanel.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const subject: AccessSubject = {
  ref: "usr_fixture",
  kind: "USER",
  displayName: "Сотрудник",
  active: true,
  oidcGroupRefs: ["grp_fixture"],
};
const createdAt = "2026-01-01T10:00:00Z";
function binding(
  name: string,
  override: Partial<AccessBinding> = {},
): AccessBinding {
  return {
    ref: "binding_" + name,
    version: 1,
    subject,
    state: "ACTIVE",
    scope: { kind: "ORGANIZATION" },
    managementKind: "DIRECT",
    roleVersion: {
      ref: "version",
      roleRef: "role",
      revision: 1,
      name,
      description: "",
      permissionKeys: ["access.manage"],
      allowedScopes: ["ORGANIZATION"],
      changeComment: "",
      createdAt,
      createdBy: subject,
    },
    conditions: { requireOwner: false },
    createdAt,
    updatedAt: createdAt,
    ...override,
  };
}

async function render(
  bindings: AccessBinding[],
  options: Partial<InstanceType<typeof ParticipantsPanel>["$props"]> = {},
) {
  const change = vi.fn();
  const app = createSSRApp({
    render: () =>
      h(ParticipantsPanel, {
        subjects: [subject],
        groups: [],
        projects: [],
        platformMemberships: [],
        projectMemberships: [],
        bindings,
        onBind: change,
        onRevokePlatformMembership: change,
        onRevokeMembership: change,
        ...options,
      }),
  }).use(i18n);
  const html = await renderToString(app);
  expect(change).not.toHaveBeenCalled();
  return [
    html.match(/<article[^]*?<\/article>/)?.[0] ?? "",
    html.match(/<aside[^]*?<\/aside>/)?.[0] ?? "",
  ];
}

describe("Участники в списке и карточке", () => {
  it("различает активную учётную запись без членства и прямую роль владельца", async () => {
    for (const html of await render([binding("Владелец")])) {
      expect(html).toContain("Активен");
      expect(html).toContain("Нет членства в организации");
      expect(html).toContain("Владелец");
      expect(html).toContain("Прямое назначение");
      expect(html).toContain("Область организации");
      expect(html).not.toMatch(/Отключён|Не назначена/);
    }
  });

  it("сохраняет независимое групповое назначение после отзыва прямого и не выводит роль из разрешения", async () => {
    const group = binding("Контроль", {
      subject: {
        ...subject,
        ref: "grp_fixture",
        kind: "OIDC_GROUP",
        displayName: "Руководители",
      },
    });
    for (const state of ["ACTIVE", "REVOKED"] as const) {
      for (const html of await render([
        group,
        binding("Владелец", { state }),
      ])) {
        expect(html).toContain("Через группу «Руководители»");
        expect(html).toContain("Контроль");
        expect(html.includes("Владелец")).toBe(state === "ACTIVE");
      }
    }
  });

  it("не выдаёт проектную, отозванную, будущую и истёкшую роли за действующие роли организации", async () => {
    const items = [
      binding("Проектная", {
        scope: { kind: "PROJECT", projectRef: "prj_sample" },
      }),
      binding("Отозвана", { state: "REVOKED" }),
      binding("Истекла", {
        conditions: { requireOwner: false, validUntil: "2001-01-01T00:00:00Z" },
      }),
      binding("Будущая", {
        conditions: { requireOwner: false, validFrom: "2099-01-01T00:00:00Z" },
      }),
    ];
    for (const html of await render(items)) {
      expect(html).toContain("Не назначена");
      expect(html).toContain("Проектная");
      expect(html).not.toMatch(/Отозвана|Истекла|Будущая|Владелец/);
    }
  });

  it("отделяет отключённую учётную запись от приостановленного членства", async () => {
    const membership: Membership = {
      ref: "mem_fixture",
      user: subject,
      version: 1,
      active: false,
      permissions: [],
      nextActions: [],
      platformRole: "OWNER",
    };
    for (const active of [true, false]) {
      for (const html of await render([], {
        subjects: [{ ...subject, active }],
        platformMemberships: [membership],
      })) {
        expect(html).toContain("Членство в организации приостановлено");
        expect(html).toContain(active ? "Активен" : "Отключён");
        expect(html).not.toContain("Владелец");
      }
    }
  });

  it("сохраняет доступные действия только у существующего членства", async () => {
    const membership: Membership = {
      ref: "mem_fixture",
      user: subject,
      version: 1,
      active: true,
      permissions: [],
      nextActions: ["EDIT", "REVOKE"],
      platformRole: "OWNER",
    };
    const [row, detail] = await render([], {
      platformMemberships: [membership],
    });
    expect(row).toContain("Эффективный доступ");
    expect(row).toContain("Владелец");
    expect(detail).toContain("Изменить роль");
    expect(detail).toContain("Удалить из организации");
    expect(detail).toContain("Членство в организации активно");
  });

  it.each([{ bindingsUnavailable: true }, { bindingsNextPageToken: "next" }])(
    "обозначает неполноту без ложного отрицания",
    async (options) => {
      for (const html of await render([], {
        ...options,
        platformMembershipsUnavailable: true,
      })) {
        expect(html).toContain("Данные о членстве недоступны");
        expect(html).toContain("Назначения загружены не полностью");
        expect(html).not.toMatch(
          /Нет членства|Отключён|Не назначена|Активных назначений нет/,
        );
      }
    },
  );
});
