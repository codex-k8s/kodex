import type {
  AccessBinding,
  AccessBindingInput,
  AccessConditions,
  AccessResourceKind,
  AccessRoleInput,
  AccessRoleVersion,
  AccessScope,
  AccessScopeKind,
  AccessSubject,
  AccessSubjectKind,
  Membership,
  PermissionDefinition,
} from "@/shared/api/generated/openapi/types.gen";

export type AccessSection =
  | "participants"
  | "groups"
  | "roles"
  | "bindings"
  | "effective";

export const accessSections: AccessSection[] = [
  "participants",
  "groups",
  "roles",
  "bindings",
  "effective",
];

export const accessScopeKinds: AccessScopeKind[] = [
  "ORGANIZATION",
  "PROJECT",
  "RESOURCE_KIND",
  "RESOURCE_INSTANCE",
];

export const accessResourceKinds: AccessResourceKind[] = [
  "ORGANIZATION",
  "PROJECT",
  "AGENT",
  "WORKFLOW",
  "RUN",
  "SESSION",
  "OWNER_GATE",
  "ARTIFACT",
  "SCHEDULE",
  "INTEGRATION",
  "RUNTIME_ENVIRONMENT",
  "ROLE_IMAGE",
  "SECRET",
];

export interface ScopeDraft {
  kind: AccessScopeKind;
  projectRef: string;
  resourceKind: AccessResourceKind;
  resourceRef: string;
}

export interface BindingDraft {
  subjectKind: AccessSubjectKind;
  subjectRef: string;
  roleVersionRef: string;
  scope: ScopeDraft;
  validFrom: string;
  validUntil: string;
  requireOwner: boolean;
}

// Симуляция использует полномочия текущего реестра для точной области привязки.
export function simulationRoleForScope(
  role: Pick<AccessRoleVersion, "permissionKeys" | "allowedScopes">,
  scope: AccessScopeKind,
  permissions: readonly Pick<PermissionDefinition, "key" | "allowedScopes">[],
) {
  if (!role.allowedScopes.includes(scope)) return undefined;
  const allowed = new Set(
    permissions
      .filter((permission) => permission.allowedScopes.includes(scope))
      .map((permission) => permission.key),
  );
  const permissionKeys = [
    ...new Set(role.permissionKeys.filter((key) => allowed.has(key))),
  ];
  return {
    permissionKeys,
    allowedScopes: [scope],
    ignoredCount: role.permissionKeys.length - permissionKeys.length,
  };
}

export function emptyScopeDraft(projectRef = ""): ScopeDraft {
  return {
    kind: projectRef ? "PROJECT" : "ORGANIZATION",
    projectRef,
    resourceKind: projectRef ? "PROJECT" : "ORGANIZATION",
    resourceRef: "",
  };
}

export function emptyBindingDraft(projectRef = ""): BindingDraft {
  return {
    subjectKind: "USER",
    subjectRef: "",
    roleVersionRef: "",
    scope: emptyScopeDraft(projectRef),
    validFrom: "",
    validUntil: "",
    requireOwner: false,
  };
}

export function toAccessScope(draft: ScopeDraft): AccessScope {
  if (draft.kind === "ORGANIZATION") return { kind: "ORGANIZATION" };
  if (draft.kind === "PROJECT") {
    return { kind: "PROJECT", projectRef: draft.projectRef };
  }
  if (draft.kind === "RESOURCE_KIND") {
    return {
      kind: "RESOURCE_KIND",
      projectRef: draft.projectRef,
      resourceKind: draft.resourceKind,
    };
  }
  return {
    kind: "RESOURCE_INSTANCE",
    projectRef: draft.projectRef,
    resourceKind: draft.resourceKind,
    resourceRef: draft.resourceRef,
  };
}

export function scopeToDraft(scope: AccessScope): ScopeDraft {
  return {
    kind: scope.kind,
    projectRef: scope.projectRef ?? "",
    resourceKind: scope.resourceKind ?? "PROJECT",
    resourceRef: scope.resourceRef ?? "",
  };
}

export function bindingLocalMinute(value?: string): string {
  if (!value) return "";
  const date = new Date(value);
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000);
  return local.toISOString().slice(0, 16);
}

// Поле datetime-local показывает минуты. Неизменённую границу возвращаем
// с исходной точностью и часовым поясом, в том числе при переходе на зимнее время.
function bindingTimestamp(value: string, previous?: string): string {
  return previous && value === bindingLocalMinute(previous)
    ? previous
    : new Date(value).toISOString();
}

export function validBindingWindow(
  draft: BindingDraft,
  previous?: AccessConditions,
): boolean {
  if (!draft.validFrom || !draft.validUntil) return true;
  const from = bindingTimestamp(draft.validFrom, previous?.validFrom);
  const until = bindingTimestamp(draft.validUntil, previous?.validUntil);
  // Сохранённый сервером интервал может быть короче миллисекунды.
  if (from === previous?.validFrom && until === previous.validUntil)
    return true;
  return Date.parse(from) < Date.parse(until);
}

export function toAccessConditions(
  draft: BindingDraft,
  previous?: AccessConditions,
): AccessConditions {
  return {
    ...(draft.validFrom
      ? { validFrom: bindingTimestamp(draft.validFrom, previous?.validFrom) }
      : {}),
    ...(draft.validUntil
      ? { validUntil: bindingTimestamp(draft.validUntil, previous?.validUntil) }
      : {}),
    requireOwner: draft.requireOwner,
  };
}

export function toBindingInput(
  draft: BindingDraft,
  previous?: AccessConditions,
): AccessBindingInput {
  return {
    subjectKind: draft.subjectKind,
    subjectRef: draft.subjectRef,
    roleVersionRef: draft.roleVersionRef,
    scope: toAccessScope(draft.scope),
    conditions: toAccessConditions(draft, previous),
  };
}

export function validScope(draft: ScopeDraft): boolean {
  if (draft.kind === "ORGANIZATION") return true;
  if (!draft.projectRef) return false;
  if (draft.kind === "PROJECT") return true;
  return draft.kind !== "RESOURCE_INSTANCE" || Boolean(draft.resourceRef);
}

export function isExactAgentScope(scope: AccessScope): boolean {
  return (
    scope.kind === "RESOURCE_INSTANCE" &&
    scope.resourceKind === "AGENT" &&
    Boolean(scope.projectRef) &&
    Boolean(scope.resourceRef)
  );
}

export function roleInput(
  name: string,
  description: string,
  permissionKeys: string[],
  allowedScopes: AccessScopeKind[],
  changeComment: string,
): AccessRoleInput {
  return {
    name: name.trim(),
    description: description.trim(),
    permissionKeys: [...new Set(permissionKeys)].sort(),
    allowedScopes: accessScopeKinds.filter((scope) =>
      allowedScopes.includes(scope),
    ),
    changeComment: changeComment.trim(),
  };
}

export function permissionI18nKey(
  permission: PermissionDefinition,
  field: "name" | "description",
): string {
  const source =
    field === "name" ? permission.nameKey : permission.descriptionKey;
  return source.startsWith("i18n:") ? `access.registry.${source.slice(5)}` : "";
}

export function subjectsOfKind(
  subjects: AccessSubject[],
  kind: AccessSubjectKind,
): AccessSubject[] {
  return subjects.filter((subject) => subject.kind === kind);
}

export function subjectMatchesBinding(
  subject: AccessSubject,
  binding: AccessBinding,
): boolean {
  return (
    (binding.subject.kind === subject.kind &&
      binding.subject.ref === subject.ref) ||
    (binding.subject.kind === "OIDC_GROUP" &&
      subject.oidcGroupRefs.includes(binding.subject.ref))
  );
}

// Период действия в интерфейсе повторяет полуоткрытый интервал сервера.
// Окончательное решение по конкретному действию выдаёт «Эффективный доступ».
export function activeBinding(binding: AccessBinding, now: number): boolean {
  const { validFrom, validUntil } = binding.conditions;
  return (
    binding.state === "ACTIVE" &&
    (validFrom === undefined || Date.parse(validFrom) <= now) &&
    (validUntil === undefined || now < Date.parse(validUntil))
  );
}

export function subjectBindings(
  subject: AccessSubject,
  bindings: readonly AccessBinding[],
  now = Date.now(),
): AccessBinding[] {
  return bindings.filter(
    (binding) =>
      subjectMatchesBinding(subject, binding) && activeBinding(binding, now),
  );
}

export function subjectProjectBindings(
  subject: AccessSubject,
  bindings: readonly AccessBinding[],
  projectRef?: string,
  now = Date.now(),
): AccessBinding[] {
  return subjectBindings(subject, bindings, now).filter(
    ({ scope }) =>
      scope.kind !== "ORGANIZATION" &&
      (!projectRef || scope.projectRef === projectRef),
  );
}

export function membershipForSubject(
  subject: AccessSubject,
  memberships: readonly Membership[],
): Membership | undefined {
  return memberships.find((membership) => membership.user.ref === subject.ref);
}

export function uniquePermissionKeys(
  bindings: readonly AccessBinding[],
): string[] {
  return [
    ...new Set(
      bindings.flatMap((binding) => binding.roleVersion.permissionKeys),
    ),
  ].sort();
}
