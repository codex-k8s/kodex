import type { WorkflowResultRequirement } from "@/shared/api/generated/openapi/types.gen";
import {
  nativeWorkflowEvidenceProfile,
  validPDLCFileTarget,
  validPDLCPullTarget,
} from "@/shared/api/workflow-pdlc";

export const workflowResultKinds = [
  "ARTIFACT",
  "ARTIFACT_REVIEW",
  "REPOSITORY_FILE",
  "PR_COMMENT",
  "PULL_REQUEST",
  "REVIEW",
  "QA",
  "INTEGRATION_RECEIPT",
  "DEPLOYMENT",
] as const;
export type WorkflowExecutionMode = "MANAGER_DRIVEN" | "SERVER_DAG_V1";
export type WorkflowResultContract = {
  ref?: string;
  dependsOn?: string[];
  resultRequirements?: WorkflowResultRequirement[];
};
type Item = Record<string, unknown>;
const encoder = new TextEncoder();
const byteLength = (value: string) => encoder.encode(value).length;
export function workflowItem(value: unknown): value is Item {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
export function missingWorkflowFileAccess(
  requirements: unknown,
  capabilities: unknown,
): boolean {
  return (
    Array.isArray(requirements) &&
    requirements.some(
      (item) => workflowItem(item) && item.kind === "ARTIFACT",
    ) &&
    !(
      Array.isArray(capabilities) &&
      capabilities.includes("platform.artifact.manage")
    )
  );
}
export function validWorkflowKey(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length >= 1 &&
    value.length <= 96 &&
    !/[^A-Za-z0-9_-]/u.test(value)
  );
}
function boundedText(value: unknown, max: number): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    byteLength(value) <= max &&
    !["\0", "\r", "\n"].some((character) => value.includes(character))
  );
}

export function workflowArtifactFileNameIssue(
  value: unknown,
): "required" | "format" | "reserved" | undefined {
  if (value === "") return "required";
  if (
    !boundedText(value, 160) ||
    /[/\\]/u.test(value) ||
    value === "." ||
    value === ".."
  )
    return "format";
  if (value === "result.md" || value === "workspace-write-result.json")
    return "reserved";
}

// Проверка формы до отправки; полномочия и доказательства проверяет сервер.
export function validWorkflowRequirements(
  value: unknown,
  dependencies: string[],
  profile?: unknown,
): value is WorkflowResultRequirement[] {
  if (profile !== undefined && !nativeWorkflowEvidenceProfile(profile))
    return false;
  if (!Array.isArray(value) || value.length < 1 || value.length > 4)
    return false;
  const seen = new Set<string>();
  const verified: Item[] = [];
  for (const item of value) {
    if (
      !workflowItem(item) ||
      !validWorkflowKey(item.key) ||
      seen.has(item.key)
    )
      return false;
    seen.add(item.key);
    const keys = ["key", "kind"];
    switch (item.kind) {
      case "ARTIFACT":
        keys.push("fileName", "mediaType");
        if (
          workflowArtifactFileNameIssue(item.fileName) ||
          !boundedText(item.mediaType, 160)
        )
          return false;
        break;
      case "ARTIFACT_REVIEW":
        keys.push("subjectStepKey", "subjectResultKey");
        if (!validWorkflowKey(item.subjectResultKey)) return false;
        break;
      case "PULL_REQUEST":
        keys.push("repository");
        if (profile === "GITHUB_PDLC_V1") {
          keys.push("targetRef");
          if (!validPDLCPullTarget(item.repository, item.targetRef))
            return false;
        }
        break;
      case "REPOSITORY_FILE":
        keys.push("repository", "targetRef", "branch", "fileName");
        if (
          profile !== "GITHUB_PDLC_V1" ||
          !validPDLCFileTarget(
            item.repository,
            item.branch,
            item.fileName,
            item.targetRef,
          )
        )
          return false;
        break;
      case "PR_COMMENT":
        keys.push("repository", "targetRef");
        if (
          profile !== "GITHUB_PDLC_V1" ||
          !validPDLCPullTarget(item.repository, item.targetRef)
        )
          return false;
        break;
      case "REVIEW":
      case "QA":
        keys.push("subjectStepKey");
        break;
      case "INTEGRATION_RECEIPT":
        keys.push("repository", "subjectStepKey", "operation");
        if (item.operation !== "github.pull_request.merge") return false;
        break;
      case "DEPLOYMENT":
        keys.push("repository", "subjectStepKey", "operation", "targetRef");
        if (
          item.operation !== "ssh.compose.deploy" ||
          !boundedText(item.targetRef, 96) ||
          !item.targetRef.startsWith("ssh_")
        )
          return false;
        break;
      default:
        return false;
    }
    if (item.kind === "QA" && nativeWorkflowEvidenceProfile(profile))
      keys.push("evidenceKey");
    if (
      Object.keys(item).some((key) => !keys.includes(key)) ||
      keys.some((key) => typeof item[key] !== "string" || item[key] === "")
    )
      return false;
    if (
      keys.includes("repository") &&
      (!boundedText(item.repository, 200) ||
        /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/u.exec(item.repository)?.[0] !==
          item.repository)
    )
      return false;
    if (
      keys.includes("subjectStepKey") &&
      (typeof item.subjectStepKey !== "string" ||
        !dependencies.includes(item.subjectStepKey))
    )
      return false;
    verified.push(item);
  }
  if (nativeWorkflowEvidenceProfile(profile)) {
    for (const kind of ["REVIEW", "QA"]) {
      if (verified.filter((item) => item.kind === kind).length > 1)
        return false;
    }
    for (const item of verified) {
      if (
        item.kind === "QA" &&
        (!validWorkflowKey(item.evidenceKey) ||
          !verified.some(
            (report) =>
              report.key === item.evidenceKey &&
              report.kind === "ARTIFACT" &&
              report.mediaType === "application/json",
          ))
      )
        return false;
    }
  }
  if (profile === "GITHUB_PDLC_V1") {
    const targets = verified.filter((item) =>
      ["REPOSITORY_FILE", "PR_COMMENT", "PULL_REQUEST"].includes(
        String(item.kind),
      ),
    );
    for (const kind of ["REPOSITORY_FILE", "PR_COMMENT", "PULL_REQUEST"])
      if (targets.filter((item) => item.kind === kind).length > 1) return false;
    if (
      targets.some(
        (item) =>
          item.repository !== targets[0]?.repository ||
          item.targetRef !== targets[0]?.targetRef,
      )
    )
      return false;
    if (
      targets.some((item) => item.kind === "PULL_REQUEST") &&
      !targets.some((item) => item.kind === "REPOSITORY_FILE")
    )
      return false;
  }
  return true;
}

// Вычисляем доступные предметы в порядке этапов. При возврате автору
// промежуточный этап должен однозначно вести к одному источнику PR.
export function workflowReviewSubjects(
  steps: unknown,
  keyField: "ref" | "key",
  reworkPolicy: unknown,
  profile?: unknown,
): { allowed?: ReadonlySet<string>; invalidSteps: number[] } {
  const upstream = reworkPolicy === "OWNER_APPROVED_UPSTREAM_V1";
  const direct = nativeWorkflowEvidenceProfile(profile);
  const invalidSteps: number[] = [];
  if (!upstream && !direct) return { invalidSteps };
  const authors = new Map<string, string>();
  if (Array.isArray(steps)) {
    for (const [index, step] of steps.entries()) {
      if (!workflowItem(step) || !Array.isArray(step.resultRequirements))
        continue;
      const key = step[keyField];
      const requirements = step.resultRequirements.filter(workflowItem);
      let author: string | undefined;
      let ambiguous = false;
      let invalid = false;
      for (const result of requirements) {
        if (result.kind !== "REVIEW" && result.kind !== "QA") continue;
        const subject = result.subjectStepKey;
        const source = typeof subject === "string" && authors.get(subject);
        if (!source) {
          invalid = true;
          break;
        }
        if (author && author !== source) ambiguous = true;
        author = source;
      }
      if (invalid) {
        invalidSteps.push(index + 1);
        continue;
      }
      if (
        !validWorkflowKey(key) ||
        (upstream &&
          requirements.some(
            (r) => r.kind === "INTEGRATION_RECEIPT" || r.kind === "DEPLOYMENT",
          ))
      )
        continue;
      const pulls = requirements.filter(
        (r) => r.kind === "PULL_REQUEST",
      ).length;
      if (pulls === 1 && (direct || !author)) authors.set(key, key);
      else if (pulls === 0 && !direct && !ambiguous && author)
        authors.set(key, author);
    }
  }
  return { allowed: new Set(authors.keys()), invalidSteps };
}

export function validWorkflowDAG(
  steps: unknown,
  concurrency: unknown,
  text: string,
  keyField: "ref" | "key",
  reworkPolicy: unknown = "",
  profile?: unknown,
  allowEmpty = false,
): boolean {
  if (
    !Array.isArray(steps) ||
    (!allowEmpty && steps.length < 1) ||
    steps.length > 12 ||
    typeof concurrency !== "number" ||
    !Number.isInteger(concurrency) ||
    concurrency < 1 ||
    concurrency > 2 ||
    byteLength(text) > 8192
  )
    return false;
  if (
    reworkPolicy !== undefined &&
    reworkPolicy !== "" &&
    reworkPolicy !== "OWNER_APPROVED_UPSTREAM_V1"
  )
    return false;
  const published = new Map<string, WorkflowResultRequirement[]>();
  const agents = new Map<string, string>();
  const reviewers = new Map<string, string>();
  if (
    workflowReviewSubjects(steps, keyField, reworkPolicy, profile).invalidSteps
      .length
  )
    return false;
  for (const step of steps) {
    if (!workflowItem(step)) return false;
    const key = step[keyField];
    const deps: unknown = step.dependsOn;
    if (
      !validWorkflowKey(key) ||
      agents.has(key) ||
      typeof step.agentRef !== "string" ||
      !step.agentRef ||
      !Array.isArray(deps) ||
      deps.length > 8 ||
      new Set(deps).size !== deps.length ||
      !deps.every(
        (dep): dep is string => typeof dep === "string" && agents.has(dep),
      ) ||
      !validWorkflowRequirements(step.resultRequirements, deps, profile)
    )
      return false;
    if (
      !Array.isArray(step.requiredCapabilityKeys) ||
      step.requiredCapabilityKeys.some(
        (cap) =>
          cap === "platform.run.delegate" || cap === "platform.run.launch",
      )
    )
      return false;
    for (const requirement of step.resultRequirements) {
      if (
        requirement.kind === "ARTIFACT_REVIEW" &&
        (reworkPolicy !== "OWNER_APPROVED_UPSTREAM_V1" ||
          !published
            .get(requirement.subjectStepKey ?? "")
            ?.some(
              (result) =>
                result.kind === "ARTIFACT" &&
                result.key === requirement.subjectResultKey,
            ))
      )
        return false;
      if (
        requirement.kind !== "REVIEW" &&
        requirement.kind !== "ARTIFACT_REVIEW"
      )
        continue;
      const subject = requirement.subjectStepKey ?? "";
      const reviewer = `${subject}:${step.agentRef}`;
      if (
        agents.get(subject) === step.agentRef ||
        (reviewers.has(reviewer) && reviewers.get(reviewer) !== key)
      )
        return false;
      reviewers.set(reviewer, key);
    }
    agents.set(key, step.agentRef);
    published.set(key, step.resultRequirements);
  }
  return true;
}

export function newWorkflowStepKey(keys: unknown[]): string {
  let index = 1;
  while (keys.includes(`step-${String(index)}`)) index++;
  return `step-${String(index)}`;
}

// Переключение режима не выводит зависимости по порядку и не удаляет старые поля молча:
// вызывающая форма предварительно показывает подтверждение изменения режима.
export function workflowModeSteps<T extends object>(
  steps: T[],
  mode: WorkflowExecutionMode,
  keyField: "ref" | "key",
  keepLegacyKey: boolean,
): T[] {
  const keys = steps.map((step) => (step as Item)[keyField]);
  return steps.map((step) => {
    const next = { ...step } as Item;
    if (mode === "SERVER_DAG_V1") {
      if (!next[keyField]) {
        next[keyField] = newWorkflowStepKey(keys);
        keys.push(next[keyField]);
      }
      next.dependsOn ??= [];
      next.resultRequirements ??= [];
    } else {
      delete next.dependsOn;
      delete next.resultRequirements;
      if (!keepLegacyKey) {
        if (keyField === "ref") delete next.ref;
        else delete next.key;
      }
    }
    return next as T;
  });
}

// Выбор profile меняет только редактируемые QA selectors; published snapshots и evidence не меняются.
export function workflowEvidenceProfileSteps<T extends object>(
  steps: T[],
  profile: unknown,
): T[] {
  return steps.map((step) => {
    const next = { ...step } as Item;
    if (Array.isArray(next.resultRequirements))
      next.resultRequirements = next.resultRequirements.map((item: unknown) => {
        if (!workflowItem(item)) return item;
        const requirement = { ...item };
        if (!nativeWorkflowEvidenceProfile(profile))
          delete requirement.evidenceKey;
        else if (requirement.kind === "QA") requirement.evidenceKey ??= "";
        return requirement;
      });
    return next as T;
  });
}
