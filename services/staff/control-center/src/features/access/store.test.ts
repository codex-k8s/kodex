import { createDeferred } from "@/test-utils/create-deferred";
import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type {
  AccessBinding,
  Membership,
} from "@/shared/api/generated/openapi/types.gen";
import { AppProblem } from "@/shared/api/problem";

const fetchAccessSubjects = vi.hoisted(() => vi.fn());
const fetchAccessBindings = vi.hoisted(() => vi.fn());
const removeAccessBinding = vi.hoisted(() => vi.fn());
const fetchPlatformMemberships = vi.hoisted(() => vi.fn());
const fetchProjectMemberships = vi.hoisted(() => vi.fn());
const updatePlatformMembership = vi.hoisted(() => vi.fn());
const revokePlatformMembership = vi.hoisted(() => vi.fn());
const updateProjectMembership = vi.hoisted(() => vi.fn());
const revokeProjectMembership = vi.hoisted(() => vi.fn());
const fetchAccessRoles = vi.hoisted(() => vi.fn());
const fetchAccessRoleVersions = vi.hoisted(() => vi.fn());
const fetchPermissionRegistry = vi.hoisted(() => vi.fn());
const addAccessRole = vi.hoisted(() => vi.fn());
const addAccessBinding = vi.hoisted(() => vi.fn());

vi.mock("@/features/access/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/features/access/api")>()),
  fetchAccessSubjects,
  fetchAccessBindings,
  removeAccessBinding,
  fetchPlatformMemberships,
  fetchProjectMemberships,
  updatePlatformMembership,
  revokePlatformMembership,
  updateProjectMembership,
  revokeProjectMembership,
  fetchAccessRoles,
  fetchAccessRoleVersions,
  fetchPermissionRegistry,
  addAccessRole,
  addAccessBinding,
}));

import { useAccessStore } from "@/features/access/store";

function deferred<T>(): {
  promise: Promise<T>;
  resolve: (value: T) => void;
} {
  const { promise, resolve } = createDeferred<T>();
  return { promise, resolve };
}

function subject(ref: string) {
  return {
    ref,
    kind: "USER" as const,
    displayName: ref,
    active: true,
    oidcGroupRefs: [],
  };
}

function accessRole(ref: string, name = ref) {
  return {
    ref,
    version: 1,
    kind: "CUSTOM" as const,
    state: "ACTIVE" as const,
    currentVersion: {
      ref: `${ref}_v1`,
      roleRef: ref,
      revision: 1,
      name,
      description: "Точечный запуск сотрудника",
      permissionKeys: ["agent.read", "agent.run"],
      allowedScopes: ["RESOURCE_INSTANCE" as const],
      changeComment: "Проверка RBAC",
      createdAt: "2026-09-03T00:00:00Z",
      createdBy: {
        ref: "subject_owner",
        displayName: "Владелец",
        emailMasked: "o***@kodex.local",
      },
    },
    bindingCount: 0,
    updatedAt: "2026-09-03T00:00:00Z",
  };
}

function accessBinding(ref: string): AccessBinding {
  const role = accessRole(`role_${ref}`);
  return {
    ref,
    version: 1,
    state: "ACTIVE",
    managementKind: "DIRECT",
    subject: subject("subject_sales"),
    roleVersion: role.currentVersion,
    scope: {
      kind: "RESOURCE_INSTANCE",
      projectRef: "project_sales",
      resourceKind: "AGENT",
      resourceRef: "agent_coordinator",
    },
    conditions: { requireOwner: false },
    createdAt: "2026-09-03T00:00:00Z",
    updatedAt: "2026-09-03T00:00:00Z",
  };
}

describe("access store", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
    fetchAccessSubjects.mockReset();
    fetchAccessBindings.mockReset();
    removeAccessBinding.mockReset();
    fetchPlatformMemberships.mockReset();
    updatePlatformMembership.mockReset();
    revokePlatformMembership.mockReset();
    fetchProjectMemberships.mockReset();
    fetchAccessRoles.mockReset();
    fetchAccessRoleVersions.mockReset();
    fetchPermissionRegistry.mockReset();
    addAccessRole.mockReset();
    addAccessBinding.mockReset();
  });

  it("повторяет временно недоступное чтение реестра полномочий", async () => {
    const registry = {
      items: [
        {
          key: "agent.read",
          nameKey: "access.permissionsRegistry.agent.read.name",
          descriptionKey: "access.permissionsRegistry.agent.read.description",
          risk: "READ",
          allowedScopes: ["RESOURCE_INSTANCE"],
          resourceKinds: ["AGENT"],
          ownerConditionSupported: false,
        },
      ],
    };
    fetchPermissionRegistry
      .mockRejectedValueOnce(new TypeError("Failed to fetch"))
      .mockResolvedValueOnce(registry);
    const store = useAccessStore();

    await store.loadPermissions();

    expect(fetchPermissionRegistry).toHaveBeenCalledTimes(2);
    expect(store.permissions).toEqual(registry.items);
    expect(store.problems.permissions).toBeUndefined();
  });

  it("не позволяет старому поиску участников заменить новый", async () => {
    const oldRequest = deferred<{ items: ReturnType<typeof subject>[] }>();
    const newRequest = deferred<{ items: ReturnType<typeof subject>[] }>();
    fetchAccessSubjects
      .mockReturnValueOnce(oldRequest.promise)
      .mockReturnValueOnce(newRequest.promise);
    const store = useAccessStore();

    const oldLoad = store.loadSubjects("старый");
    const newLoad = store.loadSubjects("новый");
    newRequest.resolve({ items: [subject("subject_new")] });
    await newLoad;
    oldRequest.resolve({ items: [subject("subject_old")] });
    await oldLoad;

    expect(store.subjects.map((item) => item.ref)).toEqual(["subject_new"]);
    expect(store.loading.subjects).toBe(false);
  });

  it.each([false, true])(
    "после нового снимка отбрасывает запоздалый список ролей и участников (догрузка %s)",
    async (append) => {
      const store = useAccessStore();
      const direct: AccessBinding = {
        ...accessBinding("owner"),
        scope: { kind: "ORGANIZATION" },
      };
      const throughGroup: AccessBinding = {
        ...direct,
        ref: "independent",
        subject: { ...subject("group"), kind: "OIDC_GROUP" },
      };
      const delayed = deferred<{
        items: AccessBinding[];
        nextPageToken: string;
      }>();
      const users = deferred<{ items: ReturnType<typeof subject>[] }>();
      fetchAccessBindings.mockReturnValueOnce(delayed.promise);
      fetchAccessSubjects.mockReturnValueOnce(users.promise);
      store.bindingNextPageToken = "old";
      store.subjectNextPageToken = "old";
      const previous = store.loadBindings({}, append);
      const previousUsers = store.loadSubjects("", undefined, append);
      const disabled = { ...direct.subject, active: false };
      store.applySnapshot({
        permissions: [],
        subjects: [disabled],
        groups: [],
        roles: [],
        bindings: [throughGroup],
        projectMemberships: [],
        bindingNextPageToken: "fresh",
        subjectNextPageToken: "fresh",
      });
      delayed.resolve({ items: [direct], nextPageToken: "old-more" });
      users.resolve({ items: [subject(direct.subject.ref)] });
      await Promise.all([previous, previousUsers]);
      expect(store.bindings).toEqual([throughGroup]);
      expect(store.bindingNextPageToken).toBe("fresh");
      expect(store.subjects).toEqual([disabled]);
      expect(store.subjectNextPageToken).toBe("fresh");
      fetchAccessBindings.mockResolvedValueOnce({
        items: [accessBinding("more")],
      });
      await store.loadBindings({}, true);
      expect(fetchAccessBindings).toHaveBeenLastCalledWith({
        pageToken: "fresh",
        pageSize: 20,
      });
      expect(store.bindings).toEqual([throughGroup, accessBinding("more")]);
    },
  );

  it("повторяет незавершённый поиск после нового снимка с первой страницы", async () => {
    const store = useAccessStore();
    const delayed = deferred<{ items: ReturnType<typeof subject>[] }>();
    store.subjectNextPageToken = "old";
    fetchAccessSubjects
      .mockReturnValueOnce(delayed.promise)
      .mockResolvedValueOnce({ items: [subject("fresh")] });
    const previous = store.loadSubjects("пользователь", "USER", true, 50);
    store.applySnapshot({
      permissions: [],
      subjects: [subject("other")],
      groups: [],
      roles: [],
      bindings: [],
      projectMemberships: [],
    });
    delayed.resolve({ items: [subject("obsolete")] });
    await previous;
    expect(fetchAccessSubjects).toHaveBeenCalledTimes(2);
    expect(fetchAccessSubjects).toHaveBeenLastCalledWith({
      query: "пользователь",
      kind: "USER",
      pageSize: 50,
      pageToken: undefined,
    });
    expect(store.subjects).toEqual([subject("fresh")]);
    expect(store.loading.subjects).toBe(false);
  });

  it("не возвращает прямую роль из старого чтения после квитанции отзыва", async () => {
    const store = useAccessStore();
    const direct = accessBinding("owner");
    const revoked = { ...direct, version: 2, state: "REVOKED" };
    const delayed = deferred<{ items: AccessBinding[] }>();
    fetchAccessBindings.mockReturnValueOnce(delayed.promise);
    const previous = store.loadBindings();
    removeAccessBinding.mockResolvedValueOnce(revoked);
    await store.revokeBinding(direct);
    delayed.resolve({ items: [direct] });
    await previous;
    expect(store.bindings).toEqual([revoked]);
    expect(store.loading.bindings).toBe(false);
  });

  it("не начинает чтение прежнего проекта после смены области во время запроса членства", async () => {
    const store = useAccessStore();
    const delayed = deferred<{ items: Membership[]; nextActions: [] }>();
    fetchPlatformMemberships.mockReturnValueOnce(delayed.promise);
    const previous = store.loadMembershipPresentation("old");
    store.applySnapshot({
      permissions: [],
      subjects: [],
      groups: [],
      roles: [],
      bindings: [],
      projectMemberships: [],
      scopeProjectRef: "new",
    });
    delayed.resolve({ items: [], nextActions: [] });
    await previous;
    expect(fetchProjectMemberships).not.toHaveBeenCalled();
    expect(store.realtimeScopeKey).toBe("new");
  });

  it("сохраняет forbidden как явное состояние сценария", async () => {
    fetchAccessSubjects.mockRejectedValue(
      new AppProblem({
        status: 403,
        code: "FORBIDDEN",
        retryable: false,
        kind: "forbidden",
      }),
    );
    const store = useAccessStore();

    await store.loadSubjects();

    expect(store.problems.subjects?.kind).toBe("forbidden");
    expect(store.subjects).toEqual([]);
  });

  it("передаёт project filter авторитетному API bindings", async () => {
    fetchAccessBindings.mockResolvedValue({ items: [] });
    const store = useAccessStore();

    await store.loadBindings({
      projectRef: "project_sales",
      includeRevoked: true,
    });

    expect(fetchAccessBindings).toHaveBeenCalledWith({
      projectRef: "project_sales",
      includeRevoked: true,
      pageToken: undefined,
      pageSize: 20,
    });
  });

  it("загружает platform role и Project membership отдельными read paths", async () => {
    const platformMembership = {
      ref: "membership_platform",
      version: 1,
      user: { ref: "subject_owner", displayName: "Владелец" },
      platformRole: "OWNER" as const,
      permissions: [],
      active: true,
      nextActions: [],
    };
    const projectMembership = {
      ...platformMembership,
      ref: "membership_project",
      permissions: ["MANAGE_AGENTS" as const],
    };
    fetchPlatformMemberships.mockResolvedValue({
      items: [platformMembership],
      nextActions: ["MANAGE_MEMBERS"],
    });
    fetchProjectMemberships.mockResolvedValue([projectMembership]);
    const store = useAccessStore();

    await store.loadMembershipPresentation("project_sales");

    expect(fetchPlatformMemberships).toHaveBeenCalledOnce();
    expect(fetchProjectMemberships).toHaveBeenCalledWith("project_sales");
    expect(store.platformMemberships).toEqual([platformMembership]);
    expect(store.platformMembershipActions).toEqual(["MANAGE_MEMBERS"]);
    expect(store.projectMemberships).toEqual([projectMembership]);
  });

  it("находит выбранного участника проекта за пределами первой страницы", async () => {
    const first: Membership = {
      ref: "membership_first",
      projectRef: "project_sales",
      version: 1,
      user: { ref: "subject_first", displayName: "Первый" },
      platformRole: "MEMBER",
      permissions: ["VIEW"],
      active: true,
      nextActions: [],
    };
    const selected: Membership = {
      ...first,
      ref: "membership_selected",
      user: { ref: "subject_selected", displayName: "Выбранный" },
    };
    fetchPlatformMemberships.mockResolvedValue({ items: [], nextActions: [] });
    fetchProjectMemberships
      .mockResolvedValueOnce([first])
      .mockResolvedValueOnce([selected]);
    const store = useAccessStore();

    await store.loadMembershipPresentation("project_sales", "subject_selected");

    expect(fetchProjectMemberships).toHaveBeenNthCalledWith(1, "project_sales");
    expect(fetchProjectMemberships).toHaveBeenNthCalledWith(
      2,
      "project_sales",
      "subject_selected",
    );
    expect(store.projectMemberships).toEqual([first, selected]);
  });

  it("не возвращает старую платформенную роль после восстановления и повторного отзыва членства", async () => {
    const store = useAccessStore();
    const member: Membership = {
      ref: "membership_platform",
      version: 1,
      active: false,
      user: subject("subject_sales"),
      platformRole: "MEMBER",
      permissions: [],
      nextActions: ["EDIT"],
    };
    const restored = { ...member, version: 2, active: true };
    const suspended = { ...member, version: 3 };
    const assignment: AccessBinding = {
      ...accessBinding(member.ref),
      version: 2,
      managementKind: "PLATFORM_MEMBERSHIP",
      scope: { kind: "ORGANIZATION" },
    };
    const direct = accessBinding("direct");
    const project = {
      ...accessBinding("project"),
      managementKind: "PROJECT_MEMBERSHIP" as const,
    };
    const shared = {
      projects: [],
      integrations: [],
      platformMemberships: [restored],
      platformMembershipActions: [],
    };
    const snapshot = {
      permissions: [],
      groups: [],
      subjects: [assignment.subject],
      roles: [],
      projectMemberships: [],
      bindings: [assignment, direct, project],
    };
    store.platformMemberships = [member];
    store.bindings = [direct];
    updatePlatformMembership.mockResolvedValueOnce(restored);
    await store.updatePlatformMembership(member, {
      platformRole: "MEMBER",
      active: true,
    });
    fetchAccessBindings.mockResolvedValueOnce({ items: snapshot.bindings });
    await store.loadBindings();
    expect(store.bindings).toEqual(snapshot.bindings);
    const stale = deferred<{ items: AccessBinding[] }>();
    fetchAccessBindings.mockReturnValueOnce(stale.promise);
    const late = store.loadBindings();
    revokePlatformMembership.mockResolvedValueOnce(suspended);
    await store.revokePlatformMembership(restored);
    expect(store.bindings).toEqual([direct]);
    stale.resolve({ items: snapshot.bindings });
    await late;
    store.applySharedSnapshot(shared);
    store.applySnapshot(snapshot);
    expect(store.platformMemberships).toEqual([suspended]);
    expect(store.bindings).toEqual([direct]);
    fetchAccessBindings.mockRejectedValueOnce(
      new AppProblem({
        kind: "forbidden",
        status: 403,
        code: "FORBIDDEN",
        retryable: false,
      }),
    );
    await store.loadBindings();
    expect(store.problems.bindings?.kind).toBe("forbidden");
    expect(store.bindings).toEqual([direct]);
  });

  it("после изменения и отзыва членства сохраняет серверную версию в read model", async () => {
    const current: Membership = {
      ref: "membership_project",
      projectRef: "project_sales",
      version: 1,
      user: { ref: "subject_owner", displayName: "Владелец" },
      platformRole: "OWNER" as const,
      permissions: ["VIEW" as const],
      active: true,
      nextActions: ["EDIT" as const, "REVOKE" as const],
    };
    fetchPlatformMemberships.mockResolvedValue({ items: [], nextActions: [] });
    fetchProjectMemberships.mockResolvedValue([current]);
    const changed: Membership = {
      ...current,
      version: 2,
      permissions: ["VIEW_AUDIT"],
    };
    const revoked: Membership = {
      ...changed,
      version: 3,
      active: false,
      nextActions: [],
    };
    updateProjectMembership.mockResolvedValue(changed);
    revokeProjectMembership.mockResolvedValue(revoked);
    const store = useAccessStore();
    await store.loadMembershipPresentation("project_sales");

    await store.saveProjectMembership("project_sales", current, {
      active: true,
      permissions: ["VIEW_AUDIT"],
    });
    expect(updateProjectMembership).toHaveBeenCalledWith(
      "project_sales",
      current,
      { active: true, permissions: ["VIEW_AUDIT"] },
    );
    expect(store.projectMemberships).toEqual([changed]);

    await store.revokeProjectMembership("project_sales", changed);
    expect(revokeProjectMembership).toHaveBeenCalledWith(
      "project_sales",
      changed,
    );
    expect(store.projectMemberships).toEqual([revoked]);
  });

  it("применяет квитанцию созданной роли без catalog readback", async () => {
    const created = accessRole(
      "role_created",
      "e2e — точечный запуск сотрудника",
    );
    addAccessRole.mockResolvedValue(created);
    const store = useAccessStore();

    const result = await store.saveRole({
      name: created.currentVersion.name,
      description: created.currentVersion.description,
      permissionKeys: created.currentVersion.permissionKeys,
      allowedScopes: created.currentVersion.allowedScopes,
      changeComment: created.currentVersion.changeComment,
    });

    expect(result).toEqual(created);
    expect(store.roles).toEqual([created]);
    expect(fetchAccessRoles).not.toHaveBeenCalled();
    expect(fetchAccessRoleVersions).not.toHaveBeenCalled();
  });

  it("применяет квитанцию созданной привязки без catalog readback", async () => {
    const created = accessBinding("binding_created");
    addAccessBinding.mockResolvedValue(created);
    const store = useAccessStore();

    const result = await store.saveBinding({
      subjectKind: created.subject.kind,
      subjectRef: created.subject.ref,
      roleVersionRef: created.roleVersion.ref,
      scope: created.scope,
      conditions: created.conditions,
    });

    expect(result).toEqual(created);
    expect(store.bindings).toEqual([created]);
    expect(fetchAccessBindings).not.toHaveBeenCalled();
  });

  it("собирает все страницы активных ролей для новой привязки", async () => {
    const firstPage = Array.from({ length: 50 }, (_, index) =>
      accessRole(`role_${String(index).padStart(2, "0")}`),
    );
    const expected = accessRole("role_target", "Точечный запуск сотрудника");
    fetchAccessRoles
      .mockResolvedValueOnce({
        items: firstPage,
        nextPageToken: "role_49",
      })
      .mockResolvedValueOnce({ items: [expected] });
    const store = useAccessStore();

    await store.loadBindingRoles();

    expect(fetchAccessRoles).toHaveBeenNthCalledWith(1, {
      includeArchived: false,
      pageToken: undefined,
    });
    expect(fetchAccessRoles).toHaveBeenNthCalledWith(2, {
      includeArchived: false,
      pageToken: "role_49",
    });
    expect(store.bindingRoles).toHaveLength(51);
    expect(store.bindingRoles).toContainEqual(expected);
    expect(store.roles).toEqual([]);
    expect(store.roleNextPageToken).toBeUndefined();
  });
});
