import type { Agent, Workflow } from "@/shared/api/generated/openapi/types.gen";
import type { ExecutionTargetPickerOption } from "@/shared/api/execution-target-picker";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";
import type { SourceTarget } from "./form";

interface TargetCatalog {
  agents: Record<string, Agent>;
  workflows: Record<string, Workflow>;
}

function describeTarget(item: Agent | Workflow): SourceTarget | undefined {
  const base = {
    projectRef: item.projectRef,
    ref: item.ref,
    name: item.name,
    resourceVersion: item.version,
  };
  if (!("inputFields" in item))
    return { ...base, type: "AGENT", version: item.version };
  if (
    item.state !== "PUBLISHED" ||
    !item.revision ||
    !item.publishedRevisionRef ||
    item.revisionRef !== item.publishedRevisionRef
  )
    return;
  return {
    ...base,
    type: "WORKFLOW",
    version: item.revision,
    inputs: item.inputFields.map((field) => ({
      key: field.key,
      label: field.label,
      type:
        field.valueType === "NUMBER" || field.valueType === "BOOLEAN"
          ? field.valueType
          : "STRING",
      required: field.required,
    })),
  };
}

// Каталог добавляет только подписи. Версия правила меняется исключительно при явном выборе.
export function ruleTargetStatus(
  catalog: TargetCatalog,
  projectRef: string,
  pin: SourceTarget,
): { view?: SourceTarget; newerVersion?: number } | undefined {
  if (
    !pin.ref ||
    !pin.version ||
    (pin.projectRef && pin.projectRef !== projectRef)
  )
    return;
  const item =
    pin.type === "AGENT" ? catalog.agents[pin.ref] : catalog.workflows[pin.ref];
  if (item && (item.ref !== pin.ref || item.projectRef !== projectRef)) return;
  // Выбор в поиске может быть новее уже загруженной страницы проекта.
  if (!item || (pin.resourceVersion && pin.resourceVersion > item.version))
    return pin.projectRef === projectRef ? { view: pin } : undefined;
  const current = describeTarget(item);
  if (current?.type !== pin.type || !current.version) return;
  if (current.version === pin.version) return { view: current };
  // При расхождении не переносим в правило имя и схему полей другой версии.
  if (current.version > pin.version) return { newerVersion: current.version };
}

export function ruleTargetView(
  catalog: TargetCatalog,
  projectRef: string,
  pin: SourceTarget,
) {
  return ruleTargetStatus(catalog, projectRef, pin)?.view;
}

// Список сопоставляет строки по ref. Новая ревизия не должна подменять заголовок закреплённой.
export function rulePickerRef(target: SourceTarget) {
  return target.ref
    ? [target.ref, target.version, target.resourceVersion].join(":")
    : "";
}

export interface RuleOption extends AsyncEntityOption {
  pin: SourceTarget;
}

export function ruleOption(
  projectRef: string,
  type: SourceTarget["type"],
  option: ExecutionTargetPickerOption | AsyncEntityOption,
): RuleOption | undefined {
  if (
    !("target" in option) ||
    option.targetType !== type ||
    option.target.projectRef !== projectRef ||
    option.target.ref !== option.ref
  )
    return;
  const pin = describeTarget(option.target);
  if (pin?.type !== type || !pin.version) return;
  return {
    ...option,
    ref: rulePickerRef(pin),
    meta: [
      "v" + String(pin.version),
      type === "AGENT" && option.meta !== option.title && option.meta,
    ]
      .filter(Boolean)
      .join(" · "),
    pin,
  };
}
