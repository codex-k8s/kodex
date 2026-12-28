import { defineStore } from "pinia";
import { reactive, ref } from "vue";

import * as api from "@/features/access/api";
import type {
  AccessBinding,
  AccessBindingChangeInput,
  AccessBindingInput,
  AccessRole,
  AccessRoleInput,
  AccessRoleVersion,
  AccessSubject,
  AccessSubjectKind,
  Agent,
  EffectiveAccessPage,
  EffectiveAccessQuery,
  ExplainAccessInput,
  ExplainAccessResult,
  IntegrationConnection,
  Membership,
  NextAction,
  PlatformMembershipChangeInput,
  PlatformMembershipCreateInput,
  ProjectMembershipChangeInput,
  OidcGroup,
  PermissionDefinition,
  Project,
  SimulateAccessInput,
  SimulateAccessResult,
  Workflow,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { readWithRetry } from "@/shared/api/read-retry";
import { setSnapshotValue } from "@/shared/lib/snapshot-equality";

export type AccessLoadKey =
  | "permissions"
  | "subjects"
  | "groups"
  | "roles"
  | "bindingRoles"
  | "roleVersions"
  | "bindings"
  | "projects"
  | "agents"
  | "workflows"
  | "integrations"
  | "platformMemberships"
  | "projectMemberships"
  | "effective"
  | "explanation"
  | "simulation";

function appendUnique<T>(
  target: T[],
  values: T[],
  key: (value: T) => string,
): T[] {
  const result = new Map(target.map((value) => [key(value), value]));
  for (const value of values) result.set(key(value), value);
  return [...result.values()];
}

export const useAccessStore = defineStore("access", () => {
  const permissions = ref<PermissionDefinition[]>([]);
  const subjects = ref<AccessSubject[]>([]);
  const groups = ref<OidcGroup[]>([]);
  const roles = ref<AccessRole[]>([]);
  const bindingRoles = ref<AccessRole[]>([]);
  const bindings = ref<AccessBinding[]>([]);
  const projects = ref<Project[]>([]);
  const agents = reactive<Record<string, Agent[]>>({});
  const workflows = reactive<Record<string, Workflow[]>>({});
  const integrations = ref<IntegrationConnection[]>([]);
  const platformMemberships = ref<Membership[]>([]);
  const platformMembershipActions = ref<NextAction[]>([]);
  const projectMemberships = ref<Membership[]>([]);
  const roleVersions = reactive<Record<string, AccessRoleVersion[]>>({});
  const effective = ref<EffectiveAccessPage>();
  const explanation = ref<ExplainAccessResult>();
  const simulation = ref<SimulateAccessResult>();
  const subjectNextPageToken = ref<string>();
  const groupNextPageToken = ref<string>();
  const roleNextPageToken = ref<string>();
  const bindingNextPageToken = ref<string>();
  const realtimeScopeKey = ref<string>();
  const loading = reactive<Record<AccessLoadKey, boolean>>({
    permissions: false,
    subjects: false,
    groups: false,
    roles: false,
    bindingRoles: false,
    roleVersions: false,
    bindings: false,
    projects: false,
    agents: false,
    workflows: false,
    integrations: false,
    platformMemberships: false,
    projectMemberships: false,
    effective: false,
    explanation: false,
    simulation: false,
  });
  const problems = reactive<Partial<Record<AccessLoadKey, AppProblem>>>({});
  const sequence = reactive<Record<AccessLoadKey, number>>({
    permissions: 0,
    subjects: 0,
    groups: 0,
    roles: 0,
    bindingRoles: 0,
    roleVersions: 0,
    bindings: 0,
    projects: 0,
    agents: 0,
    workflows: 0,
    integrations: 0,
    platformMemberships: 0,
    projectMemberships: 0,
    effective: 0,
    explanation: 0,
    simulation: 0,
  });

  // Снимок и квитанция записи заменяют данные так же, как новое чтение.
  // Поздний ответ HTTP не должен возвращать роль или курсор прежней страницы.
  function supersedeRead(key: AccessLoadKey): void {
    sequence[key]++;
    loading[key] = false;
  }

  let pendingSubjectSearch: (() => Promise<void>) | undefined;

  // Членство и соответствующее назначение используют один ref и версию.
  // Они приходят по разным каналам. Старый снимок не отменяет квитанцию.
  function reconcileMemberships(
    current: Membership[],
    incoming: Membership[],
  ): Membership[] {
    const previous = new Map(current.map((item) => [item.ref, item]));
    return incoming.map((item) => {
      const known = previous.get(item.ref);
      return known && known.version > item.version ? known : item;
    });
  }

  function currentBindings(items: AccessBinding[]): AccessBinding[] {
    const memberships = new Map(
      [...platformMemberships.value, ...projectMemberships.value].map(
        (item) => [item.ref, item],
      ),
    );
    const suspended = new Set(
      platformMemberships.value
        .filter((item) => !item.active)
        .map((item) => item.user.ref),
    );
    return items.filter((binding) => {
      if (binding.managementKind === "DIRECT" || binding.state !== "ACTIVE")
        return true;
      if (
        binding.managementKind === "PROJECT_MEMBERSHIP" &&
        suspended.has(binding.subject.ref)
      )
        return false;
      const membership = memberships.get(binding.ref);
      return (
        !membership ||
        binding.version > membership.version ||
        (binding.version === membership.version && membership.active)
      );
    });
  }

  function applyMembership(
    updated: Membership,
    key: "platformMemberships" | "projectMemberships",
  ) {
    const list =
      key === "platformMemberships" ? platformMemberships : projectMemberships;
    list.value = reconcileMemberships(
      list.value,
      appendUnique(list.value, [updated], (item) => item.ref),
    );
    supersedeRead(key);
    supersedeRead("bindings");
    bindings.value = currentBindings(bindings.value);
  }

  async function query<T>(
    key: AccessLoadKey,
    request: () => Promise<T>,
    apply: (value: T) => void,
  ): Promise<void> {
    const current = ++sequence[key];
    loading[key] = true;
    problems[key] = undefined;
    try {
      const value = await readWithRetry(request);
      if (sequence[key] === current) apply(value);
    } catch (error) {
      if (sequence[key] === current) problems[key] = asProblem(error);
    } finally {
      if (sequence[key] === current) loading[key] = false;
    }
  }

  function applySnapshot(input: {
    scopeProjectRef?: string;
    permissions: PermissionDefinition[];
    subjects: AccessSubject[];
    subjectNextPageToken?: string;
    groups: OidcGroup[];
    groupNextPageToken?: string;
    roles: AccessRole[];
    roleNextPageToken?: string;
    bindings: AccessBinding[];
    bindingNextPageToken?: string;
    projectMemberships: Membership[];
  }): void {
    const restartSearch = loading.subjects ? pendingSubjectSearch : undefined;
    setSnapshotValue(permissions, input.permissions);
    setSnapshotValue(subjects, input.subjects);
    subjectNextPageToken.value = input.subjectNextPageToken;
    setSnapshotValue(groups, input.groups);
    groupNextPageToken.value = input.groupNextPageToken;
    setSnapshotValue(roles, input.roles);
    roleNextPageToken.value = input.roleNextPageToken;
    setSnapshotValue(
      projectMemberships,
      reconcileMemberships(projectMemberships.value, input.projectMemberships),
    );
    setSnapshotValue(bindings, currentBindings(input.bindings));
    bindingNextPageToken.value = input.bindingNextPageToken;
    realtimeScopeKey.value = input.scopeProjectRef ?? "";
    for (const key of [
      "permissions",
      "subjects",
      "groups",
      "roles",
      "bindings",
      "projectMemberships",
    ] as const) {
      supersedeRead(key);
      Reflect.deleteProperty(problems, key);
    }
    // Курсор устарел вместе с прежним снимком. Поиск продолжаем с первой страницы.
    if (restartSearch) {
      void restartSearch();
      // Серия снимков не должна порождать очередь повторных запросов.
      pendingSubjectSearch = undefined;
    }
  }

  function applySharedSnapshot(input: {
    projects: Project[];
    integrations: IntegrationConnection[];
    platformMemberships: Membership[];
    platformMembershipActions: NextAction[];
  }): void {
    setSnapshotValue(projects, input.projects);
    setSnapshotValue(integrations, input.integrations);
    setSnapshotValue(
      platformMemberships,
      reconcileMemberships(
        platformMemberships.value,
        input.platformMemberships,
      ),
    );
    setSnapshotValue(bindings, currentBindings(bindings.value));
    setSnapshotValue(
      platformMembershipActions,
      input.platformMembershipActions,
    );
    for (const key of [
      "projects",
      "integrations",
      "platformMemberships",
    ] as const) {
      supersedeRead(key);
      Reflect.deleteProperty(problems, key);
    }
  }

  async function loadPermissions(): Promise<void> {
    await query("permissions", api.fetchPermissionRegistry, (page) => {
      permissions.value = page.items;
    });
  }

  async function loadSubjects(
    queryText = "",
    kind?: AccessSubjectKind,
    append = false,
    pageSize = 20,
  ): Promise<void> {
    const pageToken = append ? subjectNextPageToken.value : undefined;
    pendingSubjectSearch =
      queryText || kind
        ? () => loadSubjects(queryText, kind, false, pageSize)
        : undefined;
    await query(
      "subjects",
      () =>
        api.fetchAccessSubjects({
          query: queryText,
          kind,
          pageToken,
          pageSize,
        }),
      (page) => {
        subjects.value = append
          ? appendUnique(subjects.value, page.items, (item) => item.ref)
          : page.items;
        subjectNextPageToken.value = page.nextPageToken;
      },
    );
  }

  async function loadGroups(
    queryText = "",
    append = false,
    pageSize = 20,
  ): Promise<void> {
    const pageToken = append ? groupNextPageToken.value : undefined;
    await query(
      "groups",
      () => api.fetchOidcGroups({ query: queryText, pageToken, pageSize }),
      (page) => {
        groups.value = append
          ? appendUnique(groups.value, page.items, (item) => item.ref)
          : page.items;
        groupNextPageToken.value = page.nextPageToken;
      },
    );
  }

  async function loadRoles(
    includeArchived = false,
    append = false,
    pageSize = 20,
    queryText = "",
  ): Promise<void> {
    const pageToken = append ? roleNextPageToken.value : undefined;
    await query(
      "roles",
      () =>
        api.fetchAccessRoles({
          includeArchived,
          query: queryText,
          pageToken,
          pageSize,
        }),
      (page) => {
        roles.value = append
          ? appendUnique(roles.value, page.items, (item) => item.ref)
          : page.items;
        roleNextPageToken.value = page.nextPageToken;
      },
    );
  }

  async function loadBindingRoles(): Promise<void> {
    await query(
      "bindingRoles",
      async () => {
        const items: AccessRole[] = [];
        const seenPageTokens = new Set<string>();
        let pageToken: string | undefined;
        do {
          const page = await api.fetchAccessRoles({
            includeArchived: false,
            pageToken,
          });
          items.push(...page.items);
          pageToken = page.nextPageToken;
          if (pageToken && seenPageTokens.has(pageToken)) {
            throw new Error("Access role pagination token was repeated");
          }
          if (pageToken) seenPageTokens.add(pageToken);
        } while (pageToken);
        return items;
      },
      (items) => {
        bindingRoles.value = appendUnique([], items, (item) => item.ref);
      },
    );
  }

  async function loadRoleVersions(roleRef: string): Promise<void> {
    await query(
      "roleVersions",
      () => api.fetchAccessRoleVersions(roleRef),
      (page) => {
        roleVersions[roleRef] = page.items;
      },
    );
  }

  async function loadBindings(
    options: Parameters<typeof api.fetchAccessBindings>[0] = {},
    append = false,
    pageSize = 20,
  ): Promise<void> {
    const pageToken = append ? bindingNextPageToken.value : undefined;
    await query(
      "bindings",
      () => api.fetchAccessBindings({ ...options, pageToken, pageSize }),
      (page) => {
        bindings.value = currentBindings(
          append
            ? appendUnique(bindings.value, page.items, (item) => item.ref)
            : page.items,
        );
        bindingNextPageToken.value = page.nextPageToken;
      },
    );
  }

  async function loadProjects(queryText = ""): Promise<void> {
    await query(
      "projects",
      () => api.fetchProjects(queryText),
      (page) => {
        projects.value = page.items;
      },
    );
  }

  async function loadAgents(projectRef: string, queryText = ""): Promise<void> {
    if (!projectRef) return;
    await query(
      "agents",
      () => api.fetchAgents(projectRef, queryText),
      (page) => {
        agents[projectRef] = page.items;
      },
    );
  }

  async function loadWorkflows(
    projectRef: string,
    queryText = "",
  ): Promise<void> {
    if (!projectRef) return;
    await query(
      "workflows",
      () => api.fetchWorkflows(projectRef, queryText),
      (page) => {
        workflows[projectRef] = page.items;
      },
    );
  }

  async function loadIntegrations(): Promise<void> {
    await query("integrations", api.fetchIntegrationConnections, (items) => {
      integrations.value = items;
    });
  }

  async function loadMembershipPresentation(
    projectRef = "",
    selectedUserRef = "",
  ): Promise<void> {
    // Резервируем обе ступени до первого await. Если пока запрашивали
    // организацию, область сменилась, старый проект больше не читаем.
    supersedeRead("projectMemberships");
    const projectRead = sequence.projectMemberships;
    await query("platformMemberships", api.fetchPlatformMemberships, (page) => {
      platformMemberships.value = reconcileMemberships(
        platformMemberships.value,
        page.items,
      );
      bindings.value = currentBindings(bindings.value);
      platformMembershipActions.value = page.nextActions;
    });
    if (projectRead !== sequence.projectMemberships) return;
    if (!projectRef) {
      projectMemberships.value = [];
      delete problems.projectMemberships;
      return;
    }
    await query(
      "projectMemberships",
      async () => {
        const firstPage = await api.fetchProjectMemberships(projectRef);
        if (
          !selectedUserRef ||
          firstPage.some((item) => item.user.ref === selectedUserRef)
        ) {
          return firstPage;
        }
        const selected = await api.fetchProjectMemberships(
          projectRef,
          selectedUserRef,
        );
        return appendUnique(
          firstPage,
          selected.filter(
            (item) =>
              item.projectRef === projectRef &&
              item.user.ref === selectedUserRef,
          ),
          (item) => item.ref,
        );
      },
      (items) => {
        projectMemberships.value = reconcileMemberships(
          projectMemberships.value,
          items,
        );
        bindings.value = currentBindings(bindings.value);
      },
    );
  }

  async function saveProjectMembership(
    projectRef: string,
    membership: Membership,
    input: ProjectMembershipChangeInput,
  ): Promise<Membership> {
    const updated = await api.updateProjectMembership(
      projectRef,
      membership,
      input,
    );
    applyMembership(updated, "projectMemberships");
    return updated;
  }

  async function createPlatformMembership(
    input: PlatformMembershipCreateInput,
  ): Promise<Membership> {
    const updated = await api.createPlatformMembership(input);
    applyMembership(updated, "platformMemberships");
    return updated;
  }

  async function updatePlatformMembership(
    membership: Membership,
    input: PlatformMembershipChangeInput,
  ): Promise<Membership> {
    const updated = await api.updatePlatformMembership(membership, input);
    applyMembership(updated, "platformMemberships");
    return updated;
  }

  async function revokePlatformMembership(
    membership: Membership,
  ): Promise<void> {
    const updated = await api.revokePlatformMembership(membership);
    applyMembership(updated, "platformMemberships");
  }

  async function revokeProjectMembership(
    projectRef: string,
    membership: Membership,
  ): Promise<Membership> {
    const updated = await api.revokeProjectMembership(projectRef, membership);
    applyMembership(updated, "projectMemberships");
    return updated;
  }

  async function saveRole(
    input: AccessRoleInput,
    current?: AccessRole,
  ): Promise<AccessRole> {
    const role = current
      ? await api.addAccessRoleVersion(current, input)
      : await api.addAccessRole(input);
    roles.value = appendUnique(roles.value, [role], (item) => item.ref);
    return role;
  }

  async function archiveRole(role: AccessRole): Promise<void> {
    const updated = await api.archiveRole(role);
    roles.value = appendUnique(roles.value, [updated], (item) => item.ref);
  }

  async function saveBinding(
    input: AccessBindingInput | AccessBindingChangeInput,
    current?: AccessBinding,
  ): Promise<AccessBinding> {
    const binding = current
      ? await api.updateAccessBinding(
          current,
          input as AccessBindingChangeInput,
        )
      : await api.addAccessBinding(input as AccessBindingInput);
    supersedeRead("bindings");
    bindings.value = appendUnique(
      bindings.value,
      [binding],
      (item) => item.ref,
    );
    return binding;
  }

  async function revokeBinding(binding: AccessBinding): Promise<void> {
    const updated = await api.removeAccessBinding(binding);
    supersedeRead("bindings");
    bindings.value = appendUnique(
      bindings.value,
      [updated],
      (item) => item.ref,
    );
  }

  async function queryEffective(input: EffectiveAccessQuery): Promise<void> {
    await query(
      "effective",
      () => api.fetchEffectiveAccess(input),
      (value) => {
        effective.value = value;
      },
    );
  }

  async function explain(input: ExplainAccessInput): Promise<void> {
    await query(
      "explanation",
      () => api.fetchAccessExplanation(input),
      (value) => {
        explanation.value = value;
      },
    );
  }

  async function simulate(input: SimulateAccessInput): Promise<void> {
    await query(
      "simulation",
      () => api.fetchAccessSimulation(input),
      (value) => {
        simulation.value = value;
      },
    );
  }

  function clearDecision(): void {
    effective.value = undefined;
    explanation.value = undefined;
    simulation.value = undefined;
    delete problems.effective;
    delete problems.explanation;
    delete problems.simulation;
  }

  function clearOwnerState(): void {
    pendingSubjectSearch = undefined;
    permissions.value = [];
    subjects.value = [];
    groups.value = [];
    roles.value = [];
    bindingRoles.value = [];
    bindings.value = [];
    projects.value = [];
    integrations.value = [];
    platformMemberships.value = [];
    platformMembershipActions.value = [];
    projectMemberships.value = [];
    for (const target of [agents, workflows, roleVersions])
      for (const key of Object.keys(target))
        Reflect.deleteProperty(target, key);
    subjectNextPageToken.value = undefined;
    groupNextPageToken.value = undefined;
    roleNextPageToken.value = undefined;
    bindingNextPageToken.value = undefined;
    realtimeScopeKey.value = undefined;
    for (const key of Object.keys(loading) as AccessLoadKey[]) {
      loading[key] = false;
      Reflect.deleteProperty(problems, key);
      sequence[key] += 1;
    }
    clearDecision();
  }

  // jscpd:ignore-start
  // Явный интерфейс Pinia store: одноимённые поля другого store и его импорты
  // не представляют общего исполняемого алгоритма. Исключён только перечень.
  return {
    permissions,
    subjects,
    groups,
    roles,
    bindingRoles,
    bindings,
    projects,
    agents,
    workflows,
    integrations,
    platformMemberships,
    platformMembershipActions,
    projectMemberships,
    roleVersions,
    effective,
    explanation,
    simulation,
    subjectNextPageToken,
    groupNextPageToken,
    roleNextPageToken,
    bindingNextPageToken,
    realtimeScopeKey,
    loading,
    problems,
    applySnapshot,
    applySharedSnapshot,
    loadPermissions,
    loadSubjects,
    loadGroups,
    loadRoles,
    loadBindingRoles,
    loadRoleVersions,
    loadBindings,
    loadProjects,
    loadAgents,
    loadWorkflows,
    loadIntegrations,
    loadMembershipPresentation,
    saveProjectMembership,
    createPlatformMembership,
    updatePlatformMembership,
    revokePlatformMembership,
    revokeProjectMembership,
    saveRole,
    archiveRole,
    saveBinding,
    revokeBinding,
    queryEffective,
    explain,
    simulate,
    clearDecision,
    clearOwnerState,
  };
});
// jscpd:ignore-end
