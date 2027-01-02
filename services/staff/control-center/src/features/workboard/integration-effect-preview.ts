import type { IntegrationIntent } from "@/shared/api/generated/openapi/types.gen";

export interface IntegrationEffectField {
  key: string;
  value?: string | number | boolean;
  label?: string;
  format?: "SHORT_TEXT" | "MULTILINE" | "MARKDOWN" | "CODE" | "STRUCTURED";
  important?: boolean;
  missing?: boolean;
  hidden: boolean;
  truncated: boolean;
}

// Совпадают с bounded scalar projection владельца OwnerGate; raw input не читается.
const fieldBytes = 4096;
const contentBytes = 16384;
const importantBytes = 65536;
const fieldCount = 64;
const privateField =
  /credential|password|token|header|secret|authorization|cookie|attachment|base64|workflow_inputs/i;
const fieldKey = /^[A-Za-z][A-Za-z0-9_]{0,127}$/;
const encoder = new TextEncoder();

function record(value: unknown): value is Record<string, unknown> {
  return Boolean(value && typeof value === "object" && !Array.isArray(value));
}

function displayText(value: unknown, maximum: number): string | undefined {
  return typeof value === "string" && value.trim() && value.length <= maximum
    ? value
    : undefined;
}

function previewFormat(value: unknown): IntegrationEffectField["format"] {
  switch (value) {
    case "SHORT_TEXT":
    case "MULTILINE":
    case "MARKDOWN":
    case "CODE":
    case "STRUCTURED":
      return value;
    default:
      return undefined;
  }
}

function boundedText(
  value: string,
  limit: number,
): { value: string; bytes: number; truncated: boolean } {
  let bytes = 0;
  const characters: string[] = [];
  for (const character of value) {
    const size = encoder.encode(character).length;
    if (bytes + size > limit) break;
    characters.push(character);
    bytes += size;
  }
  const text = characters.join("");
  return { value: text, bytes, truncated: text.length !== value.length };
}

// Из поля файла показываем только проверенные размер и хеш. Содержимое
// целиком и неизвестные свойства ответа в карточку решения не попадают.
export function approvalDisplayValue(
  intent: IntegrationIntent,
  path: string,
  value: unknown,
): unknown {
  if (!privateField.test(path)) return value;
  if (
    intent.definitionKey !== "ssh-managed" ||
    intent.resourceScope.kind !== "SSH_TARGET" ||
    intent.capabilityKey !== intent.operation ||
    !["ssh.file.create", "ssh.file.replace"].includes(intent.operation) ||
    path !== "/content_base64" ||
    !record(value) ||
    typeof value.bytes !== "number" ||
    !Number.isSafeInteger(value.bytes) ||
    value.bytes < 0 ||
    typeof value.sha256 !== "string" ||
    !/^[0-9a-f]{64}$/.test(value.sha256)
  )
    return null;
  return { bytes: value.bytes, sha256: value.sha256 };
}

export function integrationEffectPreview(
  intent: IntegrationIntent | undefined,
) {
  const preview = intent?.effectPreview;
  const fields: IntegrationEffectField[] = [];
  const supplied = Array.isArray(preview?.fields) ? preview.fields : [];
  let complete =
    preview?.contentComplete === true && Array.isArray(preview.fields);
  let approvable =
    preview?.approvalAvailable === true && Array.isArray(preview.fields);
  let remaining = contentBytes;
  let importantRemaining = importantBytes;
  const seen = new Set<string>();
  const bounded = supplied.slice(0, fieldCount);
  const duplicateKeys = new Set<string>();
  for (const candidate of bounded) {
    if (!record(candidate) || typeof candidate.key !== "string") continue;
    if (seen.has(candidate.key)) duplicateKeys.add(candidate.key);
    seen.add(candidate.key);
  }
  seen.clear();
  if (supplied.length > fieldCount) complete = approvable = false;
  for (const candidate of bounded) {
    if (
      !record(candidate) ||
      typeof candidate.key !== "string" ||
      !fieldKey.test(candidate.key)
    ) {
      complete = approvable = false;
      continue;
    }
    if (seen.has(candidate.key)) continue;
    seen.add(candidate.key);
    const field: IntegrationEffectField = {
      key: candidate.key,
      hidden: true,
      truncated: false,
    };
    const format = previewFormat(candidate.format);
    const label = displayText(candidate.label, 120);
    if (format) field.format = format;
    if (label) field.label = label;
    if (candidate.important === true) field.important = true;
    if (candidate.missing === true) field.missing = true;
    const required = candidate.required === true;
    if (
      candidate.opaque === false &&
      !field.missing &&
      !privateField.test(candidate.key) &&
      !duplicateKeys.has(candidate.key)
    ) {
      if (candidate.type === "STRING" && typeof candidate.value === "string") {
        const text = boundedText(
          candidate.value,
          required ? importantRemaining : Math.min(fieldBytes, remaining),
        );
        field.value = text.value;
        if (required) importantRemaining -= text.bytes;
        else remaining -= text.bytes;
        field.hidden = false;
        field.truncated = candidate.truncated !== false || text.truncated;
      } else if (
        candidate.type === "INTEGER" &&
        Number.isSafeInteger(candidate.value)
      ) {
        field.value = candidate.value as number;
        field.hidden = false;
        field.truncated =
          candidate.truncated !== undefined && candidate.truncated !== false;
      } else if (
        candidate.type === "BOOLEAN" &&
        typeof candidate.value === "boolean"
      ) {
        field.value = candidate.value;
        field.hidden = false;
        field.truncated =
          candidate.truncated !== undefined && candidate.truncated !== false;
      }
    }
    if (field.hidden || field.truncated) {
      complete = false;
      if (required || field.important || duplicateKeys.has(field.key))
        approvable = false;
    }
    fields.push(field);
  }
  const scope = intent?.resourceScope;
  const owner = scope?.values.owner;
  const repository = scope?.values.repository;
  const fixedRepositoryName =
    scope?.kind === "GITHUB_REPOSITORY" &&
    typeof owner === "string" &&
    /^[A-Za-z0-9][A-Za-z0-9-]{0,38}$/.test(owner) &&
    typeof repository === "string" &&
    /^[A-Za-z0-9_.-]{1,100}$/.test(repository)
      ? `${owner}/${repository}`
      : undefined;
  const selectedName = fields.find(
    (field) =>
      field.key === "repository_full_name" && !field.hidden && !field.truncated,
  )?.value;
  const selectedID = fields.find(
    (field) =>
      field.key === "repository_id" && !field.hidden && !field.truncated,
  )?.value;
  const scopedRepositoryName =
    scope?.kind === "GITHUB_SCOPE" &&
    intent?.definitionKey === "github" &&
    intent.capabilityKey === intent.operation &&
    intent.operation.startsWith("github.") &&
    ["ALL_ACCESSIBLE", "SELECTED"].includes(scope.values.scope_kind ?? "") &&
    typeof selectedName === "string" &&
    /^[A-Za-z0-9_.-]{1,100}\/[A-Za-z0-9_.-]{1,100}$/.test(selectedName) &&
    !selectedName.split("/").some((part) => part === "." || part === "..") &&
    typeof selectedID === "number" &&
    Number.isSafeInteger(selectedID) &&
    selectedID > 0
      ? selectedName
      : undefined;
  const repositoryName = fixedRepositoryName ?? scopedRepositoryName;
  const operationLabel = displayText(preview?.operationLabel, 120);
  const summary = displayText(preview?.summary, 500);
  const sshTarget = nativeSSHIntent(intent)
    ? observedSSHAddress(fields)
    : undefined;
  if (nativeSSHIntent(intent) && !sshTarget) approvable = false;
  if (
    intent &&
    applicationGate(intent) &&
    (!complete || !applicationPins(intent, fields))
  ) {
    complete = approvable = false;
  }
  const jiraTarget = jiraDescriptionTarget(intent, fields);
  const targetLabel =
    repositoryName ??
    sshTarget ??
    jiraTarget ??
    integrationTargetLabel(intent, fields);
  if (
    intent?.operation === "jira.issue.description.update" &&
    (!complete || !jiraTarget)
  )
    approvable = false;
  const issue = fields.find(
    (field) =>
      field.key === "issue_number" && !field.hidden && !field.truncated,
  );
  const commentIssue =
    intent?.definitionKey === "github" &&
    intent.operation === "github.issue.comment.create" &&
    intent.capabilityKey === "github.issue.comment.create" &&
    repositoryName &&
    typeof issue?.value === "number" &&
    issue.value > 0
      ? issue.value
      : undefined;
  const technical: Record<string, string | number | boolean> = {};
  if (
    typeof preview?.inputDigest === "string" &&
    /^(?:sha256:)?[a-f0-9]{64}$/.test(preview.inputDigest)
  )
    technical.inputDigest = preview.inputDigest;
  if (
    Number.isSafeInteger(preview?.inputBytes) &&
    Number(preview?.inputBytes) >= 0
  )
    technical.inputBytes = preview?.inputBytes as number;
  if (typeof preview?.contentComplete === "boolean")
    technical.contentComplete = preview.contentComplete;
  if (
    typeof preview?.approvalPolicy === "string" &&
    ["NONE", "HUMAN_EACH_EFFECT", "HUMAN_SCOPED"].includes(
      preview.approvalPolicy,
    )
  )
    technical.approvalPolicy = preview.approvalPolicy;
  // fields и неизвестные preview keys не возвращаются в raw technical fallback.
  return {
    fields,
    complete,
    approvable,
    operationLabel,
    summary,
    targetLabel,
    repositoryName,
    commentIssue,
    technical,
  };
}

function applicationGate(intent: IntegrationIntent): boolean {
  return (
    intent.operation === "application.build" ||
    (intent.operation === "ssh.compose.deploy" &&
      intent.resourceScope.values.runtime_image === "APPLICATION")
  );
}

function applicationPins(
  intent: IntegrationIntent,
  fields: IntegrationEffectField[],
): boolean {
  const scope = intent.resourceScope;
  const build = intent.operation === "application.build";
  if (
    intent.definitionKey !== "ssh-compose" ||
    intent.operation !== intent.capabilityKey ||
    scope.kind !== "SSH_TARGET" ||
    scope.values.runtime_image !== "APPLICATION" ||
    !scope.values.owner ||
    !scope.values.repository ||
    !scope.values.address ||
    !scope.values.user ||
    !/^ssh_[a-f0-9]{32}$/.test(scope.values.target_ref ?? "") ||
    intent.effectPreview.approvalPolicy !== "HUMAN_EACH_EFFECT" ||
    intent.effectPreview.risk !== (build ? "SENSITIVE" : "WRITE")
  )
    return false;
  const matches = (key: string, pattern: RegExp) => {
    const field = fields.find(
      (f) => f.key === key && !f.hidden && !f.truncated,
    );
    return typeof field?.value === "string" && pattern.test(field.value);
  };
  if (!matches("merged_sha", /^[a-f0-9]{40}$/)) return false;
  if (build) return matches("merge_invocation_ref", /^inv_[a-zA-Z0-9_-]+$/);
  return (
    matches("inspect_invocation_ref", /^inv_[a-zA-Z0-9_-]+$/) &&
    matches("tree_sha", /^[a-f0-9]{40}$/) &&
    matches("bundle_sha256", /^[a-f0-9]{64}$/) &&
    matches("runtime_image", /^sha256:[a-f0-9]{64}$/) &&
    matches("admission_sha256", /^[a-f0-9]{64}$/)
  );
}

function jiraDescriptionTarget(
  intent: IntegrationIntent | undefined,
  fields: IntegrationEffectField[],
): string | undefined {
  if (
    intent?.operation !== "jira.issue.description.update" ||
    intent.capabilityKey !== intent.operation ||
    intent.definitionKey !== "jira-server-dc" ||
    intent.resourceScope.kind !== "JIRA_PROJECT" ||
    intent.effectPreview.approvalPolicy !== "HUMAN_EACH_EFFECT" ||
    intent.effectPreview.risk !== "WRITE" ||
    fields.length !== 7
  )
    return;
  const value = (key: string, format: "SHORT_TEXT" | "CODE" = "SHORT_TEXT") => {
    const field = fields.find(
      (field) =>
        field.key === key &&
        field.important &&
        !field.hidden &&
        !field.truncated &&
        field.format === format,
    );
    return typeof field?.value === "string" ? field.value : undefined;
  };
  const issue = value("issue_key");
  const before = value("current_description", "CODE");
  const proposed = value("description_wiki", "CODE");
  if (
    !issue ||
    !/^[A-Z][A-Z0-9_]*-[1-9][0-9]*$/.test(issue) ||
    issue.split("-")[0] !== intent.resourceScope.values.project_key ||
    before === undefined ||
    !proposed?.trim() ||
    proposed === before ||
    !value("updated") ||
    !value("source_receipt_ref") ||
    !/^[0-9a-f]{64}$/.test(value("description_sha256") ?? "") ||
    !/^[1-9][0-9]*$/.test(value("issue_id") ?? "")
  )
    return;
  return issue;
}

function nativeSSHIntent(intent: IntegrationIntent | undefined): boolean {
  return (
    intent?.resourceScope.kind === "SSH_TARGET" &&
    (intent.definitionKey === "ssh-managed" ||
      intent.definitionKey === "ssh-execute")
  );
}

function observedSSHAddress(
  fields: IntegrationEffectField[],
): string | undefined {
  const value = (key: string) =>
    fields.find(
      (field) =>
        field.key === key &&
        field.format === "SHORT_TEXT" &&
        !field.hidden &&
        !field.truncated,
    )?.value;
  const host = value("ssh_host"),
    login = value("ssh_login");
  if (
    typeof host !== "string" ||
    !/^[0-9a-f:.]{1,45}$/.test(host) ||
    !/[.:]/.test(host) ||
    typeof login !== "string" ||
    !/^[a-z_][a-z0-9_-]{0,31}$/.test(login) ||
    login === "root"
  )
    return undefined;
  return `${login}@${host.includes(":") ? `[${host}]` : host}`;
}

function integrationTargetLabel(
  intent: IntegrationIntent | undefined,
  fields: IntegrationEffectField[],
): string | undefined {
  const values = intent?.resourceScope.values;
  if (!values) return undefined;
  const address = displayText(values.address, 256);
  const user = displayText(values.user, 96);
  if (intent.resourceScope.kind === "SSH_TARGET" && address && user)
    return `${user}@${address}`;
  const parts = ["resource", "path"].flatMap((key) => {
    const field = fields.find(
      (field) => field.key === key && !field.hidden && !field.truncated,
    );
    const value = displayText(field?.value, 1024);
    return value ? [value] : [];
  });
  if (intent.resourceScope.kind === "SSH_TARGET") {
    const targetRef = displayText(values.target_ref, 96);
    return [intent.connectionName, targetRef, ...parts]
      .filter(Boolean)
      .join(" · ");
  }
  return (
    [
      values.project_path,
      values.group_path,
      values.project_key,
      values.space_key,
      values.channel,
      values.mailbox_id,
      values.journal,
      values.base_url,
    ]
      .map((value) => displayText(value, 2048))
      .find(Boolean) ?? displayText(intent.connectionName, 160)
  );
}

export function canApproveIntegrationPreview(
  intent: IntegrationIntent | undefined,
): boolean {
  if (!intent) return true;
  const preview = integrationEffectPreview(intent);
  if (
    intent.operation === "jira.issue.description.update" ||
    applicationGate(intent) ||
    nativeSSHIntent(intent) ||
    typeof intent.effectPreview.approvalAvailable === "boolean"
  )
    return preview.approvable;
  return (
    preview.complete || intent.operation === "github.repository.bundle.publish"
  );
}
