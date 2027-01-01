// Состояние формы хранит числа текстом. Приведение к Number изменило бы
// большие идентификаторы и десятичные значения ещё до проверки сервером.
export const fieldKinds = [
  "STRING",
  "NUMBER",
  "BOOLEAN",
  "LIST",
  "OBJECT",
] as const;
export type FieldKind = (typeof fieldKinds)[number];
export const operators = [
  "EQ",
  "NE",
  "GT",
  "GE",
  "LT",
  "LE",
  "EXISTS",
  "MISSING",
  "AND",
  "OR",
] as const;
export type Operation = (typeof operators)[number];
export type ValueKind = FieldKind | "NULL";
export interface TestForm {
  op: Operation;
  path: string;
  kind: "STRING" | "NUMBER" | "BOOLEAN" | "NULL";
  value: string;
  terms: TestForm[];
}
export interface MappingForm {
  key: string;
  path: string;
  kind: FieldKind;
  required: boolean;
  entire: boolean;
  useFallback: boolean;
  fallback: string;
}
export interface SourceTarget {
  projectRef?: string;
  resourceVersion?: number;
  type: "AGENT" | "WORKFLOW";
  ref: string;
  version?: number;
  name: string;
  inputs?: { key: string; label: string; type: FieldKind; required: boolean }[];
}
export interface BranchForm {
  key: string;
  when?: TestForm;
  default: boolean;
  fields: MappingForm[];
  kind: "AGENT" | "WORKFLOW" | "WEBHOOK";
  target: SourceTarget;
  automationText: string;
  connectionRef: string;
  connectionVersion?: number;
  files: { path: string; mode: "INLINE" | "LINK"; required: boolean }[];
}

export function newTarget(type: SourceTarget["type"] = "AGENT"): SourceTarget {
  return { type, ref: "", name: "" };
}
export function newTest(op: Operation = "EQ"): TestForm {
  return {
    op,
    path: "",
    kind: ["GT", "LT", "GE", "LE"].includes(op) ? "NUMBER" : "STRING",
    value: "",
    terms: isGroup(op) ? [newTest()] : [],
  };
}
export function isGroup(op: Operation): boolean {
  return op === "AND" || op === "OR";
}
export function needsValue(op: Operation): boolean {
  return !isGroup(op) && op !== "EXISTS" && op !== "MISSING";
}
export function newField(): MappingForm {
  return {
    key: "",
    path: "",
    kind: "STRING",
    required: true,
    entire: false,
    useFallback: false,
    fallback: "",
  };
}
export function newBranch(key: string): BranchForm {
  return {
    key,
    default: false,
    fields: [],
    kind: "AGENT",
    target: newTarget(),
    automationText: "",
    connectionRef: "",
    files: [],
  };
}

export const maxDocumentSize = 256 * 1024;
export const maxBranches = 16;
export const maxFields = 64;
export const maxDepth = 4;
const pointerDepth = 16;
const maxConditions = 128;
const maxLiteralSize = 8192;

export function byteLength(value: string): number {
  return new TextEncoder().encode(value).length;
}

export function validPointer(value: string): boolean {
  return (
    value.startsWith("/") &&
    byteLength(value) <= 512 &&
    value.split("/").length <= pointerDepth + 1 &&
    !/~(?![01])/.test(value)
  );
}
export function validRuleKey(key: string): boolean {
  return (
    /^[a-zA-Z][a-zA-Z0-9_-]{0,63}$/.test(key) &&
    !["constructor", "prototype"].includes(key)
  );
}

// Распознаём только имена путей. Пример остаётся в исходном виде, без
// округления сумм, удаления повторных ключей или подстановки переменных.
export function samplePaths(
  text: string,
  acceptedTypes?: string[],
): string[] | undefined {
  if (!text.trim() || byteLength(text) > maxDocumentSize) return;
  let sample: unknown;
  try {
    sample = JSON.parse(text);
  } catch {
    return;
  }
  if (!sample || typeof sample !== "object" || Array.isArray(sample)) return;
  if (
    acceptedTypes &&
    (!("eventType" in sample) ||
      typeof sample.eventType !== "string" ||
      !sample.eventType ||
      !acceptedTypes.includes(sample.eventType))
  )
    return;
  const paths: string[] = [];
  function append(value: unknown, base: string, depth: number) {
    if (!value || typeof value !== "object" || depth >= pointerDepth) return;
    for (const [name, item] of Object.entries(value)) {
      if (paths.length >= 256) break;
      const path =
        base + "/" + name.replaceAll("~", "~0").replaceAll("/", "~1");
      if (byteLength(path) > 512) continue;
      paths.push(path);
      append(item, path, depth + 1);
    }
  }
  append(sample, "", 0);
  return paths;
}

export function literal(kind: ValueKind, value: string): string | undefined {
  const text =
    kind === "STRING"
      ? JSON.stringify(value)
      : kind === "NULL"
        ? "null"
        : value.trim();
  if (byteLength(text) > maxLiteralSize) return;
  if (kind === "NUMBER") {
    if (
      text.length > 128 ||
      !/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(text)
    )
      return;
    const power = text.split(/[eE]/)[1];
    if (power && Math.abs(Number(power)) > 128) return;
  }
  if (kind === "BOOLEAN" && !["true", "false"].includes(text)) return;
  if (kind === "OBJECT" || kind === "LIST") {
    try {
      const parsed: unknown = JSON.parse(text);
      if (
        !parsed ||
        typeof parsed !== "object" ||
        Array.isArray(parsed) !== (kind === "LIST")
      )
        return;
    } catch {
      return;
    }
  }
  return text;
}

export function validateBranches(branches: BranchForm[]) {
  let remaining = maxConditions;
  function validWhen(test: TestForm, depth: number): boolean {
    if (--remaining < 0 || depth > maxDepth || !operators.includes(test.op))
      return false;
    if (isGroup(test.op))
      return (
        test.terms.length > 0 &&
        test.terms.every((term) => validWhen(term, depth + 1))
      );
    if (!validPointer(test.path)) return false;
    if (!needsValue(test.op)) return true;
    if (test.op !== "EQ" && test.op !== "NE" && test.kind !== "NUMBER")
      return false;
    return literal(test.kind, test.value) !== undefined;
  }
  if (!branches.length || branches.length > maxBranches) return "count";
  const seen = new Set<string>();
  for (const [index, branch] of branches.entries()) {
    if (!validRuleKey(branch.key) || seen.has(branch.key)) return "branch";
    seen.add(branch.key);
    if (
      branch.default &&
      (branch.when || index === 0 || index !== branches.length - 1)
    )
      return "default";
    if (branch.when && !validWhen(branch.when, 0)) return "condition";
    const fields = new Set<string>();
    if (branch.fields.length > maxFields) return "mapping";
    for (const field of branch.fields) {
      if (
        !validRuleKey(field.key) ||
        fields.has(field.key) ||
        !fieldKinds.includes(field.kind)
      )
        return "mapping";
      fields.add(field.key);
      if (
        field.entire
          ? field.kind !== "OBJECT" || field.useFallback || field.path !== ""
          : !validPointer(field.path)
      )
        return "path";
      if (
        field.useFallback &&
        literal(field.kind, field.fallback) === undefined
      )
        return "fallback";
    }
    if (branch.kind === "WEBHOOK") {
      if (!branch.connectionRef || !branch.connectionVersion)
        return "recipient";
    } else if (
      !branch.target.ref ||
      !branch.target.version ||
      branch.target.type !== branch.kind
    )
      return "target";
    const files = new Set<string>();
    for (const file of branch.files) {
      if (
        !file.path ||
        file.path.trim() !== file.path ||
        file.path.includes("\\") ||
        file.path.split("/").some((part) => ["", ".", ".."].includes(part)) ||
        files.has(file.path)
      )
        return "files";
      files.add(file.path);
    }
  }
  return undefined;
}

export interface RuleForm {
  name: string;
  source: "WEBHOOK" | "RUN_FINISHED";
  eventTypes: string;
  sourceTarget: SourceTarget;
  outcomes: Array<"SUCCEEDED" | "FAILED" | "CANCELLED">;
  mode: "FIRST" | "ALL";
  maxConcurrent: number;
  maxAttempts: number;
  branches: BranchForm[];
}

export function newRule(): RuleForm {
  return {
    name: "",
    source: "WEBHOOK",
    eventTypes: "",
    sourceTarget: newTarget(),
    outcomes: ["SUCCEEDED"],
    mode: "FIRST",
    maxConcurrent: 1,
    maxAttempts: 1,
    branches: [newBranch("main")],
  };
}

export function addBranch(branches: BranchForm[]) {
  if (branches.length >= maxBranches) return;
  let index = branches.length + 1;
  while (branches.some((branch) => branch.key === "branch_" + String(index)))
    index++;
  branches.splice(
    branches.length - (branches.at(-1)?.default ? 1 : 0),
    0,
    newBranch("branch_" + String(index)),
  );
}
export function eventTypes(text: string): string[] {
  return text.split(",").map((key) => key.trim());
}
export function validateRule(rule: RuleForm) {
  if (!rule.name.trim()) return "name";
  if (rule.source === "WEBHOOK") {
    if (
      rule.branches.some((item) => item.kind === "WEBHOOK" || item.files.length)
    )
      return "webhookDestination";
    const types = eventTypes(rule.eventTypes);
    if (types.some((type) => !type) || new Set(types).size !== types.length)
      return "events";
  } else if (
    !rule.sourceTarget.ref ||
    !rule.sourceTarget.version ||
    !rule.outcomes.length
  )
    return "source";
  if (
    !Number.isSafeInteger(rule.maxConcurrent) ||
    rule.maxConcurrent < 1 ||
    !Number.isSafeInteger(rule.maxAttempts) ||
    rule.maxAttempts < 1
  )
    return "limits";
  for (const branch of rule.branches) {
    if (branch.kind === "AGENT" && !branch.automationText.trim()) return "task";
  }
  return validateBranches(rule.branches);
}

export const previewReasons = [
  "SELECTED",
  "NO_MATCH",
  "PREVIOUS_MATCH",
  "MISSING_FIELD",
  "INVALID_TYPE",
  "OVERSIZE",
  "INVALID_INPUT",
  "NUMBER_PRECISION",
] as const;
export interface RuleDecision {
  key: string;
  reason: (typeof previewReasons)[number];
  field?: string;
  inputJson?: string;
}

export function exampleEvent(
  source: RuleForm["source"],
  type = "ticket.created",
) {
  const request = {
    request: { id: "001", amount: 1500, priority: "normal", approved: false },
    items: [{ name: "A", sum: 1500 }],
  };
  return JSON.stringify(
    source === "WEBHOOK"
      ? { eventType: type, ...request }
      : {
          state: "SUCCEEDED",
          input: request,
          runRef: "run_example",
          result: { summary: "OK", data: { amount: 1500 } },
        },
    null,
    2,
  );
}

export interface RecipientOption {
  ref: string;
  name: string;
  version: number;
}

// Смена ключа или адреса не должна незаметно перенаправить существующую ветку.
export function recipientAvailable(
  branch: BranchForm,
  recipients: readonly RecipientOption[],
) {
  return recipients.some(
    (item) =>
      item.ref === branch.connectionRef &&
      item.version === branch.connectionVersion,
  );
}
