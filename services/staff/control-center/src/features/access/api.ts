import { requestSignal } from "@/shared/api/client";
import {
  addPlatformMembership,
  archiveAccessRole,
  changePlatformMembership,
  changeAccessBinding,
  changeProjectMembership,
  createAccessBinding,
  createAccessRole,
  createAccessRoleVersion,
  explainAccess,
  listAccessBindings,
  listAccessRoles,
  listAccessRoleVersions,
  listAccessSubjects,
  listAgents,
  listIntegrationConnections,
  listOidcGroups,
  listPermissionRegistry,
  listPlatformMemberships,
  listPlatformMembershipCandidates,
  listProjectMemberships,
  listProjects,
  listWorkflows,
  queryEffectiveAccess,
  removeProjectMembership,
  revokeAccessBinding,
  removePlatformMembership,
  simulateAccess,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  AccessBinding,
  AccessBindingChangeInput,
  AccessBindingInput,
  AccessBindingPage,
  AccessRole,
  AccessRoleInput,
  AccessRolePage,
  AccessRoleVersionPage,
  AccessSubjectKind,
  AccessSubjectPage,
  AgentPage,
  EffectiveAccessPage,
  EffectiveAccessQuery,
  ExplainAccessInput,
  ExplainAccessResult,
  OidcGroupPage,
  IntegrationConnection,
  Membership,
  NextAction,
  PlatformMembershipChangeInput,
  PlatformMembershipCreateInput,
  ProjectMembershipChangeInput,
  PermissionDefinitionPage,
  ProjectPage,
  SimulateAccessInput,
  SimulateAccessResult,
  WorkflowPage,
  UserSummary,
} from "@/shared/api/generated/openapi/types.gen";
import { csrfToken, mutate, type MutationHeaders } from "@/shared/api/mutation";
import { unwrap } from "@/shared/api/problem";

function mutationHeaders(headers: MutationHeaders): {
  "Idempotency-Key": string;
  "X-CSRF-Token": string;
} {
  return {
    "Idempotency-Key": headers["Idempotency-Key"],
    "X-CSRF-Token": headers["X-CSRF-Token"],
  };
}

function versionedHeaders(headers: MutationHeaders): {
  "Idempotency-Key": string;
  "X-CSRF-Token": string;
  "If-Match": string;
} {
  if (!headers["If-Match"]) throw new Error("Version header is unavailable");
  return { ...mutationHeaders(headers), "If-Match": headers["If-Match"] };
}

function accessPickerQuery(query: string): {
  query?: string;
  pageSize: number;
} {
  return { ...(query ? { query } : {}), pageSize: 100 };
}

export async function fetchPermissionRegistry(): Promise<PermissionDefinitionPage> {
  return (await unwrap(listPermissionRegistry({ signal: requestSignal() })))
    .data;
}

export async function fetchAccessSubjects(options: {
  query?: string;
  kind?: AccessSubjectKind;
  pageToken?: string;
  pageSize?: number;
  signal?: AbortSignal;
}): Promise<AccessSubjectPage> {
  return (
    await unwrap(
      listAccessSubjects({
        query: {
          ...(options.query ? { query: options.query } : {}),
          ...(options.kind ? { kind: options.kind } : {}),
          ...(options.pageToken ? { pageToken: options.pageToken } : {}),
          pageSize: options.pageSize ?? 20,
        },
        signal: requestSignal(options.signal),
      }),
    )
  ).data;
}

export async function fetchOidcGroups(options: {
  query?: string;
  pageToken?: string;
  pageSize?: number;
}): Promise<OidcGroupPage> {
  return (
    await unwrap(
      listOidcGroups({
        query: {
          ...(options.query ? { query: options.query } : {}),
          ...(options.pageToken ? { pageToken: options.pageToken } : {}),
          pageSize: options.pageSize ?? 20,
        },
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function fetchAccessRoles(options: {
  query?: string;
  pageToken?: string;
  includeArchived?: boolean;
  pageSize?: number;
}): Promise<AccessRolePage> {
  return (
    await unwrap(
      listAccessRoles({
        query: {
          ...(options.query ? { query: options.query } : {}),
          ...(options.pageToken ? { pageToken: options.pageToken } : {}),
          pageSize: options.pageSize ?? 20,
          includeArchived: options.includeArchived ?? false,
        },
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function fetchAccessRoleVersions(
  roleRef: string,
): Promise<AccessRoleVersionPage> {
  return (
    await unwrap(
      listAccessRoleVersions({
        path: { roleRef },
        query: { pageSize: 100 },
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function fetchAccessBindings(options: {
  query?: string;
  pageToken?: string;
  subjectKind?: AccessSubjectKind;
  subjectRef?: string;
  roleRef?: string;
  projectRef?: string;
  includeRevoked?: boolean;
  pageSize?: number;
}): Promise<AccessBindingPage> {
  return (
    await unwrap(
      listAccessBindings({
        query: {
          ...(options.query ? { query: options.query } : {}),
          ...(options.pageToken ? { pageToken: options.pageToken } : {}),
          ...(options.subjectKind ? { subjectKind: options.subjectKind } : {}),
          ...(options.subjectRef ? { subjectRef: options.subjectRef } : {}),
          ...(options.roleRef ? { roleRef: options.roleRef } : {}),
          ...(options.projectRef ? { projectRef: options.projectRef } : {}),
          pageSize: options.pageSize ?? 20,
          includeRevoked: options.includeRevoked ?? false,
        },
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function fetchProjects(query = ""): Promise<ProjectPage> {
  return (
    await unwrap(
      listProjects({
        query: accessPickerQuery(query),
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function fetchAgents(
  projectRef: string,
  query = "",
): Promise<AgentPage> {
  return (
    await unwrap(
      listAgents({
        path: { projectRef },
        query: accessPickerQuery(query),
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function fetchWorkflows(
  projectRef: string,
  query = "",
): Promise<WorkflowPage> {
  return (
    await unwrap(
      listWorkflows({
        path: { projectRef },
        query: accessPickerQuery(query),
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function fetchIntegrationConnections(): Promise<
  IntegrationConnection[]
> {
  return (await unwrap(listIntegrationConnections({ signal: requestSignal() })))
    .data.items;
}

export async function fetchPlatformMembershipPage(
  pageToken?: string,
  signal?: AbortSignal,
) {
  return (
    await unwrap(
      listPlatformMemberships({
        query: { pageSize: 100, ...(pageToken ? { pageToken } : {}) },
        signal: requestSignal(signal),
      }),
    )
  ).data;
}

export async function fetchPlatformMemberships(): Promise<{
  items: Membership[];
  nextActions: NextAction[];
}> {
  const items: Membership[] = [];
  let nextActions: NextAction[] = [];
  const seenPageTokens = new Set<string>();
  let pageToken: string | undefined;
  do {
    const page = await fetchPlatformMembershipPage(pageToken);
    items.push(...page.items);
    if (!seenPageTokens.size) nextActions = page.nextActions;
    pageToken = page.nextPageToken;
    if (pageToken && seenPageTokens.has(pageToken)) {
      throw new Error("Platform membership pagination token was repeated");
    }
    if (pageToken) seenPageTokens.add(pageToken);
  } while (pageToken);
  return { items, nextActions };
}

export async function fetchPlatformMembershipCandidates(options: {
  query: string;
  pageToken?: string;
  pageSize?: number;
  signal?: AbortSignal;
}): Promise<{ items: UserSummary[]; nextPageToken?: string }> {
  return (
    await unwrap(
      listPlatformMembershipCandidates({
        query: {
          query: options.query,
          pageSize: options.pageSize ?? 20,
          ...(options.pageToken ? { pageToken: options.pageToken } : {}),
        },
        signal: requestSignal(options.signal),
      }),
    )
  ).data;
}

export async function createPlatformMembership(
  input: PlatformMembershipCreateInput,
): Promise<Membership> {
  return (
    await mutate((headers) =>
      addPlatformMembership({
        body: input,
        headers: mutationHeaders(headers),
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function updatePlatformMembership(
  membership: Membership,
  input: PlatformMembershipChangeInput,
): Promise<Membership> {
  return (
    await mutate(
      (headers) =>
        changePlatformMembership({
          path: { membershipRef: membership.ref },
          body: input,
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      membership.version,
    )
  ).data;
}

export async function revokePlatformMembership(
  membership: Membership,
): Promise<Membership> {
  return (
    await mutate(
      (headers) =>
        removePlatformMembership({
          path: { membershipRef: membership.ref },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      membership.version,
    )
  ).data;
}

export async function fetchProjectMemberships(
  projectRef: string,
  userRef?: string,
): Promise<Membership[]> {
  const items: Membership[] = [];
  const seenPageTokens = new Set<string>();
  let pageToken: string | undefined;
  do {
    const page = (
      await unwrap(
        listProjectMemberships({
          path: { projectRef },
          query: userRef
            ? { query: userRef, pageSize: 1 }
            : { pageSize: 100, ...(pageToken ? { pageToken } : {}) },
          signal: requestSignal(),
        }),
      )
    ).data;
    items.push(...page.items);
    if (userRef) break;
    pageToken = page.nextPageToken;
    if (pageToken && seenPageTokens.has(pageToken)) {
      throw new Error("Project membership pagination token was repeated");
    }
    if (pageToken) seenPageTokens.add(pageToken);
  } while (pageToken);
  return items;
}

export async function updateProjectMembership(
  projectRef: string,
  membership: Membership,
  input: ProjectMembershipChangeInput,
): Promise<Membership> {
  return (
    await mutate(
      (headers) =>
        changeProjectMembership({
          path: { projectRef, membershipRef: membership.ref },
          body: input,
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      membership.version,
    )
  ).data;
}

export async function revokeProjectMembership(
  projectRef: string,
  membership: Membership,
): Promise<Membership> {
  return (
    await mutate(
      (headers) =>
        removeProjectMembership({
          path: { projectRef, membershipRef: membership.ref },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      membership.version,
    )
  ).data;
}

export async function addAccessRole(
  input: AccessRoleInput,
): Promise<AccessRole> {
  return (
    await mutate((headers) =>
      createAccessRole({
        body: input,
        headers: mutationHeaders(headers),
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function addAccessRoleVersion(
  role: AccessRole,
  input: AccessRoleInput,
): Promise<AccessRole> {
  return (
    await mutate(
      (headers) =>
        createAccessRoleVersion({
          path: { roleRef: role.ref },
          body: input,
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      role.version,
    )
  ).data;
}

export async function archiveRole(role: AccessRole): Promise<AccessRole> {
  return (
    await mutate(
      (headers) =>
        archiveAccessRole({
          path: { roleRef: role.ref },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      role.version,
    )
  ).data;
}

export async function addAccessBinding(
  input: AccessBindingInput,
): Promise<AccessBinding> {
  return (
    await mutate((headers) =>
      createAccessBinding({
        body: input,
        headers: mutationHeaders(headers),
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function updateAccessBinding(
  binding: AccessBinding,
  input: AccessBindingChangeInput,
): Promise<AccessBinding> {
  return (
    await mutate(
      (headers) =>
        changeAccessBinding({
          path: { bindingRef: binding.ref },
          body: input,
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      binding.version,
    )
  ).data;
}

export async function removeAccessBinding(
  binding: AccessBinding,
): Promise<AccessBinding> {
  return (
    await mutate(
      (headers) =>
        revokeAccessBinding({
          path: { bindingRef: binding.ref },
          headers: versionedHeaders(headers),
          signal: requestSignal(),
        }),
      binding.version,
    )
  ).data;
}

export async function fetchEffectiveAccess(
  input: EffectiveAccessQuery,
): Promise<EffectiveAccessPage> {
  return (
    await unwrap(
      queryEffectiveAccess({
        body: input,
        headers: { "X-CSRF-Token": csrfToken() },
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function fetchAccessExplanation(
  input: ExplainAccessInput,
): Promise<ExplainAccessResult> {
  return (
    await unwrap(
      explainAccess({
        body: input,
        headers: { "X-CSRF-Token": csrfToken() },
        signal: requestSignal(),
      }),
    )
  ).data;
}

export async function fetchAccessSimulation(
  input: SimulateAccessInput,
): Promise<SimulateAccessResult> {
  return (
    await unwrap(
      simulateAccess({
        body: input,
        headers: { "X-CSRF-Token": csrfToken() },
        signal: requestSignal(),
      }),
    )
  ).data;
}
