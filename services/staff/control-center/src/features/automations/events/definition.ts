import type {
  AutomationCondition,
  AutomationDefinition,
  AutomationField,
  AutomationTarget,
} from "@/shared/api/generated/openapi/types.gen";
import {
  eventTypes,
  isGroup,
  literal,
  maxDepth,
  needsValue,
  newBranch,
  newRule,
  newTarget,
  newTest,
  validateRule,
  type BranchForm,
  type MappingForm,
  type RuleForm,
  type TestForm,
} from "./form";

const invalid = "Invalid automation definition";
function condition(test: TestForm): AutomationCondition {
  if (isGroup(test.op))
    return { op: test.op, terms: test.terms.map(condition) };
  return {
    op: test.op,
    path: test.path,
    ...(needsValue(test.op)
      ? { valueJson: literal(test.kind, test.value) }
      : {}),
  };
}
function mapping(field: MappingForm): AutomationField {
  return {
    key: field.key,
    kind: field.kind,
    required: field.required,
    ...(field.entire ? { entire: true } : { path: field.path }),
    ...(field.useFallback
      ? { fallbackJson: literal(field.kind, field.fallback) }
      : {}),
  };
}
function target(branch: BranchForm): AutomationTarget {
  const base = {
    key: branch.key,
    kind: branch.kind,
    files: branch.files.map((file) => ({ ...file })),
  };
  if (branch.kind === "WEBHOOK")
    return {
      ...base,
      connectionRef: branch.connectionRef,
      connectionVersion: branch.connectionVersion,
    };
  return {
    ...base,
    targetRef: branch.target.ref,
    targetVersion: branch.target.version,
    ...(branch.kind === "AGENT"
      ? { automationText: branch.automationText }
      : {}),
  };
}

// В сеть попадают только данные контракта, без образца, имён из каталога
// и скрытых полей ранее выбранного адресата.
export function definition(form: RuleForm): AutomationDefinition {
  if (validateRule(form)) throw new Error(invalid);
  const source =
    form.source === "WEBHOOK"
      ? { kind: form.source, eventTypes: eventTypes(form.eventTypes) }
      : {
          kind: form.source,
          outcomes: [...form.outcomes],
          targetType: form.sourceTarget.type,
          targetRef: form.sourceTarget.ref,
          targetVersion: form.sourceTarget.version,
        };
  const branches = form.branches.map((item) => ({
    key: item.key,
    ...(item.default ? { default: true } : {}),
    ...(item.when ? { when: condition(item.when) } : {}),
    fields: item.fields.map(mapping),
  }));
  return {
    name: form.name.trim(),
    source,
    routing: { mode: form.mode, branches },
    targets: form.branches.map(target),
    maxConcurrent: form.maxConcurrent,
    maxAttempts: form.maxAttempts,
  };
}

function fromLiteral(json: string) {
  const text = json.trim();
  if (text.startsWith('"')) {
    const value: unknown = JSON.parse(text);
    if (typeof value !== "string") throw new Error(invalid);
    return value;
  }
  return text;
}
function fromCondition(input: AutomationCondition, depth = 0): TestForm {
  if (depth > maxDepth) throw new Error(invalid);
  const test = newTest(input.op);
  if (isGroup(input.op)) {
    if (input.path || input.valueJson || !input.terms?.length)
      throw new Error(invalid);
    test.terms = input.terms.map((item) => fromCondition(item, depth + 1));
    return test;
  }
  if (input.terms?.length) throw new Error(invalid);
  test.path = input.path ?? "";
  const json = input.valueJson?.trim();
  if (needsValue(input.op)) {
    if (!json) throw new Error(invalid);
    test.kind = json.startsWith('"')
      ? "STRING"
      : json === "null"
        ? "NULL"
        : json === "true" || json === "false"
          ? "BOOLEAN"
          : "NUMBER";
    test.value = fromLiteral(json);
  } else if (json) throw new Error(invalid);
  return test;
}
function fromMapping(field: AutomationField): MappingForm {
  const json = field.fallbackJson;
  if (json && (field.kind === "STRING") !== json.trim().startsWith('"'))
    throw new Error(invalid);
  return {
    key: field.key,
    path: field.path ?? "",
    kind: field.kind,
    required: !!field.required,
    entire: !!field.entire,
    useFallback: !!json,
    fallback: json ? fromLiteral(json) : "",
  };
}

export function editRule(rule: AutomationDefinition): RuleForm {
  const { source, routing } = rule;
  if (
    !["WEBHOOK", "RUN_FINISHED"].includes(source.kind) ||
    !["FIRST", "ALL"].includes(routing.mode)
  )
    throw new Error(invalid);
  const form = newRule();
  form.name = rule.name;
  form.maxAttempts = rule.maxAttempts;
  form.maxConcurrent = rule.maxConcurrent;
  form.source = source.kind;
  form.mode = routing.mode;
  if (source.kind === "WEBHOOK") {
    form.eventTypes = source.eventTypes?.join(", ") ?? "";
  } else {
    if (source.targetType !== "AGENT" && source.targetType !== "WORKFLOW")
      throw new Error(invalid);
    form.sourceTarget = {
      ...newTarget(source.targetType),
      ref: source.targetRef ?? "",
      version: source.targetVersion,
    };
    form.outcomes = (source.outcomes ?? []).map((outcome) => {
      if (
        outcome !== "SUCCEEDED" &&
        outcome !== "FAILED" &&
        outcome !== "CANCELLED"
      )
        throw new Error(invalid);
      return outcome;
    });
  }
  const targets = new Map(rule.targets.map((item) => [item.key, item]));
  if (
    targets.size !== rule.targets.length ||
    targets.size !== routing.branches.length
  )
    throw new Error(invalid);
  form.branches = routing.branches.map((branch) => {
    const dst = targets.get(branch.key);
    if (!dst || !["AGENT", "WORKFLOW", "WEBHOOK"].includes(dst.kind))
      throw new Error(invalid);
    const item = newBranch(branch.key);
    item.default = !!branch.default;
    item.when = branch.when ? fromCondition(branch.when) : undefined;
    item.fields = (branch.fields ?? []).map(fromMapping);
    item.kind = dst.kind;
    if (dst.kind === "WEBHOOK") {
      item.connectionRef = dst.connectionRef ?? "";
      item.connectionVersion = dst.connectionVersion;
    } else {
      item.target = {
        ...newTarget(dst.kind),
        ref: dst.targetRef ?? "",
        version: dst.targetVersion,
      };
      item.automationText = dst.automationText ?? "";
    }
    item.files = (dst.files ?? []).map((file) => ({ ...file }));
    return item;
  });
  if (validateRule(form)) throw new Error(invalid);
  return form;
}
